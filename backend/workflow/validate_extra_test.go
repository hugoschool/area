package workflow_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hugoschool/area/backend/workflow"
)

func validationProblems(t *testing.T, input workflow.WorkflowInput) string {
	t.Helper()
	err := workflow.ValidateWorkflow(input, testCatalog(t), true)
	if err == nil {
		return ""
	}
	return err.Error()
}

func baseValidInput() workflow.WorkflowInput {
	return workflow.WorkflowInput{
		Name:    "valid",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			node("trigger", workflow.KindAction, "start", nil),
			node("node_2", workflow.KindReaction, "record", map[string]any{"value": "{{ trigger.subject }}"}),
		},
		Edges: []workflow.EdgeInput{edge("trigger", "node_2", "")},
	}
}

func TestValidateWorkflowRejectsMalformedStructure(t *testing.T) {
	cases := []struct {
		name string
		edit func(*workflow.WorkflowInput)
		want string
	}{
		{name: "empty name", edit: func(in *workflow.WorkflowInput) { in.Name = " " }, want: "workflow name is required"},
		{name: "long name", edit: func(in *workflow.WorkflowInput) { in.Name = strings.Repeat("a", 121) }, want: "workflow name must be at most"},
		{name: "too many nodes", edit: func(in *workflow.WorkflowInput) {
			in.Nodes = make([]workflow.NodeInput, 201)
			for i := range in.Nodes {
				in.Nodes[i] = node(fmt.Sprintf("node_%d", i), workflow.KindReaction, "record", nil)
			}
		}, want: "too many nodes"},
		{name: "too many edges", edit: func(in *workflow.WorkflowInput) {
			in.Edges = make([]workflow.EdgeInput, 501)
			for i := range in.Edges {
				in.Edges[i] = edge("trigger", "node_2", "")
			}
		}, want: "too many edges"},
		{name: "invalid ref", edit: func(in *workflow.WorkflowInput) { in.Nodes[1].Ref = "1bad" }, want: "invalid ref"},
		{name: "duplicate ref", edit: func(in *workflow.WorkflowInput) { in.Nodes[1].Ref = "trigger" }, want: "used twice"},
		{name: "unknown kind", edit: func(in *workflow.WorkflowInput) { in.Nodes[1].Kind = "weird" }, want: "unknown kind"},
		{name: "unknown capability", edit: func(in *workflow.WorkflowInput) { in.Nodes[1].Name = "missing" }, want: "references unknown reaction"},
		{name: "invalid params", edit: func(in *workflow.WorkflowInput) { in.Nodes[1].Params["value"] = 42 }, want: `parameter "value" must be a string`},
		{name: "invalid branch", edit: func(in *workflow.WorkflowInput) { in.Edges[0].Branch = "maybe" }, want: "invalid branch"},
		{name: "self edge", edit: func(in *workflow.WorkflowInput) { in.Edges[0].Target = "trigger" }, want: "links node"},
		{name: "unknown source", edit: func(in *workflow.WorkflowInput) { in.Edges[0].Source = "missing" }, want: "unknown source"},
		{name: "unknown target", edit: func(in *workflow.WorkflowInput) { in.Edges[0].Target = "missing" }, want: "unknown target"},
		{name: "branch on action", edit: func(in *workflow.WorkflowInput) { in.Edges[0].Branch = workflow.BranchTrue }, want: "leaves action"},
		{name: "duplicate edge", edit: func(in *workflow.WorkflowInput) { in.Edges = append(in.Edges, in.Edges[0]) }, want: "declared twice"},
		{name: "no action", edit: func(in *workflow.WorkflowInput) {
			in.Nodes = in.Nodes[1:]
			in.Edges = nil
		}, want: "must have exactly one action"},
		{name: "two actions", edit: func(in *workflow.WorkflowInput) {
			in.Nodes = append(in.Nodes, node("action_2", workflow.KindAction, "start", nil))
		}, want: "must have exactly one action"},
		{name: "no reaction", edit: func(in *workflow.WorkflowInput) {
			in.Nodes = in.Nodes[:1]
			in.Edges = nil
		}, want: "must have at least one reaction"},
		{name: "trigger ref wrong", edit: func(in *workflow.WorkflowInput) {
			in.Nodes[0].Ref = "start"
			in.Edges[0].Source = "start"
			in.Nodes[1].Params["value"] = "{{ start.subject }}"
		}, want: "must be \"trigger\""},
		{name: "action incoming", edit: func(in *workflow.WorkflowInput) {
			in.Nodes = append(in.Nodes, node("node_3", workflow.KindReaction, "record", nil))
			in.Edges = []workflow.EdgeInput{edge("trigger", "node_2", ""), edge("node_2", "trigger", "")}
		}, want: "must not have incoming edges"},
		{name: "reaction two incoming", edit: func(in *workflow.WorkflowInput) {
			in.Nodes = append(in.Nodes, node("node_3", workflow.KindReaction, "record", nil))
			in.Edges = []workflow.EdgeInput{edge("trigger", "node_2", ""), edge("trigger", "node_3", "")}
		}, want: "must have at most one outgoing edge"},
		{name: "unreachable reaction", edit: func(in *workflow.WorkflowInput) {
			in.Nodes = append(in.Nodes, node("node_3", workflow.KindReaction, "record", nil))
		}, want: "is not reachable"},
		{name: "invalid template", edit: func(in *workflow.WorkflowInput) {
			in.Nodes[1].Params["value"] = "{{ bad path }}"
		}, want: "invalid template"},
		{name: "reference later node", edit: func(in *workflow.WorkflowInput) {
			in.Nodes = append(in.Nodes, node("node_3", workflow.KindReaction, "record", nil))
			in.Nodes[1].Params["value"] = "{{ node_3.result }}"
			in.Edges = []workflow.EdgeInput{edge("trigger", "node_2", ""), edge("node_2", "node_3", "")}
		}, want: "not an earlier node"},
		{name: "reference no key", edit: func(in *workflow.WorkflowInput) {
			in.Nodes[1].Params["value"] = "{{ trigger }}"
		}, want: "without a key"},
		{name: "reference undeclared key", edit: func(in *workflow.WorkflowInput) {
			in.Nodes[1].Params["value"] = "{{ trigger.missing }}"
		}, want: "undeclared key"},
		{name: "reference nested scalar", edit: func(in *workflow.WorkflowInput) {
			in.Nodes[1].Params["value"] = "{{ trigger.subject.nested }}"
		}, want: "nested key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := baseValidInput()
			tc.edit(&input)
			problems := validationProblems(t, input)
			if problems == "" || !strings.Contains(problems, tc.want) {
				t.Fatalf("problems = %q, want containing %q", problems, tc.want)
			}
		})
	}
}

