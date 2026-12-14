package server

import (
	"testing"
	"time"

	"tokenpulse/internal/database"
)

// TestIsContextOverflow pins the hard-overflow detection used to mark tiers as
// unfixable: the gateway's 400 message must be recognised, ordinary errors and
// empty errors must not.
func TestIsContextOverflow(t *testing.T) {
	cases := []struct {
		err  string
		want bool
	}{
		{`HTTP 400: {"error":{"code":400,"message":"request (168470 tokens) exceeds the available context size (163840 tokens)"}}`, true},
		{"exceeds the available context size", true},
		{"connection refused", false},
		{"", false},
	}
	for _, c := range cases {
		if got := isContextOverflow(c.err); got != c.want {
			t.Errorf("isContextOverflow(%q) = %v, want %v", c.err, got, c.want)
		}
	}
}

// TestShouldStopChain pins the improvement guard: the first pass always runs,
// then the chain continues while the problem-tier count (dirty + hard overflow)
// drops OR — when the count is flat — while the deviation magnitude shrinks.
// A flat count with a flat-or-rising magnitude stops it (corrections stalled).
func TestShouldStopChain(t *testing.T) {
	if shouldStopChain(-1, 2, 0, 0) {
		t.Error("first pass (prevProblem < 0) must run")
	}
	if shouldStopChain(2, 1, 0.5, 0.9) {
		t.Error("problem 2→1 is improvement, chain must continue")
	}
	// Count flat but magnitude shrinking: real convergence (code -18.6%→-5.07%),
	// chain must continue. This is the root-cause-2 premature stop.
	if shouldStopChain(1, 1, 0.186, 0.0507) {
		t.Error("count flat but deviation magnitude shrinking is convergence, chain must continue")
	}
	if !shouldStopChain(1, 1, 0.05, 0.05) {
		t.Error("count flat and magnitude flat is stalled, chain must stop")
	}
	if !shouldStopChain(1, 1, 0.05, 0.12) {
		t.Error("count flat and magnitude rising is not converging, chain must stop")
	}
	if !shouldStopChain(1, 2, 0.05, 0.2) {
		t.Error("problem 1→2 is regression, chain must stop")
	}
}

// TestDirtyCountsUnfixableToDirty reproduces the incident that motivated the
// problem-count guard: a source run with one deviating tier and one hard
// overflow, then the post-recheck state where the overflow shrank into a
// measurable deviation. The raw dirty count stays 1 across both states — the
// old guard read that as "no improvement" and stopped the chain — while the
// problem count (dirty + unfixable) drops 2→1, the real progress signal.
func TestDirtyCountsUnfixableToDirty(t *testing.T) {
	if _, err := database.InitDB(t.TempDir(), "info"); err != nil {
		t.Fatalf("init db: %v", err)
	}
	if err := database.DB.Create(&database.BenchmarkRun{
		RunID:     "src",
		StartedAt: time.Now(),
		Status:    "completed",
	}).Error; err != nil {
		t.Fatalf("create run: %v", err)
	}

	// Pass-1 state: creative deviated (dirty), code hard overflow (unfixable).
	points := []database.BenchmarkPoint{
		{RunID: "src", Model: "m", Scenario: "creative", Ctx: 131072, Conc: 1, AllOK: true, PromptTokens: 158237, Anomalies: `[{"type":"ctx_deviation"}]`},
		{RunID: "src", Model: "m", Scenario: "code", Ctx: 131072, Conc: 1, AllOK: false, PromptTokens: 0, Anomalies: `[{"type":"ctx_overflow"}]`},
	}
	for i := range points {
		if err := database.DB.Create(&points[i]).Error; err != nil {
			t.Fatalf("create point: %v", err)
		}
	}
	failed, dirty, unfixable, mag1 := dirtyCounts("src")
	if failed != 0 || dirty != 1 || unfixable != 1 {
		t.Fatalf("pass-1 counts: failed=%d dirty=%d unfixable=%d, want 0/1/1", failed, dirty, unfixable)
	}
	problem := dirty + unfixable
	if problem != 2 {
		t.Fatalf("pass-1 problem = %d, want 2", problem)
	}

	// Post-recheck state: creative converged (clean), code shrunk into a
	// measurable deviation (dirty, no longer unfixable).
	if err := database.DB.Model(&database.BenchmarkPoint{}).
		Where("run_id = ? AND scenario = ?", "src", "creative").
		Update("anomalies", "").Error; err != nil {
		t.Fatalf("update creative: %v", err)
	}
	if err := database.DB.Model(&database.BenchmarkPoint{}).
		Where("run_id = ? AND scenario = ?", "src", "code").
		Updates(map[string]any{"all_ok": true, "anomalies": `[{"type":"ctx_deviation"},{"type":"ctx_short"}]`}).Error; err != nil {
		t.Fatalf("update code: %v", err)
	}

	failed, dirty, unfixable, mag2 := dirtyCounts("src")
	if failed != 0 || dirty != 1 || unfixable != 0 {
		t.Fatalf("post-recheck counts: failed=%d dirty=%d unfixable=%d, want 0/1/0", failed, dirty, unfixable)
	}
	problem2 := dirty + unfixable
	if problem2 != 1 {
		t.Fatalf("post-recheck problem = %d, want 1", problem2)
	}
	if shouldStopChain(problem, problem2, mag1, mag2) {
		t.Error("problem 2→1 must not stop the chain (the incident's premature stop)")
	}
}
