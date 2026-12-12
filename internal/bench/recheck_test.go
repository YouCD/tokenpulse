package bench

import (
	"testing"

	"tokenpulse/internal/models"
)

func TestTierCharsSecant(t *testing.T) {
	// Two pairs from the tier's own builds (the real code/131072 history: a
	// scaled-down success then an over-cap rejection): the secant slope
	// carries the composition response.
	// Insertion order deliberately not ascending: the secant must live on the
	// two deepest builds regardless of the order rows arrived in.
	pairs := [][2]float64{{586899, 194497}, {397405, 106770}}
	// slope = (194497-106770)/(586899-397405) ≈ 0.46295 tokens/char
	// next = 586899 + (131072-194497)/slope ≈ 449913
	c, ok := TierChars(pairs, 131072)
	if !ok || c < 440000 || c > 460000 {
		t.Fatalf("want secant chars ~449913, got %d ok=%v", c, ok)
	}
}

func TestTierCharsAnchor(t *testing.T) {
	// One pair (the rejected build's server-reported count): multiplicative
	// anchor chars × target/tokens lands the build on its label.
	c, ok := TierChars([][2]float64{{510968, 168527}}, 131072)
	if !ok || c < 390000 || c > 405000 {
		t.Fatalf("want anchor chars ~397405, got %d ok=%v", c, ok)
	}
	// Empty history cannot speak.
	if _, ok := TierChars(nil, 131072); ok {
		t.Fatal("want false without history")
	}
	// Degenerate pair (same char count) falls back to the anchor rule.
	c, ok = TierChars([][2]float64{{500000, 100000}, {500000, 120000}}, 131072)
	if !ok || c < 540000 || c > 550000 {
		t.Fatalf("want anchor chars ~546133, got %d ok=%v", c, ok)
	}
}

func TestCorrectionsDeviationFallback(t *testing.T) {
	// No ledger history: the run's own measured ratio is the only evidence.
	pts := []models.Point{
		{Scenario: "code", Ctx: 32768, PromptTokens: 35840}, // f≈1.094 → scale ≈0.914
		{Scenario: "code", Ctx: 32768, PromptTokens: 35840},
		{Scenario: "code", Ctx: 4096, PromptTokens: 4100},  // inside the ±5% band
		{Scenario: "creative", Ctx: 8192, PromptTokens: 0}, // unmeasured, no history → ignored
	}
	chars, scales := Corrections(pts, nil)
	if len(chars) != 0 || len(scales) != 1 {
		t.Fatalf("want 1 ratio correction, got chars=%v scales=%v", chars, scales)
	}
	if s := scales["code:32768"]; s < 0.9 || s > 0.92 {
		t.Fatalf("want scale ~0.914, got %f", s)
	}
}

func TestCorrectionsHistoryWins(t *testing.T) {
	// A failed tier with build history is corrected by absolute chars, not by
	// a ratio — the char count is what the tier's own response predicts.
	pts := []models.Point{{Scenario: "code", Ctx: 131072, PromptTokens: 0}}
	hist := map[string][][2]float64{"code:131072": {{397405, 106770}, {586899, 194497}}}
	chars, scales := Corrections(pts, hist)
	if len(scales) != 0 {
		t.Fatalf("want no ratio when history predicts chars, got %v", scales)
	}
	if c := chars["code:131072"]; c < 440000 || c > 460000 {
		t.Fatalf("want secant chars ~449913, got %d", c)
	}
}

func TestCorrectionsHealthySkipped(t *testing.T) {
	// A tier that measured healthy gets nothing even with history behind it.
	pts := []models.Point{{Scenario: "code", Ctx: 4096, PromptTokens: 4100}}
	hist := map[string][][2]float64{"code:4096": {{16000, 4100}, {16200, 4150}}}
	chars, scales := Corrections(pts, hist)
	if len(chars) != 0 || len(scales) != 0 {
		t.Fatalf("want healthy tier uncorrected, got chars=%v scales=%v", chars, scales)
	}
}

func TestCorrectionsEmpty(t *testing.T) {
	chars, scales := Corrections(nil, nil)
	if len(chars) != 0 || len(scales) != 0 {
		t.Fatalf("want empty corrections, got %v %v", chars, scales)
	}
}
