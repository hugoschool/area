package workflow

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hugoschool/area/backend/models"
)

const (
	runTimeout  = 10 * time.Minute
	stepTimeout = 2 * time.Minute
	maxSteps    = 1000
)

type StepRecorder interface {
	AddStep(ctx context.Context, step *models.WorkflowRunStep) error
}

type ExecutionInput struct {
	WorkflowID    int64
	RunID         int64
	UserID        int64
	TriggerNodeID int64
	Event         Event
	Graph         *Graph
}

type AccountResolver interface {
	AccessToken(ctx context.Context, userID, accountID int64, provider string) (string, error)
}

type EngineOption func(*Engine)

func WithAccountResolver(resolver AccountResolver) EngineOption {
	return func(engine *Engine) {
		engine.accounts = resolver
	}
}

type Engine struct {
	catalog  *Catalog
	now      func() time.Time
	accounts AccountResolver
}

func NewEngine(catalog *Catalog, options ...EngineOption) *Engine {
	engine := &Engine{
		catalog: catalog,
		now:     time.Now,
	}
	for _, option := range options {
		option(engine)
	}
	return engine
}

func (e *Engine) Execute(ctx context.Context, input ExecutionInput, recorder StepRecorder) error {
	if input.Graph == nil {
		return errors.New("workflow: no graph")
	}
	if recorder == nil {
		return errors.New("workflow: no step recorder")
	}

	trigger, ok := input.Graph.NodeByID(input.TriggerNodeID)
	if !ok || trigger.Kind != KindAction {
		return errors.New("workflow: trigger node not found")
	}

	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	data := map[string]map[string]any{
		TriggerRef: cloneMap(input.Event.Payload),
	}

	edges := input.Graph.Outgoing(trigger.ID)
	if len(edges) != 1 {
		return fmt.Errorf("workflow: trigger %q has %d outgoing edges", trigger.NodeRef, len(edges))
	}

	currentID := edges[0].TargetNodeID
	for steps := 0; currentID != 0; steps++ {
		if steps >= maxSteps {
			return errors.New("workflow: maximum step count reached")
		}

		node, ok := input.Graph.NodeByID(currentID)
		if !ok {
			return errors.New("workflow: edge points to a missing node")
		}
		if node.Kind == KindAction {
			return errors.New("workflow: encountered a second action node")
		}

		started := e.now()
		var output map[string]any
		var stepErr error

		switch node.Kind {
		case KindCondition:
			result, err := e.evaluateCondition(ctx, input, *node, data)
			output = map[string]any{"result": result}
			stepErr = err
		case KindReaction:
			output, stepErr = e.executeReaction(ctx, input, *node, data)
			if output == nil {
				output = map[string]any{}
			}
		default:
			stepErr = fmt.Errorf("workflow: unknown node kind %q", node.Kind)
		}

		step := &models.WorkflowRunStep{
			RunID:     input.RunID,
			NodeID:    &node.ID,
			NodeRef:   node.NodeRef,
			Kind:      node.Kind,
			Service:   node.Service,
			Name:      node.Name,
			Status:    models.StepSucceeded,
			Output:    output,
			StartedAt: started,
		}
		if stepErr != nil {
			step.Status = models.StepFailed
			step.Error = stepErr.Error()
		}
		finished := e.now()
		step.FinishedAt = &finished

		if err := recorder.AddStep(ctx, step); err != nil {
			return fmt.Errorf("workflow: recording step %q: %w", node.NodeRef, err)
		}

		if stepErr != nil {
			return fmt.Errorf("node %q: %w", node.NodeRef, stepErr)
		}

		if output != nil {
			data[node.NodeRef] = output
		}

		nextEdges := input.Graph.Outgoing(node.ID)
		switch node.Kind {
		case KindCondition:
			branch := BranchFalse
			if result, _ := output["result"].(bool); result {
				branch = BranchTrue
			}
			nextEdges = edgesForBranch(nextEdges, branch)
			if len(nextEdges) != 1 {
				return fmt.Errorf("workflow: condition %q has %d edges for branch %s", node.NodeRef, len(nextEdges), branch)
			}
		default:
			if len(nextEdges) > 1 {
				return fmt.Errorf("workflow: node %q has %d outgoing edges", node.NodeRef, len(nextEdges))
			}
		}

		if len(nextEdges) == 0 {
			currentID = 0
			continue
		}
		currentID = nextEdges[0].TargetNodeID
	}

	return nil
}

