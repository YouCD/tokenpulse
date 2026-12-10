package database

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"tokenpulse/internal/models"

	"github.com/youcd/toolkit/log"
)

// DB holds the GORM database instance
var DB *gorm.DB

// InitDB initializes the database connection
// Uses pure Go SQLite (no CGO required)
func InitDB(dataDir string) (*gorm.DB, error) {
	// SQLite database path
	dbPath := filepath.Join(dataDir, "tokenpulse.db")

	// Migrate legacy llm-speed.db (rename db + WAL sidecar files) so
	// existing data carries over to the new name.
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		legacy := filepath.Join(dataDir, "llm-speed.db")
		if _, err2 := os.Stat(legacy); err2 == nil {
			for _, suffix := range []string{"", "-wal", "-shm"} {
				if _, err := os.Stat(legacy + suffix); err == nil {
					_ = os.Rename(legacy+suffix, dbPath+suffix)
				}
			}
		}
	}

	// Configure GORM
	config := &gorm.Config{
		Logger: logger.Default.LogMode(logger.Info),
		// Disable foreign key constraints for better compatibility
		DisableForeignKeyConstraintWhenMigrating: true,
	}

	// Use pure Go SQLite driver (github.com/glebarez/sqlite)
	db, err := gorm.Open(sqlite.Open(dbPath+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"), config)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	// Auto-migrate schema
	if err := autoMigrate(db); err != nil {
		return nil, fmt.Errorf("failed to migrate database: %w", err)
	}

	DB = db
	return db, nil
}

// autoMigrate runs automatic database schema migration
func autoMigrate(db *gorm.DB) error {
	if err := db.AutoMigrate(
		&BenchmarkRun{},
		&BenchmarkPoint{},
		&BenchmarkRequest{},
		&DensityLedger{},
		&DensityLedgerAnchor{},
		&Provider{}, // 新增：供应商表
		&RunGroup{}, // 用户自定义运行分组
	); err != nil {
		return fmt.Errorf("auto migrate failed: %w", err)
	}
	dropRetiredColumns(db)
	return nil
}

// dropRetiredColumns removes columns whose Go field no longer exists.
//
// AutoMigrate only ever adds columns, so a retired field leaves its column
// behind. That is not harmless litter: re-adding a field with the same column
// name later would silently resurrect whatever stale values the old column
// held, and nobody would notice.
//
// benchmark_runs.display_name is retired. It carried no user data — every
// non-empty value in it was the frontend's derived "model · scenario" fallback
// written back on page load — so dropping it loses nothing.
func dropRetiredColumns(db *gorm.DB) {
	// HasColumn works from a bare table name — it is a sqlite_master lookup.
	if !db.Migrator().HasColumn("benchmark_runs", "display_name") {
		return
	}

	// Deliberately raw SQL rather than Migrator().DropColumn. That method
	// recreates the whole table from the Go schema, and it panics when handed a
	// table name instead of a model: recreateTable calls
	// stmt.Schema.LookUpField, and the schema is nil for a bare name, so the
	// call dereferences a nil pointer. Handing it the model would work, but it
	// would rebuild benchmark_runs and every index on it to drop one column.
	// SQLite has supported ALTER TABLE ... DROP COLUMN since 3.35, and the
	// driver bundles a recent enough build.
	if err := db.Exec("ALTER TABLE benchmark_runs DROP COLUMN display_name").Error; err != nil {
		// Not fatal. Refusing to start the server over a leftover column would
		// be worse than leaving it; the column is simply unused from here on.
		log.GetLogger().Warnf("could not drop retired column benchmark_runs.display_name: %v", err)
		return
	}
	log.GetLogger().Infof("dropped retired column benchmark_runs.display_name")
}

// BenchmarkRun represents a single benchmark run in the database
type BenchmarkRun struct {
	ID         uint      `gorm:"primaryKey"`
	RunID      string    `gorm:"uniqueIndex;size:100;not null"`
	StartedAt  time.Time `gorm:"not null"`
	FinishedAt time.Time
	Status     string `gorm:"size:20;default:'pending'"` // pending, running, completed, failed, stopped

	// Configuration
	BaseURL       string  `gorm:"size:500;not null"`
	APIKey        string  `gorm:"size:200"`
	Models        string  `gorm:"type:text;not null"` // JSON array of model names
	Scenarios     string  `gorm:"type:text;not null"` // JSON array of scenario names
	Contexts      string  `gorm:"type:text;not null"` // JSON array of context tiers
	Concurrencies string  `gorm:"type:text;not null"` // JSON array of concurrency levels
	Repeats       int     `gorm:"default:1"`
	MaxTokens     int     `gorm:"default:512"`
	Temperature   float64 `gorm:"default:0.7"`
	CacheMode     string  `gorm:"size:20;default:'off'"`
	ReplyMode     string  `gorm:"size:20;default:'free'"`
	TimeoutS      int     `gorm:"default:30"`

	// Results summary
	TotalPoints     int  `gorm:"default:0"`
	CompletedPoints int  `gorm:"default:0"`
	FailedPoints    int  `gorm:"default:0"`
	AllOK           bool `gorm:"default:false"`

	// Metrics (averages across all points)
	AvgDecodeSpeed  float64 `gorm:"default:0"`
	AvgPrefillSpeed float64 `gorm:"default:0"`
	AvgTTFT         float64 `gorm:"default:0"`

	// Anomaly info
	AnomalyCount int    `gorm:"default:0"`
	AnomalyTypes string `gorm:"type:text"` // JSON object of anomaly type -> count

	// User annotations (persisted corrections made in the UI)
	ModelID string `gorm:"size:200"`
	Note    string `gorm:"type:text"`

	// Metadata
	CreatedAt time.Time `gorm:"autoCreateTime"`
	UpdatedAt time.Time `gorm:"autoUpdateTime"`

	// Relationships
	Points []BenchmarkPoint `gorm:"foreignKey:RunID"`
}

// TableName specifies the table name for BenchmarkRun
func (BenchmarkRun) TableName() string {
	return "benchmark_runs"
}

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
	PrefillTokS  float64 `gorm:"default:0"` // PromptTokens / TTFTS
	DecodeTokS   float64 `gorm:"default:0"` // Σout_tokens / Σdecode_window

	// Metadata
	TotalS float64 `gorm:"default:0"`
	Err    string  `gorm:"size:500"`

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
	FinishReason string  `gorm:"size:50"`
	UsageReal    bool    `gorm:"default:false"`

	// Absolute timestamps for batch-level aggregation
	StartAbs float64 `gorm:"default:0"`
	FirstAbs float64 `gorm:"default:0"`
	LastAbs  float64 `gorm:"default:0"`

	// Error info
	Err string `gorm:"size:500"`

	CreatedAt time.Time `gorm:"autoCreateTime"`

	// Relationships
	Point BenchmarkPoint `gorm:"foreignKey:PointID"`
}

