package bench

import (
	"math"
	"testing"
	"time"

	"tokenpulse/internal/models"
)

// The net-caliber figures (RTT-deducted prefill, gap-corrected decode) were
// ported from LLM-SPEED, whose calibers went through several rounds of
// incident fixes (uncapped RTT deduction inflating a 0K point to 79000
// tok/s, dropped zero-gaps desyncing the corrected window, …). These tests
// pin the ported behavior so a refactor cannot silently reopen them.

func TestNetElapsed(t *testing.T) {
	tests := []struct {
		name         string
		elapsed, rtt float64
		want         float64
	}{
		{"normal deduction", 2.0, 0.1, 1.9},
		{"baseline larger than elapsed caps at half", 0.1, 0.5, 0.05},
		{"baseline equal to elapsed caps at half", 1.0, 1.0, 0.5},
		{"zero baseline deducts nothing", 1.0, 0.0, 1.0},
		{"tiny elapsed stays above the floor", 1e-9, 0.0, 1e-6},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := netElapsed(tt.elapsed, tt.rtt)
			if math.Abs(got-tt.want) > 1e-9 {
				t.Errorf("netElapsed(%v, %v) = %v, want %v", tt.elapsed, tt.rtt, got, tt.want)
			}
		})
	}
}

func TestNoteGap(t *testing.T) {
	st := &streamState{}

	// Gaps: one above the cap (1.5s), one at the stall gate (0.5s), one below
	// both (0.2s). Corrected window caps the big one; the stall gate counts
	// the 0.5s gap at full value but not the 0.2s one.
	st.noteGap(1.5)
	st.noteGap(0.5)
	st.noteGap(0.2)

	if want := decodeGapCapS + 0.5 + 0.2; math.Abs(st.adjTime-want) > 1e-9 {
		t.Errorf("adjTime = %v, want %v (each gap capped at %vs)", st.adjTime, want, decodeGapCapS)
	}
	if math.Abs(st.maxGap-1.5) > 1e-9 {
		t.Errorf("maxGap = %v, want 1.5", st.maxGap)
	}
	if math.Abs(st.stallS-2.0) > 1e-9 {
		t.Errorf("stallS = %v, want 2.0 (0.5s + 1.5s, the 0.2s gap is below the gate)", st.stallS)
	}
	if st.stallCount != 2 {
		t.Errorf("stallCount = %d, want 2", st.stallCount)
	}

	// Negative gaps (coarse clock / same-instant arrivals) clamp to zero and
	// must not corrupt the accumulators — a dropped or negative entry would
	// desync the corrected window from the event timeline.
	st.noteGap(-0.3)
	if math.Abs(st.adjTime-(decodeGapCapS+0.7)) > 1e-9 {
		t.Errorf("adjTime after negative gap = %v, want %v", st.adjTime, decodeGapCapS+0.7)
	}
}

// TestFinalizeResultNetCaliber feeds a synthetic stream state — two seconds of
// decode with one 1.5s transport stall in the middle — through finalizeResult
// and checks both calibers come out side by side: the raw window/rate keep
// the stall, the corrected ones cap it.
func TestFinalizeResultNetCaliber(t *testing.T) {
	t0 := time.Unix(1700000000, 0)
	st := &streamState{
		firstTime: t0.Add(100 * time.Millisecond),
		lastTime:  t0.Add(2100 * time.Millisecond), // raw window: 2000ms
		textLen:   400,
		usage: map[string]any{
			"prompt_tokens":     float64(2000),
			"completion_tokens": float64(100),
		},
		adjTime:    1.5, // 1.5s + 0.3s + 0.2s with the 1.5s gap capped at 1.0s
		maxGap:     1.5,
		stallS:     1.5,
		stallCount: 1,
	}
	result := &models.RequestResult{}

	finalizeResult(st, t0, result)

	if math.Abs(result.DecodeWindow-2000) > 1e-6 {
		t.Errorf("DecodeWindow = %v, want 2000ms", result.DecodeWindow)
	}
	if math.Abs(result.DecodeSpeed-50) > 1e-6 {
		t.Errorf("DecodeSpeed = %v, want 50 tok/s (100 tok / 2s raw window)", result.DecodeSpeed)
	}
	if math.Abs(result.DecodeWindowAdj-1500) > 1e-6 {
		t.Errorf("DecodeWindowAdj = %v, want 1500ms", result.DecodeWindowAdj)
	}
	if math.Abs(result.DecodeSpeedAdj-100/1.5) > 1e-6 {
		t.Errorf("DecodeSpeedAdj = %v, want %v tok/s (100 tok / 1.5s corrected window)",
			result.DecodeSpeedAdj, 100/1.5)
	}
	if math.Abs(result.MaxGapMs-1500) > 1e-6 || math.Abs(result.StallMs-1500) > 1e-6 || result.StallCount != 1 {
		t.Errorf("stall diagnostics = gap %vms / stall %vms ×%d, want 1500 / 1500 ×1",
			result.MaxGapMs, result.StallMs, result.StallCount)
	}
}

