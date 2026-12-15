package database

import (
	"encoding/json"
	"time"

	"tokenpulse/internal/models"

	"gorm.io/gorm/clause"
)

// BenchmarkPoint represents a single benchmark point (model × scenario × ctx × conc)
type BenchmarkPoint struct {
	ID    uint   `gorm:"primaryKey"`
	RunID string `gorm:"index;size:100;not null"`

	// Point identification
	Model    string `gorm:"size:200;not null"`
	Scenario string `gorm:"size:50;not null"`
	Ctx      int    `gorm:"not null"`  // Context tier (tokens)
	Conc     int    `gorm:"not null"`  // Concurrency level
	Rep      int    `gorm:"default:0"` // Repetition index

	// Point-level metrics
	AllOK        bool    `gorm:"default:false"`
	PromptTokens int     `gorm:"default:0"`
	TTFTS        float64 `gorm:"default:0"` // Max TTFT across requests
	PrefillTokS  float64 `gorm:"default:0"` // PromptTokens / TTFTS (gross)
	DecodeTokS   float64 `gorm:"default:0"` // Σout_tokens / Σdecode_window

	// Net-caliber figures (see models.Point): prefill with the RTT baseline
	// deducted, decode with the gap-corrected window, the Σ decode windows,
	// the baseline itself, and the conc=1 stall diagnostics. Zero means
	// "not produced" (e.g. the RTT probe failed), which reads back as the
	// frontend's fallback to the gross figures.
	PrefillNetTokS  float64 `gorm:"default:0"`
	CacheHit        int     `gorm:"default:0"`
	PrefillUncached float64 `gorm:"default:0"`
	CalibCpt        float64 `gorm:"default:0"`
	CalibSrc        string  `gorm:"size:16"`
	CtxScale        float64 `gorm:"default:0"`
	DecodeTokSAdj   float64 `gorm:"default:0"`
	DecodeTimeMs    float64 `gorm:"default:0"`
	RttMs           float64 `gorm:"default:0"`
	StallMs         float64 `gorm:"default:0"`
	StallCount      int     `gorm:"default:0"`
	MaxGapMs        float64 `gorm:"default:0"`

	// Metadata
	TotalS float64 `gorm:"default:0"`
	Err    string  `gorm:"size:500"`

	// Anomalies is the JSON encoding of []models.AnomalyInfo detected for
	// this point. Stored as one text column rather than a child table: the
	// findings are read back wholesale (detail API) and never queried by
	// type/severity in SQL.
	Anomalies string `gorm:"type:text"`

	// Revision counts how many user-initiated re-measurements merged new
	// results over this point in place (see server.mergeRecheckIntoOriginal);
	// LastRecheckAt is the Unix time of the latest merge. The superseded
	// values live in point_revisions, so an in-place update never destroys
	// the record of what was originally measured.
	Revision      int     `gorm:"default:0"`
	LastRecheckAt float64 `gorm:"default:0"`

	CreatedAt time.Time `gorm:"autoCreateTime"`

	// Relationships
	Run      BenchmarkRun       `gorm:"foreignKey:RunID"`
	Requests []BenchmarkRequest `gorm:"foreignKey:PointID"`
}

// TableName specifies the table name for BenchmarkPoint
func (BenchmarkPoint) TableName() string {
	return "benchmark_points"
}

