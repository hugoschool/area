package models

import "time"

const (
	AuditActionUserDisable    = "user.disable"
	AuditActionUserEnable     = "user.enable"
	AuditActionUserRoleGrant  = "user.role_grant"
	AuditActionServiceDisable = "service.disable"
	AuditActionServiceEnable  = "service.enable"
)

type DisabledService struct {
	Service    string    `gorm:"primaryKey" json:"service"`
	DisabledAt time.Time `gorm:"not null" json:"disabled_at"`
	DisabledBy *int64    `json:"disabled_by,omitempty"`
}

func (DisabledService) TableName() string {
	return "disabled_services"
}

type AdminAuditLog struct {
	ID            int64          `gorm:"primaryKey" json:"id"`
	ActorUserID   int64          `gorm:"not null" json:"actor_user_id"`
	ActorUsername string         `gorm:"not null" json:"actor_username"`
	Action        string         `gorm:"not null" json:"action"`
	TargetType    string         `gorm:"not null" json:"target_type"`
	TargetID      string         `gorm:"not null" json:"target_id"`
	Details       map[string]any `gorm:"serializer:json;type:jsonb;not null" json:"details"`
	CreatedAt     time.Time      `json:"created_at"`
}

func (AdminAuditLog) TableName() string {
	return "admin_audit_logs"
}
