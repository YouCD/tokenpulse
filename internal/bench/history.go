package bench

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"tokenpulse/internal/models"
)

// Sentinel errors for history operations
var (
	ErrNotEnoughRuns     = errors.New("need at least 2 runs for comparison")
	ErrNoValidRuns       = errors.New("not enough valid runs found for comparison")
	ErrUnsupportedFormat = errors.New("unsupported export format")
	ErrPNGNotImplemented = errors.New("PNG export not yet implemented")
	ErrNoRunsInHistory   = errors.New("no runs found in history")
)

// HistoryManager manages historical run data and provides comparison features
type HistoryManager struct {
	resultsDir string
	maxHistory int // Maximum number of runs to keep in history
}

// NewHistoryManager creates a new history manager
func NewHistoryManager(resultsDir string, maxHistory int) *HistoryManager {
	return &HistoryManager{
		resultsDir: resultsDir,
		maxHistory: maxHistory,
	}
}

// RunHistoryEntry represents a single run in the history
type RunHistoryEntry struct {
	RunID       string            `json:"run_id"`
	Timestamp   time.Time         `json:"timestamp"`
	Config      models.Config     `json:"config"`
	Summary     models.RunSummary `json:"summary"`
	ResultsPath string            `json:"results_path"`
	AnomalyInfo map[string]any    `json:"anomaly_info,omitempty"`
}

// HistoryComparison represents a comparison between multiple runs
type HistoryComparison struct {
	RunIDs     []string                    `json:"run_ids"`
	RunLabels  []string                    `json:"run_labels"`
	Metrics    map[string]MetricComparison `json:"metrics"`
	BestValues map[string]string           `json:"best_values"` // metric -> best run_id
	Timestamp  time.Time                   `json:"timestamp"`
}

// MetricComparison holds comparison data for a single metric across runs
type MetricComparison struct {
	Values    []float64 `json:"values"`     // One value per run
	RunIDs    []string  `json:"run_ids"`    // Corresponding run IDs
	BestIndex int       `json:"best_index"` // Index of best value (0-based)
}

// LoadHistory loads all historical runs from the results directory
func (hm *HistoryManager) LoadHistory() ([]RunHistoryEntry, error) {
	entries := make([]RunHistoryEntry, 0)

	// Read all JSON files in the results directory
	files, err := os.ReadDir(hm.resultsDir)
	if err != nil {
		if os.IsNotExist(err) {
			// Directory doesn't exist yet, return empty history
			return entries, nil
		}
		return nil, fmt.Errorf("failed to read results directory: %w", err)
	}

	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}

		// Extract run_id from filename (remove .json extension)
		runID := strings.TrimSuffix(file.Name(), ".json")

		// Skip non-run files (like ledgers)
		if strings.Contains(runID, "-ledger") || strings.Contains(runID, "-audit") {
			continue
		}

		resultsPath := filepath.Join(hm.resultsDir, file.Name())

		// Load the run data
		data, err := os.ReadFile(resultsPath)
		if err != nil {
			// Skip files that can't be read
			continue
		}

		var runData map[string]any
		if err := json.Unmarshal(data, &runData); err != nil {
			// Skip files that can't be parsed
			continue
		}

		// Extract run summary
		summary, ok := runData["summary"].(map[string]any)
		if !ok {
			continue
		}

		// Parse the summary (simplified for now)
		entry := RunHistoryEntry{
			RunID:       runID,
			Timestamp:   time.Now(), // TODO: Extract actual timestamp from run data
			ResultsPath: resultsPath,
		}

		// Extract config if available
		if _, ok := runData["config"].(map[string]any); ok {
			// Parse config (simplified) - for now just use empty config
			entry.Config = models.Config{} // TODO: Parse actual config
		}

		// Extract summary metrics
		entry.Summary = models.RunSummary{
			RunID:      runID,
			StartedAt:  float64(time.Now().Unix()),
			FinishedAt: float64(time.Now().Unix()),
			Model:      "", // TODO: Extract actual model
			Scenario:   "", // TODO: Extract actual scenario
			Points:     0,
			AllOK:      false,
			AvgDecode:  0.0,
			AvgPrefill: 0.0,
		}

		// Count points from results inside summary
		if points, ok := summary["results"].([]any); ok {
			entry.Summary.Points = len(points)
		}

		entries = append(entries, entry)
	}

	// Sort by timestamp (most recent first)
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Timestamp.After(entries[j].Timestamp)
	})

	// Limit to max history
	if len(entries) > hm.maxHistory {
		entries = entries[:hm.maxHistory]
	}

	return entries, nil
}

