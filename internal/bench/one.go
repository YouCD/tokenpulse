package bench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"tokenpulse/internal/models"

	"github.com/go-resty/resty/v2"
	"github.com/youcd/toolkit/log"
)

// Sentinel errors for request failures
var (
	ErrUnexpectedHTTPStatus = errors.New("unexpected HTTP status")
	ErrEmptyOutput          = errors.New("empty output")
	// ErrSoftCtxOverflow marks the soft-overflow case: the gateway answered an
	// oversized prompt with HTTP 200 + a tiny "prompt too long" placeholder
	// instead of a 400 (fastllm does this). The reply never ran a real prefill,
	// so recording it as a normal fast response would fabricate a multi-thousand
	// tok/s reading. Detected in One(), failed here so the point tags ctx_overflow.
	ErrSoftCtxOverflow = errors.New("soft context overflow")
)

// softCtxOverflowPlaceholder is the only placeholder text recognized today
// (fastllm). A const so the error message below can be a const too; widen to a
// slice if another gateway's wording needs covering.
const softCtxOverflowPlaceholder = "prompt too long"

// softCtxOverflowMaxChars bounds the reply that can be the placeholder: a real
// generated answer is longer, so gating on a tiny total keeps false positives
// (a model legitimately echoing the phrase inside a longer answer) out. Mirrors
// LLM-SPEED's 32-char head window.
const softCtxOverflowMaxChars = 32

// isSoftCtxOverflow reports whether a completed stream is the gateway's
// oversized-prompt placeholder rather than a real answer. Both the content and
// the reasoning channel are checked (some gateways put the placeholder in
// reasoning_content), each gated on a tiny length so a normal reply never trips
// it. Ported from LLM-SPEED's _is_soft_ctx_overflow.
func isSoftCtxOverflow(st *streamState) bool {
	if st.textLen+st.reasonLen > softCtxOverflowMaxChars {
		return false
	}
	for _, head := range []string{st.previewContent.String(), st.previewReason.String()} {
		h := strings.ToLower(strings.TrimSpace(head))
		if h != "" && strings.Contains(h, softCtxOverflowPlaceholder) {
			return true
		}
	}
	return false
}

// softCtxOverflowErrMsg is the per-request failure text for a soft overflow.
// The "context overflow (soft)" prefix is what point.go keys on to tag the
// point, so it must stay stable.
const softCtxOverflowErrMsg = "context overflow (soft): gateway returned a '" + softCtxOverflowPlaceholder + "' placeholder (HTTP 200) instead of rejecting the oversized prompt — no real prefill ran"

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
	client    *resty.Client
	artifacts *ArtifactStore // nil = forensic artifact persistence disabled
}

// NewBenchmarkClient creates a new benchmark client
func NewBenchmarkClient(baseURL, apiKey string, timeout time.Duration) *BenchmarkClient {
	client := resty.New()
	client.SetBaseURL(baseURL)
	client.SetTimeout(timeout)
	client.SetHeader("Content-Type", "application/json")
	client.SetTransport(benchTransport())

	if apiKey != "" {
		client.SetAuthToken(apiKey)
	}

	return &BenchmarkClient{
		client: client,
	}
}

