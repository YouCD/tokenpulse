package bench

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryManagerCreation(t *testing.T) {
	tempDir := t.TempDir()
	hm := NewHistoryManager(tempDir, 100)

	if hm == nil {
		t.Fatal("NewHistoryManager returned nil")
	}

	if hm.resultsDir != tempDir {
		t.Errorf("Expected resultsDir %s, got %s", tempDir, hm.resultsDir)
	}

	if hm.maxHistory != 100 {
		t.Errorf("Expected maxHistory 100, got %d", hm.maxHistory)
	}
}

func TestLoadHistoryEmpty(t *testing.T) {
	tempDir := t.TempDir()
	hm := NewHistoryManager(tempDir, 100)

	entries, err := hm.LoadHistory()
	if err != nil {
		t.Fatalf("LoadHistory failed: %v", err)
	}

	if len(entries) != 0 {
		t.Errorf("Expected empty history, got %d entries", len(entries))
	}
}

func TestLoadHistoryWithRuns(t *testing.T) {
	tempDir := t.TempDir()

	// Create a mock run file
	runID := "test-run-123"
	runData := map[string]any{
		"run_id": runID,
		"config": map[string]any{
			"base_url": "http://example.com",
		},
		"summary": map[string]any{
			"results": []any{
				map[string]any{
					"model":    "test-model",
					"scenario": "creative",
					"ctx":      1024,
					"conc":     1,
				},
			},
		},
	}

	data, err := json.Marshal(runData)
	if err != nil {
		t.Fatalf("Failed to marshal run data: %v", err)
	}

	resultsPath := filepath.Join(tempDir, runID+".json")
	if err := os.WriteFile(resultsPath, data, 0o644); err != nil {
		t.Fatalf("Failed to write run file: %v", err)
	}

	hm := NewHistoryManager(tempDir, 100)
	entries, err := hm.LoadHistory()
	if err != nil {
		t.Fatalf("LoadHistory failed: %v", err)
	}

	if len(entries) != 1 {
		t.Fatalf("Expected 1 entry, got %d", len(entries))
	}

	entry := entries[0]
	if entry.RunID != runID {
		t.Errorf("Expected RunID %s, got %s", runID, entry.RunID)
	}

	if entry.Summary.Points != 1 {
		t.Errorf("Expected 1 point, got %d", entry.Summary.Points)
	}
}

func TestCompareRuns(t *testing.T) {
	tempDir := t.TempDir()

	// Create two mock run files
	runIDs := []string{"run-1", "run-2"}
	for i, runID := range runIDs {
		runData := map[string]any{
			"run_id": runID,
			"config": map[string]any{
				"base_url": "http://example.com",
			},
			"summary": map[string]any{
				"results": []any{
					map[string]any{
						"model":    "test-model",
						"scenario": "creative",
						"ctx":      1024 * (i + 1),
						"conc":     1,
					},
				},
			},
		}

		data, err := json.Marshal(runData)
		if err != nil {
			t.Fatalf("Failed to marshal run data: %v", err)
		}

		resultsPath := filepath.Join(tempDir, runID+".json")
		if err := os.WriteFile(resultsPath, data, 0o644); err != nil {
			t.Fatalf("Failed to write run file: %v", err)
		}
	}

	hm := NewHistoryManager(tempDir, 100)

	// Compare the two runs
	comparison, err := hm.CompareRuns(runIDs)
	if err != nil {
		t.Fatalf("CompareRuns failed: %v", err)
	}

	if len(comparison.RunIDs) != 2 {
		t.Errorf("Expected 2 run IDs, got %d", len(comparison.RunIDs))
	}

	if len(comparison.RunLabels) != 2 {
		t.Errorf("Expected 2 run labels, got %d", len(comparison.RunLabels))
	}

	if len(comparison.Metrics) == 0 {
		t.Error("Expected metrics in comparison")
	}

	// Check that best values are set
	if len(comparison.BestValues) == 0 {
		t.Error("Expected best values in comparison")
	}
}

func TestCompareRunsInsufficient(t *testing.T) {
	tempDir := t.TempDir()
	hm := NewHistoryManager(tempDir, 100)

	// Try to compare with only 1 run
	_, err := hm.CompareRuns([]string{"run-1"})
	if err == nil {
		t.Error("Expected error when comparing with only 1 run")
	}

	// Try with empty list
	_, err = hm.CompareRuns([]string{})
	if err == nil {
		t.Error("Expected error when comparing with empty list")
	}
}

