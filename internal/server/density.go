package server

import (
	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
)

// densityStore persists bench density observations append-only in SQLite:
// every measured observation is one INSERT (no read-modify-write), so two
// runs closing at the same instant cannot lose each other's rows; sub-tables
// and anchors are materialized from the rows on the read side.
type densityStore struct{}

func (densityStore) LoadRaw(key string) ([]bench.DensityObs, error) {
	var rows []database.DensityObsRow
	if err := database.DB.Where("ledger_key = ?", key).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]bench.DensityObs, 0, len(rows))
	for _, r := range rows {
		out = append(out, bench.DensityObs{
			Chars: r.Chars, Real: r.Real, Dens: r.Dens, Source: r.Source, Seen: r.Seen, Tier: r.Tier,
		})
	}
	return out, nil
}

func (densityStore) Append(key string, o bench.DensityObs) error {
	return database.DB.Create(&database.DensityObsRow{
		LedgerKey: key, Chars: o.Chars, Real: o.Real, Dens: o.Dens,
		Source: o.Source, Seen: o.Seen, Tier: o.Tier,
	}).Error
}
