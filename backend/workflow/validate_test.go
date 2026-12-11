package workflow_test

import (
	"context"
	"testing"

	"github.com/hugoschool/area/backend/workflow"
)

func testCatalog(t *testing.T) *workflow.Catalog {
	t.Helper()
	catalog := workflow.NewCatalog()

	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service:     "test",
		Name:        "start",
		DisplayName: "Start",
		Trigger:     workflow.TriggerWebhook,
		Publishes: []workflow.Publish{
			{Key: "body", Type: workflow.PublishObject},
			{Key: "subject", Type: workflow.PublishString},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if err := catalog.RegisterCondition(workflow.ConditionDefinition{
		Service:     "test",
		Name:        "result",
		DisplayName: "Result",
		Params: []workflow.Param{
			{Key: "result", Type: workflow.ParamBoolean, Required: true},
		},
		Publishes: []workflow.Publish{{Key: "result", Type: workflow.PublishBoolean}},
	}, workflow.ConditionFunc(func(_ context.Context, node workflow.NodeContext) (bool, error) {
		result, _ := node.Node.Params["result"].(bool)
		return result, nil
	})); err != nil {
		t.Fatal(err)
	}

	if err := catalog.RegisterReaction(workflow.ReactionDefinition{
		Service:     "test",
		Name:        "record",
		DisplayName: "Record",
		Params: []workflow.Param{
			{Key: "value", Type: workflow.ParamText, Required: false},
		},
		Publishes: []workflow.Publish{{Key: "result", Type: workflow.PublishString}},
	}, workflow.ReactionFunc(func(_ context.Context, node workflow.NodeContext) (map[string]any, error) {
		return map[string]any{"result": node.Node.Params["value"]}, nil
	})); err != nil {
		t.Fatal(err)
	}

	return catalog
}

func node(ref, kind, name string, params map[string]any) workflow.NodeInput {
	return workflow.NodeInput{
		Ref:     ref,
		Kind:    kind,
		Service: "test",
		Name:    name,
		Params:  params,
	}
}

func edge(source, target, branch string) workflow.EdgeInput {
	return workflow.EdgeInput{Source: source, Target: target, Branch: branch}
}

func accepted(t *testing.T, catalog *workflow.Catalog, input workflow.WorkflowInput) {
	t.Helper()
	if err := workflow.ValidateWorkflow(input, catalog, true); err != nil {
		t.Fatalf("expected workflow to be accepted, got %v", err)
	}
}

func rejected(t *testing.T, catalog *workflow.Catalog, input workflow.WorkflowInput, contains string) {
	t.Helper()
	err := workflow.ValidateWorkflow(input, catalog, true)
	if err == nil {
		t.Fatalf("expected workflow to be rejected")
	}
	if contains != "" {
		if !containsProblem(err, contains) {
			t.Fatalf("expected error containing %q, got %v", contains, err)
		}
	}
}

func containsProblem(err error, text string) bool {
	validation, ok := err.(*workflow.ValidationError)
	if !ok {
		return false
	}
	for _, problem := range validation.Problems {
		if contains(problem, text) {
			return true
		}
	}
	return false
}

func contains(value, part string) bool {
	for i := 0; i+len(part) <= len(value); i++ {
		if value[i:i+len(part)] == part {
			return true
		}
	}
	return false
}

func TestValidateSingleReactionWithoutCondition(t *testing.T) {
	catalog := testCatalog(t)
	accepted(t, catalog, workflow.WorkflowInput{
		Name:    "one reaction",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			node("trigger", workflow.KindAction, "start", nil),
			node("node_2", workflow.KindReaction, "record", map[string]any{"value": "ok"}),
		},
		Edges: []workflow.EdgeInput{edge("trigger", "node_2", "")},
	})
}

func TestValidateConditionBranches(t *testing.T) {
	catalog := testCatalog(t)
	accepted(t, catalog, workflow.WorkflowInput{
		Name:    "branches",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			node("trigger", workflow.KindAction, "start", nil),
			node("node_2", workflow.KindCondition, "result", map[string]any{"result": true}),
			node("node_3", workflow.KindReaction, "record", map[string]any{"value": "true"}),
			node("node_4", workflow.KindReaction, "record", map[string]any{"value": "false"}),
		},
		Edges: []workflow.EdgeInput{
			edge("trigger", "node_2", ""),
			edge("node_2", "node_3", "true"),
			edge("node_2", "node_4", "false"),
		},
	})
}

