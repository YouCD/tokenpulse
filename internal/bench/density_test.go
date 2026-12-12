package bench

import (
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
	for i := 0; i < DensityLedgerMaxSubtables+1; i++ {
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
