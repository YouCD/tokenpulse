package server

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/youcd/toolkit/log"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
	"tokenpulse/internal/models"
)

// handleRecheckDeviation starts a user-initiated corrected re-measurement of a
// run: tiers whose measured prompt tokens landed off their label get their
// filler scaled by 1/f in a fresh run. Never automatic (README 设计宗旨 #3):
// the original run stays intact and the correction factors persist on the new
// run. The gateway key is resolved from the provider matching the run's URL
// (run rows redact their key at save time).
func (s *Server) handleRecheckDeviation(c *gin.Context) {
	runID := c.Param("run_id")
	row, err := database.GetRun(runID)
	if err != nil || row == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found"})
		return
	}
	// Re-measure opens only once the run is over: mid-run the ledger is still
	// learning and the rows are half-known (README 设计宗旨 #3).
	s.mu.RLock()
	_, active := s.runners[runID]
	s.mu.RUnlock()
	if active {
		c.JSON(http.StatusBadRequest, gin.H{"error": "run 进行中：重测入口在 run 结束后开放"})
		return
	}
	rows, err := database.GetPoints(runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to load points: %v", err)})
		return
	}
	pts := make([]models.Point, 0, len(rows))
	failed := 0
	for _, r := range rows {
		pts = append(pts, models.Point{Scenario: r.Scenario, Ctx: r.Ctx, PromptTokens: r.PromptTokens})
		if !r.AllOK || r.Err != "" {
			failed++
		}
	}
	chars, scales := bench.Corrections(pts, tierHistory(row))
	if len(chars) == 0 && len(scales) == 0 {
		// Failed tiers carry no measured prompt tokens, so deviation correction
		// can never see them — point the user at the entry that can.
		msg := "该 run 没有偏差超过 5% 的档位，无需校正重测"
		if failed > 0 {
			msg += fmt.Sprintf("；另有 %d 个失败档，请用「重测失败档」或失败行上的单档重测", failed)
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}

	cfg := bench.MatrixConfig{Config: row.ConvertToModelsConfig()}
	cfg.APIKey = resolveGatewayKey(row)
	cfg.CtxScale = scales
	cfg.CtxChars = chars
	// Merge contract: the re-measure run's results land back on this run's rows
	// in place (no targets = every tier the re-measure run measures).
	cfg.RecheckOf = &bench.RecheckMeta{RunID: runID}

	newID := s.startRun(cfg)
	log.GetLogger().Infof("recheck of run %s started as %s with chars=%v scales=%v", runID, newID, cfg.CtxChars, cfg.CtxScale)
	c.JSON(http.StatusAccepted, gin.H{
		"run_id":        newID,
		"status":        "started",
		"source_run_id": runID,
		"ctx_scale":     scales,
	})
}

