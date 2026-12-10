package bench

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"time"
)

// Sentinel errors for calibration validation
var (
	ErrNoUsageInfo       = errors.New("probe request did not return usage info")
	ErrRetryNoUsageInfo  = errors.New("retry request did not return usage info")
	ErrNilCalibResult    = errors.New("calibration result is nil")
	ErrInvalidDensity    = errors.New("invalid density")
	ErrDensityOutOfRange = errors.New("density out of reasonable range")
	ErrInvalidRealTokens = errors.New("invalid real tokens")
	ErrInvalidOutCPT     = errors.New("invalid out_cpt")
)

// Calibration constants (matching Python's bench.py)
const (
	CALIB_PROBE_TOKENS  = 2048 // Probe request target tokens (2K)
	CALIB_DEV_TOLERANCE = 0.10 // 10% deviation tolerance
	CALIB_MAX_RETRIES   = 1    // Max retries for deviation correction
)

// CalibResult holds the calibration results from a probe request
type CalibResult struct {
	RealTokens   float64      // Actual prompt_tokens from server
	TargetTokens float64      // Target prompt_tokens (CALIB_PROBE_TOKENS)
	Density      float64      // Chars per token (calibrated)
	OutCPT       float64      // Output coefficient (tokens per second estimate)
	IsDeviation  bool         // Whether deviation exceeded tolerance
	Deviation    float64      // Actual deviation percentage
	Retried      bool         // Whether a retry was performed
	RetryResult  *CalibResult // Result of the retry (if any)
}

// generateNonce generates a random nonce string of the specified length
func generateNonce(length int) string {
	b := make([]byte, length)
	if _, err := rand.Read(b); err != nil {
		// Fallback to timestamp-based nonce
		return fmt.Sprintf("%x", time.Now().UnixNano())[:length]
	}
	return hex.EncodeToString(b)[:length]
}

// convertMessages converts map-based messages to Message struct
func convertMessages(messages []map[string]any) []Message {
	result := make([]Message, len(messages))
	for i, msg := range messages {
		role, _ := msg["role"].(string)
		content, _ := msg["content"].(string)
		result[i] = Message{
			Role:    role,
			Content: content,
		}
	}
	return result
}

