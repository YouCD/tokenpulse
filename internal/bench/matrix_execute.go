package bench

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"tokenpulse/internal/models"

	"github.com/youcd/toolkit/log"
)

// fatalPointStreak is how many consecutive all-requests-4xx points trip the
// circuit breaker. One is too eager: a single hiccup (gateway restart, load
// balancer flapping a 400) would kill an otherwise healthy run. Two
// consecutive points — i.e. at least 2×conc identical rejections — is a
// config error (bad model id, revoked key), not weather.
const fatalPointStreak = 2

// pointIsFatal reports whether a failed point's every request was rejected
// with a 4xx status (and at least one request exists). Points that failed for
// other reasons (timeout, empty output, cancelled) return false: those can be
// transient and a later point may succeed, so they never count toward the
// breaker.
func pointIsFatal(p *models.Point) bool {
	if p.AllOK || len(p.Reqs) == 0 {
		return false
	}
	for _, r := range p.Reqs {
		if r == nil || r.HTTPStatus < 400 || r.HTTPStatus >= 500 {
			return false
		}
	}
	return true
}

// fatalBreaker is the circuit breaker's state: how many consecutive points
// were rejected outright by the gateway. A 4xx means the gateway refused the
// request itself — wrong model id, bad auth, malformed payload — so running
// the remaining points can only produce the same failure while burning
// wall-clock time (and possibly quota). 5xx/timeouts/empty-output never
// count: those can be transient and a later point may succeed.
type fatalBreaker struct {
	streak int
}

// observe feeds one completed point to the breaker and returns the abort
// message (and true) once fatalPointStreak consecutive all-4xx points have
// been seen.
func (b *fatalBreaker) observe(p *models.Point) (string, bool) {
	if !pointIsFatal(p) {
		b.streak = 0
		return "", false
	}
	b.streak++
	if b.streak < fatalPointStreak {
		return "", false
	}
	// Deliberately just the status codes, not pointErrors(): the latter carries
	// the gateway's full response body (a whole JSON error document with
	// request_id), which made the toast unreadable. The operator can diagnose
	// from the code — and the per-point logs / detail view keep the full body.
	codes := make([]int, 0, len(p.Reqs))
	seen := map[int]bool{}
	for _, r := range p.Reqs {
		if r != nil && !seen[r.HTTPStatus] {
			seen[r.HTTPStatus] = true
			codes = append(codes, r.HTTPStatus)
		}
	}
	sort.Ints(codes)
	status := fmt.Sprint(codes)
	return fmt.Sprintf(
		"网关连续拒绝请求（HTTP %s），已中止测试 — 请检查模型 ID / API Key / Base URL",
		strings.Trim(status, "[]"),
	), true
}

// iterateMatrix walks the model x scenario x context x concurrency matrix,
// running each point. Labels let any nesting level bail out on stop.
func (mr *MatrixRunner) iterateMatrix(ctx context.Context) {
	// seq/total drive the [3/14] progress prefix. Points run strictly one after
	// another (concurrency is *within* a point), so a plain counter needs no
	// synchronisation.
	total := PlannedPoints(mr.cfg)
	seq := 0

	// Breaker state is local: two concurrent runs must not share one counter.
	var breaker fatalBreaker

	log.GetLogger().Infof("run %s: matrix start — %d point(s) planned across %d model(s) x %d scenario(s) x %d ctx tier(s) x %d concurrency level(s) x %d repeat(s)",
		mr.results.RunID, total, len(mr.cfg.Models), len(mr.cfg.Scenarios), len(mr.cfg.Contexts), len(mr.cfg.Concurrencies), mr.cfg.Repeats)

runMatrix:
	for _, model := range mr.cfg.Models {
		if mr.checkStop() {
			break runMatrix
		}

		for _, scenario := range mr.cfg.Scenarios {
			if mr.checkStop() {
				break runMatrix
			}

			var stop bool
			stop, seq = mr.iterateCtxConc(ctx, &breaker, model, scenario, seq, total)
			if stop {
				break runMatrix
			}
		}
	}

	// Final boundary check: a stop pressed mid-point aborts the in-flight
	// request, and when no point is left the loops exhaust without passing
	// another boundary check — without this the stopped flag never sets, the
	// 'stopped' SSE event never fires, and the run persists as 'completed'.
	mr.checkStop()
}

