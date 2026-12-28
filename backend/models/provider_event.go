package models

import "time"

// ProviderEventOutbox stores provider events that arrived from a long-lived
// source and have not yet been dispatched to workflows. Rows are claimed with
// leases by outbox workers and deleted after successful dispatch.
type ProviderEventOutbox struct {
	ID              int64          `gorm:"primaryKey" json:"id"`
	Service         string         `gorm:"not null" json:"service"`
	TargetUserID    *int64         `gorm:"column:target_user_id;index" json:"target_user_id,omitempty"`
	TargetAccountID *int64         `gorm:"column:target_account_id;index" json:"target_account_id,omitempty"`
	Event           string         `gorm:"not null" json:"event"`
	Occurrence      string         `gorm:"not null;default:''" json:"occurrence"`
	Payload         map[string]any `gorm:"serializer:json;type:jsonb;not null" json:"payload"`
	ReceivedAt      time.Time      `gorm:"not null" json:"received_at"`
	Attempts        int            `gorm:"not null;default:0" json:"attempts"`
	AvailableAt     time.Time      `gorm:"not null" json:"available_at"`
	ClaimedBy       string         `gorm:"not null;default:''" json:"claimed_by"`
	LeaseExpiresAt  *time.Time     `json:"lease_expires_at,omitempty"`
	LastError       string         `gorm:"not null;default:''" json:"last_error"`
	CreatedAt       time.Time      `gorm:"not null" json:"created_at"`
}

func (ProviderEventOutbox) TableName() string {
	return "workflow_provider_event_outbox"
}