// handleRecheckTier re-measures exactly one (scenario, ctx) tier of a run in a
// fresh single-tier run: the entry point for failed tiers (e.g. a hard 400
// overflow, which produces no ledger observation and so cannot converge on its
// own). The original run stays intact; the new run carries the source id in its
// response for provenance.
func (s *Server) handleRecheckTier(c *gin.Context) {
	runID := c.Param("run_id")
	var body struct {
		Scenario string `json:"scenario"`
		Ctx      int    `json:"ctx"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Scenario == "" || body.Ctx <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "需要 scenario 与 ctx 正整数"})
		return
	}
	row, err := database.GetRun(runID)
	if err != nil || row == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found"})
		return
	}
	// Re-measure opens only once the run is over (README 设计宗旨 #3).
	s.mu.RLock()
	_, active := s.runners[runID]
	s.mu.RUnlock()
	if active {
		c.JSON(http.StatusBadRequest, gin.H{"error": "run 进行中：重测入口在 run 结束后开放"})
		return
	}
	rows, err := database.GetPoints(runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to load points: %v", err)})
		return
	}
	found := false
	var mp models.Point
	rep := 0
	for _, r := range rows {
		if r.Scenario == body.Scenario && r.Ctx == body.Ctx {
			found = true
			mp = models.Point{Scenario: r.Scenario, Ctx: r.Ctx, PromptTokens: r.PromptTokens}
			rep = overflowReported(r)
			break
		}
	}
	if !found {
		c.JSON(http.StatusBadRequest, gin.H{"error": "该 run 没有此档位（scenario/ctx），无可重测"})
		return
	}

	cfg := bench.MatrixConfig{Config: row.ConvertToModelsConfig()}
	cfg.Scenarios = []string{body.Scenario}
	cfg.Contexts = []int{body.Ctx}
	cfg.APIKey = resolveGatewayKey(row)
	// The tier's own build history (secant/anchor) beats a blind 1/f: an
	// overflow-failed tier converges from the rejected build's server-reported
	// count, a deviating tier from its measured ratio (bench.CorrectionScales).
	hist := tierHistory(row)
	chars, scales := bench.Corrections([]models.Point{mp}, hist)
	if len(chars) > 0 {
		cfg.CtxChars = chars
	}
	if rep > 0 && len(chars) == 0 && mp.PromptTokens <= 0 {
		// Legacy ledger rows carry no tier attribution: the rejected build's
		// server-reported count still yields a converging ratio on the current
		// sizing base (the rejected build is itself the measurement).
		scales = map[string]float64{fmt.Sprintf("%s:%d", body.Scenario, body.Ctx): float64(body.Ctx) / float64(rep)}
	}
	if len(scales) > 0 {
		cfg.CtxScale = scales
	}
	// Merge contract: results land back on this run's single-tier row in place.
	cfg.RecheckOf = &bench.RecheckMeta{
		RunID:   runID,
		Targets: []bench.RecheckTarget{{Scenario: body.Scenario, Ctx: body.Ctx}},
	}

	newID := s.startRun(cfg)
	log.GetLogger().Infof("tier recheck of run %s (%s/%d) started as %s with chars=%v scales=%v", runID, body.Scenario, body.Ctx, newID, cfg.CtxChars, cfg.CtxScale)
	c.JSON(http.StatusAccepted, gin.H{
		"run_id":        newID,
		"status":        "started",
		"source_run_id": runID,
		"scenario":      body.Scenario,
		"ctx":           body.Ctx,
	})
}

// handleRecheckFailed re-measures every FAILED tier of a run in one fresh run:
// the run-level entry point for the 「128K 失败了怎么重测」 question — failed
// tiers produce no ledger observation and cannot converge on their own. Failed
// pairs spanning multiple scenarios are refused (the matrix is a cross product;
// use the per-row single-tier re-measure for mixed failures).
func (s *Server) handleRecheckFailed(c *gin.Context) {
	runID := c.Param("run_id")
	row, err := database.GetRun(runID)
	if err != nil || row == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found"})
		return
	}
	// Re-measure opens only once the run is over (README 设计宗旨 #3).
	s.mu.RLock()
	_, active := s.runners[runID]
	s.mu.RUnlock()
	if active {
		c.JSON(http.StatusBadRequest, gin.H{"error": "run 进行中：重测入口在 run 结束后开放"})
		return
	}
	rows, err := database.GetPoints(runID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to load points: %v", err)})
		return
	}
	seen := map[string]bool{}
	scenSet := map[string]bool{}
	var contexts []int
	ctxSeen := map[int]bool{}
	var failedPts []models.Point
	var targets []bench.RecheckTarget
	repMap := map[string]int{}
	hist := tierHistory(row)
	for _, r := range rows {
		if r.AllOK && r.Err == "" {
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
		c.JSON(http.StatusBadRequest, gin.H{"error": "该 run 没有失败档位，无需重测"})
		return
	}
	scenarios := make([]string, 0, len(scenSet))
	for sc := range scenSet {
		scenarios = append(scenarios, sc)
	}
	if len(scenarios) > 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "失败档位跨多个场景，请用失败行上的单档重测逐档发起"})
		return
	}

	cfg := bench.MatrixConfig{Config: row.ConvertToModelsConfig()}
	cfg.Scenarios = scenarios
	cfg.Contexts = contexts
	cfg.APIKey = resolveGatewayKey(row)
	// Failed tiers carry no measured tokens; the tier's own build history (or,
	// on legacy rows, the rejected builds' server-reported counts) is the only
	// converging evidence.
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
	// Merge contract: results land back on this run's failed-tier rows in place.
	cfg.RecheckOf = &bench.RecheckMeta{RunID: runID, Targets: targets}

	newID := s.startRun(cfg)
	log.GetLogger().Infof("failed-tier recheck of run %s (%v @ %v) started as %s with chars=%v scales=%v", runID, scenarios, contexts, newID, cfg.CtxChars, cfg.CtxScale)
	c.JSON(http.StatusAccepted, gin.H{
		"run_id":        newID,
		"status":        "started",
		"source_run_id": runID,
		"scenarios":     scenarios,
		"contexts":      contexts,
		"failed_count":  len(seen),
	})
}

// ActiveRecheck describes a re-measure run that is currently executing, so a
// browser that did not start it (the server-side auto re-measure chain) can
// still discover and attach to it.
type ActiveRecheck struct {
	RunID       string `json:"run_id"`
	SourceRunID string `json:"source_run_id"`
	StartedAt   int64  `json:"started_at"`
}

// handleActiveRechecks lists re-measure runs that are running right now.
//
// Re-measure runs are hidden from /api/runs (ListRuns filters recheck_of), so a
// list refresh can never surface them. The user-initiated flows already learn the
// new run id from the POST response and call attachRecheck directly, but the
// server-side auto re-measure chain starts without any browser round-trip — the
// frontend has no way to know it exists and shows no re-measure feedback.
// This endpoint closes that gap: the frontend polls it (and after each run
// settles) and, when it finds a running re-measure, attaches the live monitor to
// it exactly as it would for a user-initiated one.
//
// Only runs this process is actively executing (present in s.runners) are
// reported, so a stale "running" row left by a crashed server is never surfaced.
func (s *Server) handleActiveRechecks(c *gin.Context) {
	s.mu.RLock()
	live := make(map[string]struct{}, len(s.runners))
	for id := range s.runners {
		live[id] = struct{}{}
	}
	s.mu.RUnlock()

	var rows []database.BenchmarkRun
	if err := database.DB.
		Where("status = ? AND COALESCE(recheck_of, '') != ''", "running").
		Order("started_at DESC").
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	out := make([]ActiveRecheck, 0, len(rows))
	for _, row := range rows {
		if _, ok := live[row.RunID]; !ok {
			continue
		}
		var meta bench.RecheckMeta
		_ = json.Unmarshal([]byte(row.RecheckOf), &meta)
		out = append(out, ActiveRecheck{
			RunID:       row.RunID,
			SourceRunID: meta.RunID,
			StartedAt:   row.StartedAt.Unix(),
		})
	}
	c.JSON(http.StatusOK, gin.H{"rechecks": out})
}
