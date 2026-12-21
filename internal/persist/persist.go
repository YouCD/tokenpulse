// Package persist owns run persistence shared by the HTTP server and the
// CLI: the density ledger adapter, the running placeholder row, and the
// completed-run save (points + requests in one transaction). Keeping the
// three in one place means a CLI run and a Web run land identically — same
// density history, same payload blobs, same summary口径.
package persist

import (
	"encoding/json"
	"os"
	"time"

	"github.com/youcd/toolkit/log"
	"gorm.io/gorm"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
)

// Store is bound to one data directory (the SQLite file and the forensic
// payload blobs live under it).
type Store struct {
	DataDir string
}

// DensityStore returns the SQLite-backed density ledger adapter.
func (s Store) DensityStore() bench.DensityStore { return densityStore{} }

// Placeholder inserts the status="running" row so a run is visible while it
// executes; Save updates it on completion. Failures are logged only — a
// missing placeholder must not stop the measurement.
func (s Store) Placeholder(cfg bench.MatrixConfig, runID string) {
	placeholder := &database.BenchmarkRun{
		RunID:         runID,
		StartedAt:     time.Now(),
		Status:        "running",
		BaseURL:       cfg.BaseURL,
		Models:        stringSliceJSON(cfg.Models),
		Scenarios:     stringSliceJSON(cfg.Scenarios),
		Contexts:      intSliceJSON(cfg.Contexts),
		Concurrencies: intSliceJSON(cfg.Concurrencies),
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
}

// Save persists a completed run: updates the placeholder (or inserts if
// absent) and writes every point and request in one transaction.
func (s Store) Save(runID string, cfg bench.MatrixConfig, results *bench.MatrixResult) {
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

	avgDecode, avgPrefill, avgTTFT, pointCount, allOK := Summarize(results)

	// Run-level summary. Logged before persistence so a database failure cannot
	// swallow the measurement results — the numbers are the point of the run,
	// the rows are just where they are kept.
	elapsed := time.Unix(int64(results.FinishedAt), 0).Sub(time.Unix(int64(results.StartedAt), 0))
	if results.Stopped {
		log.GetLogger().Warnf("run %s finished EARLY (stopped by user): %d/%d point(s) ok, avg ttft=%.0fms, avg prefill=%.1f tok/s, avg decode=%.1f tok/s, elapsed=%s",
			runID, pointCount, len(results.Points), avgTTFT, avgPrefill, avgDecode, elapsed.Round(100*time.Millisecond))
	} else {
		log.GetLogger().Infof("run %s finished: %d/%d point(s) ok, avg ttft=%.0fms, avg prefill=%.1f tok/s, avg decode=%.1f tok/s, elapsed=%s",
			runID, pointCount, len(results.Points), avgTTFT, avgPrefill, avgDecode, elapsed.Round(100*time.Millisecond))
	}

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

	run.BaseURL = cfg.BaseURL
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

	run.AvgDecodeSpeed = avgDecode
	run.AvgPrefillSpeed = avgPrefill
	run.AvgTTFT = avgTTFT

	if err := database.SaveRun(run); err != nil {
		log.GetLogger().Errorf("Failed to save run %s to database: %v", runID, err)
		return
	}

	reqCount := s.persistPoints(runID, results)

	// Reclaim the append-only density ledger: keep the newest observations per
	// key so the table stays bounded across many runs. Best-effort — a failed
	// prune only means the table grows a little longer.
	if err := database.PruneDensityObs(database.DensityPruneKeepPerKey); err != nil {
		log.GetLogger().Warnf("density ledger prune: %v", err)
	}

	log.GetLogger().Infof("run %s persisted: %d point(s), %d request(s)", runID, len(results.Points), reqCount)
}

// Summarize averages the decode/prefill/TTFT figures over the run's OK
// points and reports the OK count plus the run-wide AllOK flag.
func Summarize(results *bench.MatrixResult) (avgDecode, avgPrefill, avgTTFT float64, pointCount int, allOK bool) {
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

func marshalRunField(runID, field string, v any) (string, bool) {
	b, err := json.Marshal(v)
	if err != nil {
		log.GetLogger().Errorf("Failed to marshal %s for run %s: %v", field, runID, err)
		return "", false
	}
	return string(b), true
}

func stringSliceJSON(v []string) string {
	b, err := json.Marshal(v)
	if err != nil {
		log.GetLogger().Errorf("Failed to marshal models/scenarios: %v", err)
		return ""
	}
	return string(b)
}

func intSliceJSON(v []int) string {
	b, err := json.Marshal(v)
	if err != nil {
		log.GetLogger().Errorf("Failed to marshal contexts/concurrencies: %v", err)
		return ""
	}
	return string(b)
}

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

// persistPoints writes the run's points and their requests, indexes the
// forensic payload blobs they reference, and returns the request count.
// Every row goes in as ONE transaction (see the former server version for
// why: one SQLite commit per row was thousands of fsyncs for a large matrix).
func (s Store) persistPoints(runID string, results *bench.MatrixResult) int {
	type pointRows struct {
		point *database.BenchmarkPoint
		reqs  []*database.BenchmarkRequest
	}
	rows := make([]pointRows, 0, len(results.Points))
	payloadShas := make(map[string]bool)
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
		if len(point.Anomalies) > 0 {
			if b, err := json.Marshal(point.Anomalies); err == nil {
				dbPoint.Anomalies = string(b)
			}
		}
		pr := pointRows{point: dbPoint}
		for _, req := range point.Reqs {
			dbReq := &database.BenchmarkRequest{
				RunID:        runID,
				ReqI:         req.ReqI,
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

	for sha := range payloadShas {
		path := bench.PayloadBlobPath(s.DataDir, sha)
		if fi, err := os.Stat(path); err == nil {
			if err := database.SavePayload(&database.BenchmarkPayload{
				SHA256: sha, Path: path, Bytes: fi.Size(),
			}); err != nil {
				log.GetLogger().Warnf("payload index %s: %v", sha, err)
			}
		}
	}
	return reqCount
}

// densityStore persists bench density observations append-only in SQLite:
// every measured observation is one INSERT (no read-modify-write), so two
// runs closing at the same instant cannot lose each other's rows.
type densityStore struct{}

func (densityStore) LoadRaw(key string) ([]bench.DensityObs, error) {
	var rows []database.DensityObsRow
	if err := database.DB.Where("ledger_key = ?", key).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]bench.DensityObs, 0, len(rows))
	for _, r := range rows {
		out = append(out, bench.DensityObs{
			Chars: r.Chars, Real: r.Real, Dens: r.Dens, Source: r.Source, Seen: r.Seen, Tier: r.Tier,
		})
	}
	return out, nil
}

func (densityStore) Append(key string, o bench.DensityObs) error {
	return database.DB.Create(&database.DensityObsRow{
		LedgerKey: key, Chars: o.Chars, Real: o.Real, Dens: o.Dens,
		Source: o.Source, Seen: o.Seen, Tier: o.Tier,
	}).Error
}
