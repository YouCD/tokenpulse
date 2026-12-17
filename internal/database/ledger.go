package database

// DensityObsRow is one append-only density observation (bench.DensityObs
// persisted): writers INSERT rows only; sub-tables and piecewise anchors are
// materialized on the read side (bench.DensityLedger), so concurrent runs can
// never clobber each other's observations. The legacy `density_ledgers`
// sub-table table is retired (empty shell under the add-columns-only
// migration convention).
type DensityObsRow struct {
	ID        int64  `gorm:"primaryKey;autoIncrement"`
	LedgerKey string `gorm:"index"` // model|scenario@corpus-fingerprint
	Chars     float64
	Real      float64
	Dens      float64
	Source    string
	Seen      float64
	// Tier is the scenario tier (prompt label) the observation measured; 0 on
	// legacy rows written before tier attribution existed. Tier-tagged rows let
	// corrections use a tier's own build history instead of cross-tier mixing.
	Tier int `gorm:"default:0"`
}

// TableName specifies the table name for DensityObsRow
func (DensityObsRow) TableName() string {
	return "density_obs"
}

// DensityPruneKeepPerKey bounds the append-only ledger: the read side
// materializes sub-tables from these rows, and a sub-table keeps at most
// DensityLedgerMaxPoints anchors (max DensityLedgerMaxSubtables per key), so a
// generous per-key keep count reproduces the materialized view exactly while
// capping unbounded growth across many runs.
const DensityPruneKeepPerKey = 2000

// PruneDensityObs deletes older observations, keeping the newest
// keepPerKey rows per ledger_key. The ledger is append-only by design (no
// read-modify-write), so pruning is the only reclamation path; it is safe
// because the materialized sub-tables are rebuilt from the surviving rows on
// every load. Called once per run settle.
func PruneDensityObs(keepPerKey int) error {
	return DB.Exec(`
		DELETE FROM density_obs
		WHERE id NOT IN (
			SELECT id FROM (
				SELECT id, ROW_NUMBER() OVER (PARTITION BY ledger_key ORDER BY id DESC) AS rn
				FROM density_obs
			) WHERE rn <= ?
		)`, keepPerKey).Error
}