// BenchmarkRequest represents a single request result within a point
type BenchmarkRequest struct {
	ID      uint   `gorm:"primaryKey"`
	PointID uint   `gorm:"index;not null"`
	RunID   string `gorm:"index;size:100;not null"`

	// Request identification
	ReqI int `gorm:"not null"` // Request index within the point

	// Timing and usage data
	PromptTokens int     `gorm:"default:0"`
	OutTokens    int     `gorm:"default:0"`
	TTFT         float64 `gorm:"default:0"`
	DecodeWindow float64 `gorm:"default:0"`
	DecodeSpeed  float64 `gorm:"default:0"`

	// Net-caliber decode figures (conc=1 only): gap-corrected window, the rate
	// over it, and the stall diagnostics (longest gap, stall sum/count).
	DecodeWindowAdj float64 `gorm:"default:0"`
	DecodeSpeedAdj  float64 `gorm:"default:0"`
	MaxGapMs        float64 `gorm:"default:0"`
	StallMs         float64 `gorm:"default:0"`
	StallCount      int     `gorm:"default:0"`

	FinishReason string `gorm:"size:50"`
	UsageReal    bool   `gorm:"default:false"`

	// Absolute timestamps for batch-level aggregation
	StartAbs float64 `gorm:"default:0"`
	FirstAbs float64 `gorm:"default:0"`
	LastAbs  float64 `gorm:"default:0"`

	// Error info
	Err string `gorm:"size:500"`

	// Preview is the quick-look head of the generated output (bench
	// trimPreview, ≤ maxPreviewBytes + ellipsis). It exists in the live SSE
	// events but was never persisted, so a reloaded page showed an empty
	// 生成内容预览 block; the column makes it survive like every other
	// per-request metric. The FULL response text lives in the forensic
	// artifact (ResponsePath) — this is the glanceable head only.
	Preview string `gorm:"size:2000"`

	// Forensic artifact references (bench/payload_store.go): PayloadSHA256 is
	// the sha256 of the exact wire body sent (blob at
	// <data dir>/payloads/<sha[:2]>/<sha>.json.zst); ResponsePath is the
	// artifact-root-relative path of the assembled response record. Both empty
	// when persistence was disabled or the write failed.
	PayloadSHA256 string `gorm:"column:payload_sha256;size:64;index"`
	ResponsePath  string `gorm:"column:response_path;size:300"`

	CreatedAt time.Time `gorm:"autoCreateTime"`

	// Relationships
	Point BenchmarkPoint `gorm:"foreignKey:PointID"`
}

// TableName specifies the table name for BenchmarkRequest
func (BenchmarkRequest) TableName() string {
	return "benchmark_requests"
}

// BenchmarkPayload indexes one content-addressed forensic payload blob: the
// wire body every request sent, stored once per distinct sha256 (repeats,
// rechecks and replays of the same request dedupe to a single blob). The row
// is the index; the blob lives at bench.PayloadBlobPath(dataDir, sha256).
type BenchmarkPayload struct {
	SHA256    string    `gorm:"primaryKey;size:64"`
	Path      string    `gorm:"size:300"`
	Bytes     int64     `gorm:"default:0"` // compressed blob size on disk
	CreatedAt time.Time `gorm:"autoCreateTime"`
}

// TableName specifies the table name for BenchmarkPayload
func (BenchmarkPayload) TableName() string {
	return "benchmark_payloads"
}

// PointRevision archives a point's values before a re-measure merges new
// results over it in place: one row per supersession, oldest first. The run
// list then shows the latest measurement per tier while the audit trail
// (what was measured before, and from which re-measure run) stays queryable.
type PointRevision struct {
	ID       uint   `gorm:"primaryKey"`
	RunID    string `gorm:"index;size:100;not null"`
	PointID  uint   `gorm:"index;not null"`
	Revision int    `gorm:"default:0"` // revision number this row supersedes
	PrevJSON string `gorm:"type:text"` // superseded point values (metrics + anomalies + err)
	Note     string `gorm:"size:200"`  // id of the re-measure run that merged over it

	CreatedAt time.Time `gorm:"autoCreateTime"`
}

// TableName specifies the table name for PointRevision
func (PointRevision) TableName() string {
	return "point_revisions"
}

// SavePointRevision archives one supersession
func SavePointRevision(rev *PointRevision) error {
	return DB.Save(rev).Error
}

// GetPointRevisions returns a point's supersessions, oldest first
func GetPointRevisions(pointID uint) ([]PointRevision, error) {
	var revs []PointRevision
	err := DB.Where("point_id = ?", pointID).Order("id ASC").Find(&revs).Error
	return revs, err
}

// DeleteRequestsByPoint removes a point's request rows (used when a re-measure
// merge reparents the new session's requests onto the merged point)
func DeleteRequestsByPoint(pointID uint) error {
	return DB.Where("point_id = ?", pointID).Delete(&BenchmarkRequest{}).Error
}

// SavePoint saves a benchmark point to the database
func SavePoint(point *BenchmarkPoint) error {
	return DB.Save(point).Error
}

