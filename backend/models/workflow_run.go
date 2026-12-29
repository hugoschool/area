package models

import (
	"fmt"
	"time"
)

const (
	RunPending   = "pending"
	RunRunning   = "running"
	RunSucceeded = "succeeded"
	RunFailed    = "failed"

	StepSucceeded = "succeeded"
	StepFailed    = "failed"
	StepSkipped   = "skipped"
)

type WorkflowRun struct {
	ID             int64          `gorm:"primaryKey" json:"id"`
	WorkflowID     int64          `gorm:"not null;index" json:"workflow_id"`
	TriggerNodeID  *int64         `json:"trigger_node_id,omitempty"`
	TriggerSource  string         `gorm:"not null" json:"trigger_source"`
	EventKey       string         `gorm:"not null;default:''" json:"event_key"`
	Payload        map[string]any `gorm:"serializer:json;type:jsonb;not null" json:"payload"`
	Status         string         `gorm:"not null;default:'pending'" json:"status"`
	Error          string         `gorm:"not null;default:''" json:"error"`
	WorkerID       string         `gorm:"not null;default:''" json:"-"`
	LeaseExpiresAt *time.Time     `json:"-"`
	StartedAt      *time.Time     `json:"started_at,omitempty"`
	FinishedAt     *time.Time     `json:"finished_at,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
}

func (WorkflowRun) TableName() string {
	return "workflow_runs"
}

type WorkflowRunStep struct {
	ID         int64          `gorm:"primaryKey" json:"id"`
	RunID      int64          `gorm:"not null;index" json:"run_id"`
	NodeID     *int64         `json:"node_id,omitempty"`
	NodeRef    string         `gorm:"not null" json:"node_ref"`
	Kind       string         `gorm:"not null" json:"kind"`
	Service    string         `gorm:"not null" json:"service"`
	Name       string         `gorm:"not null" json:"name"`
	Status     string         `gorm:"not null" json:"status"`
	Output     map[string]any `gorm:"serializer:json;type:jsonb;not null" json:"output"`
	Error      string         `gorm:"not null;default:''" json:"error"`
	StartedAt  time.Time      `json:"started_at"`
	FinishedAt *time.Time     `json:"finished_at,omitempty"`
}

func (WorkflowRunStep) TableName() string {
	return "workflow_run_steps"
}

type WorkflowEventKey struct {
	WorkflowID  int64     `gorm:"primaryKey" json:"workflow_id"`
	NodeID      int64     `gorm:"primaryKey" json:"node_id"`
	EventKey    string    `gorm:"primaryKey" json:"event_key"`
	FirstSeenAt time.Time `json:"first_seen_at"`
}

func (WorkflowEventKey) TableName() string {
	return "workflow_event_keys"
}

type WorkflowTriggerState struct {
	WorkflowID int64          `gorm:"primaryKey" json:"workflow_id"`
	NodeID     int64          `gorm:"primaryKey" json:"node_id"`
	Cursor     map[string]any `gorm:"serializer:json;type:jsonb;not null" json:"cursor"`
	NextRunAt  *time.Time     `json:"next_run_at,omitempty"`
	LastRunAt  *time.Time     `json:"last_run_at,omitempty"`
}

func (WorkflowTriggerState) TableName() string {
	return "workflow_trigger_states"
}

type WorkflowWebhookToken struct {
	WorkflowID int64     `gorm:"primaryKey" json:"workflow_id"`
	NodeID     int64     `gorm:"not null" json:"node_id"`
	Token      string    `gorm:"not null;uniqueIndex" json:"token"`
	CreatedAt  time.Time `json:"created_at"`
}

func (WorkflowWebhookToken) TableName() string {
	return "workflow_webhook_tokens"
}

// WorkflowProviderCursor stores a provider-specific polling cursor per linked
// account and resource. It never contains OAuth tokens or other credentials.
type WorkflowProviderCursor struct {
	Provider  string         `gorm:"primaryKey" json:"provider"`
	AccountID int64          `gorm:"primaryKey" json:"account_id"`
	Resource  string         `gorm:"primaryKey" json:"resource"`
	Cursor    map[string]any `gorm:"serializer:json;type:jsonb;not null" json:"cursor"`
	UpdatedAt time.Time      `json:"updated_at"`
}

func (WorkflowProviderCursor) TableName() string {
	return "workflow_provider_cursors"
}

type WorkflowProviderWebhook struct {
	WorkflowID int64          `gorm:"primaryKey" json:"workflow_id"`
	NodeID     int64          `gorm:"not null" json:"node_id"`
	Provider   string         `gorm:"not null;index" json:"provider"`
	Token      string         `gorm:"not null;uniqueIndex" json:"-"`
	Secret     string         `gorm:"not null" json:"-"`
	Metadata   map[string]any `gorm:"serializer:json;type:text;not null" json:"-"`
	CreatedAt  time.Time      `json:"created_at"`
}

func (WorkflowProviderWebhook) TableName() string {
	return "workflow_provider_webhooks"
}

// String redacts webhook credentials when a registration is formatted in logs.
func (w WorkflowProviderWebhook) String() string {
	return fmt.Sprintf("WorkflowProviderWebhook{WorkflowID:%d NodeID:%d Provider:%s}",
		w.WorkflowID, w.NodeID, w.Provider)
}
