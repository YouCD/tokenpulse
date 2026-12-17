package server

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"time"

	"github.com/youcd/toolkit/log"
	"gorm.io/gorm"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
)

// startRun launches cfg in the background and returns its run id: creates the
// event channel and runner, registers them, inserts the running placeholder,
// and hands the engine off to runWg. Shared by handleStartRun and
// handleRecheckDeviation so both paths persist and log identically.
func (s *Server) startRun(cfg bench.MatrixConfig) string {
	// Cross-run density ledger: every run persists its observations so the
	// next run's tiers are built on piecewise history, not just its own probe.
	cfg.Density = densityStore{}
	// Forensic artifacts (wire bodies + response records) land under the
	// server data dir; see bench/payload_store.go.
	cfg.ArtifactDir = s.dataDir

	// Create event channel for SSE
	eventCh := make(chan any, 100)
	hub := newEventHub()

	// Nanosecond precision: second-precision IDs collide when two runs are
	// started within the same second (UNIQUE constraint on run_id).
	// Generated before the runner so the engine logs the same id the API
	// returns and the database stores.
	runID := strconv.FormatInt(time.Now().UnixNano(), 10)

	// Create runner
	runner := bench.NewMatrixRunner(cfg, eventCh, runID)

	// Store runner and fan-out hub
	s.mu.Lock()
	s.runners[runID] = runner
	s.hubs[runID] = hub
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

	// Fan the engine's single event channel out to every SSE subscriber: one
	// goroutine drains it and broadcasts, so concurrent viewers each get the
	// complete stream instead of splitting events between them. Starts before
	// the run goroutine so result events (which block until accepted) have a
	// reader from the first emission; tracked by runWg so shutdown waits for it.
	s.runWg.Go(func() {
		for evt := range eventCh {
			hub.broadcast(evt)
		}
		hub.closeHub()
		s.mu.Lock()
		delete(s.hubs, runID)
		s.mu.Unlock()
	})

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
			// Server-driven auto re-measure: the run opted in (auto_recheck), so
			// drive the corrected re-measure chain from here instead of from an
			// open browser tab. Re-measure runs carry RecheckOf and never chain.
			if cfg.AutoRecheck && cfg.RecheckOf == nil && results.Err == "" && !results.Stopped {
				s.runWg.Go(func() { s.autoRecheckChain(runID) })
			}
		}

		// Send final event
		eventCh <- map[string]any{
			"type":   "finished",
			"run_id": runID,
			"err":    err,
		}
		close(eventCh)

		// Clean up runner
		s.mu.Lock()
		delete(s.runners, runID)
		s.mu.Unlock()
	})

	return runID
}

// saveRunToDatabase saves a completed run to the database
func (s *Server) saveRunToDatabase(runID string, cfg bench.MatrixConfig, results *bench.MatrixResult) {
	// Convert config to JSON strings
	modelsJSON, ok := marshalRunField(runID, "models", cfg.Models)
	if !ok {
		return
	}
	scenariosJSON, ok := marshalRunField(runID, "scenarios", cfg.Scenarios)
	if !ok {
		return
	}
	contextsJSON, ok := marshalRunField(runID, "contexts", cfg.Contexts)
	if !ok {
		return
	}
	concurrenciesJSON, ok := marshalRunField(runID, "concurrencies", cfg.Concurrencies)
	if !ok {
		return
	}

	// Calculate metrics
	totalDecode, totalPrefill, totalTTFT, pointCount, allOK := summarizeRunPoints(results)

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
	run.Models = modelsJSON
	run.Scenarios = scenariosJSON
	run.Contexts = contextsJSON
	run.Concurrencies = concurrenciesJSON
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

	reqCount := s.persistRunPoints(runID, results)

	// Reclaim the append-only density ledger: keep the newest observations per
	// key so the table stays bounded across many runs. Best-effort — a failed
	// prune only means the table grows a little longer.
	if err := database.PruneDensityObs(database.DensityPruneKeepPerKey); err != nil {
		log.GetLogger().Warnf("density ledger prune: %v", err)
	}

	log.GetLogger().Infof("run %s persisted: %d point(s), %d request(s)", runID, len(results.Points), reqCount)
}