// benchTransport builds the HTTP transport for benchmark requests. resty's
// default client rides http.DefaultTransport, whose MaxIdleConnsPerHost is 2
// (Go's DefaultMaxIdleConnsPerHost): a point fires conc requests at one
// gateway at once, and when the point ends every connection past the 2-idle
// cap is closed — the next point re-dials them. One() takes its start
// timestamp before the request goes out, so each re-dial's TCP (and TLS)
// round trip lands inside the measured TTFT: on a plain-HTTP remote gateway
// that is one RTT of fabricated latency per excess connection per point.
// Size the idle pool above any realistic concurrency so connections survive
// across points. HTTPS gateways multiplex every request over one HTTP/2
// connection regardless (ForceAttemptHTTP2), so the pool sizing only
// matters for plain-HTTP gateways — the common local case is unaffected
// either way, but the cost of getting it right is zero.
func benchTransport() *http.Transport {
	return &http.Transport{
		Proxy:             http.ProxyFromEnvironment,
		ForceAttemptHTTP2: true,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          256,
		MaxIdleConnsPerHost:   256,
		MaxConnsPerHost:       0, // concurrency is bounded by the matrix, not the pool
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

// SetArtifactStore enables forensic persistence of every request's wire body
// and assembled response under root (the server data dir), tagged with runID.
// Called once per runner; an empty root disables persistence.
func (bc *BenchmarkClient) SetArtifactStore(root, runID string) {
	bc.artifacts = NewArtifactStore(root, runID)
}

// FlushArtifacts drains pending forensic-artifact writes so every blob is on
// disk. Called once at run end (before the run settles and is persisted), so
// the detail view's download links resolve immediately afterwards.
func (bc *BenchmarkClient) FlushArtifacts() {
	if bc.artifacts != nil {
		bc.artifacts.Flush()
	}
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
	//
	// The exact wire body is no longer dumped to the debug log: it persists as
	// a forensic artifact (payload_store.go — content-addressed blob, served
	// by GET /api/runs/:id/request-payload), which supersedes the old dump at
	// lower cost (no pre-send marshal of 128K-token payloads, no ~500KB log
	// lines) and better access (download / replay instead of log spelunking).
	// Marshal the payload once and send the bytes: resty would marshal the
	// map again for the wire, and storeArtifacts used to marshal it a second
	// time for the artifact — two serializations of a 128K-tier payload
	// (~500KB) per request. The same bytes now go on the wire and into the
	// forensic blob, so the artifact is byte-identical to what was sent.
	rawPayload, merr := json.Marshal(buildPayload(params))
	if merr != nil {
		result.Err = fmt.Sprintf("marshal payload: %v", merr)
		return result, fmt.Errorf("marshal payload: %w", merr)
	}

	var resp *resty.Response
	var err error
	for attempt := 0; ; attempt++ {
		resp, err = bc.client.R().
			SetContext(ctx).
			SetBody(rawPayload).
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
		// The request went out (or tried to) but nothing came back: keep the
		// wire body — "what did we send" is exactly the question for a
		// transport failure.
		bc.storeArtifacts(params, rawPayload, nil, 0, nil, result)
		result.Err = fmt.Sprintf("request failed: %v", err)
		return result, fmt.Errorf("request failed: %w", err)
	}

	// With SetDoNotParseResponse(true) resty hands the raw body over and never
	// closes it: every exit path — including the 4xx/5xx branch below, which
	// the circuit breaker and overflow detection hit constantly — must close it
	// or the connection leaks. Registered before any early return.
	defer func() { _ = resp.RawBody().Close() }()

	if resp.StatusCode() != 200 {
		body, _ := io.ReadAll(resp.RawBody())
		bc.storeArtifacts(params, rawPayload, nil, resp.StatusCode(), body, result)
		result.Err = fmt.Sprintf("HTTP %d: %s", resp.StatusCode(), string(body)[:min(len(body), 200)])
		// Record the status so the matrix's fatal-error breaker can tell a
		// deterministic rejection (4xx: bad model id, bad auth) from a
		// transient failure (5xx, timeout) — see matrix.go.
		result.HTTPStatus = resp.StatusCode()
		return result, fmt.Errorf("%w: %d", ErrUnexpectedHTTPStatus, resp.StatusCode())
	}

	// Parse SSE stream and finalize metrics
	st, err := bc.consumeStream(ctx, params, startTime, resp.RawBody())
	if err != nil {
		bc.storeArtifacts(params, rawPayload, nil, 0, nil, result)
		result.Err = "context cancelled"
		return result, err
	}
	finalizeResult(st, startTime, result)

	// Forensic artifacts: the exact wire body + the assembled response. The
	// stream is fully consumed and every metric is final by this point, so the
	// compression/write here sit outside the measurement window (the wire
	// bytes themselves were marshaled once, before the send).
	bc.storeArtifacts(params, rawPayload, st, 0, nil, result)

	// Soft context overflow (LLM-SPEED _is_soft_ctx_overflow): some gateways
	// answer an oversized prompt with HTTP 200 + a tiny "prompt too long"
	// placeholder instead of a 400. Left unchecked, finalizeResult would record
	// the placeholder's instant reply as a real measurement — a fabricated
	// multi-thousand tok/s "prefill" from a request that never ran prefill. Fail
	// it as an overflow so the point is tagged ctx_overflow, not aggregated.
	if isSoftCtxOverflow(st) {
		result.Err = softCtxOverflowErrMsg
		return result, ErrSoftCtxOverflow
	}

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

// storeArtifacts persists one request's forensic artifacts: the
// content-addressed wire-body blob plus the response record. st == nil with
// httpStatus == 0 means nothing was answered (transport failure) — only the
// payload is stored. httpStatus != 0 stores the error-shaped record instead
// of the assembled one. Best-effort by contract: failures are logged inside
// the store and leave the result references empty; this must never affect the
// measurement.
func (bc *BenchmarkClient) storeArtifacts(params RequestParams, rawPayload []byte, st *streamState, httpStatus int, errBody []byte, result *RequestResult) {
	if !bc.artifacts.Enabled() {
		return
	}
	if len(rawPayload) > 0 {
		if sha, ok := bc.artifacts.StorePayload(rawPayload); ok {
			result.PayloadSHA256 = sha
		}
	}
	if st == nil && httpStatus == 0 {
		return
	}
	var rec ResponseRecord
	if httpStatus != 0 {
		rec = ResponseRecord{HTTPStatus: httpStatus, ErrorBody: string(errBody)}
	} else {
		rec = ResponseRecord{
			Content:          st.previewContent.String(),
			ReasoningContent: st.previewReason.String(),
			FinishReason:     st.finishReason,
			Usage:            st.usage,
		}
	}
	name := ResponseName(params.Scenario, params.Ctx, params.Conc, params.Rep, params.ReqI)
	if rel, ok := bc.artifacts.StoreResponse(name, rec); ok {
		result.ResponsePath = rel
	}
	// Debug-level breadcrumb replacing the old wire-body dump: says WHERE the
	// request's forensics landed without marshaling or logging the body.
	if result.PayloadSHA256 != "" || result.ResponsePath != "" {
		log.GetLogger().Debugf("forensic artifacts %s/req%d: payload=sha256:%s response=%s",
			pointLabel(params.Model, params.Scenario, params.Ctx, params.Conc, params.Rep), params.ReqI,
			result.PayloadSHA256, result.ResponsePath)
	}
}