func (e *Engine) evaluateCondition(ctx context.Context, input ExecutionInput, node models.WorkflowNode, data map[string]map[string]any) (bool, error) {
	handler, ok := e.catalog.ConditionHandler(node.Service, node.Name)
	if !ok {
		return false, fmt.Errorf("workflow: no handler for condition %s/%s", node.Service, node.Name)
	}

	params, err := RenderParams(data, node.Params, "path")
	if err != nil {
		return false, err
	}
	node.Params = params

	stepCtx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()

	account, err := e.resolveAccount(stepCtx, input, node)
	if err != nil {
		return false, err
	}

	return safeCondition(stepCtx, handler, NodeContext{
		UserID:     input.UserID,
		WorkflowID: input.WorkflowID,
		RunID:      input.RunID,
		Node:       node,
		Event:      input.Event,
		Data:       data,
		Now:        e.now,
		Account:    account,
	})
}

func (e *Engine) executeReaction(ctx context.Context, input ExecutionInput, node models.WorkflowNode, data map[string]map[string]any) (map[string]any, error) {
	handler, ok := e.catalog.ReactionHandler(node.Service, node.Name)
	if !ok {
		return nil, fmt.Errorf("workflow: no handler for reaction %s/%s", node.Service, node.Name)
	}

	params, err := RenderParams(data, node.Params)
	if err != nil {
		return nil, err
	}
	node.Params = params

	stepCtx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()

	account, err := e.resolveAccount(stepCtx, input, node)
	if err != nil {
		return nil, err
	}

	return safeReaction(stepCtx, handler, NodeContext{
		UserID:     input.UserID,
		WorkflowID: input.WorkflowID,
		RunID:      input.RunID,
		Node:       node,
		Event:      input.Event,
		Data:       data,
		Now:        e.now,
		Account:    account,
	})
}

func (e *Engine) requiresAccount(node models.WorkflowNode) bool {
	switch node.Kind {
	case KindReaction:
		def, ok := e.catalog.Reaction(node.Service, node.Name)
		return ok && def.RequiresAccount
	default:
		return false
	}
}

func (e *Engine) resolveAccount(ctx context.Context, input ExecutionInput, node models.WorkflowNode) (*AccountCredentials, error) {
	if node.AccountID == nil {
		if !e.requiresAccount(node) {
			return nil, nil
		}
		if e.accounts == nil {
			return nil, errors.New("workflow: account resolver is not configured")
		}
		resolver, ok := e.accounts.(interface {
			AccountForService(ctx context.Context, userID int64, service string) (models.OAuthAccount, error)
		})
		if !ok {
			return nil, errors.New("workflow: account resolver cannot resolve linked accounts")
		}
		account, err := resolver.AccountForService(ctx, input.UserID, node.Service)
		if err != nil {
			return nil, fmt.Errorf("workflow: resolving account for %s/%s: %w", node.Service, node.Name, err)
		}
		token, err := e.accounts.AccessToken(ctx, input.UserID, account.ID, node.Service)
		if err != nil {
			return nil, fmt.Errorf("workflow: resolving account for %s/%s: %w", node.Service, node.Name, err)
		}
		return &AccountCredentials{
			ID:          account.ID,
			Provider:    node.Service,
			AccessToken: token,
		}, nil
	}
	if e.accounts == nil {
		return nil, errors.New("workflow: account resolver is not configured")
	}
	token, err := e.accounts.AccessToken(ctx, input.UserID, *node.AccountID, node.Service)
	if err != nil {
		return nil, fmt.Errorf("workflow: resolving account for %s/%s: %w", node.Service, node.Name, err)
	}
	return &AccountCredentials{
		ID:          *node.AccountID,
		Provider:    node.Service,
		AccessToken: token,
	}, nil
}

func safeCondition(ctx context.Context, handler ConditionHandler, node NodeContext) (result bool, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("condition panicked: %v", recovered)
		}
	}()
	return handler.Evaluate(ctx, node)
}

func safeReaction(ctx context.Context, handler ReactionHandler, node NodeContext) (output map[string]any, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("reaction panicked: %v", recovered)
		}
	}()
	return handler.Execute(ctx, node)
}

func edgesForBranch(edges []models.WorkflowEdge, branch string) []models.WorkflowEdge {
	out := make([]models.WorkflowEdge, 0, len(edges))
	for _, edge := range edges {
		if edge.Branch == branch {
			out = append(out, edge)
		}
	}
	return out
}

func cloneMap(input map[string]any) map[string]any {
	if input == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(input))
	for key, value := range input {
		out[key] = value
	}
	return out
}
