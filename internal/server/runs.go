package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/youcd/toolkit/log"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
	"tokenpulse/internal/models"
)

// handleDeleteRun deletes a run and all of its points/requests
func (s *Server) handleDeleteRun(c *gin.Context) {
	runID := c.Param("run_id")

	if err := database.DeleteRunCascade(runID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to delete run: %v", err)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// handleListRuns returns a list of completed runs
func (s *Server) handleListRuns(c *gin.Context) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Get pagination parameters
	limit := 50
	offset := 0
	if l := c.Query("limit"); l != "" {
		if v, err := strconv.Atoi(l); err == nil && v > 0 {
			limit = v
		}
	}
	if o := c.Query("offset"); o != "" {
		if v, err := strconv.Atoi(o); err == nil && v > 0 {
			offset = v
		}
	}
	status := c.Query("status")

	// Query database
	runs, total, err := database.ListRuns(limit, offset, status)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to list runs: %v", err)})
		return
	}

	// Convert to models.RunSummary, resolving provider name/kind by BaseURL
	provs := []database.Provider{}
	database.DB.Find(&provs)
	byURL := make(map[string]database.Provider, len(provs))
	for _, p := range provs {
		byURL[p.BaseURL] = p
	}
	summaries := make([]models.RunSummary, 0, len(runs))
	for _, run := range runs {
		sum := run.ConvertToModelsRun()
		if p, ok := byURL[run.BaseURL]; ok {
			sum.ProviderName = p.Name
			sum.ProviderKind = p.Kind
		}
		summaries = append(summaries, sum)
	}

	c.JSON(http.StatusOK, gin.H{
		"runs":   summaries,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

// handleGetRun returns a specific run by ID
// scenarioSpan is a read-side derivation of a scenario's wall-clock window:
// min(start_abs) → max(last_abs) over the scenario's request rows. Nothing
// new is written — benchmark_requests already persists the timestamps — so
// old runs gain the view without a migration.
type scenarioSpan struct {
	Scenario string  `json:"scenario"`
	StartAbs float64 `json:"start_abs"`
	EndAbs   float64 `json:"end_abs"`
	SpanS    float64 `json:"span_s"`
}

func computeScenarioSpans(points []models.Point) []scenarioSpan {
	type acc struct{ start, end float64 }
	accs := map[string]*acc{}
	var order []string
	for i := range points {
		p := &points[i]
		for _, r := range p.Reqs {
			if r == nil {
				continue
			}
			a := accs[p.Scenario]
			if a == nil {
				a = &acc{}
				accs[p.Scenario] = a
				order = append(order, p.Scenario)
			}
			if r.StartAbs > 0 && (a.start == 0 || r.StartAbs < a.start) {
				a.start = r.StartAbs
			}
			// End of attempt: completion time when it streamed, else first token,
			// else the request start (rejected/failed builds never reach first/last).
			end := r.LastAbs
			if end == 0 {
				end = r.FirstAbs
			}
			if end == 0 {
				end = r.StartAbs
			}
			if end > a.end {
				a.end = end
			}
		}
	}
	sort.Strings(order)
	spans := make([]scenarioSpan, 0, len(order))
	for _, sc := range order {
		a := accs[sc]
		span := 0.0
		if a.start > 0 && a.end > a.start {
			span = a.end - a.start
		}
		spans = append(spans, scenarioSpan{Scenario: sc, StartAbs: a.start, EndAbs: a.end, SpanS: span})
	}
	return spans
}

func (s *Server) handleGetRun(c *gin.Context) {
	runID := c.Param("run_id")

	s.mu.RLock()
	defer s.mu.RUnlock()

	// Check if run is active: return in-memory partial results plus the
	// stored config (the placeholder row written at start time).
	if runner, ok := s.runners[runID]; ok {
		res := runner.Results()
		resp := gin.H{
			"run_id":         runID,
			"status":         "running",
			"points":         res.Points,
			"scenario_spans": computeScenarioSpans(res.Points),
		}
		if row, err := database.GetRun(runID); err == nil {
			resp["config"] = row.ConvertToModelsConfig()
			resp["summary"] = row.ConvertToModelsRun()
		}
		c.JSON(http.StatusOK, resp)
		return
	}

	// Query database
	run, err := database.GetRun(runID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found"})
		return
	}

	// Get points for this run (with per-request rows) and convert to
	// models.Point so the JSON uses the snake_case keys the frontend expects.
	points, err := database.GetPointsWithRequests(runID)
	if err != nil {
		log.GetLogger().Errorf("Failed to get points for run %s: %v", runID, err)
	}
	modelPoints := make([]models.Point, 0, len(points))
	for i := range points {
		modelPoints = append(modelPoints, points[i].ConvertToModelsPoint())
	}

	// Convert to response format
	response := gin.H{
		"run_id":         run.RunID,
		"status":         run.Status,
		"config":         run.ConvertToModelsConfig(),
		"summary":        run.ConvertToModelsRun(),
		"points":         modelPoints,
		"started_at":     run.StartedAt,
		"finished_at":    run.FinishedAt,
		"scenario_spans": computeScenarioSpans(modelPoints),
	}

	c.JSON(http.StatusOK, response)
}

// handleAnnotateRun persists user corrections (model id / note) for a
// completed or running run.
func (s *Server) handleAnnotateRun(c *gin.Context) {
	runID := c.Param("run_id")
	var body struct {
		ModelID string `json:"model_id"`
		Note    string `json:"note"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Invalid body: %v", err)})
		return
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	run, err := database.GetRun(runID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found"})
		return
	}
	run.ModelID = body.ModelID
	run.Note = body.Note
	if err := database.SaveRun(run); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to save: %v", err)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// handleStartRun starts a new benchmark run
func (s *Server) handleStartRun(c *gin.Context) {
	var cfg bench.MatrixConfig
	if err := c.ShouldBindJSON(&cfg); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Invalid config: %v", err)})
		return
	}

	// Validate config
	if len(cfg.Models) == 0 || len(cfg.Scenarios) == 0 || len(cfg.Contexts) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Config missing required fields"})
		return
	}

	// Scenario ids are checked against the engine's own table, not merely for
	// non-emptiness. buildMessages falls back to "creative" for anything it does
	// not recognise, so an unvalidated id would produce a run that looks fine
	// and reports the wrong scenario's numbers.
	if err := bench.ValidateScenarios(cfg.Scenarios); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Validate gateway_url is not empty
	if cfg.GatewayURL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Gateway URL is required"})
		return
	}

	// NOTE: Duplicate check removed to allow repeated test runs with the same gateway_url
	// If duplicate prevention is needed in the future, consider adding:
	// - Time-based window (e.g., prevent runs within 5 minutes)
	// - User confirmation dialog in frontend
	// - Version/timestamp in gateway_url

	runID := s.startRun(cfg)

	// Return JSON response immediately with run_id
	// Frontend will subscribe to SSE events via GET /api/events/:run_id
	c.JSON(http.StatusAccepted, gin.H{
		"run_id":  runID,
		"status":  "started",
		"message": "Run started successfully, subscribe to /api/events/" + runID + " for real-time updates",
	})
}

// startRun launches cfg in the background and returns its run id: creates the
// event channel and runner, registers them, inserts the running placeholder,
// and hands the engine off to runWg. Shared by handleStartRun and
// handleRecheckDeviation so both paths persist and log identically.
func (s *Server) startRun(cfg bench.MatrixConfig) string {
	// Cross-run density ledger: every run persists its observations so the
	// next run's tiers are built on piecewise history, not just its own probe.
	cfg.Density = densityStore{}

	// Create event channel for SSE
	eventCh := make(chan any, 100)

	// Nanosecond precision: second-precision IDs collide when two runs are
	// started within the same second (UNIQUE constraint on run_id).
	// Generated before the runner so the engine logs the same id the API
	// returns and the database stores.
	runID := strconv.FormatInt(time.Now().UnixNano(), 10)

	// Create runner
	runner := bench.NewMatrixRunner(cfg, eventCh, runID)

	// Store runner and event channel
	s.mu.Lock()
	s.runners[runID] = runner
	s.eventChs[runID] = eventCh
	s.mu.Unlock()

	// Insert a placeholder row (status "running") so the run is visible in
	// /api/runs while executing; saveRunToDatabase updates it on completion.
	placeholder := &database.BenchmarkRun{
		RunID:         runID,
		StartedAt:     time.Now(),
		Status:        "running",
		BaseURL:       cfg.GatewayURL,
		Models:        toJSONString(cfg.Models),
		Scenarios:     toJSONString(cfg.Scenarios),
		Contexts:      toJSONString(cfg.Contexts),
		Concurrencies: toJSONString(cfg.Concurrencies),
		Repeats:       cfg.Repeats,
		MaxTokens:     cfg.MaxTokens,
		Temperature:   cfg.Temperature,
		CacheMode:     cfg.CacheMode,
		ReplyMode:     cfg.ReplyMode,
		CorpusDir:     cfg.CorpusDir,
		Thinking:      cfg.Thinking,
		TimeoutS:      cfg.TimeoutS,
		CtxScale:      ctxScaleJSON(cfg.CtxScale),
		RecheckOf:     recheckOfJSON(cfg.RecheckOf),
	}
	if err := database.SaveRun(placeholder); err != nil {
		log.GetLogger().Errorf("Failed to insert running placeholder for %s: %v", runID, err)
	}

	log.GetLogger().Infof("run %s accepted: gateway=%s models=%v scenarios=%v contexts=%v concurrencies=%v repeats=%d max_tokens=%d temperature=%v timeout=%ds cache_mode=%q reply_mode=%q corpus=%q thinking=%q — %d point(s) planned",
		runID, cfg.GatewayURL, cfg.Models, cfg.Scenarios, cfg.Contexts, cfg.Concurrencies,
		cfg.Repeats, cfg.MaxTokens, cfg.Temperature, cfg.TimeoutS, cfg.CacheMode, cfg.ReplyMode, cfg.CorpusDir, cfg.Thinking,
		bench.PlannedPoints(cfg))

	// Start run in background. runWg lets Server.Shutdown wait for this
	// goroutine to persist results before closing the database.
	s.runWg.Go(func() {
		ctx := context.Background()
		results, err := runner.Run(ctx)

		if err != nil {
			log.GetLogger().Errorf("Run %s failed: %v", runID, err)
			if updateErr := database.UpdateRunStatus(runID, "failed"); updateErr != nil {
				log.GetLogger().Errorf("Failed to mark run %s as failed: %v", runID, updateErr)
			}
		} else {
			// Save results to database
			s.saveRunToDatabase(runID, cfg, results)
			// A re-measure run merges its results onto the source run in place
			// (superseded values archived in point_revisions); a stopped or
			// circuit-broken re-measure must not overwrite the source rows.
			if cfg.RecheckOf != nil && !results.Stopped && results.Err == "" {
				s.mergeRecheckIntoOriginal(cfg.RecheckOf, runID)
			}
		}

		// Send final event
		eventCh <- map[string]any{
			"type":   "finished",
			"run_id": runID,
			"err":    err,
		}
		close(eventCh)

		// Clean up runner and event channel
		s.mu.Lock()
		delete(s.runners, runID)
		delete(s.eventChs, runID)
		s.mu.Unlock()
	})

	return runID
}

// recheckOfJSON serializes the merge contract for storage; nil persists as "".
func recheckOfJSON(m *bench.RecheckMeta) string {
	if m == nil {
		return ""
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}

// mergeRecheckIntoOriginal applies a finished re-measure run's results onto the
// source run in place: each targeted tier's point row is updated with the new
// session's measurements (the source run keeps its identity, card and config),
// the superseded values are archived in point_revisions, and the old request
// rows are replaced by the new session's requests reparented onto the merged
// point. Run-level aggregates are recomputed from the merged points. The
// re-measure run itself stays in the database as an audit source but is hidden
// from the run list (see database.ListRuns).
func (s *Server) mergeRecheckIntoOriginal(meta *bench.RecheckMeta, recheckRunID string) {
	origID := meta.RunID
	if origID == "" {
		return
	}
	origRow, err := database.GetRun(origID)
	if err != nil || origRow == nil {
		log.GetLogger().Warnf("recheck merge skipped: source run %s not found", origID)
		return
	}
	rcPts, err := database.GetPointsWithRequests(recheckRunID)
	if err != nil {
		log.GetLogger().Errorf("recheck merge: load recheck run %s: %v", recheckRunID, err)
		return
	}
	origPts, err := database.GetPoints(origID)
	if err != nil {
		log.GetLogger().Errorf("recheck merge: load source run %s: %v", origID, err)
		return
	}
	tset := map[string]bool{}
	for _, t := range meta.Targets {
		tset[fmt.Sprintf("%s:%d", t.Scenario, t.Ctx)] = true
	}
	merged := 0
	for i := range origPts {
		p := &origPts[i]
		key := fmt.Sprintf("%s:%d", p.Scenario, p.Ctx)
		if len(tset) > 0 && !tset[key] {
			continue
		}
		// Pair by rep: with repeats > 1 each session round merges onto its own
		// row, so rep + revision stays unique per row (the displayed 轮次).
		var rc, fallback *database.BenchmarkPoint
		for j := range rcPts {
			q := &rcPts[j]
			if q.Scenario != p.Scenario || q.Ctx != p.Ctx {
				continue
			}
			if q.Rep == p.Rep {
				rc = q
				break
			}
			if fallback == nil {
				fallback = q
			}
		}
		if rc == nil {
			rc = fallback
		}
		if rc == nil {
			continue
		}
		// Archive the superseded values before overwriting: the merge must never
		// destroy the record of what was originally measured.
		prev, _ := json.Marshal(map[string]any{
			"all_ok": p.AllOK, "prompt_tokens": p.PromptTokens, "ttft_s": p.TTFTS,
			"prefill_tok_s": p.PrefillTokS, "decode_tok_s": p.DecodeTokS,
			"calib_cpt": p.CalibCpt, "calib_src": p.CalibSrc, "ctx_scale": p.CtxScale,
			"anomalies": p.Anomalies, "err": p.Err,
		})
		if err := database.SavePointRevision(&database.PointRevision{
			RunID: origID, PointID: p.ID, Revision: p.Revision + 1,
			PrevJSON: string(prev), Note: recheckRunID,
		}); err != nil {
			log.GetLogger().Errorf("recheck merge: archive revision for point %d: %v", p.ID, err)
		}
		// In-place update: the merged session's measurements replace the row.
		p.Model = rc.Model
		p.AllOK = rc.AllOK
		p.PromptTokens = rc.PromptTokens
		p.TTFTS = rc.TTFTS
		p.PrefillTokS = rc.PrefillTokS
		p.DecodeTokS = rc.DecodeTokS
		p.PrefillNetTokS = rc.PrefillNetTokS
		p.CacheHit = rc.CacheHit
		p.PrefillUncached = rc.PrefillUncached
		p.CalibCpt = rc.CalibCpt
		p.CalibSrc = rc.CalibSrc
		p.CtxScale = rc.CtxScale
		p.DecodeTokSAdj = rc.DecodeTokSAdj
		p.DecodeTimeMs = rc.DecodeTimeMs
		p.RttMs = rc.RttMs
		p.StallMs = rc.StallMs
		p.StallCount = rc.StallCount
		p.MaxGapMs = rc.MaxGapMs
		p.TotalS = rc.TotalS
		p.Err = rc.Err
		p.Anomalies = rc.Anomalies
		p.Revision++
		p.LastRecheckAt = float64(time.Now().Unix())
		if err := database.SavePoint(p); err != nil {
			log.GetLogger().Errorf("recheck merge: update point %d: %v", p.ID, err)
			continue
		}
		// Requests: the old session's rows go, the new session's rows are
		// reparented onto the merged point under the source run id.
		if err := database.DeleteRequestsByPoint(p.ID); err != nil {
			log.GetLogger().Errorf("recheck merge: drop old requests for point %d: %v", p.ID, err)
		}
		for _, r := range rc.Requests {
			r.ID = 0
			r.PointID = p.ID
			r.RunID = origID
			if err := database.SaveRequest(&r); err != nil {
				log.GetLogger().Errorf("recheck merge: save request: %v", err)
			}
		}
		merged++
	}
	// Recompute run-level aggregates from the merged points.
	var totalDecode, totalPrefill, totalTTFT float64
	var pointCount int
	allOK := true
	for _, p := range origPts {
		if p.AllOK {
			totalDecode += p.DecodeTokS
			totalPrefill += p.PrefillTokS
			totalTTFT += p.TTFTS
			pointCount++
		} else {
			allOK = false
		}
	}
	if pointCount > 0 {
		totalDecode /= float64(pointCount)
		totalPrefill /= float64(pointCount)
		totalTTFT /= float64(pointCount)
	}
	origRow.TotalPoints = len(origPts)
	origRow.CompletedPoints = pointCount
	origRow.FailedPoints = len(origPts) - pointCount
	origRow.AllOK = allOK
	origRow.AvgDecodeSpeed = totalDecode
	origRow.AvgPrefillSpeed = totalPrefill
	origRow.AvgTTFT = totalTTFT
	if err := database.SaveRun(origRow); err != nil {
		log.GetLogger().Errorf("recheck merge: save source run %s: %v", origID, err)
		return
	}
	log.GetLogger().Infof("recheck merge: %d point(s) of run %s updated in place from run %s", merged, origID, recheckRunID)
}

// ctxScaleJSON serializes a corrected re-measurement scale map for storage;
// an empty map persists as "" so plain runs keep reading as "no correction".
func ctxScaleJSON(m map[string]float64) string {
	if len(m) == 0 {
		return ""
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}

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

// overflowReported reads the server-reported input token count off a failed
// point's ctx_overflow anomaly (JSON numbers arrive as float64). The rejected
// build's report is itself a measurement: used as a one-pair build history it
// makes an overflow tier's re-measure converge even when the ledger rows
// predate tier attribution.
func overflowReported(p database.BenchmarkPoint) int {
	if p.Anomalies == "" {
		return 0
	}
	var anoms []models.AnomalyInfo
	if err := json.Unmarshal([]byte(p.Anomalies), &anoms); err != nil {
		return 0
	}
	for _, a := range anoms {
		if a.Type != models.AnomalyCtxOverflow {
			continue
		}
		if v, ok := a.Details["reported_tokens"].(float64); ok && v > 0 {
			return int(v)
		}
		if v, ok := a.Details["reported_tokens"].(int); ok && v > 0 {
			return v
		}
	}
	return 0
}

// tierHistory loads the ledger's per-tier build history for a run's scenarios:
// "scenario:tier" -> (chars, tokens) pairs, oldest first. Tier-tagged rows let
// corrections use a tier's own composition response (secant/anchor) instead of
// mixing anchors across tiers; legacy untagged rows simply yield no history
// and the deviation fallback applies.
func tierHistory(row *database.BenchmarkRun) map[string][][2]float64 {
	out := map[string][][2]float64{}
	var modelsList, scenarios []string
	_ = json.Unmarshal([]byte(row.Models), &modelsList)
	_ = json.Unmarshal([]byte(row.Scenarios), &scenarios)
	if len(modelsList) == 0 {
		return out
	}
	for _, sc := range scenarios {
		key, ok := bench.LedgerKey(modelsList[0], sc)
		if !ok {
			continue
		}
		var rows []database.DensityObsRow
		if err := database.DB.Where("ledger_key = ? AND tier > 0", key).Order("id ASC").Find(&rows).Error; err != nil {
			continue
		}
		for _, r := range rows {
			k := fmt.Sprintf("%s:%d", sc, r.Tier)
			out[k] = append(out[k], [2]float64{r.Chars, r.Real})
		}
	}
	return out
}

// resolveGatewayKey finds the provider matching the run's base URL; a key is
// optional (local gateways run without auth) and a provider key wins over the
// legacy key carried on the run row (new rows redact it at save time).
func resolveGatewayKey(row *database.BenchmarkRun) string {
	var providers []database.Provider
	if err := database.DB.Find(&providers).Error; err == nil {
		for _, p := range providers {
			if p.BaseURL == row.BaseURL && p.APIKey != "" {
				return p.APIKey
			}
		}
	}
	return row.APIKey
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

// handleStopRun stops an active run
func (s *Server) handleStopRun(c *gin.Context) {
	runID := c.Param("run_id")

	s.mu.Lock()
	defer s.mu.Unlock()

	runner, ok := s.runners[runID]
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found"})
		return
	}

	runner.Stop()
	log.GetLogger().Infof("Stopped run %s", runID)

	c.JSON(http.StatusOK, gin.H{"status": "stopped"})
}

// saveRunToDatabase saves a completed run to the database
func (s *Server) saveRunToDatabase(runID string, cfg bench.MatrixConfig, results *bench.MatrixResult) {
	// Convert config to JSON strings
	modelsJSON, err := json.Marshal(cfg.Models)
	if err != nil {
		log.GetLogger().Errorf("Failed to marshal models for run %s: %v", runID, err)
		return
	}
	scenariosJSON, err := json.Marshal(cfg.Scenarios)
	if err != nil {
		log.GetLogger().Errorf("Failed to marshal scenarios for run %s: %v", runID, err)
		return
	}
	contextsJSON, err := json.Marshal(cfg.Contexts)
	if err != nil {
		log.GetLogger().Errorf("Failed to marshal contexts for run %s: %v", runID, err)
		return
	}
	concurrenciesJSON, err := json.Marshal(cfg.Concurrencies)
	if err != nil {
		log.GetLogger().Errorf("Failed to marshal concurrencies for run %s: %v", runID, err)
		return
	}

	// Calculate metrics
	var totalDecode, totalPrefill, totalTTFT float64
	var pointCount int
	allOK := true

	for _, point := range results.Points {
		if point.AllOK {
			totalDecode += point.DecodeTokS
			totalPrefill += point.PrefillTokS
			totalTTFT += point.TTFTS
			pointCount++
		} else {
			allOK = false
		}
	}

	if pointCount > 0 {
		totalDecode /= float64(pointCount)
		totalPrefill /= float64(pointCount)
		totalTTFT /= float64(pointCount)
	}

	// Run-level summary. Logged before persistence so a database failure cannot
	// swallow the measurement results — the numbers are the point of the run, the
	// rows are just where they are kept.
	elapsed := time.Unix(int64(results.FinishedAt), 0).Sub(time.Unix(int64(results.StartedAt), 0))
	if results.Stopped {
		log.GetLogger().Warnf("run %s finished EARLY (stopped by user): %d/%d point(s) ok, avg ttft=%.0fms, avg prefill=%.1f tok/s, avg decode=%.1f tok/s, elapsed=%s",
			runID, pointCount, len(results.Points), totalTTFT, totalPrefill, totalDecode, elapsed.Round(100*time.Millisecond))
	} else {
		log.GetLogger().Infof("run %s finished: %d/%d point(s) ok, avg ttft=%.0fms, avg prefill=%.1f tok/s, avg decode=%.1f tok/s, elapsed=%s",
			runID, pointCount, len(results.Points), totalTTFT, totalPrefill, totalDecode, elapsed.Round(100*time.Millisecond))
	}

	// Update the placeholder row created at start time (or insert if absent)
	startedAt := time.Unix(int64(results.StartedAt), 0)
	finishedAt := time.Unix(int64(results.FinishedAt), 0)

	run, _ := database.GetRun(runID)
	if run == nil {
		run = &database.BenchmarkRun{RunID: runID}
	}
	run.StartedAt = startedAt
	run.FinishedAt = finishedAt
	// A stopped run keeps its stopped marker: the UI maps 'stopped' to the
	// cancelled run card, so persisting it as 'completed' would mislabel a
	// half-run as a finished measurement. A circuit-breaker abort
	// (results.Err set) means the gateway rejected everything — failure, not
	// completion, even though points were persisted.
	switch {
	case results.Stopped:
		run.Status = "stopped"
	case results.Err != "":
		run.Status = "failed"
	default:
		run.Status = "completed"
	}

	run.BaseURL = cfg.GatewayURL
	run.APIKey = "" // Redacted
	run.Models = string(modelsJSON)
	run.Scenarios = string(scenariosJSON)
	run.Contexts = string(contextsJSON)
	run.Concurrencies = string(concurrenciesJSON)
	run.Repeats = cfg.Repeats
	run.MaxTokens = cfg.MaxTokens
	run.Temperature = cfg.Temperature
	run.CacheMode = cfg.CacheMode
	run.ReplyMode = cfg.ReplyMode
	run.CorpusDir = cfg.CorpusDir
	run.Thinking = cfg.Thinking
	run.TimeoutS = cfg.TimeoutS
	run.CtxScale = ctxScaleJSON(cfg.CtxScale)

	run.TotalPoints = len(results.Points)
	run.CompletedPoints = pointCount
	run.FailedPoints = len(results.Points) - pointCount
	run.AllOK = allOK

	run.AvgDecodeSpeed = totalDecode
	run.AvgPrefillSpeed = totalPrefill
	run.AvgTTFT = totalTTFT

	// Save run
	if err := database.SaveRun(run); err != nil {
		log.GetLogger().Errorf("Failed to save run %s to database: %v", runID, err)
		return
	}

	// Save points
	reqCount := 0
	for _, point := range results.Points {
		dbPoint := &database.BenchmarkPoint{
			RunID:    runID,
			Model:    point.Model,
			Scenario: point.Scenario,
			Ctx:      point.Ctx,
			Conc:     point.Conc,
			Rep:      point.Rep,

			AllOK:        point.AllOK,
			PromptTokens: point.PromptTokens,
			TTFTS:        point.TTFTS,
			PrefillTokS:  point.PrefillTokS,
			DecodeTokS:   point.DecodeTokS,

			PrefillNetTokS:  point.PrefillNetTokS,
			CacheHit:        point.CacheHitTokens,
			PrefillUncached: point.PrefillUncachedTokS,
			CalibCpt:        point.CalibCpt,
			CalibSrc:        point.CalibSrc,
			CtxScale:        point.CtxScale,
			DecodeTokSAdj:   point.DecodeTokSAdj,
			DecodeTimeMs:    point.DecodeTimeMs,
			RttMs:           point.RttMs,
			StallMs:         point.StallMs,
			StallCount:      point.StallCount,
			MaxGapMs:        point.MaxGapMs,

			TotalS: point.TotalS,
			Err:    point.Err,
		}

		// Persist the detector's findings as JSON so the detail API can replay
		// them after a restart (see database.BenchmarkPoint.Anomalies).
		if len(point.Anomalies) > 0 {
			if b, err := json.Marshal(point.Anomalies); err == nil {
				dbPoint.Anomalies = string(b)
			}
		}

		if err := database.SavePoint(dbPoint); err != nil {
			log.GetLogger().Errorf("Failed to save point for run %s: %v", runID, err)
			continue
		}

		// Save requests for this point
		reqCount += len(point.Reqs)
		for _, req := range point.Reqs {
			dbReq := &database.BenchmarkRequest{
				PointID: dbPoint.ID,
				RunID:   runID,
				ReqI:    req.ReqI,

				PromptTokens: req.PromptTokens,
				OutTokens:    req.OutTokens,
				TTFT:         req.TTFT,
				DecodeWindow: req.DecodeWindow,
				DecodeSpeed:  req.DecodeSpeed,

				DecodeWindowAdj: req.DecodeWindowAdj,
				DecodeSpeedAdj:  req.DecodeSpeedAdj,
				MaxGapMs:        req.MaxGapMs,
				StallMs:         req.StallMs,
				StallCount:      req.StallCount,

				FinishReason: req.FinishReason,
				UsageReal:    req.UsageReal,

				StartAbs: req.StartAbs,
				FirstAbs: req.FirstAbs,
				LastAbs:  req.LastAbs,

				Err: req.Err,
			}

			if err := database.SaveRequest(dbReq); err != nil {
				log.GetLogger().Errorf("Failed to save request for run %s: %v", runID, err)
			}
		}
	}

	log.GetLogger().Infof("run %s persisted: %d point(s), %d request(s)", runID, len(results.Points), reqCount)
}
