package workflow

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hugoschool/area/backend/models"
)

func engineTestCatalog() *Catalog {
	catalog := NewCatalog()
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	must(catalog.RegisterAction(ActionDefinition{Service: "test", Name: "start", DisplayName: "Start", Trigger: TriggerWebhook, Publishes: []Publish{{Key: "ok", Type: PublishString}}}))
	must(catalog.RegisterCondition(ConditionDefinition{
		Service: "test", Name: "cond", DisplayName: "Cond",
		Params:    []Param{{Key: "value", Type: ParamString}},
		Publishes: []Publish{{Key: "result", Type: PublishBoolean}},
	}, ConditionFunc(func(_ context.Context, node NodeContext) (bool, error) {
		return node.Node.Params["value"] == "true", nil
	})))
	must(catalog.RegisterReaction(ReactionDefinition{
		Service: "test", Name: "react", DisplayName: "React",
		Params:    []Param{{Key: "value", Type: ParamText}},
		Publishes: []Publish{{Key: "out", Type: PublishString}},
	}, ReactionFunc(func(_ context.Context, node NodeContext) (map[string]any, error) {
		return map[string]any{"out": node.Node.Params["value"]}, nil
	})))
	return catalog
}

func engineGraph(nodes []models.WorkflowNode, edges []models.WorkflowEdge) *Graph {
	for i := range nodes {
		if nodes[i].Params == nil {
			nodes[i].Params = map[string]any{}
		}
	}
	return NewGraph(models.Workflow{ID: 1, Name: "test"}, nodes, edges)
}

