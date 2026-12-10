package database

import (
	"time"
)

// RunGroup is a user-defined grouping of benchmark runs.
// RunIDs stores a JSON array of run ids (a run may belong to
// multiple groups, matching the frontend semantics).
type RunGroup struct {
	ID        string    `gorm:"primaryKey;size:100" json:"id"`
	Name      string    `gorm:"size:200;not null" json:"name"`
	RunIDs    string    `gorm:"type:text" json:"run_ids"` // JSON array of run ids
	CreatedAt time.Time `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt time.Time `gorm:"autoUpdateTime" json:"updated_at"`
}

// TableName specifies the table name for the RunGroup model
func (RunGroup) TableName() string {
	return "run_groups"
}
