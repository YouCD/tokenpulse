package bench

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"tokenpulse/internal/models"
)

// pointLabel renders a point's coordinates the way every log line names one:
// model/scenario/ctx/conc/rep. Context tiers are powers of two, so the /1024
// is exact for anything the UI can select.
func pointLabel(model, scenario string, ctxTier, conc, rep int) string {
	return fmt.Sprintf("%s/%s/%dK/conc%d/rep%d", model, scenario, ctxTier/1024, conc, rep)
}

// outTokens sums the output tokens across a point's requests.
func outTokens(p *models.Point) int {
	n := 0
	for _, r := range p.Reqs {
		if r != nil {
			n += r.OutTokens
		}
	}
	return n
}

// pointErrors collects the per-request failure reasons of a point. A point is
// only "not ok" because some request failed, and the reason lives on that
// request — without this the log would say "FAILED" and nothing else, which is
// the one thing an operator cannot act on.
func pointErrors(p *models.Point) string {
	var msgs []string
	for i, r := range p.Reqs {
		switch {
		case r == nil:
			msgs = append(msgs, fmt.Sprintf("req%d: no result returned", i))
		case r.Err != "":
			msgs = append(msgs, fmt.Sprintf("req%d: %s", r.ReqI, r.Err))
		}
	}
	if len(msgs) == 0 {
		if p.Err != "" {
			return p.Err
		}
		return "point marked not-ok without a per-request reason"
	}
	return strings.Join(msgs, "; ")
}

// runPoint executes a single benchmark point (model/scenario/ctx/conc/rep).
// Logging of start and result lives in iterateMatrix, which owns the progress
// counter this needs.
func (mr *MatrixRunner) runPoint(ctx context.Context, model, scenario string, ctxTier, conc, rep int) *models.Point {
	// Build messages for all concurrent requests
	msgsList := make([][]Message, conc)
	for i := range conc {
		// Generate unique nonce per request for cache busting
		nonce := fmt.Sprintf("%d-%d-%d", time.Now().UnixNano(), i, rep)
		msgs := buildMessages(scenario, ctxTier, nonce, mr.cfg.ReplyMode)
		msgsList[i] = msgs
	}

	// Execute all concurrent requests in parallel
	var wg sync.WaitGroup
	results := make([]*RequestResult, conc)

	startTime := time.Now()

	for i := range conc {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			params := RequestParams{
				Model:       model,
				Messages:    msgsList[idx],
				MaxTokens:   mr.cfg.MaxTokens,
				Temperature: mr.cfg.Temperature,
				Scenario:    scenario,
				Ctx:         ctxTier,
				Conc:        conc,
				ReqI:        idx,
				Rep:         rep,
				OnPreview: func(preview string) {
					mr.emitEvent(map[string]any{
						"type":     "preview",
						"model":    model,
						"scenario": scenario,
						"ctx":      ctxTier,
						"conc":     conc,
						"req":      idx,
						"preview":  preview,
					})
				},
				// Emit a tick the moment the first token arrives so the live TTFT
				// tile updates immediately, instead of waiting for the whole
				// request to finish (the completion tick below).
				OnFirstToken: func(ttftMs float64) {
					mr.emitTick(TickEvent{
						Type:     EventTick,
						Model:    model,
						Scenario: scenario,
						Ctx:      ctxTier,
						Conc:     conc,
						Req:      idx,
						Phase:    "first_token",
						TTFT:     ttftMs,
						Elapsed:  time.Since(startTime).Seconds() * 1000,
					})
				},
			}
			result, err := mr.client.One(ctx, params)
			results[idx] = result
			_ = err // the failure detail travels in result.Err, which drives AllOK

			// Emit tick events for real-time monitoring
			if result != nil && result.TTFT > 0 {
				mr.emitTick(TickEvent{
					Type:     EventTick,
					Model:    model,
					Scenario: scenario,
					Ctx:      ctxTier,
					Conc:     conc,
					Req:      idx,
					Phase:    "decode",
					Tokens:   result.OutTokens,
					Speed:    result.DecodeSpeed,
					TTFT:     result.TTFT,
					Elapsed:  time.Since(startTime).Seconds() * 1000, // milliseconds
				})
			}
		}(i)
	}

	wg.Wait()

	// Aggregate results. The client already produces []*models.RequestResult
	// (bench.RequestResult is an alias), so no per-field copying is needed.
	reqResults := results

	point := &models.Point{
		Model:    model,
		Scenario: scenario,
		Ctx:      ctxTier,
		Conc:     conc,
		Rep:      rep,
		AllOK:    true,
		Reqs:     reqResults,
	}

	// Calculate point-level metrics (sum/sum for decode speed)
	var totalOutTokens, totalDecodeWindow float64
	var promptTokensSum float64
	var ttftMax float64
	var ttftCount int
	var minStart, maxLast float64

	for _, r := range results {
		if r == nil || r.Err != "" {
			point.AllOK = false
			continue
		}
		// Wall-clock span of the whole point (abs times are Unix seconds)
		if r.StartAbs > 0 && r.LastAbs > 0 {
			if minStart == 0 || r.StartAbs < minStart {
				minStart = r.StartAbs
			}
			if r.LastAbs > maxLast {
				maxLast = r.LastAbs
			}
		}
		totalOutTokens += float64(r.OutTokens)
		totalDecodeWindow += r.DecodeWindow
		promptTokensSum += float64(r.PromptTokens)
		if r.TTFT > ttftMax {
			ttftMax = r.TTFT
		}
		if r.TTFT > 0 {
			ttftCount++
		}
	}

	if totalDecodeWindow > 0 {
		point.DecodeTokS = totalOutTokens / (totalDecodeWindow / 1000)
	}

	if ttftCount > 0 {
		point.TTFTS = ttftMax
		point.PromptTokens = int(promptTokensSum / float64(ttftCount))
		if point.PromptTokens > 0 {
			point.PrefillTokS = float64(point.PromptTokens) / (point.TTFTS / 1000)
		}
	}

	if minStart > 0 && maxLast > minStart {
		point.TotalS = (maxLast - minStart) * 1000
	}

	// Anomaly pass: run the detector over every successful request of this
	// point and collect the findings onto the point. Failed requests (r.Err
	// set) are skipped — their failure is already reported by AllOK/err, and
	// the detector's empty-reply/early-stop checks would double-report it.
	// Anomalies are advisory: they never flip AllOK, because a low-speed or
	// early-stopping point is still a completed measurement the user may want
	// to keep and compare.
	batch := mr.detector.CheckBatch(
		reqResults,
		mr.cfg.MaxTokens,
	)
	for i, r := range reqResults {
		if r == nil || r.Err != "" {
			continue
		}
		for _, a := range batch[i] {
			if a.Details == nil {
				a.Details = map[string]any{}
			}
			a.Details["req"] = r.ReqI
			point.Anomalies = append(point.Anomalies, a)
		}
	}

	// Emit point completion event
	mr.emitEvent(map[string]any{
		"type":  EventPoint,
		"point": point,
	})

	return point
}