// iterateCtxConc walks the context × concurrency nesting for one scenario,
// running every point (with its repetitions). It returns the updated progress
// counter and reports whether the breaker tripped (the caller must then unwind
// the outer loops).
func (mr *MatrixRunner) iterateCtxConc(ctx context.Context, breaker *fatalBreaker, model, scenario string, seq, total int) (bool, int) {
	for _, ctxTier := range mr.cfg.Contexts {
		if mr.checkStop() {
			return true, seq
		}

		for _, conc := range mr.cfg.Concurrencies {
			if mr.checkStop() {
				return true, seq
			}

			// Run a single point with repetitions. The density ledger is
			// frozen across the repeats (LLM-SPEED): rep>0 rewinds to the
			// pre-point snapshot so every repeat constructs byte-identical
			// prompts; the loop leaves the last repeat's observation in
			// place, which advances the next tier's construction.
			snap := mr.calibSnapshot(scenario)
			for rep := range mr.cfg.Repeats {
				if rep > 0 {
					mr.calibRestore(scenario, snap)
				}
				seq++
				if mr.runAndRecordPoint(ctx, breaker, model, scenario, ctxTier, conc, rep, seq, total) {
					return true, seq
				}
			}
		}
	}
	return false, seq
}

// runAndRecordPoint executes one point, logs its outcome, appends it to the
// results and feeds the circuit breaker. Returns true when the breaker
// tripped and the matrix must stop.
func (mr *MatrixRunner) runAndRecordPoint(
	ctx context.Context,
	breaker *fatalBreaker,
	model, scenario string,
	ctxTier, conc, rep, seq, total int,
) bool {
	log.GetLogger().Infof("run %s: [%d/%d] point start %s", mr.results.RunID, seq, total, pointLabel(model, scenario, ctxTier, conc, rep))

	// Deployment-cap awareness (LLM-SPEED _plan_ctx_edge / CTX_HEADROOM): once
	// the cap is known, plan the point against it — exact fit, edge trim, or
	// skip the tier when even a zero-input point cannot fit.
	if mr.maxCtx > 0 {
		if mode, eff := planCtxEdge(ctxTier, mr.cfg.MaxTokens, mr.maxCtx); mode != "ok" {
			if mode == "skip" {
				log.GetLogger().Warnf("run %s: [%d/%d] point skipped %s — exceeds deployment cap %d tok",
					mr.results.RunID, seq, total, pointLabel(model, scenario, ctxTier, conc, rep), mr.maxCtx)
				return false
			}
			ctxTier = eff
		}
	}

	point := mr.runPoint(ctx, model, scenario, ctxTier, conc, rep)

	// Reactive cap detection: a context-length 400 reveals max_model_len
	// mid-run; re-plan the same point once against the discovered cap.
	if !point.AllOK {
		if detectedCap := parseMaxCtx(pointErrors(point)); detectedCap > 0 {
			mr.maxCtx = detectedCap
			log.GetLogger().Infof("run %s: deployment cap detected as %d tok", mr.results.RunID, detectedCap)
			if mode, eff := planCtxEdge(ctxTier, mr.cfg.MaxTokens, detectedCap); mode == "edge" {
				point = mr.runPoint(ctx, model, scenario, eff, conc, rep)
			}
		}
	}

	// Point results are the payload of the whole run: before this the server
	// log recorded that a point *started* and nothing about how it measured,
	// so the numbers existed only in the SSE stream and the database.
	if point.AllOK {
		log.GetLogger().Infof("run %s: [%d/%d] point ok %s — prompt=%d tok, ttft=%.0fms, prefill=%.1f tok/s, decode=%.1f tok/s, out=%d tok, total=%.0fms",
			mr.results.RunID, seq, total, pointLabel(model, scenario, ctxTier, conc, rep),
			point.PromptTokens, point.TTFTS, point.PrefillTokS, point.DecodeTokS, outTokens(point), point.TotalS)
	} else {
		// The reason lives on the requests (pointErrors aggregates them for the
		// log); persist it on the point too, else the failure table's 错误信息
		// column reads an empty point.Err and operators retry blind — run
		// 1797311033630705399 rechecked the same empty-output tier 4× with no
		// reason visible anywhere in the UI.
		msg := pointErrors(point)
		if point.Err == "" {
			point.Err = msg
		}
		log.GetLogger().Warnf("run %s: [%d/%d] point FAILED %s — %s",
			mr.results.RunID, seq, total, pointLabel(model, scenario, ctxTier, conc, rep), msg)
	}

	mr.mu.Lock()
	mr.results.Points = append(mr.results.Points, *point)
	mr.mu.Unlock()

	// Circuit breaker: stop the run when the gateway keeps rejecting requests
	// outright. Without it a wrong model id turns into a full-matrix wait for
	// 0% success.
	if msg, tripped := breaker.observe(point); tripped {
		mr.mu.Lock()
		mr.results.Err = msg
		mr.mu.Unlock()
		log.GetLogger().Errorf("run %s: circuit breaker tripped: %s", mr.results.RunID, msg)
		mr.emitEvent(map[string]any{"type": EventError, "msg": msg})
		return true
	}
	return false
}

