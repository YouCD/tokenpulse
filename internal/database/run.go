package database

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"tokenpulse/internal/models"
)

// BenchmarkRun represents a single benchmark run in the database
type BenchmarkRun struct {
	ID    uint   `gorm:"primaryKey"`
	RunID string `gorm:"uniqueIndex;size:100;not null"`
	// StartedAt is the run list's sort key (ORDER BY started_at DESC); an index
	// lets SQLite walk it in order and stop at the LIMIT instead of sorting the
	// whole table on every /api/runs page load.
	StartedAt  time.Time `gorm:"not null;index"`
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
	CorpusDir     string  `gorm:"size:500"`
	Thinking      string  `gorm:"size:20;default:'auto'"`
	TimeoutS      int     `gorm:"default:30"`
	// CtxScale persists the corrected re-measurement filler scales (JSON map
	// "scenario:tier" → multiplier) of the run that started it; "" = none.
	CtxScale string `gorm:"type:text"`
	// RecheckOf marks this run as a re-measure audit source: JSON
	// {"run_id":…, "targets":[…]} naming the run whose rows its results merge
	// into in place. The run list hides such rows (the source card carries the
	// merged numbers and the revision count).
	RecheckOf string `gorm:"type:text"`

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
	// Meta 是 run 级自由键值属性（JSON object，值一律为字符串）：
	// {"engine":"vLLM","gpu":"A100",…}。键开放——加维度就是加键，不改
	// schema。空串 = 无属性（历史行的规范形态）；查询侧用 json_valid 守卫。
	Meta string `gorm:"type:text"`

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

// MetaAttr 是一个属性过滤条件（attr=key:value 查询参数解析而来）。
// 键在 server 层校验过字符集（见 runs.go 的 metaKeyRe），值原样比较。
type MetaAttr struct {
	Key   string
	Value string
}

// ParseMetaJSON 解析 meta 列；空串/NULL/坏 JSON 一律返回 nil（无属性）。
// 写入侧只写合法 JSON object，这里只兜历史脏数据。
func ParseMetaJSON(s string) map[string]string {
	if s == "" {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return nil
	}
	return m
}

// MetaJSON 序列化属性映射；空映射存空串（"无属性"的规范形态）。
func MetaJSON(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}

// ListRuns lists all benchmark runs with optional filtering.
// attrs 是 AND 语义的属性过滤：json_extract(meta,'$.key') = value；
// json_valid 守卫历史空串/坏 JSON 行，否则整条查询报 malformed JSON。
func ListRuns(limit int, offset int, status string, attrs []MetaAttr) ([]BenchmarkRun, int64, error) {
	var runs []BenchmarkRun
	var total int64

	query := DB.Model(&BenchmarkRun{})

	// Re-measure runs are audit sources, not user-facing records: their
	// results merge into the source run in place, so the list hides them
	// (the source card carries the merged numbers + revision count).
	query = query.Where("COALESCE(recheck_of, '') = ''")

	if status != "" {
		query = query.Where("status = ?", status)
	}

	for _, a := range attrs {
		query = query.Where(
			"json_valid(COALESCE(meta,'')) AND json_extract(meta, ?) = ?",
			fmt.Sprintf(`$."%s"`, a.Key), a.Value,
		)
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
		// Supersession audit rows belong to the source run: cascade them too.
		if err := tx.Where("run_id = ?", runID).Delete(&PointRevision{}).Error; err != nil {
			return err
		}
		if err := tx.Where("run_id = ?", runID).Delete(&BenchmarkRun{}).Error; err != nil {
			return err
		}
		// Dangling group references: a deleted run id left in run_groups would
		// render as an invisible member in every group it belonged to. Strip it
		// in the same transaction so groups stay truthful.
		var groups []RunGroup
		if err := tx.Find(&groups).Error; err != nil {
			return err
		}
		for i := range groups {
			if groups[i].RunIDs == "" {
				continue
			}
			ids := parseJSONStringArray(groups[i].RunIDs)
			kept := make([]string, 0, len(ids))
			for _, id := range ids {
				if id != runID {
					kept = append(kept, id)
				}
			}
			if len(kept) != len(ids) {
				b, err := json.Marshal(kept)
				if err != nil {
					return fmt.Errorf("marshal run_ids for group %s: %w", groups[i].ID, err)
				}
				if err := tx.Model(&RunGroup{}).Where("id = ?", groups[i].ID).Update("run_ids", string(b)).Error; err != nil {
					return err
				}
			}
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
		Meta:       ParseMetaJSON(r.Meta),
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
		CorpusDir:     r.CorpusDir,
		Thinking:      r.Thinking,
		BaseURL:       r.BaseURL,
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