// TableName specifies the table name for BenchmarkRequest
func (BenchmarkRequest) TableName() string {
	return "benchmark_requests"
}

// DensityLedger represents a density ledger entry
type DensityLedger struct {
	ID        uint   `gorm:"primaryKey"`
	LedgerKey string `gorm:"index;size:200;not null"` // model|scenario@fingerprint

	// Ledger data
	Version   int       `gorm:"default:2"`
	UpdatedAt time.Time `gorm:"autoUpdateTime"`

	CreatedAt time.Time `gorm:"autoCreateTime"`

	// Relationships
	Anchors []DensityLedgerAnchor `gorm:"foreignKey:LedgerID"`
}

// TableName specifies the table name for DensityLedger
func (DensityLedger) TableName() string {
	return "density_ledgers"
}

// DensityLedgerAnchor represents a single anchor point in a density ledger
type DensityLedgerAnchor struct {
	ID       uint `gorm:"primaryKey"`
	LedgerID uint `gorm:"index;not null"`

	// Anchor data
	ContextLength  float64 `gorm:"not null"` // Context length in tokens
	Density        float64 `gorm:"not null"` // Chars per token
	RealTokens     int     `gorm:"default:0"`
	ExpectedTokens int     `gorm:"default:0"`
	Deviation      float64 `gorm:"default:0"`

	// Metadata
	UpdatedAt time.Time `gorm:"autoUpdateTime"`

	CreatedAt time.Time `gorm:"autoCreateTime"`

	// Relationships
	Ledger DensityLedger `gorm:"foreignKey:LedgerID"`
}