func TestValidateRejectsTwoConditions(t *testing.T) {
	catalog := testCatalog(t)
	rejected(t, catalog, workflow.WorkflowInput{
		Name:    "two conditions",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			node("trigger", workflow.KindAction, "start", nil),
			node("node_2", workflow.KindCondition, "result", map[string]any{"result": true}),
			node("node_3", workflow.KindCondition, "result", map[string]any{"result": true}),
			node("node_4", workflow.KindReaction, "record", nil),
			node("node_5", workflow.KindReaction, "record", nil),
			node("node_6", workflow.KindReaction, "record", nil),
		},
		Edges: []workflow.EdgeInput{
			edge("trigger", "node_2", ""),
			edge("node_2", "node_3", "true"),
			edge("node_2", "node_4", "false"),
			edge("node_3", "node_5", "true"),
			edge("node_3", "node_6", "false"),
		},
	}, "at most one condition")
}

func TestValidateRejectsConditionWithOneSuccessor(t *testing.T) {
	catalog := testCatalog(t)
	rejected(t, catalog, workflow.WorkflowInput{
		Name:    "one successor",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			node("trigger", workflow.KindAction, "start", nil),
			node("node_2", workflow.KindCondition, "result", map[string]any{"result": true}),
			node("node_3", workflow.KindReaction, "record", nil),
		},
		Edges: []workflow.EdgeInput{
			edge("trigger", "node_2", ""),
			edge("node_2", "node_3", "true"),
		},
	}, "exactly two outgoing edges")
}

func TestValidateRejectsMergedBranches(t *testing.T) {
	catalog := testCatalog(t)
	rejected(t, catalog, workflow.WorkflowInput{
		Name:    "merge",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			node("trigger", workflow.KindAction, "start", nil),
			node("node_2", workflow.KindCondition, "result", map[string]any{"result": true}),
			node("node_3", workflow.KindReaction, "record", nil),
		},
		Edges: []workflow.EdgeInput{
			edge("trigger", "node_2", ""),
			edge("node_2", "node_3", "true"),
			edge("node_2", "node_3", "false"),
		},
	}, "branches must not merge")
}

func TestValidateRejectsForwardReference(t *testing.T) {
	catalog := testCatalog(t)
	rejected(t, catalog, workflow.WorkflowInput{
		Name:    "forward",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			node("trigger", workflow.KindAction, "start", nil),
			node("node_2", workflow.KindReaction, "record", map[string]any{"value": "{{ node_3.result }}"}),
			node("node_3", workflow.KindReaction, "record", nil),
		},
		Edges: []workflow.EdgeInput{
			edge("trigger", "node_2", ""),
			edge("node_2", "node_3", ""),
		},
	}, "not an earlier node")
}

func TestValidateRejectsUndeclaredReference(t *testing.T) {
	catalog := testCatalog(t)
	rejected(t, catalog, workflow.WorkflowInput{
		Name:    "undeclared",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			node("trigger", workflow.KindAction, "start", nil),
			node("node_2", workflow.KindReaction, "record", map[string]any{"value": "{{ trigger.missing }}"}),
		},
		Edges: []workflow.EdgeInput{edge("trigger", "node_2", "")},
	}, "undeclared key")
}

func TestValidateRejectsNestedReferenceOnScalar(t *testing.T) {
	catalog := testCatalog(t)
	rejected(t, catalog, workflow.WorkflowInput{
		Name:    "nested",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			node("trigger", workflow.KindAction, "start", nil),
			node("node_2", workflow.KindReaction, "record", map[string]any{"value": "{{ trigger.subject.nested }}"}),
		},
		Edges: []workflow.EdgeInput{edge("trigger", "node_2", "")},
	}, "nested key")
}

func TestValidateAcceptsFiveReactions(t *testing.T) {
	catalog := testCatalog(t)
	accepted(t, catalog, workflow.WorkflowInput{
		Name:    "five reactions",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			node("trigger", workflow.KindAction, "start", nil),
			node("node_2", workflow.KindReaction, "record", nil),
			node("node_3", workflow.KindReaction, "record", nil),
			node("node_4", workflow.KindReaction, "record", nil),
			node("node_5", workflow.KindReaction, "record", nil),
			node("node_6", workflow.KindReaction, "record", nil),
		},
		Edges: []workflow.EdgeInput{
			edge("trigger", "node_2", ""),
			edge("node_2", "node_3", ""),
			edge("node_3", "node_4", ""),
			edge("node_4", "node_5", ""),
			edge("node_5", "node_6", ""),
		},
	})
}
