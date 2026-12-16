package bench

import (
	"errors"
	"sync"
	"testing"
)

// fakeDensityStore mimics the production store: append-only rows, no
// read-modify-write, so concurrent writers cannot lose observations.
type fakeDensityStore struct {
	mu   sync.Mutex
	rows map[string][]DensityObs
}

func (f *fakeDensityStore) LoadRaw(key string) ([]DensityObs, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]DensityObs(nil), f.rows[key]...), nil
}

func (f *fakeDensityStore) Append(key string, o DensityObs) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows[key] = append(f.rows[key], o)
	return nil
}

func TestLedgerAddMergeMonotonic(t *testing.T) {
	// Near points merge (new wins): 64-char delta collapses to the new one.
	anchors := ledgerAdd(nil, 3000, 2000)
	anchors = ledgerAdd(anchors, 3030, 2020)
	if len(anchors) != 1 {
		t.Fatalf("near points should merge, got %v", anchors)
	}
	if anchors[0] != ([2]float64{3030, 2020}) {
		t.Errorf("merge should keep the new reading, got %v", anchors[0])
	}

	// A reading that goes backwards (more chars, fewer tokens) is dropped:
	// interpolation must never fold back on itself.
	anchors = ledgerAdd(anchors, 6000, 1500)
	if len(anchors) != 1 {
		t.Errorf("non-monotonic reading should be dropped, got %v", anchors)
	}
	anchors = ledgerAdd(anchors, 6000, 4200)
	if len(anchors) != 2 || anchors[1] != ([2]float64{6000, 4200}) {
		t.Errorf("monotonic reading should append, got %v", anchors)
	}

	// Density clamp: malformed readings never enter the ledger.
	if a := ledgerAdd(nil, 3000, 10); len(a) != 0 {
		t.Errorf("out-of-clamp density should be ignored, got %v", a)
	}
}

func TestLedgerPickToleranceAndLRU(t *testing.T) {
	subs := []DensitySub{}
	subs, idx := ledgerPick(subs, 1.5, "a", 100)
	if idx != 0 || len(subs) != 1 {
		t.Fatalf("first pick should create table 0, got %d/%d", idx, len(subs))
	}
	// Within 5% tolerance: same tokenizer, reuse the table; source never
	// overwritten.
	subs, idx = ledgerPick(subs, 1.53, "b", 200)
	if idx != 0 || len(subs) != 1 {
		t.Errorf("within tolerance should reuse table, got %d/%d", idx, len(subs))
	}
	if subs[0].Source != "a" {
		t.Errorf("source should keep the creating deployment, got %q", subs[0].Source)
	}
	// Real vocabulary change (density way off): new table; beyond the cap the
	// least-recently-seen table is evicted.
	for i := range DensityLedgerMaxSubtables + 1 {
		subs, _ = ledgerPick(subs, 3.0+float64(i), "x", float64(300+i))
	}
	if len(subs) > DensityLedgerMaxSubtables {
		t.Errorf("sub-table cap violated: %d", len(subs))
	}
}

func TestLedgerInterpBrackets(t *testing.T) {
	anchors := [][2]float64{{3000, 2000}, {6000, 4200}, {9000, 6200}}

	// Bracketed targets use the enclosing segment's own slope: (3000,2000)-
	// (6000,4200) is 3000/2200 c/t, (6000,4200)-(9000,6200) is 1.5 c/t.
	if got, want := ledgerInterp(anchors, 3100, 1.5), 4500; got != want {
		t.Errorf("bracketed interp = %d, want %d", got, want)
	}
	if got, want := ledgerInterp(anchors, 6000, 1.5), 8700; got != want {
		t.Errorf("bracketed interp = %d, want %d", got, want)
	}
	// Below the smallest anchor: no downward extrapolation.
	if got := ledgerInterp(anchors, 1500, 1.5); got != 0 {
		t.Errorf("below min anchor should refuse, got %d", got)
	}
	// Above the largest anchor (6200 tok): last-segment slope 1.5 c/t.
	if got, want := ledgerInterp(anchors, 7000, 1.5), 10200; got != want {
		t.Errorf("above-max extrapolation = %d, want %d", got, want)
	}
	if got, want := ledgerInterp(anchors, 10000, 1.5), 14700; got != want {
		t.Errorf("above-max extrapolation = %d, want %d", got, want)
	}
	// Single anchor: no local slope, refuse (caller falls back).
	if got := ledgerInterp([][2]float64{{3000, 2000}}, 4000, 1.5); got != 0 {
		t.Errorf("single anchor should refuse, got %d", got)
	}
}

