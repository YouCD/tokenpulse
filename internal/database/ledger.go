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
