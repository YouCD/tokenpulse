package bench

import (
	"time"
	"unicode/utf8"
)

// maxPreviewBytes caps the generated-output preview sent to the frontend.
// 1600 bytes ≈ 400 runes in the worst case (4 bytes per rune). Truncation
// snaps back to a UTF-8 rune boundary so multi-byte characters stay intact,
// and it is O(1) (at most 3 backsteps) so it is safe to run per token.
const maxPreviewBytes = 1600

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