func TestExportReportJSON(t *testing.T) {
	tempDir := t.TempDir()

	// Create a mock comparison
	comparison := &HistoryComparison{
		RunIDs:    []string{"run-1", "run-2"},
		RunLabels: []string{"Run 1", "Run 2"},
		Metrics: map[string]MetricComparison{
			"prefill_avg": {
				Values:    []float64{100.0, 120.0},
				RunIDs:    []string{"run-1", "run-2"},
				BestIndex: 1,
			},
		},
		BestValues: map[string]string{
			"prefill_avg": "run-2",
		},
		Timestamp: time.Now(),
	}

	hm := NewHistoryManager(tempDir, 100)

	outputPath := filepath.Join(tempDir, "report.json")
	err := hm.ExportReport(comparison, "json", outputPath)
	if err != nil {
		t.Fatalf("ExportReport JSON failed: %v", err)
	}

	// Verify the file was created
	if _, err := os.Stat(outputPath); os.IsNotExist(err) {
		t.Error("JSON report file was not created")
	}

	// Verify the content is valid JSON
	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("Failed to read JSON report: %v", err)
	}

	var parsed HistoryComparison
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("Failed to parse JSON report: %v", err)
	}

	if len(parsed.RunIDs) != 2 {
		t.Errorf("Expected 2 run IDs in JSON, got %d", len(parsed.RunIDs))
	}
}

func TestExportReportCSV(t *testing.T) {
	tempDir := t.TempDir()

	// Create a mock comparison
	comparison := &HistoryComparison{
		RunIDs:    []string{"run-1", "run-2"},
		RunLabels: []string{"Run 1", "Run 2"},
		Metrics: map[string]MetricComparison{
			"prefill_avg": {
				Values:    []float64{100.0, 120.0},
				RunIDs:    []string{"run-1", "run-2"},
				BestIndex: 1,
			},
		},
		BestValues: map[string]string{
			"prefill_avg": "run-2",
		},
		Timestamp: time.Now(),
	}

	hm := NewHistoryManager(tempDir, 100)

	outputPath := filepath.Join(tempDir, "report.csv")
	err := hm.ExportReport(comparison, "csv", outputPath)
	if err != nil {
		t.Fatalf("ExportReport CSV failed: %v", err)
	}

	// Verify the file was created
	if _, err := os.Stat(outputPath); os.IsNotExist(err) {
		t.Error("CSV report file was not created")
	}

	// Verify the content contains expected data
	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("Failed to read CSV report: %v", err)
	}

	csvContent := string(data)
	if !contains(csvContent, "prefill_avg") {
		t.Error("CSV report should contain 'prefill_avg' metric")
	}

	if !contains(csvContent, "100.00") {
		t.Error("CSV report should contain value '100.00'")
	}

	if !contains(csvContent, "120.00") {
		t.Error("CSV report should contain value '120.00'")
	}
}

func TestExportReportUnsupportedFormat(t *testing.T) {
	tempDir := t.TempDir()

	comparison := &HistoryComparison{
		RunIDs:     []string{"run-1", "run-2"},
		RunLabels:  []string{"Run 1", "Run 2"},
		Metrics:    make(map[string]MetricComparison),
		BestValues: make(map[string]string),
		Timestamp:  time.Now(),
	}

	hm := NewHistoryManager(tempDir, 100)

	outputPath := filepath.Join(tempDir, "report.xyz")
	err := hm.ExportReport(comparison, "xyz", outputPath)
	if err == nil {
		t.Error("Expected error for unsupported format")
	}
}

func TestFormatRunLabel(t *testing.T) {
	entry := RunHistoryEntry{
		RunID:     "abc12345-6789-0abc-def0-1234567890ab",
		Timestamp: time.Date(2026, 12, 9, 15, 30, 0, 0, time.UTC),
	}

	label := formatRunLabel(entry)

	// Should contain the first 8 chars of run_id and formatted timestamp
	if !contains(label, "abc12345") {
		t.Error("Label should contain run_id prefix")
	}

	if !contains(label, "2026-12-09 15:30") {
		t.Error("Label should contain formatted timestamp")
	}
}

