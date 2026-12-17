package server

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/youcd/toolkit/log"
	"gorm.io/gorm"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
	"tokenpulse/internal/models"
)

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
		rc := findRecheckPoint(rcPts, p)
		if rc == nil {
			continue
		}
		// Archive the superseded values before overwriting: the merge must never
		// destroy the record of what was originally measured. The old request
		// rows are deleted below, so their forensic-artifact references ride
		// along here too — otherwise the pre-recheck payload blobs and response
		// records would survive on disk with no DB trail pointing at them.
		//
		// Archive + in-place update + request replacement go in as ONE
		// transaction per point: a crash mid-merge used to be able to persist a
		// half-state (point updated, old requests deleted, new ones missing),
		// and the bundle is one commit instead of one per row.
		err := database.DB.Transaction(func(tx *gorm.DB) error {
			if err := archivePointRevision(tx, p, origID, recheckRunID); err != nil {
				return err
			}
			// In-place update: the merged session's measurements replace the row.
			applyRecheckMeasurements(p, rc)
			if err := tx.Save(p).Error; err != nil {
				return err
			}
			// Requests: the old session's rows go, the new session's rows are
			// reparented onto the merged point under the source run id.
			if err := tx.Where("point_id = ?", p.ID).Delete(&database.BenchmarkRequest{}).Error; err != nil {
				return err
			}
			for _, r := range rc.Requests {
				r.ID = 0
				r.PointID = p.ID
				r.RunID = origID
				if err := tx.Save(&r).Error; err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			log.GetLogger().Errorf("recheck merge: point %d: %v", p.ID, err)
			continue
		}
		merged++
	}
	// Recompute run-level aggregates from the merged points.
	recomputeRunAggregates(origRow, origPts)
	if err := database.SaveRun(origRow); err != nil {
		log.GetLogger().Errorf("recheck merge: save source run %s: %v", origID, err)
		return
	}
	log.GetLogger().Infof("recheck merge: %d point(s) of run %s updated in place from run %s", merged, origID, recheckRunID)
}

// findRecheckPoint pairs a source point with its re-measure counterpart:
// an exact rep match wins (with repeats > 1 each session round merges onto
// its own row, so rep + revision stays unique per row — the displayed 轮次);
// otherwise the first point of the same scenario/ctx is the fallback.
func findRecheckPoint(rcPts []database.BenchmarkPoint, p *database.BenchmarkPoint) *database.BenchmarkPoint {
	var fallback *database.BenchmarkPoint
	for j := range rcPts {
		q := &rcPts[j]
		if q.Scenario != p.Scenario || q.Ctx != p.Ctx {
			continue
		}
		if q.Rep == p.Rep {
			return q
		}
		if fallback == nil {
			fallback = q
		}
	}
	return fallback
}

// archivePointRevision snapshots a point's superseded measurements (plus the
// forensic-artifact references of its old request rows) into point_revisions
// before a merge overwrites them. It runs inside the merge's transaction: a
// failed archive fails the whole point merge, so an overwrite never happens
// without its audit trail.
func archivePointRevision(tx *gorm.DB, p *database.BenchmarkPoint, origID, recheckRunID string) error {
	var prevReqs []map[string]any
	var oldReqs []database.BenchmarkRequest
	if err := tx.Where("point_id = ?", p.ID).Find(&oldReqs).Error; err != nil {
		return err
	}
	for _, or := range oldReqs {
		if or.PayloadSHA256 == "" && or.ResponsePath == "" {
			continue
		}
		prevReqs = append(prevReqs, map[string]any{
			"req_i": or.ReqI, "payload_sha256": or.PayloadSHA256, "response_path": or.ResponsePath,
		})
	}
	prev, err := json.Marshal(map[string]any{
		"all_ok": p.AllOK, "prompt_tokens": p.PromptTokens, "ttft_s": p.TTFTS,
		"prefill_tok_s": p.PrefillTokS, "decode_tok_s": p.DecodeTokS,
		"calib_cpt": p.CalibCpt, "calib_src": p.CalibSrc, "ctx_scale": p.CtxScale,
		"anomalies": p.Anomalies, "err": p.Err, "prev_reqs": prevReqs,
	})
	if err != nil {
		return fmt.Errorf("archive marshal for point %d: %w", p.ID, err)
	}
	return tx.Save(&database.PointRevision{
		RunID: origID, PointID: p.ID, Revision: p.Revision + 1,
		PrevJSON: string(prev), Note: recheckRunID,
	}).Error
}

// applyRecheckMeasurements overwrites a source point's measurements with the
// re-measured session's values (in-place update; the row keeps its identity).
func applyRecheckMeasurements(p, rc *database.BenchmarkPoint) {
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
}

// recomputeRunAggregates recomputes a run's level figures from its points.
func recomputeRunAggregates(origRow *database.BenchmarkRun, origPts []database.BenchmarkPoint) {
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
