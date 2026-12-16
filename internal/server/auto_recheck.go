package server

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/youcd/toolkit/log"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
	"tokenpulse/internal/models"
)

// Server-side auto re-measure: when a run is started with auto_recheck, the
// server re-measures its dirty tiers (failed / context deviation / guard
// anomalies) pass after pass once it settles, instead of relying on an open
// browser tab to notice the settle and re-trigger. The guards mirror what the
// UI previously enforced: a pass that does not reduce the total problem-tier
// count (dirty + hard overflow) stops the chain, and a hard pass cap is the
// backstop. Re-measure runs carry RecheckOf, so they never spawn their own
// chain (no recursion).

const (
	autoRecheckMaxPasses     = 12
	autoRecheckSettleTimeout = 30 * time.Minute
	autoRecheckMergeGrace    = 500 * time.Millisecond
)

// Poll cadence while waiting for a run to settle. Kept at 1s: the waiter only
// needs to notice the running→finished transition, and a 0.5s poll turns every
// long re-measure into a stream of identical SELECTs in the log.
const autoRecheckPollInterval = time.Second

// isContextOverflow reports whether an error is a hard 400 overflow: the built
// prompt exceeds the model's available context window. Such tiers cannot be
// fixed by re-measurement (they are beyond the model's limit), so the auto
// chain treats them as unfixable and never spends a pass on them.
func isContextOverflow(err string) bool {
	return strings.Contains(err, "exceeds the available context size")
}

// hasOverflowMark reports whether a tier is a hard, unfixable context overflow.
// The point's own Err is often empty for a 400 rejection (the reason lives on
// the request), so the persisted ctx_overflow anomaly — set by the bench once
// parseOverflowReport recognizes the gateway wording — is the reliable signal.
func hasOverflowMark(err, anomalies string) bool {
	return isContextOverflow(err) || strings.Contains(anomalies, "ctx_overflow")
}

// dirtyCounts returns the fixable-failed count, the dirty-tier count, the
// unfixable hard-overflow count, and the total deviation magnitude for a run.
// A tier is dirty when it failed (fixably) or carries any persisted anomaly;
// hard-overflow tiers are excluded from failed/dirty so a physically
// impossible tier neither triggers a recheck nor blocks the no-improvement
// guard. The magnitude sums |prompt_tokens − ctx| / ctx over measured,
// non-failed dirty tiers — the convergence signal the count alone misses.
func dirtyCounts(runID string) (failed, dirty, unfixable int, magnitude float64) {
	rows, err := database.GetPoints(runID)
	if err != nil {
		return 0, 0, 0, 0
	}
	for _, r := range rows {
		isFailed := !r.AllOK || r.Err != ""
		switch {
		case isFailed && hasOverflowMark(r.Err, r.Anomalies):
			unfixable++
		case isFailed:
			failed++
			dirty++
		case len(r.Anomalies) > 0 && r.Anomalies != "[]":
			dirty++
			// Deviation magnitude for the convergence guard: how far this
			// tier's measured prompt sits from its label. Counted only for
			// measured, non-failed tiers — a failed tier has no meaningful
			// deviation and is handled by the failed-tier path instead.
			if r.Ctx > 0 && r.PromptTokens > 0 {
				magnitude += math.Abs(float64(r.PromptTokens)-float64(r.Ctx)) / float64(r.Ctx)
			}
		}
	}
	return failed, dirty, unfixable, magnitude
}

// shouldStopChain reports whether the chain must stop. The first pass always
// runs (prevProblem < 0). The chain continues while the problem-tier count
// (dirty + hard overflow) drops, OR — when the count is flat — while the total
// deviation magnitude is still shrinking. A tier improving from -18.6% to
// -5.07% holds its dirty count at 1, but the shrinking magnitude is real
// convergence; stopping there would strand the tier just outside tolerance
// (the incident: code converged -18.6%→-5.07%, count flat 1→1, chain stopped).
// A flat count with a flat-or-rising magnitude means the corrections have
// stalled — more passes would not help.
func shouldStopChain(prevProblem, problem int, prevMag, mag float64) bool {
	if prevProblem < 0 {
		return false // first pass always runs
	}
	if problem < prevProblem {
		return false // problem count dropped → converging
	}
	// Count flat: continue only while the deviation magnitude is shrinking.
	return mag >= prevMag
}

