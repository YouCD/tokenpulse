package bench

import (
	"testing"
)

func TestFormatAnomalies(t *testing.T) {
	anomalies := []AnomalyInfo{
		{Label: "早停", Message: "输出不足"},
		{Label: "空回复", Message: "输出为 0 token"},
	}

	formatted := FormatAnomalies(anomalies)

	if formatted == "" {
		t.Error("FormatAnomalies should return non-empty string")
	}

	// Check that both anomalies are mentioned
	if !contains(formatted, "早停") {
		t.Error("Formatted output should contain '早停'")
	}
	if !contains(formatted, "空回复") {
		t.Error("Formatted output should contain '空回复'")
	}

	// Test with empty anomalies
	formatted = FormatAnomalies([]AnomalyInfo{})
	if formatted != "" {
		t.Error("FormatAnomalies with empty anomalies should return empty string")
	}
}

func TestGetAnomalySeverity(t *testing.T) {
	// Test with no anomalies
	anomalies := []AnomalyInfo{}
	if GetAnomalySeverity(anomalies) != "none" {
		t.Error("GetAnomalySeverity with no anomalies should return 'none'")
	}

	// Test with warning only
	anomalies = []AnomalyInfo{
		{Severity: "warning"},
		{Severity: "warning"},
	}
	if GetAnomalySeverity(anomalies) != "warning" {
		t.Error("GetAnomalySeverity with only warnings should return 'warning'")
	}

	// Test with error
	anomalies = []AnomalyInfo{
		{Severity: "warning"},
		{Severity: "error"},
		{Severity: "warning"},
	}
	if GetAnomalySeverity(anomalies) != "error" {
		t.Error("GetAnomalySeverity with any error should return 'error'")
	}
}

func TestIsAnomalous(t *testing.T) {
	detector := NewAnomalyDetector()

	// Test with anomalous result
	result := &RequestResult{
		OutTokens:    0, // Empty reply
		TTFT:         1000.0,
		PromptTokens: 1000,
		DecodeWindow: 2000.0,
	}

	if !IsAnomalous(result, 1024, detector) {
		t.Error("Result with empty reply should be anomalous")
	}

	// Test with glitched timing (no real prefill reaches the tripwire)
	result.OutTokens = 600 // > 50% of 1024, so no early stop
	result.TTFT = 0.5      // 1000 tokens / 0.5ms = 2e6 tok/s, above the 1e6 tripwire
	result.PromptTokens = 1000
	result.DecodeWindow = 2000.0 // 600 tokens / 2s = 300 tok/s, which is > 10, so no stall

	// This result IS anomalous: TTFT too fast to be a real prefill
	if !IsAnomalous(result, 1024, detector) {
		t.Error("Result with glitched TTFT should be anomalous")
	}

	// Test with truly normal result
	result.TTFT = 1000.0 // 1000 tokens / 1.0s = 1000 tok/s, ordinary hardware speed

	if IsAnomalous(result, 1024, detector) {
		t.Error("Truly normal result should not be anomalous")
	}
}

func TestCountAnomalies(t *testing.T) {
	anomalies := []AnomalyInfo{
		{Type: AnomalyEmptyReply},
		{Type: AnomalyEarlyStop},
		{Type: AnomalyEmptyReply},
		{Type: AnomalyTTFTAnomaly},
	}

	counts := CountAnomalies(anomalies)

	if counts[AnomalyEmptyReply] != 2 {
		t.Errorf("Expected 2 empty reply anomalies, got %d", counts[AnomalyEmptyReply])
	}
	if counts[AnomalyEarlyStop] != 1 {
		t.Errorf("Expected 1 early stop anomaly, got %d", counts[AnomalyEarlyStop])
	}
	if counts[AnomalyTTFTAnomaly] != 1 {
		t.Errorf("Expected 1 TTFT anomaly, got %d", counts[AnomalyTTFTAnomaly])
	}
	if counts[AnomalySoftOverflow] != 0 {
		t.Errorf("Expected 0 soft overflow anomalies, got %d", counts[AnomalySoftOverflow])
	}
}

