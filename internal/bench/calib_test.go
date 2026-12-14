package bench

import (
	"math"
	"testing"
	"unicode/utf8"
)

func TestCptCalibLedger(t *testing.T) {
	mr := &MatrixRunner{calibs: map[string]*cptCalib{}}

	// Before anything is learned, sizing falls back to the scenario priors.
	if got := mr.cptFor("creative"); got != 1.5 {
		t.Errorf("cptFor(creative) = %v, want prior 1.5", got)
	}
	if got := mr.cptFor("code"); got != 3.9 {
		t.Errorf("cptFor(code) = %v, want prior 3.9", got)
	}

	// Observations below the min-char gate are ignored (template overhead
	// dominates tiny prompts).
	mr.observeCpt("", "creative", 100, 100, 50, 0)
	if mr.calibs["creative"] != nil {
		t.Errorf("sub-gate observation should not create a ledger entry")
	}

	// First adopted observation seeds the ledger (obs = 6000/4000 = 1.5).
	mr.observeCpt("", "creative", 6000, 6000, 4000, 0)
	if c := mr.calibs["creative"]; c == nil || math.Abs(c.val-1.5) > 1e-9 {
		t.Fatalf("first observation should seed 1.5, got %+v", mr.calibs["creative"])
	}

	// Second observation blends by char weight: old 1.5 (w 6000) + obs 2.0
	// (w 6000) → 1.75.
	mr.observeCpt("", "creative", 6000, 6000, 3000, 0)
	if c := mr.calibs["creative"]; math.Abs(c.val-1.75) > 1e-9 {
		t.Errorf("blend = %v, want 1.75", c.val)
	}
	if c := mr.calibs["creative"]; c.w != 12000 {
		t.Errorf("weight = %v, want 12000", c.w)
	}

	// cptFor now prefers the learned value over the prior.
	if got := mr.cptFor("creative"); math.Abs(got-1.75) > 1e-9 {
		t.Errorf("cptFor(creative) = %v, want learned 1.75", got)
	}
}

func TestCptCalibDensityClamp(t *testing.T) {
	mr := &MatrixRunner{calibs: map[string]*cptCalib{}}
	// Malformed density readings are rejected (LLM-SPEED 0.3~20 bounds).
	mr.observeCpt("", "code", 3000, 3000, 15000, 0) // obs 0.2
	if mr.calibs["code"] != nil {
		t.Errorf("obs 0.2 should be rejected")
	}
	mr.observeCpt("", "code", 2500, 2500, 100, 0) // obs 25
	if mr.calibs["code"] != nil {
		t.Errorf("obs 25 should be rejected")
	}
	mr.observeCpt("", "code", 3900, 3900, 1000, 0) // obs 3.9 adopted
	if c := mr.calibs["code"]; c == nil || math.Abs(c.val-3.9) > 1e-9 {
		t.Errorf("valid obs should seed ledger, got %+v", mr.calibs["code"])
	}
}

func TestCptCalibSnapshotRestore(t *testing.T) {
	mr := &MatrixRunner{calibs: map[string]*cptCalib{}}
	mr.calibs["code"] = &cptCalib{val: 3.9, w: 1000}
	snap := mr.calibSnapshot("code")
	mr.observeCpt("", "code", 4000, 4000, 1000, 0) // obs 4.0 blends the ledger
	if c := mr.calibs["code"]; math.Abs(c.val-3.9) < 1e-9 {
		t.Errorf("observation should move the ledger, got %+v", mr.calibs["code"])
	}
	mr.calibRestore("code", snap)
	if c := mr.calibs["code"]; c == nil || math.Abs(c.val-3.9) > 1e-9 || c.w != 1000 {
		t.Errorf("restore should rewind to snapshot, got %+v", mr.calibs["code"])
	}
	// A nil snapshot (entry absent at snapshot time) removes the entry so
	// cptFor falls back to the prior.
	mr.calibRestore("creative", nil)
	if _, ok := mr.calibs["creative"]; ok {
		t.Errorf("nil snapshot should remove the entry")
	}
}

