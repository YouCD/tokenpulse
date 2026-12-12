package server

import (
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
)

// TestDensityStoreConcurrentAppend pins the append-only concurrency contract
// against a real file-backed SQLite (not :memory:, whose single connection
// would hide write contention): two goroutines appending simultaneously must
// lose no rows, which is exactly the guarantee the old load-merge-save
// replay model could not give.
func TestDensityStoreConcurrentAppend(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/ledger.db"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open temp sqlite: %v", err)
	}
	if err := db.AutoMigrate(&database.DensityObsRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	old := database.DB
	database.DB = db
	defer func() { database.DB = old }()

	store := densityStore{}
	const per = 50
	var wg sync.WaitGroup
	for g := 0; g < 2; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < per; i++ {
				if err := store.Append("k|s@fp", bench.DensityObs{
					Chars: float64(1000 + i), Real: float64(700 + i),
					Dens: 1.4, Source: "gw", Seen: float64(i),
				}); err != nil {
					t.Errorf("append: %v", err)
					return
				}
			}
		}(g)
	}
	wg.Wait()

	rows, err := store.LoadRaw("k|s@fp")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(rows) != 2*per {
		t.Fatalf("concurrent appends lost rows: got %d, want %d", len(rows), 2*per)
	}
}