func TestValidateWorkflowConditionStructureAndReferences(t *testing.T) {
	// Register a condition that accepts a path and a boolean result.
	catalog := workflow.NewCatalog()
	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service: "test", Name: "start", DisplayName: "Start", Trigger: workflow.TriggerWebhook,
		Publishes: []workflow.Publish{{Key: "subject", Type: workflow.PublishString}, {Key: "body", Type: workflow.PublishObject}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterCondition(workflow.ConditionDefinition{
		Service: "test", Name: "check", DisplayName: "Check",
		Params:    []workflow.Param{{Key: "path", Type: workflow.ParamString}, {Key: "result", Type: workflow.ParamString}},
		Publishes: []workflow.Publish{{Key: "result", Type: workflow.PublishBoolean}},
	}, workflow.ConditionFunc(func(_ context.Context, _ workflow.NodeContext) (bool, error) { return true, nil })); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterReaction(workflow.ReactionDefinition{
		Service: "test", Name: "record", DisplayName: "Record",
		Params:    []workflow.Param{{Key: "value", Type: workflow.ParamText}},
		Publishes: []workflow.Publish{{Key: "result", Type: workflow.PublishString}},
	}, workflow.ReactionFunc(func(context.Context, workflow.NodeContext) (map[string]any, error) {
		return map[string]any{}, nil
	})); err != nil {
		t.Fatal(err)
	}

	type conditionCase struct {
		name string
		in   workflow.WorkflowInput
		want string
	}
	validCondition := func() workflow.WorkflowInput {
		return workflow.WorkflowInput{
			Name: "condition", Enabled: true,
			Nodes: []workflow.NodeInput{
				node("trigger", workflow.KindAction, "start", nil),
				node("node_2", workflow.KindCondition, "check", map[string]any{"path": "trigger.subject", "result": "x"}),
				node("node_3", workflow.KindReaction, "record", map[string]any{"value": "true"}),
				node("node_4", workflow.KindReaction, "record", map[string]any{"value": "false"}),
			},
			Edges: []workflow.EdgeInput{
				edge("trigger", "node_2", ""),
				edge("node_2", "node_3", workflow.BranchTrue),
				edge("node_2", "node_4", workflow.BranchFalse),
			},
		}
	}
	cases := []conditionCase{
		{name: "valid condition", in: validCondition()},
		{name: "condition missing branch", in: func() workflow.WorkflowInput {
			in := validCondition()
			in.Edges[1].Branch = ""
			return in
		}(), want: "without a true/false branch"},
		{name: "condition one outgoing", in: func() workflow.WorkflowInput {
			in := validCondition()
			in.Edges = in.Edges[:2]
			return in
		}(), want: "exactly two outgoing edges"},
		{name: "condition both branches same target", in: func() workflow.WorkflowInput {
			in := validCondition()
			in.Edges[2].Target = "node_3"
			in.Nodes = in.Nodes[:3]
			return in
		}(), want: "branches must not merge"},
		{name: "condition branch target condition", in: func() workflow.WorkflowInput {
			in := validCondition()
			in.Nodes[2].Kind = workflow.KindCondition
			in.Nodes[2].Name = "check"
			in.Nodes[2].Params = map[string]any{"path": "trigger.subject", "result": "x"}
			return in
		}(), want: "branch true must start with a reaction"},
		{name: "condition invalid path", in: func() workflow.WorkflowInput {
			in := validCondition()
			in.Nodes[1].Params["path"] = "bad path!"
			return in
		}(), want: "invalid path"},
		{name: "condition self path reference", in: func() workflow.WorkflowInput {
			in := validCondition()
			in.Nodes[1].Params["path"] = "node_2.path"
			in.Nodes[1].Params["result"] = "{{ node_2.path }}"
			return in
		}(), want: "not an earlier node"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := workflow.ValidateWorkflow(tc.in, catalog, true)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("expected valid workflow, got %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}

	// A reaction may reference the condition result.
	condRef := validCondition()
	condRef.Nodes[2].Params["value"] = "{{ node_2.result }}"
	if err := workflow.ValidateWorkflow(condRef, catalog, true); err != nil {
		t.Fatalf("condition result reference: %v", err)
	}
	// Reference to an earlier action other than trigger is rejected even when
	// structural validation also reports the extra action.
	actionRef := workflow.WorkflowInput{
		Name: "action ref", Enabled: false,
		Nodes: []workflow.NodeInput{
			node("trigger", workflow.KindAction, "start", nil),
			node("action_2", workflow.KindAction, "start", nil),
			node("node_3", workflow.KindReaction, "record", map[string]any{"value": "{{ action_2.subject }}"}),
		},
		Edges: []workflow.EdgeInput{edge("trigger", "action_2", ""), edge("action_2", "node_3", "")},
	}
	err := workflow.ValidateWorkflow(actionRef, catalog, false)
	if err == nil || !strings.Contains(err.Error(), "but the trigger ref is") {
		t.Fatalf("action reference error = %v", err)
	}
	// Non-executable validation skips executable checks but still validates refs.
	nonExecutable := workflow.WorkflowInput{
		Name: "non executable",
		Nodes: []workflow.NodeInput{
			node("trigger", workflow.KindAction, "start", nil),
			node("node_2", workflow.KindReaction, "record", map[string]any{"value": "{{ trigger.missing }}"}),
		},
		Edges: []workflow.EdgeInput{edge("trigger", "node_2", "")},
	}
	if err := workflow.ValidateWorkflow(nonExecutable, catalog, false); err == nil || !strings.Contains(err.Error(), "undeclared key") {
		t.Fatalf("non-executable validation error = %v", err)
	}
}
