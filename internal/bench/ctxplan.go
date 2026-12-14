package bench

import (
	"regexp"
	"strconv"
)

// ctxHeadroom mirrors LLM-SPEED CTX_HEADROOM: tokenizer-drift slack kept
// between the prompt and the output budget so a long generation cannot
// overflow the deployment cap.
const ctxHeadroom = 1024

// ctxEdgeTrimRatio mirrors CTX_EDGE_TRIM_RATIO: overflow beyond this fraction
// of the cap is skipped instead of trimmed to the edge.
const ctxEdgeTrimRatio = 0.10

// planCtxEdge decides how a context tier fits the deployment cap:
//   - "ok":   exact fit, measure at the nominal tier;
//   - "edge": overflow within the trim ratio and a positive edge remains —
//     trim to cap − budget − headroom so the output budget and drift slack
//     stay intact;
//   - "skip": overflow beyond the ratio, or the edge is non-positive (not
//     even a zero-input point fits).
func planCtxEdge(inTok, budget, maxCtx int) (string, int, int) {
	excess := inTok + budget + ctxHeadroom - maxCtx
	if excess <= 0 {
		return "ok", inTok, excess
	}
	edge := maxCtx - budget - ctxHeadroom
	if excess <= int(ctxEdgeTrimRatio*float64(maxCtx)) && edge > 0 {
		return "edge", edge, excess
	}
	return "skip", 0, excess
}

var maxCtxPattern = regexp.MustCompile(`(?:maximum context length is |available context size \()(\d+)`)

// parseMaxCtx extracts the deployment cap from a gateway error body (the
// vLLM / OpenAI-compatible wording "maximum context length is N tokens").
// Returns 0 when the error carries no cap information.
func parseMaxCtx(errText string) int {
	if m := maxCtxPattern.FindStringSubmatch(errText); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}
