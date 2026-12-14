package bench

import "testing"

// TestParseOverflowReport pins the 400-body parsing that feeds the one-shot
// rescale retry: cap and reported tokens must come from the same error, and
// non-overflow errors must not trigger the retry.
func TestParseOverflowReport(t *testing.T) {
	overflow := &RequestResult{
		ReqI: 0,
		Err:  `HTTP 400: {"error":{"message":"This model's maximum context length is 163840 tokens. However, your prompt contains 169899 input tokens, which exceeds this limit even without any output tokens. Please reduce the length of the input."}}`,
	}
	capTok, reported, ok := parseOverflowReport([]*RequestResult{overflow})
	if !ok || capTok != 163840 || reported != 169899 {
		t.Fatalf("overflow report = (%d, %d, %v), want (163840, 169899, true)", capTok, reported, ok)
	}

	// A vLLM-style rejection ("request (N tokens) exceeds the available context
	// size (M tokens)") carries both numbers as well.
	vllm := &RequestResult{
		ReqI: 0,
		Err:  `HTTP 400: {"error":{"code":400,"message":"request (168470 tokens) exceeds the available context size (163840 tokens), try increasing it","type":"exceed_context_size_error"}}`,
	}
	if capTok, reported, ok := parseOverflowReport([]*RequestResult{vllm}); !ok || capTok != 163840 || reported != 168470 {
		t.Fatalf("vllm overflow report = (%d, %d, %v), want (163840, 168470, true)", capTok, reported, ok)
	}

	// A plain transport error carries neither number: no retry.
	if _, _, ok := parseOverflowReport([]*RequestResult{{Err: "connection refused"}}); ok {
		t.Error("transport error must not parse as overflow")
	}
	// A cap message without the token count is unusable for rescaling.
	if _, _, ok := parseOverflowReport([]*RequestResult{{Err: "HTTP 400: maximum context length is 163840"}}); ok {
		t.Error("cap-only error must not parse as overflow")
	}
	// Successful requests are never scanned for overflow.
	if _, _, ok := parseOverflowReport([]*RequestResult{{ReqI: 0, Err: ""}}); ok {
		t.Error("successful request must not parse as overflow")
	}
	// The first matching failure wins when several are present.
	if _, _, ok := parseOverflowReport([]*RequestResult{
		{Err: "connection refused"},
		overflow,
		{Err: "HTTP 500: internal"},
	}); !ok {
		t.Error("mixed results should still find the overflow report")
	}
}
