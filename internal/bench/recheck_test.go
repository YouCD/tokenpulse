package bench

import (
	"testing"

	"tokenpulse/internal/models"
)

func TestTierCharsSecant(t *testing.T) {
	// Two pairs from the tier's own builds (the real code/131072 history: a
	// scaled-down success then an over-cap rejection): the segment slope is
	// clamped into the pair's density range before interpolating.
	// Insertion order deliberately not ascending: the secant must live on the
	// two deepest builds regardless of the order rows arrived in.
	pairs := [][2]float64{{586899, 194497}, {397405, 106770}}
	// marginal (194497-106770 segment) = 189494/87727 ≈ 2.1600 chars/token,
	// used unclamped: target bracketed → 397405 + (131072-106770)*2.16 ≈ 449905
	c, ok := TierChars(pairs, 131072)
	if !ok || c < 445000 || c > 455000 {
		t.Fatalf("want bracketed-marginal chars ~449905, got %d ok=%v", c, ok)
	}
}

func TestTierCharsBracketedMarginal(t *testing.T) {
	// Real incident regression: code/131072 history = successful build
	// (397399 chars → 106767 tok) + over-cap rejection (510968 → 168527 tok).
	// Segment marginal 113569/61760 ≈ 1.839 chars/token (filler is token-dense,
	// far below either average density) predicts ≈442110 chars for the 131072
	// tier; an earlier clamp into the average-density range landed 81% / 84%.
	c, ok := TierChars([][2]float64{{397399, 106767}, {510968, 168527}}, 131072)
	if !ok || c < 438000 || c > 446000 {
		t.Fatalf("want bracketed-marginal chars ~442110, got %d ok=%v", c, ok)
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

func TestTierCharsDedup(t *testing.T) {
	// Append-only ledger repeats the same build across runs; without dedup the
	// two deepest pairs are one build twice (c2 == c1), the clamped secant
	// never fires and the anchor path re-lands the under-scaled 0.777 build.
	pairs := [][2]float64{{397399, 106767}, {510968, 168527}, {510968, 168527}, {397399, 106767}}
	c, ok := TierChars(pairs, 131072)
	if !ok || c < 438000 || c > 446000 {
		t.Fatalf("want deduped bracketed-marginal chars ~442110, got %d ok=%v", c, ok)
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
	// Same pairs as TestTierCharsSecant: unclamped segment marginal 2.16 →
	// bracketed interpolation chars ≈449905.
	if c := chars["code:131072"]; c < 445000 || c > 455000 {
		t.Fatalf("want bracketed-marginal chars ~449905, got %d", c)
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

func TestTierCharsProbeGuardBreaksRepeat(t *testing.T) {
	// The 128k stall: prediction collapses onto a build already in the ledger.
	// Target equals the shallower build's token count, so the secant returns
	// exactly that build's char count — re-sending it would repeat the round.
	// The guard substitutes the char midpoint of the bracketing builds.
	pairs := [][2]float64{{400000, 122268}, {478524, 152160}}
	c, ok := TierChars(pairs, 122268)
	if !ok {
		t.Fatal("want a prediction, got false")
	}
	if c == 400000 {
		t.Fatalf("prediction repeats an existing build (%d), guard failed", c)
	}
	if c < 430000 || c > 450000 {
		t.Fatalf("want midpoint probe ~439262, got %d", c)
	}
}

func TestTierCharsProbeGuardKeepsFreshPredictions(t *testing.T) {
	// Real degenerate 131072 ledger (over-build + two near-identical
	// under-builds): the secant prediction must stay clear of every measured
	// build so the next round carries new information.
	pairs := [][2]float64{{478524, 152160}, {436860, 122268}, {436854, 122263}}
	c, ok := TierChars(pairs, 131072)
	if !ok {
		t.Fatal("want a prediction, got false")
	}
	for _, p := range pairs {
		if abs(float64(c)-p[0])/p[0] < 0.005 {
			t.Fatalf("prediction %d collides with measured build %.0f", c, p[0])
		}
	}
	if c < 440000 || c > 460000 {
		t.Fatalf("want bracketed-marginal chars ~449131, got %d", c)
	}
}

func TestRecheckLoopConvergesOnDegenerateLedger(t *testing.T) {
	// Simulated gateway: tokens = chars / 3.6. The tier starts with a
	// degenerate ledger (one under-build observed twice) and must converge
	// inside the ±5% band within a few rounds — the loop the auto re-measure
	// drives must never spin on repeated builds.
	const target = 131072
	resp := func(chars float64) float64 { return chars / 3.6 }
	hist := [][2]float64{{436854, 122263}, {436854, 122263}}
	seen := map[float64]bool{}
	for round := 0; round < 5; round++ {
		c, ok := TierChars(hist, target)
		if !ok {
			t.Fatalf("round %d: no prediction", round)
		}
		if seen[float64(c)] {
			t.Fatalf("round %d: re-sent build %d already measured", round, c)
		}
		seen[float64(c)] = true
		tok := resp(float64(c))
		hist = append(hist, [2]float64{float64(c), tok})
		if abs(tok-float64(target))/float64(target) <= 0.05 {
			return // converged
		}
	}
	t.Fatal("loop did not converge within 5 rounds")
}

func TestRecheckLoopConvergesWithPlateau(t *testing.T) {
	// Harder gateway: tokens saturate at 122263 for chars up to 440000
	// (the plateau shape that produced four identical rounds), then resume
	// linear growth. The guard must still force fresh probes and converge.
	const target = 131072
	resp := func(chars float64) float64 {
		if chars <= 440000 {
			return 122263
		}
		return 122263 + (chars-440000)/2.0
	}
	hist := [][2]float64{{436854, 122263}, {436860, 122268}}
	seen := map[float64]bool{}
	for round := 0; round < 8; round++ {
		c, ok := TierChars(hist, target)
		if !ok {
			t.Fatalf("round %d: no prediction", round)
		}
		if seen[float64(c)] {
			t.Fatalf("round %d: re-sent build %d already measured", round, c)
		}
		seen[float64(c)] = true
		tok := resp(float64(c))
		hist = append(hist, [2]float64{float64(c), tok})
		if abs(tok-float64(target))/float64(target) <= 0.05 {
			return
		}
	}
	t.Fatal("loop did not converge within 8 rounds")
}

// A token regression between the two deepest builds (more chars, fewer tokens
// — caliber drift) would make the secant slope negative and invert the
// correction. The t2 > t1 guard must skip the secant and fall back to the
// multiplicative anchor.
func TestTierCharsNegativeSlopeFallsBackToAnchor(t *testing.T) {
	// (400000,130000) then (450000,120000): chars up, tokens down.
	c, ok := TierChars([][2]float64{{400000, 130000}, {450000, 120000}}, 131072)
	if !ok {
		t.Fatal("want a prediction")
	}
	// Anchor path: deepest pair (450000,120000) → 450000 × 131072/120000 ≈ 491520.
	// A negative secant would have predicted a far smaller / inverted value.
	if c < 480000 || c > 500000 {
		t.Fatalf("want anchor chars ~491520 (secant skipped on regression), got %d", c)
	}
}
