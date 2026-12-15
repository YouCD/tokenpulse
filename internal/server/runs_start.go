package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/youcd/toolkit/log"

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
	// Identify the gateway build behind this run (best-effort): sha256 of the
	// server's /props (llama.cpp: model, chat template, context) and /version
	// responses. The client never sees the server-rendered prompt — the chat
	// template is applied server-side — so this is the closest obtainable
	// server identity for a run. Failures are silent: a run without a
	// fingerprint is still valid.
	if attrs := fetchGatewayFingerprint(cfg.GatewayURL); len(attrs) > 0 {
		placeholder.Meta = database.MetaJSON(attrs)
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
// fetchGatewayFingerprint best-effort fingerprints the gateway behind a run:
// GET <root>/props and <root>/version (root = gateway URL without /v1),
// sha256 of each response body truncated to 16 hex chars. 1.5s timeout per
// probe; anything missing or slow simply yields no attribute.
func fetchGatewayFingerprint(gatewayURL string) map[string]string {
	attrs := make(map[string]string)
	root := strings.TrimSuffix(gatewayURL, "/v1")
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	for _, ep := range []struct{ path, attr string }{
		{"/props", "gateway.props_sha256"},
		{"/version", "gateway.version_sha256"},
	} {
		resp, err := client.Get(root + ep.path)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || len(body) == 0 {
			continue
		}
		sum := sha256.Sum256(body)
		attrs[ep.attr] = hex.EncodeToString(sum[:])[:16]
	}
	return attrs
}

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

				Err:     req.Err,
				Preview: req.Preview,

				PayloadSHA256: req.PayloadSHA256,
				ResponsePath:  req.ResponsePath,
			}

			if err := database.SaveRequest(dbReq); err != nil {
				log.GetLogger().Errorf("Failed to save request for run %s: %v", runID, err)
			}
			if req.PayloadSHA256 != "" {
				payloadShas[req.PayloadSHA256] = true
			}
		}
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

	log.GetLogger().Infof("run %s persisted: %d point(s), %d request(s)", runID, len(results.Points), reqCount)
}
