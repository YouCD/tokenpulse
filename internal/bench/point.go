package bench

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"tokenpulse/internal/models"
)

// overflowReportedPattern matches the gateway's own count of our prompt in a
// context-overflow rejection, across the wordings seen in the wild:
// "your prompt contains 169899 input tokens" and
// "request (168470 tokens) exceeds the available context size (163840 tokens)".
// The 400 body is a free measurement of what the construction actually
// produced, which the rescale retry turns into a converged tier.
var overflowReportedPattern = regexp.MustCompile(`(?:your prompt contains |request \()(\d+)(?: input tokens| tokens)`)

// parseOverflowReport extracts (cap, reported tokens) from the first request
// error that is a context-overflow rejection; ok is false when no request
// failed that way. Cap comes from the shared maxCtxPattern in ctxplan.go.
func parseOverflowReport(results []*RequestResult) (capTok, reported int, ok bool) {
	for _, r := range results {
		if r == nil || r.Err == "" {
			continue
		}
		capM := maxCtxPattern.FindStringSubmatch(r.Err)
		repM := overflowReportedPattern.FindStringSubmatch(r.Err)
		if capM == nil || repM == nil {
			continue
		}
		c, _ := strconv.Atoi(capM[1])
		n, _ := strconv.Atoi(repM[1])
		if c > 0 && n > 0 {
			return c, n, true
		}
	}
	return 0, 0, false
}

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
	AllOK               bool
	PromptTokens        int
	TTFTS               float64 // max TTFT across requests (ms)
	PrefillTokS         float64 // gross: PromptTokens / TTFTS
	PrefillNetTokS      float64 // net: PromptTokens / netElapsed(TTFTS, rtt)
	DecodeTokS          float64 // Σout_tokens / Σdecode_window
	DecodeTokSAdj       float64 // mean of per-request gap-corrected rates
	DecodeTimeMs        float64 // Σ per-request decode windows
	TotalS              float64 // batch wall-clock span (ms)
	StallMs             float64 // conc=1 only: mirrored stall diagnostics
	StallCount          int
	MaxGapMs            float64
	RttMs               float64 // baseline behind the net figures
	CacheHit            int     // mean reported cached prompt tokens (0 = none reported)
	PrefillUncachedTokS float64 // prefill rate over the uncached remainder
}

// metricAccum folds per-request figures into point-level sums. Extracted
// from aggregateMetrics to keep that function's cognitive complexity bounded
// (the per-request guards are the bulk of its branches).
type metricAccum struct {
	failed            bool
	totalOutTokens    float64
	totalDecodeWindow float64
	promptTokensSum   float64
	ttftMax           float64
	ttftCount         int
	minStart          float64
	maxLast           float64
	adjSum            float64
	adjN              int
	cacheHits         float64
	cacheN            int
}

