package bench

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"tokenpulse/internal/models"

	"github.com/go-resty/resty/v2"
)

// maxPreviewBytes caps the generated-output preview sent to the frontend.
// 1600 bytes ≈ 400 runes in the worst case (4 bytes per rune). Truncation
// snaps back to a UTF-8 rune boundary so multi-byte characters stay intact,
// and it is O(1) (at most 3 backsteps) so it is safe to run per token.
const maxPreviewBytes = 1600

// decodeGapCapS is the per-gap cap (seconds) of the net decode caliber: every
// inter-block gap contributes at most this much to the corrected window, so
// transport/scheduling stalls beyond the cap stop inflating it. Ported from
// LLM-SPEED's DECODE_GAP_CAP (ADR-0017 lowered it 3s → 1s: healthy-tail cloud
// scheduling pauses of 1~2s are corrected too).
const decodeGapCapS = 1.0

// stallThresholdS is the diagnostic gate below the correction cap: gaps ≥ this
// are recorded as stalls (annotated, never altering the raw reading) while
// only the part above the cap is deducted from the net caliber. Two gates by
// design — sub-second pauses (e.g. 0.6s inside a 10s decode) should be visible
// without being corrected. Ported from LLM-SPEED's STALL_THRESHOLD_S.
const stallThresholdS = 0.5

// Sentinel errors for request failures
var (
	ErrUnexpectedHTTPStatus = errors.New("unexpected HTTP status")
	ErrEmptyOutput          = errors.New("empty output")
)

// RequestParams holds the parameters for a single benchmark request
type RequestParams struct {
	Model       string
	Messages    []Message
	MaxTokens   int
	Temperature float64
	Scenario    string
	Ctx         int
	Conc        int
	ReqI        int
	Rep         int
	Prime       bool // warmup/probe request
	Quiet       bool // suppress tick events
	// ReplyMode "echo" sends the assistant prefill built by buildMessages plus
	// true-continuation params when the gateway supports them (see
	// buildPayload); ContFlagsLocked omits those params after the 400 probe.
	ReplyMode       string
	ContFlagsLocked bool
	// Thinking: "auto" (default) omits the param and follows the server
	// default; enabled/disabled toggle the reasoning stream. ThinkingLocked
	// omits both after the 400 probe.
	Thinking       string
	ThinkingLocked bool
	OnPreview      func(preview string) // Streaming preview callback (invoked as tokens arrive)
	OnFirstToken   func(ttftMs float64) // Invoked once when the first token (content or reasoning) arrives
}

// Message represents a chat message in the OpenAI format
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// RequestResult is the timing and usage data from a single request.
//
// It is an alias for the wire type rather than a separate struct: the engine,
// the SSE point events, the persistence layer and the frontend all share one
// definition, so matrix.go can hand results straight to models.Point instead
// of copying field by field (a copy is a place to silently drop a field).
type RequestResult = models.RequestResult

// BenchmarkClient wraps the HTTP client for benchmark requests
type BenchmarkClient struct {
	client *resty.Client
}

// NewBenchmarkClient creates a new benchmark client
func NewBenchmarkClient(baseURL, apiKey string, timeout time.Duration) *BenchmarkClient {
	client := resty.New()
	client.SetBaseURL(baseURL)
	client.SetTimeout(timeout)
	client.SetHeader("Content-Type", "application/json")

	if apiKey != "" {
		client.SetAuthToken(apiKey)
	}

	return &BenchmarkClient{
		client: client,
	}
}

// streamState accumulates timing and content data while consuming an SSE stream
type streamState struct {
	firstTime      time.Time
	lastTime       time.Time
	textLen        int
	reasonLen      int
	usage          map[string]any
	finishReason   string
	previewContent strings.Builder
	previewReason  strings.Builder

	// Net-caliber accumulators over the inter-block gap timeline (folded in
	// by noteGap): the corrected window, the longest single gap, and the
	// stall sum/count at the stallThresholdS gate.
	adjTime    float64
	maxGap     float64
	stallS     float64
	stallCount int
}

// noteGap folds one inter-arrival gap (seconds) between content blocks into
// the net-caliber accumulators. Pure so the accounting is unit-testable
// without a live clock:
//   - the corrected window takes min(gap, decodeGapCapS) per gap, so stalls
//     beyond the cap stop dragging it;
//   - gaps ≥ stallThresholdS are counted as stalls at full value (the gate is
//     a detection threshold, not a time discount).
func (st *streamState) noteGap(gap float64) {
	if gap < 0 {
		gap = 0 // coarse clock or extreme burst: same-instant arrivals count as 0
	}
	st.adjTime += math.Min(gap, decodeGapCapS)
	if gap > st.maxGap {
		st.maxGap = gap
	}
	if gap >= stallThresholdS {
		st.stallS += gap
		st.stallCount++
	}
}

