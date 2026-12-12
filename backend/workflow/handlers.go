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

type NodeContext struct {
	UserID     int64
	WorkflowID int64
	RunID      int64
	Node       models.WorkflowNode
	Event      Event
	Data       map[string]map[string]any
	Now        func() time.Time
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

type ReactionFunc func(ctx context.Context, node NodeContext) (map[string]any, error)

func (f ReactionFunc) Execute(ctx context.Context, node NodeContext) (map[string]any, error) {
	return f(ctx, node)
}