// autoRecheckChain drives corrected re-measurement for a settled source run.
// It runs inside runWg so Server.Shutdown waits for it before closing the DB.
func (s *Server) autoRecheckChain(src string) {
	prevProblem := -1
	prevMag := 0.0
	triedFailed := false
	for pass := range autoRecheckMaxPasses {
		row, err := database.GetRun(src)
		if err != nil || row == nil {
			return
		}
		failed, dirty, unfixable, mag := dirtyCounts(src)
		if dirty == 0 {
			return
		}
		// Progress metric: problem tiers (dirty + hard overflow), tie-broken by
		// the total deviation magnitude. The raw dirty count alone masked real
		// progress twice over: a tier moving unfixable→dirty raised dirty even
		// while another was being fixed (count flat 2→1), and a tier converging
		// -18.6%→-5.07% held its count at 1 while its magnitude shrank. Either
		// signal alone stopped the chain prematurely; together they let it run
		// while convergence is still happening.
		problem := dirty + unfixable
		if shouldStopChain(prevProblem, problem, prevMag, mag) {
			log.GetLogger().Warnf("auto recheck: run %s did not improve (%d problem tiers, was %d; deviation %.4f, was %.4f), stopping chain", src, problem, prevProblem, mag, prevMag)
			return
		}
		prevProblem = problem
		prevMag = mag

		var newID, errMsg string
		// Failed tiers get one re-measure attempt; if they remain (or after that
		// attempt) the chain falls back to corrected deviation re-measure so
		// deviation tiers are still addressed instead of being stranded.
		if failed > 0 && !triedFailed {
			newID, errMsg = s.autoFailedRecheck(row)
			triedFailed = true
		} else {
			newID, errMsg = s.autoDeviationRecheck(row)
		}
		if errMsg != "" {
			log.GetLogger().Warnf("auto recheck: run %s pass %d refused: %s", src, pass+1, errMsg)
			return
		}
		log.GetLogger().Infof("auto recheck: run %s pass %d (%d dirty, %d failed, %d unfixable-overflow) re-measured as %s", src, pass+1, dirty, failed, unfixable, newID)
		if !s.waitRunSettled(newID) {
			return
		}
	}
}

// waitRunSettled blocks until runID leaves the "running" placeholder state,
// then a short grace for the merge goroutine to finish writing source rows.
func (s *Server) waitRunSettled(runID string) bool {
	deadline := time.Now().Add(autoRecheckSettleTimeout)
	for time.Now().Before(deadline) {
		row, err := database.GetRun(runID)
		if err == nil && row != nil && row.Status != "running" {
			time.Sleep(autoRecheckMergeGrace)
			return true
		}
		time.Sleep(autoRecheckPollInterval)
	}
	return false
}

// autoDeviationRecheck builds and starts a corrected deviation re-measure of
// row (same correction contract as POST /runs/:id/recheck-deviation). Returns
// ("", msg) when there is nothing to correct.
func (s *Server) autoDeviationRecheck(row *database.BenchmarkRun) (string, string) {
	rows, err := database.GetPoints(row.RunID)
	if err != nil {
		return "", "failed to load points"
	}
	pts := make([]models.Point, 0, len(rows))
	failed := 0
	for _, r := range rows {
		pts = append(pts, models.Point{Scenario: r.Scenario, Ctx: r.Ctx, PromptTokens: r.PromptTokens})
		if (!r.AllOK || r.Err != "") && !hasOverflowMark(r.Err, r.Anomalies) {
			failed++
		}
	}
	chars, scales := bench.Corrections(pts, tierHistory(row))
	if len(chars) == 0 && len(scales) == 0 {
		msg := "该 run 没有偏差超过 5% 的档位，无需校正重测"
		if failed > 0 {
			msg += fmt.Sprintf("；另有 %d 个失败档，请用「重测失败档」或失败行上的单档重测", failed)
		}
		return "", msg
	}
	// Target ONLY the deviating tiers, and narrow the measurement to them.
	// Without Targets, mergeRecheckIntoOriginal merges EVERY tier back onto the
	// source, so a healthy tier re-measured here — uncorrected, and possibly
	// regressed by sizing's below-anchor fallback (ledgerInterp refuses to
	// extrapolate below its shallowest anchor) — would overwrite the source's
	// converged value: the creative pass-2 regression (131219 → 158237).
	// Narrowing also avoids spending a pass re-measuring healthy tiers and
	// polluting the density ledger with their (regressed) readings.
	seenTier := map[string]bool{}
	scenSet := map[string]bool{}
	ctxSeen := map[int]bool{}
	var scenarios []string
	var ctxList []int
	var targets []bench.RecheckTarget
	addTier := func(key string) {
		if seenTier[key] {
			return
		}
		idx := strings.LastIndex(key, ":")
		if idx <= 0 {
			return
		}
		sc := key[:idx]
		ctx, err := strconv.Atoi(key[idx+1:])
		if err != nil {
			return
		}
		seenTier[key] = true
		if !scenSet[sc] {
			scenSet[sc] = true
			scenarios = append(scenarios, sc)
		}
		if !ctxSeen[ctx] {
			ctxSeen[ctx] = true
			ctxList = append(ctxList, ctx)
		}
		targets = append(targets, bench.RecheckTarget{Scenario: sc, Ctx: ctx})
	}
	for k := range chars {
		addTier(k)
	}
	for k := range scales {
		addTier(k)
	}
	cfg := bench.MatrixConfig{Config: row.ConvertToModelsConfig()}
	cfg.APIKey = resolveGatewayKey(row)
	cfg.CtxScale = scales
	cfg.CtxChars = chars
	cfg.Scenarios = scenarios
	cfg.Contexts = ctxList
	cfg.RecheckOf = &bench.RecheckMeta{RunID: row.RunID, Targets: targets}
	return s.startRun(cfg), ""
}