// One executes a single benchmark request and returns timing + usage data
// transientRetryMax is the number of extra attempts for transport-level flaps
// (LLM-SPEED TRANSIENT_RETRY_MAX: 2 extra = 3 attempts total, linear backoff).
const transientRetryMax = 2

// isTransientTransportErr classifies transport-level failures worth retrying:
// EOFs, connection resets/refusals, deadlines and net op errors. HTTP-level
// failures never reach here — they surface as responses, not errors.
func isTransientTransportErr(err error) bool {
	if err == nil {
		return false
	}
	var opErr *net.OpError
	return errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.As(err, &opErr)
}

func (bc *BenchmarkClient) One(ctx context.Context, params RequestParams) (*RequestResult, error) {
	result := &RequestResult{
		ReqI: params.ReqI,
	}

	// Start timing
	startTime := time.Now()
	result.StartAbs = float64(startTime.UnixNano()) / 1e9
	// The attempt ends even when it never streams: a rejected (400) or
	// transport-failed request still records its end time, so scenario windows
	// and durations stay honest instead of blank for failure-only tiers.
	defer func() {
		if result.LastAbs == 0 {
			result.LastAbs = result.StartAbs
		}
	}()

	// Make the streaming request, retrying transport-level flaps (LLM-SPEED
	// TRANSIENT_RETRY_MAX=2 / TRANSIENT_RETRY_BASE_S=1.0 linear backoff): a
	// connection reset or EOF must not poison a whole measurement point.
	// A cancelled context is never retried.
	var resp *resty.Response
	var err error
	for attempt := 0; ; attempt++ {
		resp, err = bc.client.R().
			SetContext(ctx).
			SetBody(buildPayload(params)).
			SetDoNotParseResponse(true). // We need raw streaming access
			Post("/chat/completions")
		if err == nil || ctx.Err() != nil || attempt >= transientRetryMax ||
			!isTransientTransportErr(err) {
			break
		}
		select {
		case <-time.After(time.Duration(attempt+1) * time.Second):
		case <-ctx.Done():
		}
	}
	if err != nil {
		result.Err = fmt.Sprintf("request failed: %v", err)
		return result, fmt.Errorf("request failed: %w", err)
	}

	if resp.StatusCode() != 200 {
		body, _ := io.ReadAll(resp.RawBody())
		result.Err = fmt.Sprintf("HTTP %d: %s", resp.StatusCode(), string(body)[:min(len(body), 200)])
		// Record the status so the matrix's fatal-error breaker can tell a
		// deterministic rejection (4xx: bad model id, bad auth) from a
		// transient failure (5xx, timeout) — see matrix.go.
		result.HTTPStatus = resp.StatusCode()
		return result, fmt.Errorf("%w: %d", ErrUnexpectedHTTPStatus, resp.StatusCode())
	}

	defer func() { _ = resp.RawBody().Close() }()

	// Parse SSE stream and finalize metrics
	st, err := bc.consumeStream(ctx, params, startTime, resp.RawBody())
	if err != nil {
		result.Err = "context cancelled"
		return result, err
	}
	finalizeResult(st, startTime, result)

	// Net-caliber decode figures are only produced for single-concurrency
	// points: under a concurrent batch the requests share server resources,
	// so per-request stalls are observation noise, not a reading to correct
	// (LLM-SPEED ADR-0074). Zero them out rather than leaving raw numbers
	// that the frontend would read as net figures.
	if params.Conc > 1 {
		result.DecodeWindowAdj = 0
		result.DecodeSpeedAdj = 0
		result.MaxGapMs = 0
		result.StallMs = 0
		result.StallCount = 0
	}

	// Check for empty output (server failure indicator)
	if st.firstTime.IsZero() {
		result.Err = "empty output (no content or reasoning tokens received)"
		return result, ErrEmptyOutput
	}

	return result, nil
}