// CompareRuns compares multiple runs and returns a comparison object
func (hm *HistoryManager) CompareRuns(runIDs []string) (*HistoryComparison, error) {
	if len(runIDs) < 2 {
		return nil, ErrNotEnoughRuns
	}

	// Load all runs
	entries, err := hm.LoadHistory()
	if err != nil {
		return nil, fmt.Errorf("failed to load history: %w", err)
	}

	// Filter to requested runs
	runMap := make(map[string]RunHistoryEntry)
	for _, entry := range entries {
		runMap[entry.RunID] = entry
	}

	var selectedRuns []RunHistoryEntry
	for _, runID := range runIDs {
		if entry, ok := runMap[runID]; ok {
			selectedRuns = append(selectedRuns, entry)
		}
	}

	if len(selectedRuns) < 2 {
		return nil, ErrNoValidRuns
	}

	// Build comparison
	comparison := &HistoryComparison{
		RunIDs:     make([]string, len(selectedRuns)),
		RunLabels:  make([]string, len(selectedRuns)),
		Metrics:    make(map[string]MetricComparison),
		BestValues: make(map[string]string),
		Timestamp:  time.Now(),
	}

	for i, run := range selectedRuns {
		comparison.RunIDs[i] = run.RunID
		comparison.RunLabels[i] = formatRunLabel(run)
	}

	// Compare metrics (simplified: compare average prefill and decode speeds)
	prefillValues := make([]float64, len(selectedRuns))
	decodeValues := make([]float64, len(selectedRuns))

	for i := range selectedRuns {
		// Calculate average metrics for this run
		// TODO: Implement actual metric calculation
		prefillValues[i] = 100.0 + float64(i)*10 // Placeholder
		decodeValues[i] = 50.0 + float64(i)*5    // Placeholder
	}

	// Find best values
	bestPrefillIdx := findMaxIndex(prefillValues)
	bestDecodeIdx := findMaxIndex(decodeValues)

	comparison.Metrics["prefill_avg"] = MetricComparison{
		Values:    prefillValues,
		RunIDs:    comparison.RunIDs,
		BestIndex: bestPrefillIdx,
	}

	comparison.Metrics["decode_avg"] = MetricComparison{
		Values:    decodeValues,
		RunIDs:    comparison.RunIDs,
		BestIndex: bestDecodeIdx,
	}

	comparison.BestValues["prefill_avg"] = comparison.RunIDs[bestPrefillIdx]
	comparison.BestValues["decode_avg"] = comparison.RunIDs[bestDecodeIdx]

	return comparison, nil
}

// ExportReport exports a comparison report in various formats
func (hm *HistoryManager) ExportReport(comparison *HistoryComparison, format string, outputPath string) error {
	switch format {
	case "json":
		return hm.exportJSON(comparison, outputPath)
	case "csv":
		return hm.exportCSV(comparison, outputPath)
	case "png":
		return hm.exportPNG(comparison, outputPath)
	default:
		return fmt.Errorf("%w: %s", ErrUnsupportedFormat, format)
	}
}

// formatRunLabel creates a human-readable label for a run
func formatRunLabel(entry RunHistoryEntry) string {
	timestamp := entry.Timestamp.Format("2006-01-02 15:04")

	// Use first 8 chars of run_id, or the whole run_id if it's shorter
	prefix := entry.RunID
	if len(prefix) > 8 {
		prefix = prefix[:8]
	}

	return fmt.Sprintf("%s (%s)", prefix, timestamp)
}

// findMaxIndex returns the index of the maximum value in a slice
func findMaxIndex(values []float64) int {
	if len(values) == 0 {
		return -1
	}

	maxIdx := 0
	maxVal := values[0]

	for i, v := range values {
		if v > maxVal {
			maxVal = v
			maxIdx = i
		}
	}

	return maxIdx
}

