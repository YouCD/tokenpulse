package database

import (
	"time"
)

// Provider represents a provider configuration in the database
type Provider struct {
	ID         uint      `gorm:"primaryKey"`
	ProviderID string    `gorm:"uniqueIndex;size:100;not null"`
	Name       string    `gorm:"size:200;not null"`
	Kind       string    `gorm:"size:50;not null;default:'openai'"`
	BaseURL    string    `gorm:"size:500;not null"`
	APIKey     string    `gorm:"size:200"`
	Models     string    `gorm:"type:text"`              // JSON array of model names
	Status     string    `gorm:"size:20;default:'idle'"` // idle, loading, ready, error
	Err        string    `gorm:"type:text"`
	CreatedAt  time.Time `gorm:"autoCreateTime"`
	UpdatedAt  time.Time `gorm:"autoUpdateTime"`
}

// TableName specifies the table name for the Provider model
func (Provider) TableName() string {
	return "providers"
}