func TestFindMaxIndex(t *testing.T) {
	tests := []struct {
		name     string
		values   []float64
		expected int
	}{
		{"empty slice", []float64{}, -1},
		{"single value", []float64{100.0}, 0},
		{"max at start", []float64{100.0, 50.0, 75.0}, 0},
		{"max at end", []float64{50.0, 75.0, 100.0}, 2},
		{"max in middle", []float64{50.0, 100.0, 75.0}, 1},
		{"all equal", []float64{100.0, 100.0, 100.0}, 0},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := findMaxIndex(test.values)
			if result != test.expected {
				t.Errorf("Expected %d, got %d", test.expected, result)
			}
		})
	}
}

func TestGetString(t *testing.T) {
	m := map[string]any{
		"string_key": "value",
		"int_key":    42,
		"float_key":  3.14,
	}

	if getString(m, "string_key") != "value" {
		t.Error("getString should return string value")
	}

	if getString(m, "int_key") != "" {
		t.Error("getString should return empty string for non-string value")
	}

	if getString(m, "missing_key") != "" {
		t.Error("getString should return empty string for missing key")
	}
}

func TestGetInt(t *testing.T) {
	m := map[string]any{
		"int_key":    42.0,
		"float_key":  3.14,
		"string_key": "value",
	}

	if getInt(m, "int_key") != 42 {
		t.Error("getInt should return int value")
	}

	if getInt(m, "float_key") != 3 {
		t.Error("getInt should return truncated float value")
	}

	if getInt(m, "string_key") != 0 {
		t.Error("getInt should return 0 for non-numeric value")
	}

	if getInt(m, "missing_key") != 0 {
		t.Error("getInt should return 0 for missing key")
	}
}

func TestCleanupOldRuns(t *testing.T) {
	tempDir := t.TempDir()

	// Create 5 mock run files
	maxHistory := 3
	for i := 1; i <= 5; i++ {
		runID := "run-" + string(rune('0'+i))
		runData := map[string]any{
			"run_id": runID,
			"summary": map[string]any{
				"results": []any{},
			},
		}

		data, err := json.Marshal(runData)
		if err != nil {
			t.Fatalf("Failed to marshal run data: %v", err)
		}

		resultsPath := filepath.Join(tempDir, runID+".json")
		if err := os.WriteFile(resultsPath, data, 0o644); err != nil {
			t.Fatalf("Failed to write run file: %v", err)
		}

		// Add timestamp to ensure proper ordering
		time.Sleep(10 * time.Millisecond)
	}

	hm := NewHistoryManager(tempDir, maxHistory)

	err := hm.CleanupOldRuns()
	if err != nil {
		t.Fatalf("CleanupOldRuns failed: %v", err)
	}

	// Verify that only maxHistory runs remain
	entries, err := hm.LoadHistory()
	if err != nil {
		t.Fatalf("LoadHistory failed: %v", err)
	}

	if len(entries) > maxHistory {
		t.Errorf("Expected at most %d entries after cleanup, got %d", maxHistory, len(entries))
	}
}

func TestGetLatestRun(t *testing.T) {
	tempDir := t.TempDir()

	// Create 3 mock run files with different timestamps
	for i := 1; i <= 3; i++ {
		runID := "run-" + string(rune('0'+i))
		runData := map[string]any{
			"run_id": runID,
			"summary": map[string]any{
				"results": []any{},
			},
		}

		data, err := json.Marshal(runData)
		if err != nil {
			t.Fatalf("Failed to marshal run data: %v", err)
		}

		resultsPath := filepath.Join(tempDir, runID+".json")
		if err := os.WriteFile(resultsPath, data, 0o644); err != nil {
			t.Fatalf("Failed to write run file: %v", err)
		}

		time.Sleep(10 * time.Millisecond)
	}

	hm := NewHistoryManager(tempDir, 100)

	latestRun, err := hm.GetLatestRun()
	if err != nil {
		t.Fatalf("GetLatestRun failed: %v", err)
	}

	if latestRun == nil {
		t.Fatal("GetLatestRun returned nil")
	}

	if latestRun.RunID == "" {
		t.Error("Latest run should have a run ID")
	}
}

func TestGetLatestRunEmpty(t *testing.T) {
	tempDir := t.TempDir()
	hm := NewHistoryManager(tempDir, 100)

	_, err := hm.GetLatestRun()
	if err == nil {
		t.Error("Expected error when getting latest run from empty history")
	}
}

// contains function is already defined in one_test.go
// We'll use it here without redefining
