package bench

import (
	"errors"
	"fmt"
	"strings"

	"tokenpulse/internal/models"
)

// The anomaly wire types (AnomalyType, AnomalyInfo, AnomalyLabel) live in
// models so models.Point can carry them to the frontend; alias them here so
// the detector, its tests and callers keep using the bench-local names.
type (
	AnomalyType = models.AnomalyType
	AnomalyInfo = models.AnomalyInfo
)

var AnomalyLabel = models.AnomalyLabel

const (
	AnomalyEarlyStop     = models.AnomalyEarlyStop
	AnomalyDegenerate    = models.AnomalyDegenerate
	AnomalySoftOverflow  = models.AnomalySoftOverflow
	AnomalyEmptyReply    = models.AnomalyEmptyReply
	AnomalyTTFTAnomaly   = models.AnomalyTTFTAnomaly
	AnomalyOutputAnomaly = models.AnomalyOutputAnomaly
	AnomalyFlushAnomaly  = models.AnomalyFlushAnomaly
	AnomalyStallAnomaly  = models.AnomalyStallAnomaly
	AnomalyCtxDeviation  = models.AnomalyCtxDeviation
	AnomalyCtxShort      = models.AnomalyCtxShort
	AnomalyCtxRetry      = models.AnomalyCtxRetry
	AnomalyCtxOverflow   = models.AnomalyCtxOverflow
)

// AnomalyDetector performs anomaly detection on benchmark results
type AnomalyDetector struct {
	// Thresholds
	EarlyStopThreshold  float64 // 0.5 = 50% of budget
	EmptyReplyMaxTokens int     // 2 tokens
	TTFTMinRatio        float64 // Minimum TTFT ratio (prompt_tokens / ttft_seconds; TTFT is stored in ms)
	FlushMinInterval    float64 // 0.5 seconds (engine 0.5s gate)
	FlushMaxChunks      int     // 3 chunks per second
	StallThreshold      float64 // 1.0 seconds
	StallMaxCount       int     // 5 stalls allowed

	// Physical limits
	MaxPhysicalTTFTRatio float64 // 1e6 tokens/sec: above any real prefill, trips only on glitched timing
	MinPhysicalTTFTRatio float64 // 10 tokens/sec (physical lower bound)
}

// NewAnomalyDetector creates a new anomaly detector with default thresholds
func NewAnomalyDetector() *AnomalyDetector {
	return &AnomalyDetector{
		EarlyStopThreshold:   0.5,
		EmptyReplyMaxTokens:  2,
		TTFTMinRatio:         10.0,
		FlushMinInterval:     0.5,
		FlushMaxChunks:       3,
		StallThreshold:       1.0,
		StallMaxCount:        5,
		MaxPhysicalTTFTRatio: 1e6,
		MinPhysicalTTFTRatio: 10.0,
	}
}