func TestEngineExecutionErrorBranches(t *testing.T) {
	engine := NewEngine(engineTestCatalog())
	recorder := &testStepRecorder{}
	trigger := models.WorkflowNode{ID: 1, NodeRef: "trigger", Kind: KindAction, Service: "test", Name: "start"}
	if err := engine.Execute(context.Background(), ExecutionInput{}, recorder); err == nil {
		t.Fatal("expected nil graph error")
	}
	if err := engine.Execute(context.Background(), ExecutionInput{Graph: engineGraph(nil, nil)}, nil); err == nil {
		t.Fatal("expected nil recorder error")
	}
	if err := engine.Execute(context.Background(), ExecutionInput{Graph: engineGraph([]models.WorkflowNode{trigger}, nil), TriggerNodeID: 99}, recorder); err == nil {
		t.Fatal("expected missing trigger error")
	}
	if err := engine.Execute(context.Background(), ExecutionInput{Graph: engineGraph([]models.WorkflowNode{trigger}, nil), TriggerNodeID: 1}, recorder); err == nil || !strings.Contains(err.Error(), "outgoing edges") {
		t.Fatalf("expected trigger edge count error, got %v", err)
	}
	// Edge to missing node.
	graph := engineGraph([]models.WorkflowNode{trigger}, []models.WorkflowEdge{{ID: 1, SourceNodeID: 1, TargetNodeID: 999}})
	if err := engine.Execute(context.Background(), ExecutionInput{Graph: graph, TriggerNodeID: 1}, recorder); err == nil || !strings.Contains(err.Error(), "missing node") {
		t.Fatalf("expected missing node error, got %v", err)
	}
	// Second action.
	action2 := models.WorkflowNode{ID: 2, NodeRef: "node_2", Kind: KindAction, Service: "test", Name: "start"}
	graph = engineGraph([]models.WorkflowNode{trigger, action2}, []models.WorkflowEdge{{ID: 1, SourceNodeID: 1, TargetNodeID: 2}})
	if err := engine.Execute(context.Background(), ExecutionInput{Graph: graph, TriggerNodeID: 1}, recorder); err == nil || !strings.Contains(err.Error(), "second action") {
		t.Fatalf("expected second action error, got %v", err)
	}
	// Unknown node kind.
	unknown := models.WorkflowNode{ID: 2, NodeRef: "node_2", Kind: "weird", Service: "test", Name: "x"}
	graph = engineGraph([]models.WorkflowNode{trigger, unknown}, []models.WorkflowEdge{{ID: 1, SourceNodeID: 1, TargetNodeID: 2}})
	if err := engine.Execute(context.Background(), ExecutionInput{Graph: graph, TriggerNodeID: 1}, recorder); err == nil || !strings.Contains(err.Error(), "unknown node kind") {
		t.Fatalf("expected unknown kind error, got %v", err)
	}
	// Condition with missing branch edge.
	condNode := models.WorkflowNode{ID: 2, NodeRef: "node_2", Kind: KindCondition, Service: "test", Name: "cond", Params: map[string]any{"value": "true"}}
	reactNode := models.WorkflowNode{ID: 3, NodeRef: "node_3", Kind: KindReaction, Service: "test", Name: "react"}
	graph = engineGraph([]models.WorkflowNode{trigger, condNode, reactNode}, []models.WorkflowEdge{
		{ID: 1, SourceNodeID: 1, TargetNodeID: 2},
		{ID: 2, SourceNodeID: 2, TargetNodeID: 3, Branch: BranchFalse},
	})
	if err := engine.Execute(context.Background(), ExecutionInput{Graph: graph, TriggerNodeID: 1}, recorder); err == nil || !strings.Contains(err.Error(), "condition") {
		t.Fatalf("expected condition branch error, got %v", err)
	}
	// Reaction with two outgoing edges.
	reactNode2 := models.WorkflowNode{ID: 2, NodeRef: "node_2", Kind: KindReaction, Service: "test", Name: "react"}
	reactNode3 := models.WorkflowNode{ID: 3, NodeRef: "node_3", Kind: KindReaction, Service: "test", Name: "react"}
	graph = engineGraph([]models.WorkflowNode{trigger, reactNode2, reactNode3}, []models.WorkflowEdge{
		{ID: 1, SourceNodeID: 1, TargetNodeID: 2},
		{ID: 2, SourceNodeID: 2, TargetNodeID: 3},
		{ID: 3, SourceNodeID: 2, TargetNodeID: 3},
	})
	if err := engine.Execute(context.Background(), ExecutionInput{Graph: graph, TriggerNodeID: 1}, recorder); err == nil || !strings.Contains(err.Error(), "outgoing edges") {
		t.Fatalf("expected reaction outgoing edge error, got %v", err)
	}
	// Step recording error.
	reactNodeID2 := models.WorkflowNode{ID: 2, NodeRef: "node_2", Kind: KindReaction, Service: "test", Name: "react"}
	graph = engineGraph([]models.WorkflowNode{trigger, reactNodeID2}, []models.WorkflowEdge{{ID: 1, SourceNodeID: 1, TargetNodeID: 2}})
	if err := engine.Execute(context.Background(), ExecutionInput{Graph: graph, TriggerNodeID: 1}, failingRecorder{}); err == nil || !strings.Contains(err.Error(), "recording step") {
		t.Fatalf("expected recording error, got %v", err)
	}
	// Maximum step count reached via self-loop reaction.
	selfGraph := engineGraph([]models.WorkflowNode{trigger, reactNodeID2}, []models.WorkflowEdge{
		{ID: 1, SourceNodeID: 1, TargetNodeID: 2},
		{ID: 2, SourceNodeID: 2, TargetNodeID: 2},
	})
	if err := engine.Execute(context.Background(), ExecutionInput{Graph: selfGraph, TriggerNodeID: 1}, &testStepRecorder{}); err == nil || !strings.Contains(err.Error(), "maximum step count") {
		t.Fatalf("expected maximum steps error, got %v", err)
	}
}

type failingRecorder struct{}

func (failingRecorder) AddStep(context.Context, *models.WorkflowRunStep) error {
	return errors.New("recorder failed")
}

