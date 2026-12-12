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

// netElapsed deducts the RTT baseline from a measured elapsed time, capping
// the deduction at half of the elapsed value. Ported from LLM-SPEED's
// _net_elapsed: the /models probe is not on the /chat inference scheduling
// path and its baseline jitters (75↔368ms observed on one gateway), which can
// exceed a small prompt's TTFT entirely — an uncapped deduction once inflated
// a 0K point to 79000 tok/s. The cap bounds the net figure to at most 2× the
// gross one.
func netElapsed(elapsed, rtt float64) float64 {
	v := elapsed - rtt
	if half := elapsed / 2; v < half {
		v = half
	}
	if v < 1e-6 {
		v = 1e-6
	}
	return v
}

// pointAgg holds the point-level figures aggregated from a point's request
// results. A pure product of (requests, conc, rtt baseline): pulled out of
// runPoint so the caliber math is unit-testable without a live gateway.
type pointAgg struct {
	AllOK          bool
	PromptTokens   int
	TTFTS          float64 // max TTFT across requests (ms)
	PrefillTokS    float64 // gross: PromptTokens / TTFTS
	PrefillNetTokS float64 // net: PromptTokens / netElapsed(TTFTS, rtt)
	DecodeTokS     float64 // Σout_tokens / Σdecode_window
	DecodeTokSAdj  float64 // mean of per-request gap-corrected rates
	DecodeTimeMs   float64 // Σ per-request decode windows
	TotalS         float64 // batch wall-clock span (ms)
	StallMs        float64 // conc=1 only: mirrored stall diagnostics
	StallCount     int
	MaxGapMs       float64
	RttMs          float64 // baseline behind the net figures
}

// aggregateMetrics folds a point's request results into its point-level
// figures. Failed requests (r.Err set) contribute to nothing except flipping
// AllOK. Net-caliber fields follow LLM-SPEED's rules:
//   - PrefillNetTokS needs a measured RTT baseline (rttS > 0) and a usable
//     TTFT; without them it stays 0 and consumers fall back to the gross rate.
//   - DecodeTokSAdj is the mean of the per-request corrected rates, which one.go
//     only produces for conc=1 (ADR-0074: concurrent batches share server
//     resources, so their stalls are observation noise).
//   - Stall diagnostics mirror the single successful request for conc=1 only.
func aggregateMetrics(reqs []*RequestResult, conc int, rttS float64) pointAgg {
	agg := pointAgg{AllOK: true}

	var totalOutTokens, totalDecodeWindow float64
	var promptTokensSum float64
	var ttftMax float64
	var ttftCount int
	var minStart, maxLast float64
	var adjSum float64
	var adjN int

	for _, r := range reqs {
		if r == nil || r.Err != "" {
			agg.AllOK = false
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
		if r.DecodeSpeedAdj > 0 {
			adjSum += r.DecodeSpeedAdj
			adjN++
		}
	}

	agg.DecodeTimeMs = totalDecodeWindow
	if totalDecodeWindow > 0 {
		agg.DecodeTokS = totalOutTokens / (totalDecodeWindow / 1000)
	}
	if adjN > 0 {
		agg.DecodeTokSAdj = adjSum / float64(adjN)
	}

	if ttftCount > 0 {
		agg.TTFTS = ttftMax
		agg.PromptTokens = int(promptTokensSum / float64(ttftCount))
		if agg.PromptTokens > 0 {
			agg.PrefillTokS = float64(agg.PromptTokens) / (agg.TTFTS / 1000)
			// Net prefill: deduct the RTT baseline, capped at half of TTFT
			// (netElapsed). Same numerator as the gross rate so the two are
			// directly comparable — the only difference is the deduction.
			if rttS > 0 {
				agg.PrefillNetTokS = float64(agg.PromptTokens) / netElapsed(agg.TTFTS/1000, rttS)
			}
		}
	}

	if minStart > 0 && maxLast > minStart {
		agg.TotalS = (maxLast - minStart) * 1000
	}

	if conc == 1 {
		for _, r := range reqs {
			if r == nil || r.Err != "" {
				continue
			}
			agg.StallMs = r.StallMs
			agg.StallCount = r.StallCount
			agg.MaxGapMs = r.MaxGapMs
		}
	}
	if rttS > 0 {
		agg.RttMs = rttS * 1000
	}

	return agg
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
		Reqs:     reqResults,
	}

	// Point-level metrics: one pure fold over the request results (see
	// aggregateMetrics for the caliber rules).
	agg := aggregateMetrics(reqResults, conc, mr.rttS)
	point.AllOK = agg.AllOK
	point.PromptTokens = agg.PromptTokens
	point.TTFTS = agg.TTFTS
	point.PrefillTokS = agg.PrefillTokS
	point.PrefillNetTokS = agg.PrefillNetTokS
	point.DecodeTokS = agg.DecodeTokS
	point.DecodeTokSAdj = agg.DecodeTokSAdj
	point.DecodeTimeMs = agg.DecodeTimeMs
	point.TotalS = agg.TotalS
	point.StallMs = agg.StallMs
	point.StallCount = agg.StallCount
	point.MaxGapMs = agg.MaxGapMs
	point.RttMs = agg.RttMs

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