// autoFailedRecheck builds and starts a re-measure of every failed tier of row
// (same contract as POST /runs/:id/recheck-failed). Returns ("", msg) when
// there are no failed tiers or they span multiple scenarios.
func (s *Server) autoFailedRecheck(row *database.BenchmarkRun) (string, string) {
	rows, err := database.GetPoints(row.RunID)
	if err != nil {
		return "", "failed to load points"
	}
	seen := map[string]bool{}
	scenSet := map[string]bool{}
	var contexts []int
	ctxSeen := map[int]bool{}
	var targets []bench.RecheckTarget
	var failedPts []models.Point
	repMap := map[string]int{}
	hist := tierHistory(row)
	for _, r := range rows {
		if r.AllOK && r.Err == "" {
			continue
		}
		// Hard-overflow tiers are unfixable; never re-measure them here.
		if hasOverflowMark(r.Err, r.Anomalies) {
			continue
		}
		key := fmt.Sprintf("%s:%d", r.Scenario, r.Ctx)
		if rep := overflowReported(r); rep > 0 {
			repMap[key] = rep
		}
		if !seen[key] {
			seen[key] = true
			scenSet[r.Scenario] = true
			if !ctxSeen[r.Ctx] {
				ctxSeen[r.Ctx] = true
				contexts = append(contexts, r.Ctx)
			}
			targets = append(targets, bench.RecheckTarget{Scenario: r.Scenario, Ctx: r.Ctx})
		}
		failedPts = append(failedPts, models.Point{Scenario: r.Scenario, Ctx: r.Ctx, PromptTokens: r.PromptTokens})
	}
	if len(seen) == 0 {
		return "", "该 run 没有失败档位，无需重测"
	}
	scenarios := make([]string, 0, len(scenSet))
	for sc := range scenSet {
		scenarios = append(scenarios, sc)
	}
	if len(scenarios) > 1 {
		return "", "失败档位跨多个场景，请用失败行上的单档重测逐档发起"
	}
	cfg := bench.MatrixConfig{Config: row.ConvertToModelsConfig()}
	cfg.Scenarios = scenarios
	cfg.Contexts = contexts
	cfg.APIKey = resolveGatewayKey(row)
	chars, scales := bench.Corrections(failedPts, hist)
	for _, p := range failedPts {
		k := fmt.Sprintf("%s:%d", p.Scenario, p.Ctx)
		if _, ok := chars[k]; ok {
			continue
		}
		if _, ok := scales[k]; ok {
			continue
		}
		if rep := repMap[k]; rep > 0 && p.PromptTokens <= 0 {
			scales[k] = float64(p.Ctx) / float64(rep)
		}
	}
	if len(chars) > 0 {
		cfg.CtxChars = chars
	}
	if len(scales) > 0 {
		cfg.CtxScale = scales
	}
	cfg.RecheckOf = &bench.RecheckMeta{RunID: row.RunID, Targets: targets}
	return s.startRun(cfg), ""
}
