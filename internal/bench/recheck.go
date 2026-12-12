package bench

import (
	"fmt"
	"sort"

	"tokenpulse/internal/models"
)

// RecheckTolerance is the deviation band (±) outside of which a tier counts
// as deviated and earns a corrected scale in a user-initiated re-measurement.
const RecheckTolerance = 0.05

// TierChars predicts the absolute filler char count that lands `target`
// prompt tokens, from the tier's OWN build history: secant over the two
// newest (chars, tokens) pairs when a usable slope exists, multiplicative
// anchor (chars × target/tokens) otherwise. Composition included — the
// pairs are this tier's builds, so a prediction derived from one build
// does not misfire on the next (the cross-tier mixing that made ratio
// corrections oscillate). ok=false when history cannot speak (empty).
func TierChars(pairs [][2]float64, target int) (int, bool) {
	const minChars, maxChars = 1000.0, 8_000_000.0
	if target <= 0 || len(pairs) == 0 {
		return 0, false
	}
	ok := func(next float64) (int, bool) {
		if next >= minChars && next <= maxChars {
			return int(next), true
		}
		return 0, false
	}
	// The ledger is append-only: the same build re-observed across runs lands
	// multiple times with identical (chars, real). Collapse those first (newest
	// real per char count), else the "two deepest points" can be one build
	// twice (c2 == c1), the secant silently skips, and the anchor path repeats
	// the under-scaled build forever.
	dedup := make([][2]float64, 0, len(pairs))
	seen := map[float64]int{}
	for _, p := range pairs {
		if i, ok := seen[p[0]]; ok {
			dedup[i][1] = p[1]
			continue
		}
		seen[p[0]] = len(dedup)
		dedup = append(dedup, p)
	}
	// Char-ascending order: the secant lives on the two DEEPEST builds (the
	// segment bracketing the target depth, where the local density matches it),
	// and the anchor on the deepest pair alone. Insertion order would pair an
	// over-cap build with a shallow one and extrapolate across a density step.
	sorted := dedup
	sort.Slice(sorted, func(i, j int) bool { return sorted[i][0] < sorted[j][0] })
	if len(sorted) >= 2 {
		c1, t1 := sorted[len(sorted)-2][0], sorted[len(sorted)-2][1]
		c2, t2 := sorted[len(sorted)-1][0], sorted[len(sorted)-1][1]
		if c2 > c1 && c2 > 0 && t1 > 0 && t2 > 0 && t2 != t1 {
			// Marginal chars-per-token of the bracketing segment, used UNCLAMPED.
			// The filler corpus is token-dense: adding chars adds tokens at ~1.8-2.2
			// chars/token, far below either point's average density (3.0-3.7). An
			// earlier clamp into the average-density range mis-scaled the next build
			// (real incident: clamped 3.03 → 406627 chars → 110444 tok = 84% of tier;
			// unclamped marginal 1.77 predicts ≈440379 chars → ≈131072 tok).
			marginal := (c2 - c1) / (t2 - t1)
			tgt := float64(target)
			switch {
			case tgt >= t1 && tgt <= t2: // bracketed: interpolate from the shallower point
				return ok(c1 + (tgt-t1)*marginal)
			case tgt > t2: // deeper than history: extrapolate from the deepest point
				return ok(c2 + (tgt-t2)*marginal)
			default: // shallower than history: extrapolate downwards
				return ok(c1 - (t1-tgt)*marginal)
			}
		}
	}
	c, t := sorted[len(sorted)-1][0], sorted[len(sorted)-1][1]
	if c > 0 && t > 0 {
		return ok(c * float64(target) / t)
	}
	return 0, false
}

// Corrections returns the user-initiated corrections for a run's tiers, keyed
// "scenario:tier": absolute filler chars when the tier's own build history
// can predict them (strongest evidence), otherwise a ratio scale 1/f from
// the run's measured deviation. Healthy tiers (|f−1| within
// RecheckTolerance) get nothing; failed tiers (no measured tokens) are
// corrected from history alone — that is what turns a permanent 400 overflow
// into a converging re-measure.
//
// User-initiated only: the engine never re-measures by itself (README
// 设计宗旨 principle 3 — corrections are decided by the user, the original
// run stays intact, factors are persisted on the new run).
func Corrections(points []models.Point, hist map[string][][2]float64) (map[string]int, map[string]float64) {
	type acc struct{ sum, n float64 }
	accs := map[string]*acc{}
	targets := map[string]int{}
	for _, p := range points {
		if p.Ctx <= 0 {
			continue
		}
		k := fmt.Sprintf("%s:%d", p.Scenario, p.Ctx)
		targets[k] = p.Ctx
		if p.PromptTokens <= 0 {
			continue
		}
		a := accs[k]
		if a == nil {
			a = &acc{}
			accs[k] = a
		}
		a.sum += float64(p.PromptTokens) / float64(p.Ctx)
		a.n++
	}
	chars := map[string]int{}
	scales := map[string]float64{}
	for k, target := range targets {
		f := 0.0
		if a := accs[k]; a != nil && a.n > 0 {
			f = a.sum / a.n
		}
		if f > 0 && abs(f-1) <= RecheckTolerance {
			continue // healthy: nothing to correct
		}
		if c, ok := TierChars(hist[k], target); ok {
			chars[k] = c
			continue
		}
		if f > 0 {
			if sc := 1 / f; sc >= 0.1 && sc <= 10 {
				scales[k] = sc
			}
		}
	}
	return chars, scales
}