// checkStop reports whether the runner has been stopped, marking the result
// and emitting the stopped event exactly once.
func (mr *MatrixRunner) checkStop() bool {
	select {
	case <-mr.stopFlag:
		mr.mu.Lock()
		first := !mr.results.Stopped
		mr.results.Stopped = true
		mr.mu.Unlock()
		if first {
			mr.emitEvent(map[string]any{"type": EventStopped})
		}
		return true
	default:
		return false
	}
}

// previewReserve is the number of event-channel slots kept free for result-level
// events (point/finished/...). Preview events are emitted per token now, so they
// must never crowd results out of the shared channel.
const previewReserve = 20

// emitEvent delivers an event to the run's SSE event channel.
//
// Two lossy classes, one guaranteed class:
//   - tick and preview are high-frequency real-time noise: dropped when the
//     channel is crowded, with previews additionally yielding their slots to
//     result events once the channel nears capacity. Clients recompute live
//     figures from point events, so a lost tick is not a lost measurement.
//   - everything else (cfg/status/point/stopped/error) is a result the client
//     must not miss: the send blocks until the channel accepts it. The run's
//     broadcaster goroutine always drains the channel, so the wait is bounded
//     in practice; a nil channel means no consumer is attached and the event
//     is dropped rather than blocking forever.
func (mr *MatrixRunner) emitEvent(event any) {
	if mr.eventCh == nil {
		return
	}
	switch e := event.(type) {
	case TickEvent:
		// Ticks arrive as the wire struct, not a map: same lossy policy.
		select {
		case mr.eventCh <- e:
		default: // crowded: drop the tick
		}
		return
	case map[string]any:
		switch e["type"] {
		case EventTick:
			select {
			case mr.eventCh <- e:
			default: // crowded: drop the tick
			}
			return
		case "preview":
			if len(mr.eventCh) >= cap(mr.eventCh)-previewReserve {
				return // crowded: yield the slot to result events
			}
			select {
			case mr.eventCh <- e:
			default:
			}
			return
		}
	}
	mr.eventCh <- event // result event: block until delivered
}

// emitStatus sends a status message event
func (mr *MatrixRunner) emitStatus(msg string) {
	mr.emitEvent(map[string]any{
		"type": EventStatus,
		"msg":  msg,
	})
}

// emitTick sends a tick event
func (mr *MatrixRunner) emitTick(tick TickEvent) {
	mr.emitEvent(tick)
}
