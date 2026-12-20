package workflow

import (
	"context"
	"time"

	"github.com/hugoschool/area/backend/models"
)

type Event struct {
	Payload    map[string]any
	ReceivedAt time.Time
	EventKey   string
	Source     string
}

// AccountCredentials is passed to handlers for nodes with a linked account.
// It is never serialized and must not be copied into step outputs or errors.
type AccountCredentials struct {
	ID          int64
	Provider    string
	AccessToken string
}

type NodeContext struct {
	UserID     int64
	WorkflowID int64
	RunID      int64
	Node       models.WorkflowNode
	Event      Event
	Data       map[string]map[string]any
	Now        func() time.Time
	Account    *AccountCredentials
}

type WebhookRequest struct {
	Node    models.WorkflowNode
	Event   string
	Payload map[string]any
}

type WebhookEvent struct {
	EventKey string
	Payload  map[string]any
}

type WebhookHandler interface {
	Handle(ctx context.Context, request WebhookRequest) ([]WebhookEvent, error)
}

type WebhookProvisionRequest struct {
	AccountToken  string
	PublicBaseURL string
	Repo          string
	Trigger       string
	URL           string
	Secret        string
	HookID        int64
	Active        bool
}

type WebhookProvisioner interface {
	CreateWebhook(ctx context.Context, request WebhookProvisionRequest) (int64, error)
	UpdateWebhook(ctx context.Context, request WebhookProvisionRequest) error
	DeleteWebhook(ctx context.Context, request WebhookProvisionRequest) error
}

type ConditionHandler interface {
	Evaluate(ctx context.Context, node NodeContext) (bool, error)
}

type ReactionHandler interface {
	Execute(ctx context.Context, node NodeContext) (map[string]any, error)
}

type ConditionFunc func(ctx context.Context, node NodeContext) (bool, error)

func (f ConditionFunc) Evaluate(ctx context.Context, node NodeContext) (bool, error) {
	return f(ctx, node)
}

type WebhookFunc func(ctx context.Context, request WebhookRequest) ([]WebhookEvent, error)

func (f WebhookFunc) Handle(ctx context.Context, request WebhookRequest) ([]WebhookEvent, error) {
	return f(ctx, request)
}

type ReactionFunc func(ctx context.Context, node NodeContext) (map[string]any, error)

func (f ReactionFunc) Execute(ctx context.Context, node NodeContext) (map[string]any, error) {
	return f(ctx, node)
}