// CheckResult checks a single request result for anomalies
func (ad *AnomalyDetector) CheckResult(result *RequestResult, maxTokens int) []AnomalyInfo {
	var anomalies []AnomalyInfo

	// Check for empty reply
	if result.OutTokens <= ad.EmptyReplyMaxTokens {
		anomalies = append(anomalies, AnomalyInfo{
			Type:        AnomalyEmptyReply,
			Label:       AnomalyLabel[AnomalyEmptyReply],
			Message:     fmt.Sprintf("输出仅 %d token（正常应 > %d）", result.OutTokens, ad.EmptyReplyMaxTokens),
			Severity:    "error",
			Details:     map[string]any{"out_tokens": result.OutTokens},
			IsRetryable: true,
		})
	}

	// Check for early stop (output < 50% of budget)
	if maxTokens > 0 && result.OutTokens < int(float64(maxTokens)*ad.EarlyStopThreshold) {
		anomalies = append(anomalies, AnomalyInfo{
			Type:  AnomalyEarlyStop,
			Label: AnomalyLabel[AnomalyEarlyStop],
			Message: fmt.Sprintf("输出 %d token，不足预算 %d 的 %.0f%%",
				result.OutTokens, maxTokens, ad.EarlyStopThreshold*100),
			Severity:    "warning",
			Details:     map[string]any{"out_tokens": result.OutTokens, "max_tokens": maxTokens},
			IsRetryable: true,
		})
	}

	// Check for TTFT anomaly.
	// NOTE: result.TTFT is in milliseconds; the ratios are per second.
	//
	// The too-fast side is a broken-timing tripwire, not a hardware verdict:
	// real prefill throughput spans orders of magnitude by model and GPU
	// (hundreds to tens of thousands of tok/s, cache hits higher still), so a
	// fixed "physical upper bound" low enough to mean anything false-positives
	// on ordinary hardware. The ceiling sits above anything real prefill
	// reaches — only a glitched clock (sub-millisecond TTFT on a multi-k-token
	// prompt) trips it. The too-slow side keeps a low bar since it flags
	// measurements worth retrying.
	if result.PromptTokens > 0 && result.TTFT > 0 {
		ttftRatio := float64(result.PromptTokens) / (result.TTFT / 1000)

		// Too fast (clock glitch: no real prefill, cached or not, reaches this)
		if ttftRatio > ad.MaxPhysicalTTFTRatio {
			anomalies = append(anomalies, AnomalyInfo{
				Type:  AnomalyTTFTAnomaly,
				Label: AnomalyLabel[AnomalyTTFTAnomaly],
				Message: fmt.Sprintf("TTFT %.3fs 对应 %.0f tok/s，超出物理上限 %.0f tok/s",
					result.TTFT/1000, ttftRatio, ad.MaxPhysicalTTFTRatio),
				Severity:    "error",
				Details:     map[string]any{"ttft_ms": result.TTFT, "ratio": ttftRatio},
				IsRetryable: false,
			})
		}

		// Too slow (possible issue)
		if ttftRatio < ad.MinPhysicalTTFTRatio {
			anomalies = append(anomalies, AnomalyInfo{
				Type:  AnomalyTTFTAnomaly,
				Label: AnomalyLabel[AnomalyTTFTAnomaly],
				Message: fmt.Sprintf("TTFT %.3fs 对应 %.1f tok/s，低于物理下限 %.0f tok/s",
					result.TTFT/1000, ttftRatio, ad.MinPhysicalTTFTRatio),
				Severity:    "warning",
				Details:     map[string]any{"ttft_ms": result.TTFT, "ratio": ttftRatio},
				IsRetryable: true,
			})
		}
	}

	// Check for decode stalls (long gaps between chunks)
	// This requires access to the stream events, so we'll check in CheckBatch instead
	// For single results, we can check if decode speed is abnormally low
	if result.DecodeWindow > 0 && result.OutTokens > 0 {
		// DecodeWindow is in milliseconds.
		decodeSpeed := float64(result.OutTokens) / (result.DecodeWindow / 1000)

		// If decode speed is very low (< 10 tokens/sec), it might indicate stalls
		if decodeSpeed < 10.0 {
			anomalies = append(anomalies, AnomalyInfo{
				Type:        AnomalyStallAnomaly,
				Label:       AnomalyLabel[AnomalyStallAnomaly],
				Message:     fmt.Sprintf("Decode 速度 %.1f tok/s，可能累积停滞", decodeSpeed),
				Severity:    "warning",
				Details:     map[string]any{"decode_speed": decodeSpeed},
				IsRetryable: true,
			})
		}
	}

	return anomalies
}

// CheckBatch checks a batch of request results for anomalies
func (ad *AnomalyDetector) CheckBatch(results []*RequestResult, maxTokens int) [][]AnomalyInfo {
	batchAnomalies := make([][]AnomalyInfo, len(results))

	for i, result := range results {
		// Check individual result
		anomalies := ad.CheckResult(result, maxTokens)

		// Check for batch-level anomalies (flush detection)
		if len(results) > 1 {
			flushAnomaly := ad.checkFlushAnomaly(results)
			if flushAnomaly != nil {
				anomalies = append(anomalies, *flushAnomaly)
			}
		}

		batchAnomalies[i] = anomalies
	}

	return batchAnomalies
}

// ctxDeviationTolerance is the allowed relative gap between a point's tier
// label and the server-measured prompt_tokens. Inside ±15% the tier label is
// trustworthy; outside it the row's context is not what the label says
// (server-side truncation, or our construction drifting short/long) and the
// row must not be compared against the label or across deployments.
const ctxDeviationTolerance = 0.15

// Short-side gate mirrors LLM-SPEED's _ctx_short (ADR-0136): a point whose
// server-reported prompt_tokens falls short of its tier label by more than
// 5% (and more than 2048 tokens) is not a reading of that tier at all — the
// label lies and the row is incomparable across rounds/deployments. Same-round
// jitter sits inside ±1%, so 5% is noise-free; real historical short points
// were -8.2% and -21.2%, which this gate catches and a symmetric ±15% gate
// would silently miss. Facts only, no cause attribution: the engine cannot
// tell server-side truncation from our own construction drift.
const (
	ctxShortRatio     = 0.05
	ctxShortMinTokens = 2048
	ctxShortMinTier   = 1024
)

