package bench

import (
	"testing"
)

func TestBuildProbeMessages(t *testing.T) {
	// Test with creative scenario
	messages := buildProbeMessages("creative", "test corpus stream", 100, "abcd")
	if len(messages) != 1 {
		t.Fatalf("Expected 1 message, got %d", len(messages))
	}

	msg := messages[0]
	if msg["role"] != "user" {
		t.Errorf("Expected role 'user', got %v", msg["role"])
	}

	content, ok := msg["content"].(string)
	if !ok {
		t.Fatalf("Expected content to be string, got %T", msg["content"])
	}

	// Check that the content contains the template, filler, and nonce
	if !contains(content, "Write a detailed story") {
		t.Errorf("Content missing creative template")
	}
	if !contains(content, "test corpus stream") {
		t.Errorf("Content missing filler")
	}
	if !contains(content, "abcd") {
		t.Errorf("Content missing nonce")
	}
}

func TestBuildFiller(t *testing.T) {
	corpus := "abc"

	// Test empty target
	result := buildFiller(corpus, 0)
	if result != "" {
		t.Errorf("Expected empty string for target 0, got %q", result)
	}

	// Test exact length
	result = buildFiller(corpus, 3)
	if result != "abc" {
		t.Errorf("Expected 'abc', got %q", result)
	}

	// Test cyclic consumption
	result = buildFiller(corpus, 9)
	if result != "abcabcabc" {
		t.Errorf("Expected 'abcabcabc', got %q", result)
	}

	// Test truncation
	result = buildFiller(corpus, 5)
	if result != "abcab" {
		t.Errorf("Expected 'abcab', got %q", result)
	}

	// Test empty corpus
	result = buildFiller("", 10)
	if result != "" {
		t.Errorf("Expected empty string for empty corpus, got %q", result)
	}
}

func TestEstimateOutCPT(t *testing.T) {
	// Test with valid result
	result := &RequestResult{
		OutTokens:    100,
		DecodeWindow: 2000.0, // 2 seconds
	}

	outCPT := estimateOutCPT(result)
	if outCPT != 50.0 {
		t.Errorf("Expected 50.0 tokens/sec, got %f", outCPT)
	}

	// Test with zero out tokens
	result.OutTokens = 0
	outCPT = estimateOutCPT(result)
	if outCPT != 0 {
		t.Errorf("Expected 0 for zero out tokens, got %f", outCPT)
	}

	// Test with zero decode window
	result.OutTokens = 100
	result.DecodeWindow = 0
	outCPT = estimateOutCPT(result)
	if outCPT != 0 {
		t.Errorf("Expected 0 for zero decode window, got %f", outCPT)
	}
}

func TestValidateCalibration(t *testing.T) {
	// Valid calibration
	valid := &CalibResult{
		Density:    4.5,
		RealTokens: 2048.0,
		OutCPT:     50.0,
	}
	if err := ValidateCalibration(valid); err != nil {
		t.Errorf("Valid calibration failed validation: %v", err)
	}

	// Nil result
	if err := ValidateCalibration(nil); err == nil {
		t.Errorf("Nil calibration should fail validation")
	}

	// Negative density
	negDensity := &CalibResult{
		Density:    -4.5,
		RealTokens: 2048.0,
		OutCPT:     50.0,
	}
	if err := ValidateCalibration(negDensity); err == nil {
		t.Errorf("Negative density should fail validation")
	}

	// Density out of range (too low)
	lowDensity := &CalibResult{
		Density:    0.1,
		RealTokens: 2048.0,
		OutCPT:     50.0,
	}
	if err := ValidateCalibration(lowDensity); err == nil {
		t.Errorf("Density 0.1 (too low) should fail validation")
	}

	// Density out of range (too high)
	highDensity := &CalibResult{
		Density:    25.0,
		RealTokens: 2048.0,
		OutCPT:     50.0,
	}
	if err := ValidateCalibration(highDensity); err == nil {
		t.Errorf("Density 25.0 (too high) should fail validation")
	}

	// Negative real tokens
	negTokens := &CalibResult{
		Density:    4.5,
		RealTokens: -2048.0,
		OutCPT:     50.0,
	}
	if err := ValidateCalibration(negTokens); err == nil {
		t.Errorf("Negative real tokens should fail validation")
	}

	// Negative out_cpt
	negOutCPT := &CalibResult{
		Density:    4.5,
		RealTokens: 2048.0,
		OutCPT:     -50.0,
	}
	if err := ValidateCalibration(negOutCPT); err == nil {
		t.Errorf("Negative out_cpt should fail validation")
	}
}

func TestCorrectBuildDeviation(t *testing.T) {
	messages := []map[string]any{
		{"role": "user", "content": "test prompt"},
	}

	// No deviation needed (within tolerance)
	corrected, wasCorrected := CorrectBuildDeviation(messages, 2000, 2048, 4.5)
	if wasCorrected {
		t.Errorf("Should not correct when deviation is within tolerance")
	}
	if len(corrected) != len(messages) {
		t.Errorf("Messages should not change when no correction needed")
	}

	// Deviation exceeds tolerance (10%)
	// 2048 - 2000 = 48 tokens, 48/2048 = 2.3% (within tolerance)
	// Let's use a larger deviation: 1800 vs 2048 = 248/2048 = 12.1% (exceeds tolerance)
	_, wasCorrected = CorrectBuildDeviation(messages, 1800, 2048, 4.5)
	if !wasCorrected {
		t.Errorf("Should correct when deviation exceeds 10%%")
	}

	// Edge case: within tolerance (just under 10%)
	// 2048 * 0.9 = 1843.2, so 1844 gives deviation = 204/2048 = 9.96% (within tolerance)
	_, wasCorrected = CorrectBuildDeviation(messages, 1844, 2048, 4.5)
	if wasCorrected {
		t.Errorf("Should not correct when deviation is just under 10%%")
	}

	// Edge case: just over tolerance (10.01%)
	// 2048 * 0.8999 = 1842.9952, so 1842 gives deviation = 206/2048 = 10.06% (exceeds tolerance)
	_, wasCorrected = CorrectBuildDeviation(messages, 1842, 2048, 4.5)
	if !wasCorrected {
		t.Errorf("Should correct when deviation is just over 10%%")
	}

	// Zero density (should not correct)
	_, wasCorrected = CorrectBuildDeviation(messages, 1800, 2048, 0)
	if wasCorrected {
		t.Errorf("Should not correct with zero density")
	}
}

func TestGetScenarioTemplate(t *testing.T) {
	// Test known scenarios
	tests := []struct {
		scenario string
		expected string
	}{
		{"creative", "Write a detailed story"},
		{"code", "Implement a function"},
		{"translate", "Translate the following"},
		{"agent", "You are an AI assistant"},
	}

	for _, test := range tests {
		template := getScenarioTemplate(test.scenario)
		if !contains(template, test.expected) {
			t.Errorf("Scenario %s: expected template containing %q, got %q", test.scenario, test.expected, template)
		}
	}

	// Test unknown scenario (should return fallback)
	template := getScenarioTemplate("unknown")
	if !contains(template, "Respond to the following") {
		t.Errorf("Unknown scenario should return fallback template")
	}
}

// contains function is already defined in one_test.go, so we don't redefine it here
// The tests will use the existing contains function from one_test.go