func TestSummarizeAnomalies(t *testing.T) {
	allAnomalies := [][]AnomalyInfo{
		{
			{Type: AnomalyEmptyReply},
			{Type: AnomalyEarlyStop},
		},
		{
			{Type: AnomalyEmptyReply},
		},
		{
			{Type: AnomalyTTFTAnomaly},
			{Type: AnomalyEarlyStop},
		},
	}

	summary := SummarizeAnomalies(allAnomalies)

	if summary[AnomalyEmptyReply] != 2 {
		t.Errorf("Expected 2 empty reply anomalies in summary, got %d", summary[AnomalyEmptyReply])
	}
	if summary[AnomalyEarlyStop] != 2 {
		t.Errorf("Expected 2 early stop anomalies in summary, got %d", summary[AnomalyEarlyStop])
	}
	if summary[AnomalyTTFTAnomaly] != 1 {
		t.Errorf("Expected 1 TTFT anomaly in summary, got %d", summary[AnomalyTTFTAnomaly])
	}
}

func TestValidateAnomalyThresholds(t *testing.T) {
	// Test with valid thresholds
	detector := NewAnomalyDetector()
	if err := ValidateAnomalyThresholds(detector); err != nil {
		t.Errorf("Valid thresholds should not fail validation: %v", err)
	}

	// Test with invalid EarlyStopThreshold
	detector.EarlyStopThreshold = 1.5
	if err := ValidateAnomalyThresholds(detector); err == nil {
		t.Error("EarlyStopThreshold > 1 should fail validation")
	}

	// Test with invalid EmptyReplyMaxTokens
	detector = NewAnomalyDetector()
	detector.EmptyReplyMaxTokens = 0
	if err := ValidateAnomalyThresholds(detector); err == nil {
		t.Error("EmptyReplyMaxTokens <= 0 should fail validation")
	}

	// Test with invalid TTFT ratios
	detector = NewAnomalyDetector()
	detector.MaxPhysicalTTFTRatio = 10.0
	detector.MinPhysicalTTFTRatio = 20.0
	if err := ValidateAnomalyThresholds(detector); err == nil {
		t.Error("MaxPhysicalTTFTRatio <= MinPhysicalTTFTRatio should fail validation")
	}
}

func TestHelperFunctions(t *testing.T) {
	// Test calculateTTFTRatio
	ratio := calculateTTFTRatio(1000, 2.0)
	if ratio != 500.0 {
		t.Errorf("Expected TTFT ratio 500.0, got %f", ratio)
	}

	// Test with zero TTFT
	ratio = calculateTTFTRatio(1000, 0)
	if ratio != 0 {
		t.Errorf("Expected 0 for zero TTFT, got %f", ratio)
	}

	// Test calculateDecodeSpeed
	speed := calculateDecodeSpeed(500, 2.0)
	if speed != 250.0 {
		t.Errorf("Expected decode speed 250.0, got %f", speed)
	}

	// Test with zero decode window
	speed = calculateDecodeSpeed(500, 0)
	if speed != 0 {
		t.Errorf("Expected 0 for zero decode window, got %f", speed)
	}

	// Test estimateChunksPerSec
	chunks := estimateChunksPerSec(500, 2.0)
	if chunks != 25.0 { // 500 tokens / 2s / 10 tokens per chunk = 25
		t.Errorf("Expected chunks/sec 25.0, got %f", chunks)
	}

	// Test with zero values
	chunks = estimateChunksPerSec(0, 2.0)
	if chunks != 0 {
		t.Errorf("Expected 0 for zero tokens, got %f", chunks)
	}

	chunks = estimateChunksPerSec(500, 0)
	if chunks != 0 {
		t.Errorf("Expected 0 for zero decode window, got %f", chunks)
	}
}
