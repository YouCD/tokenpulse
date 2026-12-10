package database

import (
	"time"
)

// DensityLedger represents a density ledger entry
type DensityLedger struct {
	ID        uint   `gorm:"primaryKey"`
	LedgerKey string `gorm:"index;size:200;not null"` // model|scenario@fingerprint

	// Ledger data
	Version   int       `gorm:"default:2"`
	UpdatedAt time.Time `gorm:"autoUpdateTime"`

	CreatedAt time.Time `gorm:"autoCreateTime"`

	// Relationships
	Anchors []DensityLedgerAnchor `gorm:"foreignKey:LedgerID"`
}

// TableName specifies the table name for DensityLedger
func (DensityLedger) TableName() string {
	return "density_ledgers"
}

// DensityLedgerAnchor represents a single anchor point in a density ledger
type DensityLedgerAnchor struct {
	ID       uint `gorm:"primaryKey"`
	LedgerID uint `gorm:"index;not null"`

	// Anchor data
	ContextLength  float64 `gorm:"not null"` // Context length in tokens
	Density        float64 `gorm:"not null"` // Chars per token
	RealTokens     int     `gorm:"default:0"`
	ExpectedTokens int     `gorm:"default:0"`
	Deviation      float64 `gorm:"default:0"`

	// Metadata
	UpdatedAt time.Time `gorm:"autoUpdateTime"`

	CreatedAt time.Time `gorm:"autoCreateTime"`

	// Relationships
	Ledger DensityLedger `gorm:"foreignKey:LedgerID"`
}

// TableName specifies the table name for DensityLedgerAnchor
func (DensityLedgerAnchor) TableName() string {
	return "density_ledger_anchors"
}

// SaveLedger saves a density ledger to the database
func SaveLedger(ledger *DensityLedger) error {
	return DB.Save(ledger).Error
}

// GetLedger retrieves a density ledger by key
func GetLedger(key string) (*DensityLedger, error) {
	var ledger DensityLedger
	err := DB.Where("ledger_key = ?", key).Preload("Anchors").First(&ledger).Error
	if err != nil {
		return nil, err
	}
	return &ledger, nil
}

// ListLedgers lists all density ledgers
func ListLedgers() ([]DensityLedger, error) {
	var ledgers []DensityLedger
	err := DB.Preload("Anchors").Find(&ledgers).Error
	return ledgers, err
}

// SaveAnchor saves a density ledger anchor
func SaveAnchor(anchor *DensityLedgerAnchor) error {
	return DB.Save(anchor).Error
}

// GetAnchors retrieves all anchors for a ledger
func GetAnchors(ledgerID uint) ([]DensityLedgerAnchor, error) {
	var anchors []DensityLedgerAnchor
	err := DB.Where("ledger_id = ?", ledgerID).Find(&anchors).Error
	return anchors, err
}