// marshalRunField marshals one config field for storage; the bool reports
// success (the failure is already logged).
func marshalRunField(runID, field string, v any) (string, bool) {
	b, err := json.Marshal(v)
	if err != nil {
		log.GetLogger().Errorf("Failed to marshal %s for run %s: %v", field, runID, err)
		return "", false
	}
	return string(b), true
}

// summarizeRunPoints averages the decode/prefill/TTFT figures over the run's
// OK points and reports the OK count plus the run-wide AllOK flag.
func summarizeRunPoints(results *bench.MatrixResult) (avgDecode, avgPrefill, avgTTFT float64, pointCount int, allOK bool) {
	allOK = true
	for _, point := range results.Points {
		if point.AllOK {
			avgDecode += point.DecodeTokS
			avgPrefill += point.PrefillTokS
			avgTTFT += point.TTFTS
			pointCount++
		} else {
			allOK = false
		}
	}
	if pointCount > 0 {
		avgDecode /= float64(pointCount)
		avgPrefill /= float64(pointCount)
		avgTTFT /= float64(pointCount)
	}
	return avgDecode, avgPrefill, avgTTFT, pointCount, allOK
}

// persistRunPoints writes the run's points and their requests, indexes the
// forensic payload blobs they reference, and returns the request count.
//
// Every row goes in as ONE transaction. Row-at-a-time meant one SQLite commit
// (and its fsync) per row — thousands of commits for a large matrix — while
// the whole set is written after the run settles, so bundling costs nothing
// in latency and collapses the write into a single commit. A failed
// transaction persists nothing and logs; that is the honest outcome for the
// disk-level failures that actually happen here.
func (s *Server) persistRunPoints(runID string, results *bench.MatrixResult) int {
	type pointRows struct {
		point *database.BenchmarkPoint
		reqs  []*database.BenchmarkRequest
	}
	rows := make([]pointRows, 0, len(results.Points))
	payloadShas := make(map[string]bool) // distinct forensic payload blobs to index below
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

		pr := pointRows{point: dbPoint}
		for _, req := range point.Reqs {
			dbReq := &database.BenchmarkRequest{
				RunID: runID,
				ReqI:  req.ReqI,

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

				Err:     req.Err,
				Preview: req.Preview,

				PayloadSHA256: req.PayloadSHA256,
				ResponsePath:  req.ResponsePath,
			}

			pr.reqs = append(pr.reqs, dbReq)
			if req.PayloadSHA256 != "" {
				payloadShas[req.PayloadSHA256] = true
			}
		}
		rows = append(rows, pr)
	}

	reqCount := 0
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		for _, pr := range rows {
			if err := tx.Save(pr.point).Error; err != nil {
				return err
			}
			for _, dbReq := range pr.reqs {
				dbReq.PointID = pr.point.ID
				if err := tx.Save(dbReq).Error; err != nil {
					return err
				}
				reqCount++
			}
		}
		return nil
	}); err != nil {
		log.GetLogger().Errorf("Failed to persist run %s: %v", runID, err)
		return 0
	}

	// Index the forensic payload blobs this run sent (best-effort: the blobs
	// are already on disk; a failed index write must not fail the run).
	for sha := range payloadShas {
		path := bench.PayloadBlobPath(s.dataDir, sha)
		if fi, err := os.Stat(path); err == nil {
			if err := database.SavePayload(&database.BenchmarkPayload{
				SHA256: sha,
				Path:   path,
				Bytes:  fi.Size(),
			}); err != nil {
				log.GetLogger().Warnf("payload index %s: %v", sha, err)
			}
		}
	}

	return reqCount
}