// getString safely extracts a string from a map
func getString(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

// getInt safely extracts an int from a map
func getInt(m map[string]any, key string) int {
	if v, ok := m[key].(float64); ok {
		return int(v)
	}
	return 0
}

// GetRunDetails loads detailed information for a specific run
func (hm *HistoryManager) GetRunDetails(runID string) (*RunHistoryEntry, error) {
	resultsPath := filepath.Join(hm.resultsDir, runID+".json")

	data, err := os.ReadFile(resultsPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read run file: %w", err)
	}

	var runData map[string]any
	if err := json.Unmarshal(data, &runData); err != nil {
		return nil, fmt.Errorf("failed to parse run data: %w", err)
	}

	// Parse the run data into a RunHistoryEntry
	entry := RunHistoryEntry{
		RunID:       runID,
		Timestamp:   time.Now(), // TODO: Extract actual timestamp
		ResultsPath: resultsPath,
	}

	// Extract summary
	if summary, ok := runData["summary"].(map[string]any); ok {
		entry.Summary = models.RunSummary{
			RunID:      runID,
			StartedAt:  float64(time.Now().Unix()),
			FinishedAt: float64(time.Now().Unix()),
			Model:      "", // TODO: Extract actual model
			Scenario:   "", // TODO: Extract actual scenario
			Points:     0,
			AllOK:      false,
			AvgDecode:  0.0,
			AvgPrefill: 0.0,
		}

		// Count points from results if available
		if points, ok := summary["results"].([]any); ok {
			entry.Summary.Points = len(points)
		}
	}

	return &entry, nil
}

// CleanupOldRuns removes old runs to maintain the max history limit
func (hm *HistoryManager) CleanupOldRuns() error {
	entries, err := hm.LoadHistory()
	if err != nil {
		return fmt.Errorf("failed to load history: %w", err)
	}

	if len(entries) <= hm.maxHistory {
		return nil // No cleanup needed
	}

	// Remove oldest runs
	toRemove := entries[hm.maxHistory:]
	for _, entry := range toRemove {
		if err := os.Remove(entry.ResultsPath); err != nil {
			// Log error but continue
			fmt.Printf("Warning: failed to remove old run %s: %v\n", entry.RunID, err)
		}
	}

	return nil
}

// GetLatestRun returns the most recent run in the history
func (hm *HistoryManager) GetLatestRun() (*RunHistoryEntry, error) {
	entries, err := hm.LoadHistory()
	if err != nil {
		return nil, fmt.Errorf("failed to load history: %w", err)
	}

	if len(entries) == 0 {
		return nil, ErrNoRunsInHistory
	}

	return &entries[0], nil
}

// exportJSON exports the comparison as JSON
func (hm *HistoryManager) exportJSON(comparison *HistoryComparison, outputPath string) error {
	data, err := json.MarshalIndent(comparison, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal comparison: %w", err)
	}

	if err := os.WriteFile(outputPath, data, 0o644); err != nil {
		return fmt.Errorf("failed to write JSON report: %w", err)
	}
	return nil
}

// exportCSV exports the comparison as CSV
func (hm *HistoryManager) exportCSV(comparison *HistoryComparison, outputPath string) error {
	var csv strings.Builder

	// Header
	csv.WriteString("Metric,")
	for _, runID := range comparison.RunIDs {
		csv.WriteString(runID)
		csv.WriteString(",")
	}
	csv.WriteString("\n")

	// Data rows
	for metricName, metric := range comparison.Metrics {
		csv.WriteString(metricName)
		csv.WriteString(",")
		for _, value := range metric.Values {
			csv.WriteString(fmt.Sprintf("%.2f", value))
			csv.WriteString(",")
		}
		csv.WriteString("\n")
	}

	if err := os.WriteFile(outputPath, []byte(csv.String()), 0o644); err != nil {
		return fmt.Errorf("failed to write CSV report: %w", err)
	}
	return nil
}

// exportPNG exports the comparison as PNG (placeholder - would use html2canvas in real implementation)
func (hm *HistoryManager) exportPNG(_ *HistoryComparison, _ string) error {
	// TODO: Implement PNG export using html2canvas or similar
	// For now, just create a placeholder file
	return ErrPNGNotImplemented
}