// GetPoints retrieves all points for a run
func GetPoints(runID string) ([]BenchmarkPoint, error) {
	var points []BenchmarkPoint
	err := DB.Where("run_id = ?", runID).Find(&points).Error
	return points, err
}

// GetPointsWithRequests retrieves all points for a run with their
// per-request rows preloaded (for API detail responses).
func GetPointsWithRequests(runID string) ([]BenchmarkPoint, error) {
	var points []BenchmarkPoint
	err := DB.Where("run_id = ?", runID).Preload("Requests").Find(&points).Error
	return points, err
}

// ConvertToModelsPoint converts a BenchmarkPoint (Requests preloaded) into
// models.Point so the API emits snake_case json keys the frontend expects.
func (p BenchmarkPoint) ConvertToModelsPoint() models.Point {
	mp := models.Point{
		Model:               p.Model,
		Scenario:            p.Scenario,
		Ctx:                 p.Ctx,
		Conc:                p.Conc,
		Rep:                 p.Rep,
		AllOK:               p.AllOK,
		PromptTokens:        p.PromptTokens,
		TTFTS:               p.TTFTS,
		PrefillTokS:         p.PrefillTokS,
		DecodeTokS:          p.DecodeTokS,
		PrefillNetTokS:      p.PrefillNetTokS,
		CacheHitTokens:      p.CacheHit,
		PrefillUncachedTokS: p.PrefillUncached,
		CalibCpt:            p.CalibCpt,
		CalibSrc:            p.CalibSrc,
		CtxScale:            p.CtxScale,
		Revision:            p.Revision,
		DecodeTokSAdj:       p.DecodeTokSAdj,
		DecodeTimeMs:        p.DecodeTimeMs,
		RttMs:               p.RttMs,
		StallMs:             p.StallMs,
		StallCount:          p.StallCount,
		MaxGapMs:            p.MaxGapMs,
		TotalS:              p.TotalS,
		Err:                 p.Err,
	}
	// Anomalies round-trip through the JSON column; a corrupt or empty value
	// simply means "none recorded" (every run saved before this feature
	// existed has an empty column).
	if p.Anomalies != "" {
		if err := json.Unmarshal([]byte(p.Anomalies), &mp.Anomalies); err != nil {
			mp.Anomalies = nil
		}
	}
	for i := range p.Requests {
		r := &p.Requests[i]
		mp.Reqs = append(mp.Reqs, &models.RequestResult{
			ReqI:            r.ReqI,
			PromptTokens:    r.PromptTokens,
			OutTokens:       r.OutTokens,
			TTFT:            r.TTFT,
			DecodeWindow:    r.DecodeWindow,
			DecodeSpeed:     r.DecodeSpeed,
			DecodeWindowAdj: r.DecodeWindowAdj,
			DecodeSpeedAdj:  r.DecodeSpeedAdj,
			MaxGapMs:        r.MaxGapMs,
			StallMs:         r.StallMs,
			StallCount:      r.StallCount,
			FinishReason:    r.FinishReason,
			UsageReal:       r.UsageReal,
			StartAbs:        r.StartAbs,
			FirstAbs:        r.FirstAbs,
			LastAbs:         r.LastAbs,
			Err:             r.Err,
			Preview:         r.Preview,
			// Forensic artifact references: the API detail response carries them
			// so the frontend can build the payload/response download links.
			PayloadSHA256: r.PayloadSHA256,
			ResponsePath:  r.ResponsePath,
		})
	}
	return mp
}

// SaveRequest saves a benchmark request result
func SaveRequest(req *BenchmarkRequest) error {
	return DB.Save(req).Error
}

// SavePayload indexes one content-addressed payload blob, idempotently: an
// existing row for the sha256 is left untouched (the blob is immutable and
// shared across runs, so the first writer wins the metadata).
func SavePayload(p *BenchmarkPayload) error {
	return DB.Clauses(clause.OnConflict{DoNothing: true}).Create(p).Error
}

// GetRequests retrieves all requests for a point
func GetRequests(pointID uint) ([]BenchmarkRequest, error) {
	var requests []BenchmarkRequest
	err := DB.Where("point_id = ?", pointID).Find(&requests).Error
	return requests, err
}
