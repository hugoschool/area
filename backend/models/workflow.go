package models

import "time"

type Workflow struct {
	ID        int64     `gorm:"primaryKey" json:"id"`
	UserID    int64     `gorm:"not null;index" json:"user_id"`
	Name      string    `gorm:"not null" json:"name"`
	Enabled   bool      `gorm:"not null;default:true" json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (Workflow) TableName() string {
	return "workflows"
}

type WorkflowNode struct {
	ID         int64          `gorm:"primaryKey" json:"id"`
	WorkflowID int64          `gorm:"not null;index" json:"workflow_id"`
	NodeRef    string         `gorm:"column:node_ref;not null" json:"ref"`
	Kind       string         `gorm:"not null" json:"kind"`
	Service    string         `gorm:"not null" json:"service"`
	Name       string         `gorm:"not null" json:"name"`
	Params     map[string]any `gorm:"serializer:json;type:jsonb;not null" json:"params"`
	PositionX  float64        `gorm:"column:position_x;not null;default:0" json:"-"`
	PositionY  float64        `gorm:"column:position_y;not null;default:0" json:"-"`
	AccountID  *int64         `gorm:"column:account_id" json:"account_id,omitempty"`
}

func (WorkflowNode) TableName() string {
	return "workflow_nodes"
}

type WorkflowEdge struct {
	ID           int64  `gorm:"primaryKey" json:"id"`
	WorkflowID   int64  `gorm:"not null;index" json:"workflow_id"`
	SourceNodeID int64  `gorm:"not null" json:"source_node_id"`
	TargetNodeID int64  `gorm:"not null" json:"target_node_id"`
	Branch       string `gorm:"not null;default:''" json:"branch"`
}

func (WorkflowEdge) TableName() string {
	return "workflow_edges"
}
