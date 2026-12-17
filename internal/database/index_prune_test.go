package database

import (
	"testing"
)

// TestStartedAtIndexCreated pins that AutoMigrate creates an index on
// benchmark_runs.started_at — the run list's ORDER BY key. Without it every
// /api/runs page load sorts the whole table.
func TestStartedAtIndexCreated(t *testing.T) {
	if _, err := InitDB(t.TempDir(), "info"); err != nil {
		t.Fatalf("init db: %v", err)
	}
	var count int64
	if err := DB.Raw(`SELECT COUNT(*) FROM sqlite_master
		WHERE type='index' AND tbl_name='benchmark_runs' AND name LIKE '%started_at%'`).Scan(&count).Error; err != nil {
		t.Fatalf("query indexes: %v", err)
	}
	if count == 0 {
		t.Fatal("expected an index on benchmark_runs.started_at, found none")
	}
}

// TestPruneDensityObsKeepsNewestPerKey pins the append-only ledger's reclamation:
// PruneDensityObs keeps the newest keepPerKey rows per ledger_key and deletes
// older ones, so the table stays bounded across many runs while the read side
// (which materializes sub-tables from the surviving rows) stays correct.
func TestPruneDensityObsKeepsNewestPerKey(t *testing.T) {
	if _, err := InitDB(t.TempDir(), "info"); err != nil {
		t.Fatalf("init db: %v", err)
	}

	// 5 observations under key A, 3 under key B (ids interleave by insert order).
	for i := range 5 {
		if err := DB.Create(&DensityObsRow{
			LedgerKey: "A", Chars: float64(100 + i), Real: float64(50), Dens: 2, Source: "s", Seen: float64(i),
		}).Error; err != nil {
			t.Fatalf("insert A: %v", err)
		}
	}
	for i := range 3 {
		if err := DB.Create(&DensityObsRow{
			LedgerKey: "B", Chars: float64(200 + i), Real: float64(50), Dens: 4, Source: "s", Seen: float64(i),
		}).Error; err != nil {
			t.Fatalf("insert B: %v", err)
		}
	}

	if err := PruneDensityObs(3); err != nil {
		t.Fatalf("prune: %v", err)
	}

	// Key A: 5 rows -> keep newest 3. Key B: 3 rows -> all kept.
	var countA, countB int64
	DB.Raw(`SELECT COUNT(*) FROM density_obs WHERE ledger_key='A'`).Scan(&countA)
	DB.Raw(`SELECT COUNT(*) FROM density_obs WHERE ledger_key='B'`).Scan(&countB)
	if countA != 3 {
		t.Errorf("key A: kept %d rows, want 3", countA)
	}
	if countB != 3 {
		t.Errorf("key B: kept %d rows, want 3", countB)
	}

	// The survivors must be the NEWEST rows (highest ids), not the oldest:
	// key A had ids 1..5, keep=3 -> survivors are ids 3..5 (min == max-2).
	var minA, maxA int64
	DB.Raw(`SELECT MIN(id) FROM density_obs WHERE ledger_key='A'`).Scan(&minA)
	DB.Raw(`SELECT MAX(id) FROM density_obs WHERE ledger_key='A'`).Scan(&maxA)
	if minA != maxA-2 {
		t.Errorf("key A survivors are ids [%d..%d], want the 3 newest (min should be max-2)", minA, maxA)
	}
}

// TestPruneDensityObsNoOpWhenUnderCap pins that pruning below the keep count
// deletes nothing (the common case for a fresh or small ledger).
func TestPruneDensityObsNoOpWhenUnderCap(t *testing.T) {
	if _, err := InitDB(t.TempDir(), "info"); err != nil {
		t.Fatalf("init db: %v", err)
	}
	for i := range 2 {
		if err := DB.Create(&DensityObsRow{
			LedgerKey: "A", Chars: float64(i), Real: 1, Dens: 1, Source: "s", Seen: float64(i),
		}).Error; err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	if err := PruneDensityObs(10); err != nil {
		t.Fatalf("prune: %v", err)
	}
	var count int64
	DB.Raw(`SELECT COUNT(*) FROM density_obs`).Scan(&count)
	if count != 2 {
		t.Errorf("kept %d rows, want 2 (under cap, nothing to prune)", count)
	}
}