// CheckCtxShort implements the short-side gate over a point's successful
// requests. It only judges when every successful request reported a real
// usage.prompt_tokens (UsageReal) — a char-estimate fallback or a self-
// referential construction target would be arguing with itself. Failed
// requests are excluded from the vote, as in LLM-SPEED.
func (ad *AnomalyDetector) CheckCtxShort(ctxTier int, reqs []*RequestResult) *AnomalyInfo {
	if ctxTier < ctxShortMinTier || len(reqs) == 0 {
		return nil
	}
	ok, got := 0, -1
	for _, r := range reqs {
		if r == nil || r.Err != "" {
			continue
		}
		if !r.UsageReal {
			return nil
		}
		ok++
		if got < 0 || r.PromptTokens < got {
			got = r.PromptTokens
		}
	}
	if ok == 0 || got <= 0 {
		return nil
	}
	dropped := ctxTier - got
	if dropped <= max(ctxShortMinTokens, int(ctxShortRatio*float64(ctxTier))) {
		return nil
	}
	return &AnomalyInfo{
		Type:  AnomalyCtxShort,
		Label: AnomalyLabel[AnomalyCtxShort],
		Message: fmt.Sprintf("服务端实测 prompt_tokens 最小 %d 比档位 %d 少 %d（超过 %.0f%% 或 2048 token 下限；档位 <1024 不判，2048 地板为噪声守卫）——本行不是本档读数，跨轮/跨部署不可比；原因不指认（服务端截断或构造偏短皆有可能）",
			got, ctxTier, dropped, ctxShortRatio*100),
		Severity: "warning",
		Details: map[string]any{
			"ctx":      ctxTier,
			"reported": got,
			"dropped":  dropped,
		},
		IsRetryable: false,
	}
}

// CheckCtxDeviation compares a point's measured prompt_tokens against its
// tier label. Point-level rather than request-level: the tier is a property
// of the point, and the measured value is the aggregate over its requests.
// Returns nil when the measurement is missing or inside tolerance.
func (ad *AnomalyDetector) CheckCtxDeviation(ctxTier, promptTokens int) *AnomalyInfo {
	if ctxTier <= 0 || promptTokens <= 0 {
		return nil
	}
	ratio := float64(promptTokens) / float64(ctxTier)
	if ratio >= 1-ctxDeviationTolerance && ratio <= 1+ctxDeviationTolerance {
		return nil
	}
	dir := "偏短"
	if ratio > 1 {
		dir = "偏长"
	}
	return &AnomalyInfo{
		Type:  AnomalyCtxDeviation,
		Label: AnomalyLabel[AnomalyCtxDeviation],
		Message: fmt.Sprintf("实测 prompt_tokens %d 偏离档位 %d tokens（%.0f%%，%s）——服务端截断或构造偏差，本行读数与设定档位、与其他轮次不可比",
			promptTokens, ctxTier, ratio*100, dir),
		Severity: "warning",
		Details: map[string]any{
			"ctx":      ctxTier,
			"reported": promptTokens,
			"ratio":    ratio,
			"delta":    promptTokens - ctxTier,
		},
		IsRetryable: false,
	}
}

// CheckDegenerateOutput checks for repetitive output patterns
func (ad *AnomalyDetector) CheckDegenerateOutput(output string) bool {
	// Need at least 150 characters to check (50 for tail + 100 for search region)
	if len(output) < 150 {
		return false // Too short to check
	}

	// Simple heuristic: check if the last 50 characters are repeated in the preceding 100 characters
	tail := output[len(output)-50:]
	searchRegion := output[len(output)-150 : len(output)-50]

	// If the tail appears multiple times in the search region, it's degenerate
	count := strings.Count(searchRegion, tail)

	return count >= 2
}

// ShouldRetry determines if a result should be retried based on anomalies
func (ad *AnomalyDetector) ShouldRetry(anomalies []AnomalyInfo) bool {
	if len(anomalies) == 0 {
		return false
	}

	// Check if any anomaly is retryable
	for _, anomaly := range anomalies {
		if anomaly.IsRetryable {
			return true
		}
	}

	return false
}