// Calibrate performs a probe request to calibrate the density and output coefficient
// Returns the calibration result
func Calibrate(
	client *BenchmarkClient,
	model string,
	scenario string,
	maxOutputTokens int,
	corpusStream string,
) (*CalibResult, error) {
	// Build probe request with CALIB_PROBE_TOKENS target
	// Use a small nonce for the probe
	probeNonce := generateNonce(4)

	// Calculate filler chars based on corpus density
	// For probe, we use a rough estimate: 4 chars/token (will be calibrated)
	fillerChars := int(CALIB_PROBE_TOKENS * 4.0)

	// Build the probe request
	messages := buildProbeMessages(scenario, corpusStream, fillerChars, probeNonce)

	// Send probe request using BenchmarkClient.One method
	params := RequestParams{
		Model:     model,
		Messages:  convertMessages(messages),
		MaxTokens: maxOutputTokens,
		Scenario:  scenario,
		Prime:     true, // Mark as probe request
		Quiet:     true, // Suppress tick events
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	result, err := client.One(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("probe request failed: %w", err)
	}

	// Check if we got usage info (RequestResult has PromptTokens and OutTokens directly)
	if result.PromptTokens == 0 {
		return nil, ErrNoUsageInfo
	}

	// Extract real tokens
	realTokens := float64(result.PromptTokens)
	targetTokens := float64(CALIB_PROBE_TOKENS)

	// Calculate density: chars per token
	// We need to know the actual filler chars used
	// For simplicity, assume we used the calculated fillerChars
	density := float64(fillerChars) / realTokens

	// Check for deviation
	deviation := math.Abs(realTokens-targetTokens) / targetTokens
	isDeviation := deviation > CALIB_DEV_TOLERANCE

	calibResult := &CalibResult{
		RealTokens:   realTokens,
		TargetTokens: targetTokens,
		Density:      density,
		OutCPT:       estimateOutCPT(result),
		IsDeviation:  isDeviation,
		Deviation:    deviation,
		Retried:      false,
	}

	// If deviation exceeded tolerance, perform correction retry
	if isDeviation {
		retryResult, err := calibrateRetry(
			client, model, scenario,
			maxOutputTokens, corpusStream, fillerChars, realTokens, density,
		)
		if err != nil {
			// Retry failed, use original result
			return calibResult, nil
		}

		calibResult.Retried = true
		calibResult.RetryResult = retryResult

		// Use the retry result if it's better (closer to target)
		retryDeviation := math.Abs(retryResult.RealTokens-targetTokens) / targetTokens
		if retryDeviation < deviation {
			// Retry is better, use it
			calibResult.RealTokens = retryResult.RealTokens
			calibResult.Density = retryResult.Density
			calibResult.OutCPT = retryResult.OutCPT
			calibResult.IsDeviation = retryResult.IsDeviation
			calibResult.Deviation = retryDeviation
		}
	}

	return calibResult, nil
}

// calibrateRetry performs a retry with corrected filler chars based on observed density
func calibrateRetry(
	client *BenchmarkClient,
	model string,
	scenario string,
	maxOutputTokens int,
	corpusStream string,
	originalFillerChars int,
	realTokens float64,
	observedDensity float64,
) (*CalibResult, error) {
	// Corrected filler chars: f_new = filler_n + (ctx − real_mean) × d
	// where d is the observed density (chars/token)
	correctedFillerChars := originalFillerChars + int((CALIB_PROBE_TOKENS-realTokens)*observedDensity)

	// Generate new nonce (important: different from original)
	retryNonce := generateNonce(4)

	// Build retry request with corrected filler
	messages := buildProbeMessages(scenario, corpusStream, correctedFillerChars, retryNonce)

	// Send retry request using BenchmarkClient.One method
	params := RequestParams{
		Model:     model,
		Messages:  convertMessages(messages),
		MaxTokens: maxOutputTokens,
		Scenario:  scenario,
		Prime:     true, // Mark as probe request
		Quiet:     true, // Suppress tick events
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	result, err := client.One(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("retry request failed: %w", err)
	}

	// Check if we got usage info
	if result.PromptTokens == 0 {
		return nil, ErrRetryNoUsageInfo
	}

	// Extract real tokens
	realTokens = float64(result.PromptTokens)
	targetTokens := float64(CALIB_PROBE_TOKENS)

	// Calculate density
	density := float64(correctedFillerChars) / realTokens

	// Check for deviation
	deviation := math.Abs(realTokens-targetTokens) / targetTokens
	isDeviation := deviation > CALIB_DEV_TOLERANCE

	return &CalibResult{
		RealTokens:   realTokens,
		TargetTokens: targetTokens,
		Density:      density,
		OutCPT:       estimateOutCPT(result),
		IsDeviation:  isDeviation,
		Deviation:    deviation,
		Retried:      true,
	}, nil
}

// buildProbeMessages builds the probe request messages
// This is similar to buildMessages but for probe calibration
func buildProbeMessages(scenario string, corpusStream string, fillerChars int, nonce string) []map[string]any {
	// Get scenario template
	template := getScenarioTemplate(scenario)
	if template == "" {
		// Fallback to creative scenario
		template = "Write a detailed story about {topic}. Include vivid descriptions, character development, and emotional depth."
	}

	// Build the prompt with filler
	filler := buildFiller(corpusStream, fillerChars)

	// Combine template + filler + nonce
	prompt := fmt.Sprintf("%s\n\n%s\n\nNonce: %s", template, filler, nonce)

	return []map[string]any{
		{
			"role":    "user",
			"content": prompt,
		},
	}
}

// getScenarioTemplate returns the template for a given scenario
func getScenarioTemplate(scenario string) string {
	switch scenario {
	case "creative":
		return "Write a detailed story about {topic}. Include vivid descriptions, character development, and emotional depth."
	case "code":
		return "Implement a function that solves the following problem: {problem}. Include comments explaining your approach."
	case "translate":
		return "Translate the following Chinese text to English: {text}"
	case "agent":
		return "You are an AI assistant. Given the context and instruction, provide a helpful response."
	default:
		return "Respond to the following: {prompt}"
	}
}

// buildFiller builds filler text from the corpus stream
// The stream is cyclically consumed to reach the desired length
func buildFiller(corpusStream string, targetChars int) string {
	if corpusStream == "" {
		// Fallback to empty string
		return ""
	}

	if targetChars <= 0 {
		return ""
	}

	// Cyclically consume the stream
	streamRunes := []rune(corpusStream)
	streamLen := len(streamRunes)
	if streamLen == 0 {
		return ""
	}

	var result []rune
	for len(result) < targetChars {
		result = append(result, streamRunes...)
	}

	// Truncate to exact target length
	if len(result) > targetChars {
		result = result[:targetChars]
	}

	return string(result)
}

// estimateOutCPT estimates the output coefficient (tokens per second) from a probe result
// This is a rough estimate based on the decode window
func estimateOutCPT(result *RequestResult) float64 {
	if result.OutTokens == 0 {
		return 0
	}

	if result.DecodeWindow <= 0 {
		return 0
	}

	// Simple estimate: completion_tokens / decode_window_seconds
	// (DecodeWindow is stored in milliseconds, hence the /1000.)
	return float64(result.OutTokens) / (result.DecodeWindow / 1000)
}

// ApplyCalibration applies the calibration result to a set of messages
// This adjusts the filler chars based on the calibrated density
func ApplyCalibration(
	messages []map[string]any,
	calibResult *CalibResult,
	targetTokens int,
) ([]map[string]any, error) {
	if calibResult == nil || calibResult.Density <= 0 {
		return messages, nil
	}

	// Calculate required filler chars for target tokens
	_ = int(float64(targetTokens) * calibResult.Density)

	// Update the messages with the corrected filler
	// This is a simplified version - in the full implementation, we would need to
	// identify which part of the prompt is the filler and replace it
	// For now, we'll just return the messages as-is
	// TODO: Implement proper filler replacement

	return messages, nil
}

// LedgerCalibrate integrates calibration with the ledger
// It loads the ledger, performs calibration, and updates the ledger with the results
func LedgerCalibrate(
	resultsDir string,
	client *BenchmarkClient,
	model string,
	scenario string,
	maxOutputTokens int,
	corpusStream string,
	fingerprint string,
) (*CalibResult, error) {
	// Load ledger
	ledgerPath := GetLedgerPath(resultsDir)
	ledger, err := LoadLedger(ledgerPath)
	if err != nil {
		// If loading fails, use empty ledger
		ledger = NewLedger()
	}

	// Generate ledger key
	key := LedgerKey(model, scenario, fingerprint)

	// Perform calibration
	calibResult, err := Calibrate(client, model, scenario, maxOutputTokens, corpusStream)
	if err != nil {
		return nil, err
	}

	// Update ledger with calibration result
	// The probe itself is an observation: (fillerChars, realTokens)
	// We don't know the exact fillerChars used, but we can estimate it
	estimatedFillerChars := int(CALIB_PROBE_TOKENS * calibResult.Density)

	if _, _, isNewSub := ledger.LedgerNote(key, float64(estimatedFillerChars), calibResult.RealTokens, calibResult.Density, map[string]any{
		"calibration": true,
		"probe":       true,
	}); isNewSub {
		fmt.Printf("Info: recorded new density subtable for %s\n", key)
	}

	// Save ledger
	if err := ledger.SaveLedger(ledgerPath); err != nil {
		// Log warning but don't fail
		fmt.Printf("Warning: failed to save ledger: %v\n", err)
	}

	return calibResult, nil
}

// CorrectBuildDeviation corrects the build deviation for a set of messages
// This is used when the actual prompt_tokens deviates from the target by more than 10%
func CorrectBuildDeviation(
	messages []map[string]any,
	realTokens int,
	targetTokens int,
	density float64,
) ([]map[string]any, bool) {
	if density <= 0 {
		return messages, false
	}

	// Check if deviation exceeds tolerance
	deviation := math.Abs(float64(realTokens-targetTokens)) / float64(targetTokens)
	if deviation <= CALIB_DEV_TOLERANCE {
		return messages, false
	}

	// Corrected filler chars: f_new = filler_n + (ctx − real_mean) × d
	// We need to estimate the original filler chars
	// For simplicity, assume original filler was targetTokens * density
	estimatedOriginalFiller := int(float64(targetTokens) * density)
	_ = estimatedOriginalFiller + int((float64(targetTokens)-float64(realTokens))*density)

	// Update messages with corrected filler
	// This is a simplified version - in the full implementation, we would need to
	// identify and replace the filler portion
	// TODO: Implement proper filler replacement

	return messages, true
}

// GenerateProbeNonce generates a nonce for probe requests
// This is different from regular nonce generation to avoid confusion
func GenerateProbeNonce() string {
	return generateNonce(4)
}

// CalibrateBatch calibrates a batch of requests
// This is used when running a full matrix of tests
// It performs calibration once and applies the results to all requests
func CalibrateBatch(
	client *BenchmarkClient,
	model string,
	scenario string,
	maxOutputTokens int,
	corpusStream string,
	fingerprint string,
	resultsDir string,
) (*CalibResult, error) {
	// Perform calibration using ledger
	return LedgerCalibrate(
		resultsDir,
		client,
		model,
		scenario,
		maxOutputTokens,
		corpusStream,
		fingerprint,
	)
}

// ValidateCalibration validates a calibration result
// Checks for common issues like negative density, unrealistic values, etc.
func ValidateCalibration(calibResult *CalibResult) error {
	if calibResult == nil {
		return ErrNilCalibResult
	}

	if calibResult.Density <= 0 {
		return fmt.Errorf("%w: %f (must be > 0)", ErrInvalidDensity, calibResult.Density)
	}

	if calibResult.Density < 0.3 || calibResult.Density > 20.0 {
		return fmt.Errorf("%w: %f (expected 0.3-20.0)", ErrDensityOutOfRange, calibResult.Density)
	}

	if calibResult.RealTokens <= 0 {
		return fmt.Errorf("%w: %f (must be > 0)", ErrInvalidRealTokens, calibResult.RealTokens)
	}

	if calibResult.OutCPT < 0 {
		return fmt.Errorf("%w: %f (must be >= 0)", ErrInvalidOutCPT, calibResult.OutCPT)
	}

	return nil
}
