package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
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
func (s *Server) handleGetRun(c *gin.Context) {
	runID := c.Param("run_id")

	s.mu.RLock()
	defer s.mu.RUnlock()

	// Check if run is active: return in-memory partial results plus the
	// stored config (the placeholder row written at start time).
	if runner, ok := s.runners[runID]; ok {
		res := runner.Results()
		resp := gin.H{
			"run_id": runID,
			"status": "running",
			"points": res.Points,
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
		"run_id":      run.RunID,
		"status":      run.Status,
		"config":      run.ConvertToModelsConfig(),
		"summary":     run.ConvertToModelsRun(),
		"points":      modelPoints,
		"started_at":  run.StartedAt,
		"finished_at": run.FinishedAt,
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
		TimeoutS:      cfg.TimeoutS,
	}
	if err := database.SaveRun(placeholder); err != nil {
		log.GetLogger().Errorf("Failed to insert running placeholder for %s: %v", runID, err)
	}

	log.GetLogger().Infof("run %s accepted: gateway=%s models=%v scenarios=%v contexts=%v concurrencies=%v repeats=%d max_tokens=%d temperature=%v timeout=%ds cache_mode=%q reply_mode=%q — %d point(s) planned",
		runID, cfg.GatewayURL, cfg.Models, cfg.Scenarios, cfg.Contexts, cfg.Concurrencies,
		cfg.Repeats, cfg.MaxTokens, cfg.Temperature, cfg.TimeoutS, cfg.CacheMode, cfg.ReplyMode,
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

	// Return JSON response immediately with run_id
	// Frontend will subscribe to SSE events via GET /api/events/:run_id
	c.JSON(http.StatusAccepted, gin.H{
		"run_id":  runID,
		"status":  "started",
		"message": "Run started successfully, subscribe to /api/events/" + runID + " for real-time updates",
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
	// A circuit-breaker abort (results.Err set) means the gateway rejected
	// everything — the run is a failure, not a completed measurement, even
	// though points were persisted. Keep it distinguishable in the run list.
	if results.Err != "" {
		run.Status = "failed"
	} else {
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
	run.TimeoutS = cfg.TimeoutS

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

			PrefillNetTokS: point.PrefillNetTokS,
			DecodeTokSAdj:  point.DecodeTokSAdj,
			DecodeTimeMs:   point.DecodeTimeMs,
			RttMs:          point.RttMs,
			StallMs:        point.StallMs,
			StallCount:     point.StallCount,
			MaxGapMs:       point.MaxGapMs,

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
