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
)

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
	// headContent/headReason mirror the first maxPreviewBytes of the full
	// builders above, capped at the preview limit. The live preview callback
	// reads only these: copying the unbounded full builders on every chunk
	// made each preview emission O(output-so-far) — quadratic over a long
	// stream. The full builders stay for the forensic artifact and
	// finalizeResult, which read them once at stream end.
	headContent strings.Builder
	headReason  strings.Builder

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

// appendPreviewHead appends s to a capped preview-head builder, stopping
// once the builder already holds more than maxPreviewBytes. Appending one
// chunk past the cap (rather than stopping at exactly the cap) keeps
// trimPreview's ellipsis behaviour identical to trimming the full text:
// a head of exactly maxPreviewBytes would trim without the ellipsis the
// full text gets. The overshoot is at most one chunk.
func appendPreviewHead(b *strings.Builder, s string) {
	if b.Len() <= maxPreviewBytes {
		b.WriteString(s)
	}
}

// applyDelta merges a chunk delta into the stream state and reports whether
// any visible (content or reasoning) text arrived.
func applyDelta(delta map[string]any, st *streamState) bool {
	hasContent := false
	if content, ok := delta["content"].(string); ok && content != "" {
		st.textLen += len(content)
		st.previewContent.WriteString(content)
		appendPreviewHead(&st.headContent, content)
		hasContent = true
	}
	// Support both "reasoning" and "reasoning_content" fields
	if reasoning, ok := delta["reasoning"].(string); ok && reasoning != "" {
		st.reasonLen += len(reasoning)
		st.previewReason.WriteString(reasoning)
		appendPreviewHead(&st.headReason, reasoning)
		hasContent = true
	}
	if reasoningContent, ok := delta["reasoning_content"].(string); ok && reasoningContent != "" {
		st.reasonLen += len(reasoningContent)
		st.previewReason.WriteString(reasoningContent)
		appendPreviewHead(&st.headReason, reasoningContent)
		hasContent = true
	}
	return hasContent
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
		// instead of result events. Reads the capped head builders only, so the
		// per-chunk cost stays O(maxPreviewBytes) instead of O(output so far).
		if params.OnPreview != nil && hasContent {
			pv := st.headContent.String()
			if pv == "" {
				pv = st.headReason.String()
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
