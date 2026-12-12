package models

// Anomaly detection wire types. These live in models (not bench) because
// models.Point carries them to the frontend: bench imports models, so a
// detector-produced type in bench could not be referenced from a Point field
// without an import cycle. bench/anomaly.go aliases these names so its
// detector and tests keep compiling unchanged.

// AnomalyType represents the type of anomaly detected
type AnomalyType string

const (
	AnomalyEarlyStop     AnomalyType = "early_stop"     // Output < 50% of budget
	AnomalyDegenerate    AnomalyType = "degenerate"     // Repetitive output
	AnomalySoftOverflow  AnomalyType = "soft_overflow"  // 200 + "prompt too long"
	AnomalyEmptyReply    AnomalyType = "empty_reply"    // Empty or near-empty output
	AnomalyTTFTAnomaly   AnomalyType = "ttft_anomaly"   // TTFT physically impossible
	AnomalyOutputAnomaly AnomalyType = "output_anomaly" // Output length abnormal
	AnomalyFlushAnomaly  AnomalyType = "flush_anomaly"  // Burst delivery (buffer flush)
	AnomalyStallAnomaly  AnomalyType = "stall_anomaly"  // Long decode stalls
	AnomalyCtxDeviation  AnomalyType = "ctx_deviation"  // Measured prompt off its tier label
	AnomalyCtxShort      AnomalyType = "ctx_short"      // Server-reported prompt falls short of the tier
	AnomalyCtxRetry      AnomalyType = "ctx_retry"      // Historical: auto-corrected re-measurement (no longer emitted)
	AnomalyCtxOverflow   AnomalyType = "ctx_overflow"   // Hard 400 overflow: mark-only; re-measure converges via ledger history
)

// AnomalyLabel provides human-readable labels for anomaly types
var AnomalyLabel = map[AnomalyType]string{
	AnomalyEarlyStop:     "早停（输出不足）",
	AnomalyDegenerate:    "退化重复",
	AnomalySoftOverflow:  "软超限",
	AnomalyEmptyReply:    "空回复",
	AnomalyTTFTAnomaly:   "TTFT 异常",
	AnomalyOutputAnomaly: "输出异常",
	AnomalyFlushAnomaly:  "突发交付",
	AnomalyStallAnomaly:  "停滞累积",
	AnomalyCtxDeviation:  "上下文偏档",
	AnomalyCtxShort:      "上下文偏短",
	AnomalyCtxRetry:      "上下文校正重测",
	AnomalyCtxOverflow:   "上下文溢出",
}

// AnomalyInfo holds details about a detected anomaly
type AnomalyInfo struct {
	Type        AnomalyType    `json:"type"`
	Label       string         `json:"label"`
	Message     string         `json:"message"`
	Severity    string         `json:"severity"` // "warning", "error"
	Details     map[string]any `json:"details,omitempty"`
	IsRetryable bool           `json:"is_retryable"` // Whether the request can be retried
}
