package bench

import "testing"

func TestPlanCtxEdge(t *testing.T) {
	// cap 163840, budget 1024, headroom 1024 → edge = 161792
	if mode, eff, _ := planCtxEdge(131072, 1024, 163840); mode != "ok" || eff != 131072 {
		t.Errorf("128k tier under 160k cap: got %s/%d, want ok/131072", mode, eff)
	}
	// 256k tier overflows by 95232 (> 10% of cap) → skip
	if mode, _, _ := planCtxEdge(262144, 1024, 163840); mode != "skip" {
		t.Errorf("256k tier under 160k cap: got %s, want skip", mode)
	}
	// slight overflow within the trim ratio → edge trim
	// cap 16384: budget+headroom = 2048 → edge = 14336; in 14848 → excess 1024
	// ≤ 0.1×16384 = 1638 → edge
	if mode, eff, _ := planCtxEdge(14848, 1024, 16384); mode != "edge" || eff != 14336 {
		t.Errorf("slight overflow: got %s/%d, want edge/14336", mode, eff)
	}
	// budget too large for the cap → edge non-positive → skip
	if mode, _, _ := planCtxEdge(1024, 16384, 16384); mode != "skip" {
		t.Errorf("budget ≥ cap: got %s, want skip", mode)
	}
}

func TestParseMaxCtx(t *testing.T) {
	body := `{"object":"error","message":"This model's maximum context length is 163840 tokens. However, you requested 200000 tokens (199000 in the messages, 1000 out of the completion).","type":"invalid_request_error","code":"context_length_exceeded"}`
	if n := parseMaxCtx(body); n != 163840 {
		t.Errorf("parseMaxCtx() = %d, want 163840", n)
	}
	if n := parseMaxCtx("HTTP 500: internal server error"); n != 0 {
		t.Errorf("parseMaxCtx(non-cap error) = %d, want 0", n)
	}
	if n := parseMaxCtx(""); n != 0 {
		t.Errorf("parseMaxCtx(empty) = %d, want 0", n)
	}
}