// TableName specifies the table name for DensityLedgerAnchor
func (DensityLedgerAnchor) TableName() string {
	return "density_ledger_anchors"
}

// Helper functions for database operations

// SaveRun saves a benchmark run to the database
func SaveRun(run *BenchmarkRun) error {
	return DB.Save(run).Error
}

// GetRun retrieves a benchmark run by run_id
func GetRun(runID string) (*BenchmarkRun, error) {
	var run BenchmarkRun
	err := DB.Where("run_id = ?", runID).First(&run).Error
	if err != nil {
		return nil, err
	}
	return &run, nil
}

// ListRuns lists all benchmark runs with optional filtering
func ListRuns(limit int, offset int, status string) ([]BenchmarkRun, int64, error) {
	var runs []BenchmarkRun
	var total int64

	query := DB.Model(&BenchmarkRun{})

	if status != "" {
		query = query.Where("status = ?", status)
	}

	// Count total
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// Apply pagination and ordering
	if err := query.Order("started_at DESC").Limit(limit).Offset(offset).Find(&runs).Error; err != nil {
		return nil, 0, err
	}

	return runs, total, nil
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
		Model:        p.Model,
		Scenario:     p.Scenario,
		Ctx:          p.Ctx,
		Conc:         p.Conc,
		Rep:          p.Rep,
		AllOK:        p.AllOK,
		PromptTokens: p.PromptTokens,
		TTFTS:        p.TTFTS,
		PrefillTokS:  p.PrefillTokS,
		DecodeTokS:   p.DecodeTokS,
		TotalS:       p.TotalS,
		Err:          p.Err,
	}
	for i := range p.Requests {
		r := &p.Requests[i]
		mp.Reqs = append(mp.Reqs, &models.RequestResult{
			ReqI:         r.ReqI,
			PromptTokens: r.PromptTokens,
			OutTokens:    r.OutTokens,
			TTFT:         r.TTFT,
			DecodeWindow: r.DecodeWindow,
			DecodeSpeed:  r.DecodeSpeed,
			FinishReason: r.FinishReason,
			UsageReal:    r.UsageReal,
			StartAbs:     r.StartAbs,
			FirstAbs:     r.FirstAbs,
			LastAbs:      r.LastAbs,
			Err:          r.Err,
		})
	}
	return mp
}

// SaveRequest saves a benchmark request result
func SaveRequest(req *BenchmarkRequest) error {
	return DB.Save(req).Error
}

// GetRequests retrieves all requests for a point
func GetRequests(pointID uint) ([]BenchmarkRequest, error) {
	var requests []BenchmarkRequest
	err := DB.Where("point_id = ?", pointID).Find(&requests).Error
	return requests, err
}

// UpdateRunStatus updates the status of a run
func UpdateRunStatus(runID string, status string) error {
	return DB.Model(&BenchmarkRun{}).Where("run_id = ?", runID).Update("status", status).Error
}

// DeleteRunCascade removes a run together with its points and requests.
func DeleteRunCascade(runID string) error {
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("run_id = ?", runID).Delete(&BenchmarkRequest{}).Error; err != nil {
			return err
		}
		if err := tx.Where("run_id = ?", runID).Delete(&BenchmarkPoint{}).Error; err != nil {
			return err
		}
		if err := tx.Where("run_id = ?", runID).Delete(&BenchmarkRun{}).Error; err != nil {
			return err
		}
		return nil
	}); err != nil {
		return fmt.Errorf("delete run cascade failed: %w", err)
	}
	return nil
}

// UpdateRunMetrics updates the metrics of a run
func UpdateRunMetrics(runID string, avgDecode, avgPrefill, avgTTFT float64) error {
	return DB.Model(&BenchmarkRun{}).Where("run_id = ?", runID).Updates(map[string]any{
		"avg_decode_speed":  avgDecode,
		"avg_prefill_speed": avgPrefill,
		"avg_ttft":          avgTTFT,
	}).Error
}

// UpdateRunProgress updates the progress counters of a run
func UpdateRunProgress(runID string, completed, failed int, allOK bool) error {
	return DB.Model(&BenchmarkRun{}).Where("run_id = ?", runID).Updates(map[string]any{
		"completed_points": completed,
		"failed_points":    failed,
		"all_ok":           allOK,
	}).Error
}