// buildPayload constructs the OpenAI chat-completions request payload
func buildPayload(params RequestParams) map[string]any {
	payload := map[string]any{
		"model":    params.Model,
		"messages": params.Messages,
		"stream":   true,
		"stream_options": map[string]any{
			"include_usage": true,
		},
		"max_tokens": params.MaxTokens,
	}

	// Temperature is sent verbatim when >= 0: 0 is a valid explicit value
	// (deterministic sampling); only a negative value omits the field so the
	// gateway default applies.
	if params.Temperature >= 0 {
		payload["temperature"] = params.Temperature
	}

	// True-continuation semantics for echo mode: the chat template must not
	// close the assistant turn, otherwise the model treats the prefill as a
	// finished answer. Gateways without support (Qwen4 native encoding 400s on
	// continue_final_message) are locked off by probeContinuationFlags before
	// the matrix starts, falling back to the closed-turn prefill form.
	if params.ReplyMode == "echo" && !params.ContFlagsLocked {
		payload["add_generation_prompt"] = false
		payload["continue_final_message"] = true
	}

	// Thinking control mirrors LLM-SPEED's vocabulary: "auto" (the default)
	// sends nothing and follows the server default; enabled/disabled ask the
	// chat template to toggle the reasoning stream via vLLM's
	// chat_template_kwargs.enable_thinking. Locked-off gateways skip both.
	if (params.Thinking == "enabled" || params.Thinking == "disabled") && !params.ThinkingLocked {
		payload["chat_template_kwargs"] = map[string]any{"enable_thinking": params.Thinking == "enabled"}
	}

	return payload
}

// applyDelta merges a chunk delta into the stream state and reports whether
// any visible (content or reasoning) text arrived.
func applyDelta(delta map[string]any, st *streamState) bool {
	hasContent := false
	if content, ok := delta["content"].(string); ok && content != "" {
		st.textLen += len(content)
		st.previewContent.WriteString(content)
		hasContent = true
	}
	// Support both "reasoning" and "reasoning_content" fields
	if reasoning, ok := delta["reasoning"].(string); ok && reasoning != "" {
		st.reasonLen += len(reasoning)
		st.previewReason.WriteString(reasoning)
		hasContent = true
	}
	if reasoningContent, ok := delta["reasoning_content"].(string); ok && reasoningContent != "" {
		st.reasonLen += len(reasoningContent)
		st.previewReason.WriteString(reasoningContent)
		hasContent = true
	}
	return hasContent
}

// finalizeResult computes TTFT/decode metrics from the stream state into result
func finalizeResult(st *streamState, startTime time.Time, result *RequestResult) {
	// First-token timing (milliseconds since request start)
	if !st.firstTime.IsZero() {
		result.FirstAbs = float64(st.firstTime.UnixNano()) / 1e9
		result.TTFT = st.firstTime.Sub(startTime).Seconds() * 1000 // milliseconds
	}
	if !st.lastTime.IsZero() {
		result.LastAbs = float64(st.lastTime.UnixNano()) / 1e9
	}
	result.FinishReason = st.finishReason

	// Build the trimmed preview of the generated output (prefer visible content,
	// fall back to reasoning text for reasoning-only models).
	preview := st.previewContent.String()
	if preview == "" {
		preview = st.previewReason.String()
	}
	result.Preview = trimPreview(preview)

	// Calculate decode window and speed
	if !st.firstTime.IsZero() && !st.lastTime.IsZero() {
		result.DecodeWindow = st.lastTime.Sub(st.firstTime).Seconds() * 1000 // milliseconds

		// Net decode caliber: the gap-corrected window and the rate over it.
		// A positive raw window guarantees at least one recorded gap, so the
		// corrected window is positive whenever the raw one is — no guard
		// beyond the raw window's own is needed here.
		if st.adjTime > 0 {
			result.DecodeWindowAdj = st.adjTime * 1000
		}

		outTokens := 0
		// Extract token counts from usage or estimate
		if st.usage != nil {
			if pt, ok := st.usage["prompt_tokens"].(float64); ok {
				result.PromptTokens = int(pt)
				result.UsageReal = true
			}
			if ct, ok := st.usage["completion_tokens"].(float64); ok {
				outTokens = int(ct)
				result.UsageReal = true
			}
			// Cache-hit accounting (LLM-SPEED _cache_hit_from_usage): vLLM's
			// prompt_cache_hit_tokens, the OpenAI/LiteLLM nested
			// prompt_tokens_details.cached_tokens, and Anthropic's
			// cache_read_input_tokens, in that order of preference.
			if ch, ok := st.usage["prompt_cache_hit_tokens"].(float64); ok {
				result.CacheHit = int(ch)
				result.CacheReported = true
			} else if details, ok := st.usage["prompt_tokens_details"].(map[string]any); ok {
				if ch, ok := details["cached_tokens"].(float64); ok {
					result.CacheHit = int(ch)
					result.CacheReported = true
				}
			} else if ch, ok := st.usage["cache_read_input_tokens"].(float64); ok {
				result.CacheHit = int(ch)
				result.CacheReported = true
			}
		}

		// Fallback: estimate based on character count (rough heuristic)
		if !result.UsageReal {
			outTokens = (st.textLen + st.reasonLen) / 4 // ~4 chars per token estimate
		}

		result.OutTokens = outTokens

		if result.DecodeWindow > 0 {
			result.DecodeSpeed = float64(outTokens) / (result.DecodeWindow / 1000)
		}
		if result.DecodeWindowAdj > 0 && outTokens > 0 {
			result.DecodeSpeedAdj = float64(outTokens) / (result.DecodeWindowAdj / 1000)
		}
	}

	// Stall diagnostics ride along even on failed-ish streams: they describe
	// what the transport did, independent of whether tokens arrived.
	result.MaxGapMs = st.maxGap * 1000
	result.StallMs = st.stallS * 1000
	result.StallCount = st.stallCount
}