func TestAggregateMetrics(t *testing.T) {
	// One successful request: 4096 prompt tokens, TTFT 1000ms, 100 out tokens
	// over a 2000ms window with a gap-corrected rate of 66.7 tok/s.
	okReq := &models.RequestResult{
		ReqI: 0, PromptTokens: 4096, OutTokens: 100,
		TTFT: 1000, DecodeWindow: 2000, DecodeSpeed: 50,
		DecodeWindowAdj: 1500, DecodeSpeedAdj: 100 / 1.5,
		MaxGapMs: 1500, StallMs: 1500, StallCount: 1,
		StartAbs: 1000.0, FirstAbs: 1001.0, LastAbs: 1003.0,
	}
	failedReq := &models.RequestResult{ReqI: 1, Err: "HTTP 500"}

	t.Run("conc=1 net figures", func(t *testing.T) {
		agg := aggregateMetrics([]*models.RequestResult{okReq, failedReq}, 1, 0.1)

		// A failed request flips AllOK but contributes no figures.
		if agg.AllOK {
			t.Error("AllOK = true, want false with a failed request")
		}
		if agg.PromptTokens != 4096 {
			t.Errorf("PromptTokens = %d, want 4096 (failed request excluded)", agg.PromptTokens)
		}
		if agg.TTFTS != 1000 {
			t.Errorf("TTFTS = %v, want 1000", agg.TTFTS)
		}
		// Gross: 4096 / 1.0s. Net: 4096 / (1.0 − 0.1) = 4551.1…
		if math.Abs(agg.PrefillTokS-4096) > 1e-6 {
			t.Errorf("PrefillTokS = %v, want 4096", agg.PrefillTokS)
		}
		if want := 4096 / 0.9; math.Abs(agg.PrefillNetTokS-want) > 1e-6 {
			t.Errorf("PrefillNetTokS = %v, want %v", agg.PrefillNetTokS, want)
		}
		if math.Abs(agg.DecodeTokS-50) > 1e-6 {
			t.Errorf("DecodeTokS = %v, want 50", agg.DecodeTokS)
		}
		if math.Abs(agg.DecodeTokSAdj-100/1.5) > 1e-6 {
			t.Errorf("DecodeTokSAdj = %v, want %v", agg.DecodeTokSAdj, 100/1.5)
		}
		if agg.DecodeTimeMs != 2000 {
			t.Errorf("DecodeTimeMs = %v, want 2000", agg.DecodeTimeMs)
		}
		if agg.StallMs != 1500 || agg.StallCount != 1 || agg.MaxGapMs != 1500 {
			t.Errorf("stall mirror = %v ×%d / %v, want 1500 ×1 / 1500", agg.StallMs, agg.StallCount, agg.MaxGapMs)
		}
		if agg.RttMs != 100 {
			t.Errorf("RttMs = %v, want 100", agg.RttMs)
		}
	})

	t.Run("no rtt baseline leaves net unset", func(t *testing.T) {
		agg := aggregateMetrics([]*models.RequestResult{okReq}, 1, 0)
		if agg.PrefillNetTokS != 0 || agg.RttMs != 0 {
			t.Errorf("net figures = %v / %v, want 0 / 0 when the probe failed",
				agg.PrefillNetTokS, agg.RttMs)
		}
		if agg.PrefillTokS == 0 {
			t.Error("gross prefill must still be produced without a baseline")
		}
	})

	t.Run("conc>1 drops stall mirror", func(t *testing.T) {
		// The per-request stall fields are observation noise under a concurrent
		// batch (ADR-0074): aggregateMetrics must not mirror them at conc>1.
		agg := aggregateMetrics([]*models.RequestResult{okReq}, 2, 0.1)
		if !agg.AllOK {
			t.Error("AllOK = false, want true")
		}
		if agg.StallMs != 0 || agg.StallCount != 0 || agg.MaxGapMs != 0 {
			t.Errorf("conc>1 stall mirror = %v ×%d / %v, want zeros",
				agg.StallMs, agg.StallCount, agg.MaxGapMs)
		}
		// Decode Σ÷Σ still works across requests.
		if agg.DecodeTokS == 0 || agg.DecodeTimeMs == 0 {
			t.Error("decode figures missing at conc>1")
		}
	})

	t.Run("decode sums across concurrent requests", func(t *testing.T) {
		r1 := &models.RequestResult{OutTokens: 100, DecodeWindow: 2000, StartAbs: 1000, FirstAbs: 1001, LastAbs: 1003}
		r2 := &models.RequestResult{OutTokens: 200, DecodeWindow: 4000, StartAbs: 1000.1, FirstAbs: 1001.1, LastAbs: 1005.1}
		agg := aggregateMetrics([]*models.RequestResult{r1, r2}, 2, 0)
		// Σout = 300, Σwindow = 6s → 50 tok/s.
		if math.Abs(agg.DecodeTokS-50) > 1e-6 {
			t.Errorf("DecodeTokS = %v, want 50 (300 tok / 6s)", agg.DecodeTokS)
		}
		if agg.DecodeTimeMs != 6000 {
			t.Errorf("DecodeTimeMs = %v, want 6000", agg.DecodeTimeMs)
		}
		// Wall-clock span: min start 1000 → max last 1005.1 = 5.1s.
		if math.Abs(agg.TotalS-5100) > 1e-6 {
			t.Errorf("TotalS = %v, want 5100ms", agg.TotalS)
		}
	})
}
