package bench

import (
	"strings"
	"testing"
)

func TestAnomalyDetectorCreation(t *testing.T) {
	detector := NewAnomalyDetector()

	if detector == nil {
		t.Fatal("NewAnomalyDetector returned nil")
	}

	if detector.EarlyStopThreshold != 0.5 {
		t.Errorf("Expected EarlyStopThreshold 0.5, got %f", detector.EarlyStopThreshold)
	}

	if detector.EmptyReplyMaxTokens != 2 {
		t.Errorf("Expected EmptyReplyMaxTokens 2, got %d", detector.EmptyReplyMaxTokens)
	}

	if detector.MaxPhysicalTTFTRatio <= detector.MinPhysicalTTFTRatio {
		t.Errorf("MaxPhysicalTTFTRatio must be > MinPhysicalTTFTRatio")
	}
}

func TestCheckEmptyReply(t *testing.T) {
	detector := NewAnomalyDetector()

	// Test with empty output (0 tokens)
	result := &RequestResult{
		OutTokens:    0,
		TTFT:         1000.0,
		PromptTokens: 1000,
		DecodeWindow: 2000.0,
	}

	anomalies := detector.CheckResult(result, 1024)

	found := false
	for _, anomaly := range anomalies {
		if anomaly.Type == AnomalyEmptyReply {
			found = true
			if anomaly.Severity != "error" {
				t.Errorf("Empty reply should have 'error' severity, got %s", anomaly.Severity)
			}
			if !anomaly.IsRetryable {
				t.Errorf("Empty reply should be retryable")
			}
		}
	}

	if !found {
		t.Error("Expected empty reply anomaly, got none")
	}
}

func TestCheckEarlyStop(t *testing.T) {
	detector := NewAnomalyDetector()

	// Test with output below 50% of budget
	result := &RequestResult{
		OutTokens:    100, // 100 < 1024 * 0.5 = 512
		TTFT:         1000.0,
		PromptTokens: 1000,
		DecodeWindow: 2000.0,
	}

	anomalies := detector.CheckResult(result, 1024)

	found := false
	for _, anomaly := range anomalies {
		if anomaly.Type == AnomalyEarlyStop {
			found = true
			if anomaly.Severity != "warning" {
				t.Errorf("Early stop should have 'warning' severity, got %s", anomaly.Severity)
			}
		}
	}

	if !found {
		t.Error("Expected early stop anomaly, got none")
	}

	// Test with output above 50% of budget (should not trigger)
	result.OutTokens = 600 // 600 > 512

	anomalies = detector.CheckResult(result, 1024)

	for _, anomaly := range anomalies {
		if anomaly.Type == AnomalyEarlyStop {
			t.Error("Early stop should not trigger for output > 50% of budget")
		}
	}
}

func TestCheckTTFTAnomaly(t *testing.T) {
	detector := NewAnomalyDetector()

	// Test with glitched timing (too fast to be a real prefill)
	// 10000 tokens / 1ms = 1e7 tok/s, above the 1e6 tripwire
	result := &RequestResult{
		OutTokens:    100,
		TTFT:         1.0, // 1ms for 10000 tokens: no real prefill is this fast
		PromptTokens: 10000,
		DecodeWindow: 2000.0,
	}

	anomalies := detector.CheckResult(result, 1024)

	found := false
	for _, anomaly := range anomalies {
		if anomaly.Type == AnomalyTTFTAnomaly {
			found = true
			if anomaly.Severity != "error" {
				t.Errorf("Physically impossible TTFT should have 'error' severity, got %s", anomaly.Severity)
			}
			if anomaly.IsRetryable {
				t.Errorf("Physically impossible TTFT should not be retryable")
			}
		}
	}

	if !found {
		t.Error("Expected TTFT anomaly for physically impossible ratio, got none")
	}

	// Test with reasonable TTFT (should not trigger): 1000 tok/s is ordinary
	// hardware territory, far below the glitch tripwire
	result.PromptTokens = 1000
	result.TTFT = 1000.0 // 1000 tokens / 1s = 1000 tok/s

	anomalies = detector.CheckResult(result, 1024)

	for _, anomaly := range anomalies {
		if anomaly.Type == AnomalyTTFTAnomaly && anomaly.Severity == "error" {
			t.Error("Reasonable TTFT should not trigger error-level anomaly")
		}
	}
}