// FormatAnomalies formats a list of anomalies for display
// checkFlushAnomaly checks for burst delivery (buffer flush) across the batch
func (ad *AnomalyDetector) checkFlushAnomaly(results []*RequestResult) *AnomalyInfo {
	if len(results) == 0 {
		return nil
	}

	// Find the request with the highest number of chunks per second
	maxChunksPerSec := 0.0
	var maxResult *RequestResult

	for _, result := range results {
		if result.DecodeWindow > 0 && result.OutTokens > 0 {
			// Estimate chunks per second (simplified: assume ~10 tokens per chunk)
			// DecodeWindow is in milliseconds.
			chunksPerSec := float64(result.OutTokens) / (result.DecodeWindow / 1000) / 10.0

			if chunksPerSec > maxChunksPerSec {
				maxChunksPerSec = chunksPerSec
				maxResult = result
			}
		}
	}

	// If chunks per second is very high, it might be a flush
	if maxChunksPerSec > float64(ad.FlushMaxChunks) && maxResult != nil {
		return &AnomalyInfo{
			Type:        AnomalyFlushAnomaly,
			Label:       AnomalyLabel[AnomalyFlushAnomaly],
			Message:     fmt.Sprintf("突发交付：%.1f chunks/sec，疑似网关缓冲冲刷", maxChunksPerSec),
			Severity:    "warning",
			Details:     map[string]any{"chunks_per_sec": maxChunksPerSec},
			IsRetryable: true,
		}
	}

	return nil
}

func FormatAnomalies(anomalies []AnomalyInfo) string {
	if len(anomalies) == 0 {
		return ""
	}

	var parts []string
	for _, anomaly := range anomalies {
		parts = append(parts, fmt.Sprintf("⚠️ %s: %s", anomaly.Label, anomaly.Message))
	}

	return strings.Join(parts, "\n")
}

// GetAnomalySeverity returns the highest severity among anomalies
func GetAnomalySeverity(anomalies []AnomalyInfo) string {
	maxSeverity := "none"

	for _, anomaly := range anomalies {
		if anomaly.Severity == "error" {
			return "error"
		}
		if anomaly.Severity == "warning" && maxSeverity != "error" {
			maxSeverity = "warning"
		}
	}

	return maxSeverity
}

// IsAnomalous returns true if the result has any anomalies
func IsAnomalous(result *RequestResult, maxTokens int, detector *AnomalyDetector) bool {
	anomalies := detector.CheckResult(result, maxTokens)
	return len(anomalies) > 0
}

// CountAnomalies returns the count of anomalies by type
func CountAnomalies(anomalies []AnomalyInfo) map[AnomalyType]int {
	counts := make(map[AnomalyType]int)

	for _, anomaly := range anomalies {
		counts[anomaly.Type]++
	}

	return counts
}

// SummarizeAnomalies creates a summary of anomalies for a batch
func SummarizeAnomalies(allAnomalies [][]AnomalyInfo) map[AnomalyType]int {
	summary := make(map[AnomalyType]int)

	for _, anomalies := range allAnomalies {
		counts := CountAnomalies(anomalies)
		for anomalyType, count := range counts {
			summary[anomalyType] += count
		}
	}

	return summary
}

// Sentinel errors for anomaly threshold validation
var (
	ErrEarlyStopThreshold  = errors.New("EarlyStopThreshold must be in (0, 1]")
	ErrEmptyReplyMaxTokens = errors.New("EmptyReplyMaxTokens must be > 0")
	ErrTTFTMinRatio        = errors.New("TTFTMinRatio must be > 0")
	ErrPhysicalTTFTRatio   = errors.New("MaxPhysicalTTFTRatio must be > MinPhysicalTTFTRatio")
)

// ValidateAnomalyThresholds validates the anomaly detector thresholds
func ValidateAnomalyThresholds(detector *AnomalyDetector) error {
	if detector.EarlyStopThreshold <= 0 || detector.EarlyStopThreshold > 1 {
		return fmt.Errorf("%w, got %f", ErrEarlyStopThreshold, detector.EarlyStopThreshold)
	}

	if detector.EmptyReplyMaxTokens <= 0 {
		return fmt.Errorf("%w, got %d", ErrEmptyReplyMaxTokens, detector.EmptyReplyMaxTokens)
	}

	if detector.TTFTMinRatio <= 0 {
		return fmt.Errorf("%w, got %f", ErrTTFTMinRatio, detector.TTFTMinRatio)
	}

	if detector.MaxPhysicalTTFTRatio <= detector.MinPhysicalTTFTRatio {
		return ErrPhysicalTTFTRatio
	}

	return nil
}

// Helper functions for anomaly detection
func calculateTTFTRatio(promptTokens int, ttft float64) float64 {
	if ttft <= 0 {
		return 0
	}
	return float64(promptTokens) / ttft
}

func calculateDecodeSpeed(outTokens int, decodeWindow float64) float64 {
	if decodeWindow <= 0 {
		return 0
	}
	return float64(outTokens) / decodeWindow
}

func estimateChunksPerSec(outTokens int, decodeWindow float64) float64 {
	if decodeWindow <= 0 || outTokens <= 0 {
		return 0
	}
	// Simplified: assume ~10 tokens per chunk
	return float64(outTokens) / decodeWindow / 10.0
}