// TestLedgerInterpDownwardWithinTolerance pins the #7 deep fix: a target just
// below the smallest anchor gets a multiplicative-anchor estimate (locally
// constant density) instead of refusing and falling back to the prior. Far-below
// targets still refuse (the +89.7% incident guard).
func TestLedgerInterpDownwardWithinTolerance(t *testing.T) {
	anchors := [][2]float64{{3000, 2000}, {6000, 4200}, {9000, 6200}}
	// 1950 is 2.5% below the min anchor (2000), within ledgerDownExtrapTol 0.95:
	// multiplicative anchor 3000 * 1950/2000 = 2925.
	if got, want := ledgerInterp(anchors, 1950, 1.5), 2925; got != want {
		t.Errorf("downward within tolerance = %d, want %d", got, want)
	}
	// The creative regression shape: min anchor 131219, target 131072 (0.11%
	// below) → 162702 * 131072/131219 ≈ 162520, not the prior fallback.
	creative := [][2]float64{{162702, 131219}, {196430, 158237}}
	if got := ledgerInterp(creative, 131072, 1.5); got < 160000 || got > 165000 {
		t.Errorf("creative downward interp = %d, want ≈162520", got)
	}
	// 1500 is 25% below the min anchor (2000), outside the tolerance: refuse.
	if got := ledgerInterp(anchors, 1500, 1.5); got != 0 {
		t.Errorf("downward beyond tolerance should refuse, got %d", got)
	}
	// Exactly at the min anchor: multiplicative anchor collapses to minChars.
	if got, want := ledgerInterp(anchors, 2000, 1.5), 3000; got != want {
		t.Errorf("at min anchor = %d, want %d", got, want)
	}
}

// TestNeedCharsDownwardWithinTolerance verifies the needChars guard relaxation:
// a target within ledgerDownExtrapTol of the smallest anchor is answered via the
// multiplicative anchor instead of being skipped (which would fall back to prior).
func TestNeedCharsDownwardWithinTolerance(t *testing.T) {
	docs := LoadCorpus("", "creative", 1<<30)
	store := &fakeDensityStore{rows: map[string][]DensityObs{}}
	d := NewDensityLedger(store)
	d.note("m1", "creative", docs, 162702, 131219, 0, "gw-a")
	d.note("m1", "creative", docs, 196430, 158237, 0, "gw-a")
	// Target 131072 is 0.11% below the min anchor (131219): within tolerance,
	// needChars answers ≈162520 instead of refusing.
	if n, ok := d.needChars("m1", "creative", docs, 131072, 1.5); !ok || n < 160000 || n > 165000 {
		t.Fatalf("needChars downward within tolerance = %d/%v, want ≈162520", n, ok)
	}
	// Target 100000 is 24% below the min anchor: outside tolerance, refuse.
	if n, ok := d.needChars("m1", "creative", docs, 100000, 1.5); ok {
		t.Fatalf("needChars far below should refuse, got %d", n)
	}
}