// SaveLedger saves a density ledger to the database
func SaveLedger(ledger *DensityLedger) error {
	return DB.Save(ledger).Error
}

// GetLedger retrieves a density ledger by key
func GetLedger(key string) (*DensityLedger, error) {
	var ledger DensityLedger
	err := DB.Where("ledger_key = ?", key).Preload("Anchors").First(&ledger).Error
	if err != nil {
		return nil, err
	}
	return &ledger, nil
}

// ListLedgers lists all density ledgers
func ListLedgers() ([]DensityLedger, error) {
	var ledgers []DensityLedger
	err := DB.Preload("Anchors").Find(&ledgers).Error
	return ledgers, err
}

// SaveAnchor saves a density ledger anchor
func SaveAnchor(anchor *DensityLedgerAnchor) error {
	return DB.Save(anchor).Error
}

// GetAnchors retrieves all anchors for a ledger
func GetAnchors(ledgerID uint) ([]DensityLedgerAnchor, error) {
	var anchors []DensityLedgerAnchor
	err := DB.Where("ledger_id = ?", ledgerID).Find(&anchors).Error
	return anchors, err
}

// CloseDB closes the database connection
func CloseDB() error {
	if DB != nil {
		sqlDB, err := DB.DB()
		if err != nil {
			return fmt.Errorf("failed to get underlying sql.DB: %w", err)
		}
		if err := sqlDB.Close(); err != nil {
			return fmt.Errorf("failed to close database: %w", err)
		}
	}
	return nil
}

// ConvertToModelsRun converts a BenchmarkRun to a models.RunSummary
func (r BenchmarkRun) ConvertToModelsRun() models.RunSummary {
	return models.RunSummary{
		RunID:      r.RunID,
		StartedAt:  float64(r.StartedAt.Unix()),
		FinishedAt: float64(r.FinishedAt.Unix()),
		Model:      strings.Join(parseJSONStringArray(r.Models), ", "),
		Scenario:   strings.Join(parseJSONStringArray(r.Scenarios), ", "),
		Points:     r.TotalPoints,
		AllOK:      r.AllOK,
		AvgDecode:  r.AvgDecodeSpeed,
		AvgPrefill: r.AvgPrefillSpeed,
		BaseURL:    r.BaseURL,
		Status:     r.Status,
		ModelID:    r.ModelID,
		Note:       r.Note,
	}
}

// ConvertToModelsConfig converts a BenchmarkRun to a models.Config
func (r BenchmarkRun) ConvertToModelsConfig() models.Config {
	return models.Config{
		Models:        parseJSONStringArray(r.Models),
		Scenarios:     parseJSONStringArray(r.Scenarios),
		Contexts:      parseJSONIntArray(r.Contexts),
		Concurrencies: parseJSONIntArray(r.Concurrencies),
		Repeats:       r.Repeats,
		MaxTokens:     r.MaxTokens,
		Temperature:   r.Temperature,
		CacheMode:     r.CacheMode,
		ReplyMode:     r.ReplyMode,
		GatewayURL:    r.BaseURL,
		TimeoutS:      r.TimeoutS,
	}
}

// parseJSONStringArray parses a JSON string array (the format written by
// saveRunToDatabase via json.Marshal). Falls back to comma-separated
// splitting for legacy plain strings.
func parseJSONStringArray(s string) []string {
	if s == "" {
		return []string{}
	}
	var result []string
	if err := json.Unmarshal([]byte(s), &result); err == nil {
		return result
	}
	// Legacy fallback: comma-separated values.
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			result = append(result, strings.Trim(part, "\""))
		}
	}
	return result
}

// parseJSONIntArray parses a JSON int array (the format written by
// saveRunToDatabase via json.Marshal). Falls back to comma-separated
// numbers for legacy plain strings.
func parseJSONIntArray(s string) []int {
	if s == "" {
		return []int{}
	}
	var result []int
	if err := json.Unmarshal([]byte(s), &result); err == nil {
		return result
	}
	// Legacy fallback: comma-separated numbers.
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var num int
		if _, err := fmt.Sscanf(part, "%d", &num); err == nil {
			result = append(result, num)
		}
	}
	return result
}