func TestCheckDecodeSpeedAnomaly(t *testing.T) {
	detector := NewAnomalyDetector()

	// Test with very low decode speed (< 10 tok/s)
	result := &RequestResult{
		OutTokens:    20,
		TTFT:         1000.0,
		PromptTokens: 1000,
		DecodeWindow: 5000.0, // 20 tokens / 5s = 4 tok/s (very low)
	}

	anomalies := detector.CheckResult(result, 1024)

	found := false
	for _, anomaly := range anomalies {
		if anomaly.Type == AnomalyStallAnomaly {
			found = true
			if anomaly.Severity != "warning" {
				t.Errorf("Low decode speed should have 'warning' severity, got %s", anomaly.Severity)
			}
		}
	}

	if !found {
		t.Error("Expected stall anomaly for low decode speed, got none")
	}

	// Test with normal decode speed (should not trigger)
	result.OutTokens = 500
	result.DecodeWindow = 2000.0 // 500 tokens / 2s = 250 tok/s (normal)

	anomalies = detector.CheckResult(result, 1024)

	for _, anomaly := range anomalies {
		if anomaly.Type == AnomalyStallAnomaly {
			t.Error("Normal decode speed should not trigger stall anomaly")
		}
	}
}

func TestCheckMultipleAnomalies(t *testing.T) {
	detector := NewAnomalyDetector()

	// Test with multiple anomalies (but not empty reply)
	result := &RequestResult{
		OutTokens:    100, // Early stop (< 50% of 1024), but > 2 so not empty
		TTFT:         0.1, // Physically impossible TTFT
		PromptTokens: 10000,
		DecodeWindow: 10000.0, // Low decode speed (10 tok/s)
	}

	anomalies := detector.CheckResult(result, 1024)

	// Should have at least 2 anomalies (early stop + TTFT)
	if len(anomalies) < 2 {
		t.Errorf("Expected at least 2 anomalies, got %d", len(anomalies))
	}

	// Check that we have the expected types
	types := make(map[AnomalyType]bool)
	for _, anomaly := range anomalies {
		types[anomaly.Type] = true
	}

	if !types[AnomalyEarlyStop] {
		t.Error("Expected early stop anomaly")
	}
	if !types[AnomalyTTFTAnomaly] {
		t.Error("Expected TTFT anomaly")
	}
}

func TestShouldRetry(t *testing.T) {
	detector := NewAnomalyDetector()

	// Test with no anomalies
	anomalies := []AnomalyInfo{}
	if detector.ShouldRetry(anomalies) {
		t.Error("Should not retry with no anomalies")
	}

	// Test with retryable anomaly
	anomalies = []AnomalyInfo{
		{Type: AnomalyEmptyReply, IsRetryable: true},
	}
	if !detector.ShouldRetry(anomalies) {
		t.Error("Should retry with retryable anomaly")
	}

	// Test with non-retryable anomaly only
	anomalies = []AnomalyInfo{
		{Type: AnomalyTTFTAnomaly, IsRetryable: false},
	}
	if detector.ShouldRetry(anomalies) {
		t.Error("Should not retry with only non-retryable anomalies")
	}

	// Test with mixed anomalies (one retryable, one not)
	anomalies = []AnomalyInfo{
		{Type: AnomalyTTFTAnomaly, IsRetryable: false},
		{Type: AnomalyEmptyReply, IsRetryable: true},
	}
	if !detector.ShouldRetry(anomalies) {
		t.Error("Should retry if any anomaly is retryable")
	}
}

func TestCheckDegenerateOutput(t *testing.T) {
	detector := NewAnomalyDetector()

	// Test with degenerate output (repeated tail)
	// Create a very repetitive output with a short, obviously repeated tail
	// Use a 10-character base to make the tail calculation easier
	base := "AAAAAAAAAA" // 10 chars
	degenerateOutput := strings.Repeat(base, 20)
	// This is 200 characters long (20 repetitions of 10-char base)
	// tail = last 50 chars = positions 150-200 = 5 repetitions of "AAAAAAAAAA"
	// searchRegion = chars 50-150 = positions 50-150 = 10 repetitions of "AAAAAAAAAA"
	// The tail (5 repetitions) should appear multiple times in the search region (10 repetitions)

	if !detector.CheckDegenerateOutput(degenerateOutput) {
		t.Error("Expected degenerate output to be detected")
	}

	// Test with normal output (no repetition)
	normalOutput := "The quick brown fox jumps over the lazy dog. " +
		"Then it runs towards the river to drink some water. " +
		"Nearby, a deer is grazing peacefully in the field. " +
		"The sun is setting, casting long shadows across the landscape. " +
		"A bird flies overhead, chirping softly in the evening air. " +
		"The forest ahead is dark and mysterious, full of hidden secrets."

	if detector.CheckDegenerateOutput(normalOutput) {
		t.Error("Normal output should not be detected as degenerate")
	}

	// Test with short output (too short to check)
	shortOutput := "Short."
	if detector.CheckDegenerateOutput(shortOutput) {
		t.Error("Short output should not be checked for degeneracy")
	}
}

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