// #1 regression: the snapshot must carry the WHOLE cptCalib — anchor, marginal
// and src — not just (val, w). Otherwise rep>0 loses the nested-prefix anchor
// and constructs different bytes than rep0, and cptAndSrc mislabels the
// provenance as "run" (src="" maps to "run").
func TestCptCalibSnapshotCarriesFullState(t *testing.T) {
	mr := &MatrixRunner{calibs: map[string]*cptCalib{}}
	// Two observations build anchor (12000,8200) + marginal 6000/4200.
	mr.observeCpt("", "creative", 6000, 6000, 4000, 0)
	mr.observeCpt("", "creative", 12000, 12000, 8200, 0)
	if c := mr.calibs["creative"]; c == nil || c.marg <= 0 || c.anchorTokens == 0 {
		t.Fatalf("setup: expected anchor+marg, got %+v", mr.calibs["creative"])
	}
	mr.calibs["creative"].src = "probe" // prove src survives the snapshot

	snap := mr.calibSnapshot("creative")
	// Perturb the live entry: a new observation moves anchor/marg/val/src.
	mr.observeCpt("", "creative", 20000, 20000, 14000, 0)
	if c := mr.calibs["creative"]; c.anchorChars == 12000 {
		t.Fatalf("setup: perturbation should move the anchor, got %+v", c)
	}
	mr.calibRestore("creative", snap)

	c := mr.calibs["creative"]
	if c == nil {
		t.Fatal("restore should reinstate the entry")
	}
	if c.anchorChars != 12000 || c.anchorTokens != 8200 {
		t.Errorf("anchor = (%d,%d), want snapshot (12000,8200) — nested-prefix state lost", c.anchorChars, c.anchorTokens)
	}
	if math.Abs(c.marg-6000.0/4200.0) > 1e-9 {
		t.Errorf("marg = %v, want snapshot marginal %v — lost", c.marg, 6000.0/4200.0)
	}
	if c.src != "probe" {
		t.Errorf("src = %q, want snapshot %q — provenance lost", c.src, "probe")
	}
}

func TestMarginalSizing(t *testing.T) {
	mr := &MatrixRunner{calibs: map[string]*cptCalib{}}

	// Anchor from the first accepted observation (6000 chars / 4000 tok):
	// nothing to diff against yet, so no marginal.
	mr.observeCpt("", "creative", 6000, 6000, 4000, 0)
	if s := mr.sizing("", "creative", 0); s.marg != 0 {
		t.Fatalf("first observation has no increment, got marg=%v", s.marg)
	}

	// Increment observation: Δ6000 chars / Δ4200 tok → marginal ≈ 1.4286,
	// anchor moves to (12000, 8200).
	mr.observeCpt("", "creative", 12000, 12000, 8200, 0)
	s := mr.sizing("", "creative", 0)
	if math.Abs(s.marg-6000.0/4200.0) > 1e-9 {
		t.Errorf("marginal = %v, want %v", s.marg, 6000.0/4200.0)
	}
	if s.anchorChars != 12000 || s.anchorTokens != 8200 {
		t.Errorf("anchor = (%d,%d), want (12000,8200)", s.anchorChars, s.anchorTokens)
	}

	// Malformed increment (Δ6000 chars / Δ100 tok = 60 c/t) is ignored by the
	// density clamp, leaving the marginal unlearned.
	mr2 := &MatrixRunner{calibs: map[string]*cptCalib{}}
	mr2.observeCpt("", "creative", 6000, 6000, 4000, 0)
	mr2.observeCpt("", "creative", 12000, 12000, 4100, 0)
	if s2 := mr2.sizing("", "creative", 0); s2.marg != 0 {
		t.Errorf("out-of-clamp marginal should be ignored, got %v", s2.marg)
	}

	// Beyond the anchor: known prefix + increment × marginal, not overall
	// density. target 12288 → total = 12000 + (12288-8200)×1.42857 = 17840.
	docs := LoadCorpus("", "creative", 1<<30)
	count := func(msgs []Message) int {
		n := 0
		for _, m := range msgs {
			n += utf8.RuneCountInString(m.Content)
		}
		return n
	}
	// baseChars reserves 16 runes of slack for the 5-rune task separator, so
	// the built prompt lands 11 runes below the token-derived total.
	mm12, _ := buildMessages("creative", 12288, "n", "free", docs, s, 0, 1)
	if got, want := count(mm12), 17840-11; got != want {
		t.Errorf("marginal-path chars = %d, want %d", got, want)
	}

	// Below the anchor the overall-density path still sizes the filler.
	val := mr.calibs["creative"].val
	want := int(float64(4096)*val) - 11
	mm4, _ := buildMessages("creative", 4096, "n", "free", docs, s, 0, 1)
	if got := count(mm4); got != want {
		t.Errorf("fallback-path chars = %d, want %d", got, want)
	}
}