func TestDensityLedgerAppendOnly(t *testing.T) {
	docs := LoadCorpus("", "creative", 1<<30)
	store := &fakeDensityStore{rows: map[string][]DensityObs{}}

	d1 := NewDensityLedger(store)
	d1.note("m1", "creative", docs, 3000, 2000, 0, "gw-a")
	d1.note("m1", "creative", docs, 6000, 4200, 0, "gw-a")
	if n, ok := d1.needChars("m1", "creative", docs, 3100, 1.5); !ok || n <= 3000 {
		t.Fatalf("in-run ledger should cover 3100, got %d/%v", n, ok)
	}
	// Observations are persisted at note time, not at close: an interleaved
	// second writer's rows survive because nobody read-modify-writes.
	d2 := NewDensityLedger(store)
	d2.note("m1", "creative", docs, 9000, 6200, 0, "gw-b")
	key := ledgerKey("m1", "creative", corpusFP(docs))
	store.mu.Lock()
	nrows := len(store.rows[key])
	store.mu.Unlock()
	if nrows != 3 {
		t.Fatalf("append-only store should hold 3 observations, got %d", nrows)
	}

	// A fresh run materializes all three rows (same sub-table within the 5%
	// tolerance: 1.5 / 1.4286 / 1.4516 chars-per-token).
	d3 := NewDensityLedger(store)
	if n, ok := d3.needChars("m1", "creative", docs, 3100, 1.5); !ok || n <= 3000 {
		t.Fatalf("fresh ledger should load persisted anchors, got %d/%v", n, ok)
	}
	if subs := d3.Subs("m1", "creative", docs); len(subs) != 1 || len(subs[0].Anchors) != 3 {
		t.Errorf("materialization should merge to 3 anchors in one sub-table, got %+v", subs)
	}
}

// A regressed reading near an existing anchor must NOT net-delete that anchor.
// Old bug: the merge dropped (5200,1450) as a near point, then the monotonic
// filter dropped the new (5210,1395) (1395 <= 1400), losing BOTH anchors.
func TestLedgerAddRejectedObservationKeepsHistory(t *testing.T) {
	anchors := [][2]float64{{5000, 1400}, {5200, 1450}}
	got := ledgerAdd(anchors, 5210, 1395)
	if len(got) != 2 || got[0] != ([2]float64{5000, 1400}) || got[1] != ([2]float64{5200, 1450}) {
		t.Errorf("rejected observation must keep history untouched, got %v", got)
	}
	// A monotonic reading near the same anchor still merges (new wins).
	got2 := ledgerAdd(anchors, 5210, 1500)
	if len(got2) != 2 || got2[1] != ([2]float64{5210, 1500}) {
		t.Errorf("monotonic near point should replace neighbour, got %v", got2)
	}
}

// Corrupt persisted rows (non-positive chars/real, density outside the clamp)
// must be skipped before folding, so they never occupy a sub-table LRU slot.
func TestLoadLockedSkipsCorruptRows(t *testing.T) {
	store := &fakeDensityStore{rows: map[string][]DensityObs{"k": {
		{Chars: 3000, Real: 2000, Dens: 1.5}, // valid
		{Chars: -5, Real: 100, Dens: 1.5},    // corrupt: negative chars
		{Chars: 4000, Real: 0, Dens: 1.5},    // corrupt: zero real
		{Chars: 5000, Real: 1000, Dens: 99},  // corrupt: density out of clamp
	}}}
	d := NewDensityLedger(store)
	subs, ok := d.loadLocked("k")
	if !ok {
		t.Fatal("load should succeed (store returns no error)")
	}
	if len(subs) != 1 || len(subs[0].Anchors) != 1 {
		t.Errorf("corrupt rows should be skipped, got %+v", subs)
	}
}

type errDensityStore struct {
	fakeDensityStore
	err error
}

func (e *errDensityStore) LoadRaw(key string) ([]DensityObs, error) {
	if e.err != nil {
		return nil, e.err
	}
	return e.fakeDensityStore.LoadRaw(key)
}

// errStoreBoom is the static sentinel errDensityStore injects (err113: no
// dynamic errors in function bodies).
var errStoreBoom = errors.New("boom")

// A store error must not be cached as an empty view (which would serve "no
// history" for the rest of the run); the next access retries.
func TestLoadLockedErrorNotCached(t *testing.T) {
	store := &errDensityStore{err: errStoreBoom}
	d := NewDensityLedger(store)
	if subs, ok := d.loadLocked("k"); ok || len(subs) != 0 {
		t.Errorf("failed load should report failure and empty subs, got %v/%v", subs, ok)
	}
	// Recover the store: a retry must now load (the empty view was not cached).
	store.err = nil
	store.rows = map[string][]DensityObs{"k": {{Chars: 3000, Real: 2000, Dens: 1.5}}}
	if subs, ok := d.loadLocked("k"); !ok || len(subs) != 1 {
		t.Errorf("retry after recovery should load, got %v/%v", subs, ok)
	}
}