func TestEngineHandlerAndAccountErrorBranches(t *testing.T) {
	ctx := context.Background()
	engine := NewEngine(engineTestCatalog())
	input := ExecutionInput{UserID: 1, RunID: 2, WorkflowID: 3}

	// Missing handlers.
	if _, err := engine.evaluateCondition(ctx, input, models.WorkflowNode{Service: "missing", Name: "cond"}, nil); err == nil {
		t.Fatal("expected missing condition handler error")
	}
	if _, err := engine.executeReaction(ctx, input, models.WorkflowNode{Service: "missing", Name: "react"}, nil); err == nil {
		t.Fatal("expected missing reaction handler error")
	}
	// Invalid templates fail parameter rendering.
	if _, err := engine.evaluateCondition(ctx, input, models.WorkflowNode{Service: "test", Name: "cond", Params: map[string]any{"value": "{{ bad path }}"}}, nil); err == nil {
		t.Fatal("expected condition render error")
	}
	if _, err := engine.executeReaction(ctx, input, models.WorkflowNode{Service: "test", Name: "react", Params: map[string]any{"value": "{{ bad path }}"}}, nil); err == nil {
		t.Fatal("expected reaction render error")
	}
	// Resolver missing or returning an error.
	reactNode := models.WorkflowNode{Kind: KindReaction, Service: "test", Name: "react", AccountID: int64Ptr(5)}
	if _, err := engine.executeReaction(ctx, input, reactNode, nil); err == nil {
		t.Fatal("expected missing resolver error")
	}
	engine.accounts = failingAccountResolver{}
	if _, err := engine.executeReaction(ctx, input, reactNode, nil); err == nil {
		t.Fatal("expected resolver error")
	}
	if _, err := engine.evaluateCondition(ctx, input, models.WorkflowNode{Kind: KindCondition, Service: "test", Name: "cond", AccountID: int64Ptr(5)}, nil); err == nil {
		t.Fatal("expected condition resolver error")
	}

	// Panics in handlers are converted to errors.
	if _, err := safeCondition(ctx, ConditionFunc(func(context.Context, NodeContext) (bool, error) {
		panic("condition boom")
	}), NodeContext{}); err == nil || !strings.Contains(err.Error(), "panicked") {
		t.Fatalf("condition panic error = %v", err)
	}
	if _, err := safeReaction(ctx, ReactionFunc(func(context.Context, NodeContext) (map[string]any, error) {
		panic("reaction boom")
	}), NodeContext{}); err == nil || !strings.Contains(err.Error(), "panicked") {
		t.Fatalf("reaction panic error = %v", err)
	}
	if len(edgesForBranch([]models.WorkflowEdge{{Branch: BranchTrue}, {Branch: BranchFalse}}, BranchTrue)) != 1 {
		t.Fatal("edgesForBranch failed")
	}
	if cloned := cloneMap(nil); len(cloned) != 0 {
		t.Fatal("cloneMap nil failed")
	}
	if cloned := cloneMap(map[string]any{"k": 1}); cloned["k"] != 1 {
		t.Fatal("cloneMap failed")
	}
	if engine.requiresAccount(models.WorkflowNode{Kind: KindReaction, Service: "test", Name: "missing"}) {
		t.Fatal("unknown reaction should not require an account")
	}
	if engine.requiresAccount(models.WorkflowNode{Kind: KindAction, Service: "test", Name: "start"}) {
		t.Fatal("actions should not require a reaction account")
	}
}

type failingAccountResolver struct{}

func (failingAccountResolver) ResolveAccount(context.Context, int64, *int64, string) (*AccountCredentials, error) {
	return nil, errors.New("resolver failed")
}

type testStepRecorder struct {
	steps []*models.WorkflowRunStep
}

func (r *testStepRecorder) AddStep(_ context.Context, step *models.WorkflowRunStep) error {
	r.steps = append(r.steps, step)
	return nil
}
