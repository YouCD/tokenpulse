package server

import (
	"context"
	"strconv"
	"time"

	"github.com/youcd/toolkit/log"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
	"tokenpulse/internal/persist"
)

// startRun launches cfg in the background and returns its run id: creates the
// event channel and runner, registers them, inserts the running placeholder,
// and hands the engine off to runWg. Shared by handleStartRun and
// handleRecheckDeviation so both paths persist and log identically.
func (s *Server) startRun(cfg bench.MatrixConfig) string {
	// Cross-run density ledger: every run persists its observations so the
	// next run's tiers are built on piecewise history, not just its own probe.
	store := persist.Store{DataDir: s.dataDir}
	cfg.Density = store.DensityStore()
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
	// /api/runs while executing; Store.Save updates it on completion.
	store.Placeholder(cfg, runID)

	log.GetLogger().Infof("run %s accepted: gateway=%s models=%v scenarios=%v contexts=%v concurrencies=%v repeats=%d max_tokens=%d temperature=%v timeout=%ds cache_mode=%q reply_mode=%q corpus=%q thinking=%q — %d point(s) planned",
		runID, cfg.BaseURL, cfg.Models, cfg.Scenarios, cfg.Contexts, cfg.Concurrencies,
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
			store.Save(runID, cfg, results)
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