// contains function is already defined in one_test.go
// We'll use it here without redefining

func TestCheckCtxDeviation(t *testing.T) {
	ad := NewAnomalyDetector()

	// Inside ±15% the tier label is trustworthy.
	if a := ad.CheckCtxDeviation(4096, 4096); a != nil {
		t.Errorf("exact match should not flag, got %+v", a)
	}
	if a := ad.CheckCtxDeviation(4096, 4400); a != nil { // +7.4%
		t.Errorf("within tolerance should not flag, got %+v", a)
	}

	// Missing measurement or tier: nothing to compare.
	if a := ad.CheckCtxDeviation(0, 4096); a != nil {
		t.Errorf("zero tier should not flag, got %+v", a)
	}
	if a := ad.CheckCtxDeviation(4096, 0); a != nil {
		t.Errorf("missing measurement should not flag, got %+v", a)
	}

	// Well short of the tier: flagged as 偏短 with the measured numbers.
	a := ad.CheckCtxDeviation(4096, 2800) // 68%
	if a == nil {
		t.Fatalf("short measurement should flag")
	}
	if a.Type != AnomalyCtxDeviation || a.Severity != "warning" {
		t.Errorf("type/severity = %v/%v, want ctx_deviation/warning", a.Type, a.Severity)
	}
	if !strings.Contains(a.Message, "偏短") {
		t.Errorf("message should say 偏短: %q", a.Message)
	}
	if a.Details["reported"] != 2800 || a.Details["ctx"] != 4096 {
		t.Errorf("details = %v", a.Details)
	}

	// Well over the tier: flagged as 偏长.
	a = ad.CheckCtxDeviation(4096, 5400) // +32%
	if a == nil || !strings.Contains(a.Message, "偏长") {
		t.Errorf("over-measurement should flag as 偏长, got %+v", a)
	}
}

func TestCheckCtxShort(t *testing.T) {
	ad := NewAnomalyDetector()
	reqs := func(n int, pt int, real bool) []*RequestResult {
		out := make([]*RequestResult, n)
		for i := range out {
			out[i] = &RequestResult{PromptTokens: pt, UsageReal: real}
		}
		return out
	}

	// The historical incident: 262144 tier reporting 240536 (-8.2%) must flag.
	if a := ad.CheckCtxShort(262144, reqs(2, 240536, true)); a == nil {
		t.Errorf("-8.2%% short should flag, got nil")
	} else if a.Type != AnomalyCtxShort {
		t.Errorf("want ctx_short, got %s", a.Type)
	}

	// Same-round jitter magnitude (-4%) stays quiet.
	if a := ad.CheckCtxShort(262144, reqs(2, 251858, true)); a != nil {
		t.Errorf("-4%% short should not flag, got %+v", a)
	}

	// Small tier: the 2048-token absolute floor protects it (-8% of 2048 = 164).
	if a := ad.CheckCtxShort(2048, reqs(1, 1884, true)); a != nil {
		t.Errorf("tiny absolute drop should not flag, got %+v", a)
	}

	// No real usage reported anywhere: do not judge (self-referential estimate).
	if a := ad.CheckCtxShort(262144, reqs(2, 240536, false)); a != nil {
		t.Errorf("without usage_real should not flag, got %+v", a)
	}
	// One of the successful requests lacking a real usage also blocks the vote.
	mixed := reqs(2, 240536, true)
	mixed[1].UsageReal = false
	if a := ad.CheckCtxShort(262144, mixed); a != nil {
		t.Errorf("partial usage_real should not flag, got %+v", a)
	}

	// Failed requests are excluded from the vote, not counted as short.
	mixedErr := reqs(2, 240536, true)
	mixedErr[1].Err = "boom"
	if a := ad.CheckCtxShort(262144, mixedErr); a == nil {
		t.Errorf("failed request should be excluded, short votes still flag, got nil")
	}

	// Tiers below 1024 are not judged.
	if a := ad.CheckCtxShort(512, reqs(1, 400, true)); a != nil {
		t.Errorf("tiny tier should not flag, got %+v", a)
	}
}