// add folds one request result in; failed requests flip the point's AllOK and
// contribute to nothing else.
func (m *metricAccum) add(r *RequestResult) {
	if r == nil || r.Err != "" {
		m.failed = true
		return
	}
	// Wall-clock span of the whole point (abs times are Unix seconds)
	if r.StartAbs > 0 && r.LastAbs > 0 {
		if m.minStart == 0 || r.StartAbs < m.minStart {
			m.minStart = r.StartAbs
		}
		if r.LastAbs > m.maxLast {
			m.maxLast = r.LastAbs
		}
	}
	m.totalOutTokens += float64(r.OutTokens)
	m.totalDecodeWindow += r.DecodeWindow
	m.promptTokensSum += float64(r.PromptTokens)
	if r.TTFT > m.ttftMax {
		m.ttftMax = r.TTFT
	}
	if r.TTFT > 0 {
		m.ttftCount++
	}
	if r.DecodeSpeedAdj > 0 {
		m.adjSum += r.DecodeSpeedAdj
		m.adjN++
	}
	if r.CacheReported {
		m.cacheHits += float64(r.CacheHit)
		m.cacheN++
	}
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
	var m metricAccum
	for _, r := range reqs {
		m.add(r)
	}
	agg.AllOK = !m.failed

	agg.DecodeTimeMs = m.totalDecodeWindow
	if m.totalDecodeWindow > 0 {
		agg.DecodeTokS = m.totalOutTokens / (m.totalDecodeWindow / 1000)
	}
	if m.adjN > 0 {
		agg.DecodeTokSAdj = m.adjSum / float64(m.adjN)
	}

	if m.ttftCount > 0 {
		agg.TTFTS = m.ttftMax
		agg.PromptTokens = int(m.promptTokensSum / float64(m.ttftCount))
		if agg.PromptTokens > 0 {
			agg.PrefillTokS = float64(agg.PromptTokens) / (agg.TTFTS / 1000)
			// Net prefill: deduct the RTT baseline, capped at half of TTFT
			// (netElapsed). Same numerator as the gross rate so the two are
			// directly comparable — the only difference is the deduction.
			if rttS > 0 {
				agg.PrefillNetTokS = float64(agg.PromptTokens) / netElapsed(agg.TTFTS/1000, rttS)
			}
		}
		// Cache-hit accounting: mean cached tokens over the reporting requests,
		// and the prefill rate over the uncached remainder on the net caliber.
		if m.cacheN > 0 {
			agg.CacheHit = int(m.cacheHits / float64(m.cacheN))
			if rttS > 0 && agg.PromptTokens > agg.CacheHit {
				agg.PrefillUncachedTokS = float64(agg.PromptTokens-agg.CacheHit) /
					netElapsed(agg.TTFTS/1000, rttS)
			}
		}
	}

	if m.minStart > 0 && m.maxLast > m.minStart {
		agg.TotalS = (m.maxLast - m.minStart) * 1000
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
// runPoint executes a single benchmark point (model/scenario/ctx/conc/rep).
// Logging of start and result lives in iterateMatrix, which owns the progress
// counter this needs.
//
// No in-run auto-remedy: a context problem (tier deviation past ±15%, hard-400
// overflow) is MARKED on the point and left alone. When the whole run has
// finished, the density ledger already holds every observation this run
// produced — including the token count the server itself reported for an
// overflowed build — so a user-initiated re-measure (the ↻ / 重测 entries)
// is sized against complete context and converges. Auto-correcting inside the
// run would spend a measurement on a half-known ledger and bury the problem
// behind a tag (README 设计宗旨 #3: the recheck button is the manual path).
func (mr *MatrixRunner) runPoint(ctx context.Context, model, scenario string, ctxTier, conc, rep int) *models.Point {
	return mr.runPointOnce(ctx, model, scenario, ctxTier, conc, rep, 1)
}

// fillerScale resolves the filler multiplier for one point: the user's
// per-tier correction scale (a tier that previously landed off its label
// carries one so this run lands on it), times the auto-correction scale,
// times an absolute-char correction against the tier's own build history
// (the predicted char count wins over ledger sizing).
func (mr *MatrixRunner) fillerScale(model, scenario string, ctxTier int, autoScale float64) float64 {
	scale := 1.0
	if v, ok := mr.cfg.CtxScale[fmt.Sprintf("%s:%d", scenario, ctxTier)]; ok && v > 0 && v != 1 {
		scale = v
		mr.emitStatus(fmt.Sprintf("校正重测 %s/%d：填充字符 ×%.3f（源 run 实测偏差修正）", scenario, ctxTier, v))
	}
	if autoScale > 0 && autoScale != 1 {
		scale *= autoScale
	}
	if v, ok := mr.cfg.CtxChars[fmt.Sprintf("%s:%d", scenario, ctxTier)]; ok && v > 0 {
		// Sizing only: computeNeedChars gives the same needChars the full
		// build would have returned, without constructing the filler.
		sc, ok := scenarioDefs[scenario]
		if !ok {
			sc = scenarioDefs["creative"]
		}
		instr := sc.Instruction
		if mr.cfg.ReplyMode == "echo" && sc.EchoInstruction != "" {
			instr = sc.EchoInstruction
		}
		if ncBase := computeNeedChars(sc, instr, fmt.Sprintf("参考材料（编号 %s）：\n", "correction-probe"), ctxTier, mr.sizing(model, scenario, ctxTier), 1.0); ncBase > 0 {
			scale *= float64(v) / float64(ncBase)
			mr.emitStatus(fmt.Sprintf("校正重测 %s/%d：按该档自身构建史定填充字符 %d", scenario, ctxTier, v))
		}
	}
	return scale
}

// runPointOnce executes one point with the given extra filler scale; the
// wrapper above owns the auto-correction retry, so this path runs once per
// call.
func (mr *MatrixRunner) runPointOnce(ctx context.Context, model, scenario string, ctxTier, conc, rep int, autoScale float64) *models.Point {
	// Build messages for all concurrent requests from one plan. The
	// chars-per-token prior is frozen for the whole point so repeats
	// construct byte-identical prompts (learning between points must not
	// make "repeats" mean different lengths); the sizing is likewise
	// computed once, not per request.
	cpt, cptSrc := mr.cptAndSrc(scenario)
	scale := mr.fillerScale(model, scenario, ctxTier, autoScale)
	nonces := make([]string, conc)
	for i := range conc {
		// Generate unique nonce per request for cache busting
		nonces[i] = fmt.Sprintf("%d-%d-%d", time.Now().UnixNano(), i, rep)
	}
	msgsList, needChars := buildMessagesBatch(scenario, ctxTier, nonces, mr.cfg.ReplyMode, mr.corpus[scenario], mr.sizing(model, scenario, ctxTier), mr.cfg.MaxTokens, scale)

	// Execute all concurrent requests in parallel (one shot per call, no
	// in-run retry — README 设计宗旨 #3).
	reqResults := mr.execPointRequests(ctx, msgsList, time.Now(), model, scenario, ctxTier, conc, rep)

	// Hard/soft-overflow marks, no auto retry (README 设计宗旨 #3): both are
	// tagged on the point and left alone; the density ledger keeps the
	// server-reported counts so a user-initiated re-measure converges.
	overflowAnom := mr.markHardOverflow(model, scenario, ctxTier, needChars, reqResults)
	if overflowAnom == nil {
		overflowAnom = mr.markSoftOverflow(reqResults)
	}

	// Aggregate results. The client already produces []*models.RequestResult
	// (bench.RequestResult is an alias), so no per-field copying is needed.

	point := &models.Point{
		Model:    model,
		Scenario: scenario,
		Ctx:      ctxTier,
		Conc:     conc,
		Rep:      rep,
		Reqs:     reqResults,
	}
	point.CalibCpt = cpt
	point.CalibSrc = cptSrc
	if scale != 1 {
		point.CtxScale = scale
	}

	// Point-level metrics: one pure fold over the request results (see
	// aggregateMetrics for the caliber rules).
	agg := aggregateMetrics(reqResults, conc, mr.rttS)

	// Feed the measured density into the runtime chars-per-token ledger so
	// later tiers size their filler from reality instead of the prior.
	if agg.PromptTokens > 0 {
		chars := 0
		for _, m := range msgsList[0] {
			chars += utf8.RuneCountInString(m.Content)
		}
		mr.observeCpt(model, scenario, chars, needChars, agg.PromptTokens, ctxTier)
	}
	point.AllOK = agg.AllOK
	point.PromptTokens = agg.PromptTokens
	point.TTFTS = agg.TTFTS
	point.PrefillTokS = agg.PrefillTokS
	point.PrefillNetTokS = agg.PrefillNetTokS
	point.CacheHitTokens = agg.CacheHit
	point.PrefillUncachedTokS = agg.PrefillUncachedTokS
	point.DecodeTokS = agg.DecodeTokS
	point.DecodeTokSAdj = agg.DecodeTokSAdj
	point.DecodeTimeMs = agg.DecodeTimeMs
	point.TotalS = agg.TotalS
	point.StallMs = agg.StallMs
	point.StallCount = agg.StallCount
	point.MaxGapMs = agg.MaxGapMs
	point.RttMs = agg.RttMs

	mr.collectAnomalies(point, reqResults, ctxTier, agg.PromptTokens, overflowAnom)

	// Emit point completion event
	mr.emitEvent(map[string]any{
		"type":  EventPoint,
		"point": point,
	})

	return point
}

// execPointRequests runs one point's conc requests in parallel and returns
// their results. One shot per call: there is no in-run retry (README 设计宗旨
// #3), so this helper exists purely to keep the concurrency block beside its
// params.
func (mr *MatrixRunner) execPointRequests(ctx context.Context, msgsList [][]Message, st time.Time, model, scenario string, ctxTier, conc, rep int) []*RequestResult {
	results := make([]*RequestResult, conc)
	var wg sync.WaitGroup
	for i := range conc {
		wg.Go(func() {
			params := RequestParams{
				Model:           model,
				Messages:        msgsList[i],
				MaxTokens:       mr.cfg.MaxTokens,
				Temperature:     mr.cfg.Temperature,
				ReplyMode:       mr.cfg.ReplyMode,
				ContFlagsLocked: mr.contFlagsLocked[model],
				Thinking:        mr.cfg.Thinking,
				ThinkingLocked:  mr.thinkingLocked[model],
				Scenario:        scenario,
				Ctx:             ctxTier,
				Conc:            conc,
				ReqI:            i,
				Rep:             rep,
				OnPreview: func(preview string) {
					mr.emitEvent(map[string]any{
						"type":     "preview",
						"model":    model,
						"scenario": scenario,
						"ctx":      ctxTier,
						"conc":     conc,
						"req":      i,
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
						Req:      i,
						Phase:    "first_token",
						TTFT:     ttftMs,
						Elapsed:  time.Since(st).Seconds() * 1000,
					})
				},
			}
			result, err := mr.client.One(ctx, params)
			results[i] = result
			_ = err // the failure detail travels in result.Err, which drives AllOK

			// Emit tick events for real-time monitoring
			if result != nil && result.TTFT > 0 {
				mr.emitTick(TickEvent{
					Type:     EventTick,
					Model:    model,
					Scenario: scenario,
					Ctx:      ctxTier,
					Conc:     conc,
					Req:      i,
					Phase:    "decode",
					Tokens:   result.OutTokens,
					Speed:    result.DecodeSpeed,
					TTFT:     result.TTFT,
					Elapsed:  time.Since(st).Seconds() * 1000, // milliseconds
				})
			}
		})
	}
	wg.Wait()
	return results
}

// markHardOverflow folds a context-overflow 400 into the density ledger and
// returns the ctx_overflow anomaly, or nil when the point did not hard-overflow.
// A context-overflow 400 means the construction overshot the cap. The 400 body
// carries the server's own count of our prompt, so the rejection is still a
// measurement: feed it into the density ledger (chars built vs tokens reported)
// so the next sizing of this tier is right, tag the point ctx_overflow, and
// leave the re-measure to the user once the run has ended (README 设计宗旨 #3).
// The old one-shot rescale retry spent a measurement on a half-known ledger
// and hid the problem.
func (mr *MatrixRunner) markHardOverflow(model, scenario string, ctxTier, needChars int, reqResults []*RequestResult) *AnomalyInfo {
	capTok, reported, ok := parseOverflowReport(reqResults)
	if !ok || ctxTier <= 0 || reported <= 0 {
		return nil
	}
	mr.dens.note(model, scenario, mr.corpus[scenario], needChars, reported, ctxTier, "overflow400")
	mr.emitStatus(fmt.Sprintf("上下文溢出：服务端实测 %d tokens（上限 %d）；仅标记不自动重测，该观测已入密度台账，run 结束后请按需重测", reported, capTok))
	return &AnomalyInfo{
		Type:     AnomalyCtxOverflow,
		Label:    AnomalyLabel[AnomalyCtxOverflow],
		Message:  fmt.Sprintf("被服务端以 HTTP 400 拒收：构造 prompt 实测 %d tokens 超上限 %d（语料池密度高估）；仅标记、不自动重测；服务端自报 token 数已写入密度台账，run 结束后用重测入口发起即可按完整上下文收敛", reported, capTok),
		Severity: "warning",
		Details: map[string]any{
			"reported_tokens": reported,
			"cap":             capTok,
		},
		IsRetryable: false,
	}
}

// markSoftOverflow returns the soft_overflow anomaly when a request failed
// with the gateway's 200 + "prompt too long" placeholder, or nil otherwise.
// The gateway never rejected the oversized prompt with a 400, so there is no
// server-reported token count to feed the ledger — but the reply is not a
// real prefill measurement either. The request already failed in One()
// (ErrSoftCtxOverflow), so AllOK is false; tag it with the dedicated
// soft_overflow anomaly (models reserved this type for exactly the "200 +
// placeholder" case) so the row is never mistaken for a converged fast
// reading. Keyed on the stable prefix one.go writes into Err.
func (mr *MatrixRunner) markSoftOverflow(reqResults []*RequestResult) *AnomalyInfo {
	for _, r := range reqResults {
		if r != nil && strings.Contains(r.Err, "context overflow (soft)") {
			mr.emitStatus("软超限：网关以占位串（HTTP 200）而非 400 拒绝超长 prompt，已标记、不计入测量")
			return &AnomalyInfo{
				Type:        AnomalySoftOverflow,
				Label:       AnomalyLabel[AnomalySoftOverflow],
				Message:     "网关对超长 prompt 回了 HTTP 200 + 'prompt too long' 占位串（软超限），并未真正执行 prefill；本行读数无效，仅标记不自动重测",
				Severity:    "warning",
				IsRetryable: false,
			}
		}
	}
	return nil
}

// collectAnomalies runs the detector over every successful request of the
// point and collects the findings onto the point. Failed requests (r.Err set)
// are skipped — their failure is already reported by AllOK/err, and the
// detector's empty-reply/early-stop checks would double-report it. Anomalies
// are advisory: they never flip AllOK, because a low-speed or early-stopping
// point is still a completed measurement the user may want to keep and compare.
// The tier-label deviation, short-side gate and overflow-provenance tags are
// appended as well.
func (mr *MatrixRunner) collectAnomalies(point *models.Point, reqResults []*RequestResult, ctxTier, promptTokens int, overflowAnom *AnomalyInfo) {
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

	// Tier-label deviation: the measured prompt_tokens must match the tier
	// the row claims to be at, otherwise the label lies (server truncation
	// or construction drift). Advisory, like every other anomaly.
	if a := mr.detector.CheckCtxDeviation(ctxTier, promptTokens); a != nil {
		point.Anomalies = append(point.Anomalies, *a)
	}
	// Short-side gate (LLM-SPEED _ctx_short): server-reported prompt short of
	// the tier by >5% (and >2048 tok) means the label lies, regardless of the
	// symmetric deviation band above.
	if a := mr.detector.CheckCtxShort(ctxTier, reqResults); a != nil {
		point.Anomalies = append(point.Anomalies, *a)
	}
	// Overflow provenance: the hard 400 (ctx_overflow) or soft 200+placeholder
	// (soft_overflow) is marked, not retried; the tag must stay visible so the
	// row is never mistaken for a converged measurement.
	if overflowAnom != nil {
		point.Anomalies = append(point.Anomalies, *overflowAnom)
	}
}