// trimPreview truncates s to maxPreviewBytes, snapping back to a UTF-8 rune
// boundary so multi-byte characters are never split. It is O(1) (at most 3
// backsteps), making it safe to call on every streamed token.
func trimPreview(s string) string {
	if len(s) <= maxPreviewBytes {
		return s
	}
	cut := maxPreviewBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// MeasureRTT measures the network RTT baseline using GET /models.
//
// The path is relative to the base URL, which by convention already ends in
// /v1 (see the ProviderDialog placeholder and One()'s "/chat/completions").
// Prefixing "/v1" here as well produced /v1/v1/models, which every gateway
// answers with 404 — so the probe silently measured nothing and every run
// reported a failed baseline.
func (bc *BenchmarkClient) MeasureRTT(ctx context.Context, samples int) float64 {
	if samples <= 0 {
		samples = 5
	}

	minRTT := 1e9

	for range samples {
		if ctx.Err() != nil {
			break
		}

		start := time.Now()
		resp, err := bc.client.R().
			SetContext(ctx).
			Get("/models")

		if err != nil || resp.StatusCode() != 200 {
			continue
		}

		rtt := time.Since(start).Seconds()
		if rtt < minRTT {
			minRTT = rtt
		}
	}

	if minRTT == 1e9 {
		return 0 // Measurement failed
	}

	return minRTT
}

// consumeStream reads the SSE stream, filling in streamState. It returns an
// error only when the context is cancelled mid-stream.
func (bc *BenchmarkClient) consumeStream(
	ctx context.Context,
	params RequestParams,
	startTime time.Time,
	body io.Reader,
) (*streamState, error) {
	stream := bufio.NewScanner(body)
	stream.Buffer(make([]byte, 0, 64*1024), 1024*1024) // 1MB max line size

	st := &streamState{}

	for stream.Scan() {
		select {
		case <-ctx.Done():
			return st, fmt.Errorf("stream aborted: %w", ctx.Err())
		default:
		}

		line := stream.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}

		data := strings.TrimPrefix(line, "data: ")
		if data == "[DONE]" {
			break
		}

		var chunk map[string]any
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue // Skip malformed chunks
		}

		now := time.Now()

		// Extract usage (usually in final chunk)
		if u, ok := chunk["usage"].(map[string]any); ok && len(u) > 0 {
			st.usage = u
		}

		// Extract content/reasoning deltas
		choices, ok := chunk["choices"].([]any)
		if !ok || len(choices) == 0 {
			continue
		}

		choice, ok := choices[0].(map[string]any)
		if !ok {
			continue
		}

		delta, ok := choice["delta"].(map[string]any)
		if !ok {
			continue
		}

		hasContent := applyDelta(delta, st)

		if hasContent {
			if st.firstTime.IsZero() {
				st.firstTime = now
				if params.OnFirstToken != nil {
					params.OnFirstToken(now.Sub(startTime).Seconds() * 1000) // milliseconds
				}
			} else {
				// Gap timeline from the second content event on: st.lastTime
				// still holds the previous content event's arrival, so the
				// difference is exactly this block's inter-arrival gap. Every
				// event contributes one gap (same-instant arrivals count as 0),
				// keeping the corrected window's denominator one-to-one with the
				// events — a dropped zero-gap would skew it.
				st.noteGap(now.Sub(st.lastTime).Seconds())
			}
			st.lastTime = now
		}

		// Stream every token to the frontend in real time. The callback ends in a
		// non-blocking channel send (MatrixRunner.emitEvent), so this never blocks
		// the measurement loop; crowded previews are dropped at the channel level
		// instead of result events.
		if params.OnPreview != nil && hasContent {
			pv := st.previewContent.String()
			if pv == "" {
				pv = st.previewReason.String()
			}
			params.OnPreview(trimPreview(pv))
		}

		// Extract finish reason
		if fr, ok := choice["finish_reason"].(string); ok && fr != "" {
			st.finishReason = fr
		}
	}

	return st, nil
}
