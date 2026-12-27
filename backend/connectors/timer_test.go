package connectors

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

func timerTestCatalog(t *testing.T) *workflow.Catalog {
	t.Helper()
	catalog := workflow.NewCatalog()
	if err := Register(catalog, NewRuntime(Dependencies{})); err != nil {
		t.Fatalf("register connectors: %v", err)
	}
	return catalog
}

func timerTestWorkflow(actionParams, waitParams map[string]any) workflow.WorkflowInput {
	return workflow.WorkflowInput{
		Name:    "timer test",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			{
				Ref:     "trigger",
				Kind:    workflow.KindAction,
				Service: "timer",
				Name:    "cron",
				Params:  actionParams,
			},
			{
				Ref:     "node_2",
				Kind:    workflow.KindReaction,
				Service: "timer",
				Name:    "wait",
				Params:  waitParams,
			},
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
}

func TestRegisterTimerCapabilities(t *testing.T) {
	catalog := timerTestCatalog(t)
	if _, ok := catalog.Action("timer", "every"); !ok {
		t.Fatal("timer/every action is not registered")
	}
	action, ok := catalog.Action("timer", "cron")
	if !ok {
		t.Fatal("timer/cron action is not registered")
	}
	if len(action.Params) != 1 || action.Params[0].Key != "cron_expression" || action.Params[0].Format != workflow.ParamFormatCron {
		t.Fatalf("unexpected cron params: %+v", action.Params)
	}
	reaction, ok := catalog.Reaction("timer", "wait")
	if !ok {
		t.Fatal("timer/wait reaction is not registered")
	}
	if len(reaction.Params) != 1 || reaction.Params[0].Key != "seconds" {
		t.Fatalf("unexpected wait params: %+v", reaction.Params)
	}
	if reaction.Params[0].Min == nil || reaction.Params[0].Max == nil {
		t.Fatalf("wait bounds are missing: %+v", reaction.Params[0])
	}
	if *reaction.Params[0].Max != 120 {
		t.Fatalf("wait maximum %v must be 120 seconds (2 minutes)", *reaction.Params[0].Max)
	}
}

func TestTimerWorkflowValidation(t *testing.T) {
	catalog := timerTestCatalog(t)
	if err := workflow.ValidateWorkflow(timerTestWorkflow(
		map[string]any{"cron_expression": "*/5 * * * *"},
		map[string]any{"seconds": 2},
	), catalog, true); err != nil {
		t.Fatalf("expected valid workflow, got %v", err)
	}

	if err := workflow.ValidateWorkflow(timerTestWorkflow(
		map[string]any{"cron_expression": "60 * * * *"},
		map[string]any{"seconds": 2},
	), catalog, true); err == nil || !strings.Contains(err.Error(), "cron_expression") {
		t.Fatalf("expected invalid cron expression to be rejected, got %v", err)
	}

	if err := workflow.ValidateWorkflow(timerTestWorkflow(
		map[string]any{"cron_expression": ""},
		map[string]any{"seconds": 2},
	), catalog, true); err == nil || !strings.Contains(err.Error(), "required") {
		t.Fatalf("expected empty cron expression to be rejected, got %v", err)
	}

	for _, seconds := range []float64{0, -1, 0.05, 120.1} {
		if err := workflow.ValidateWorkflow(timerTestWorkflow(
			map[string]any{"cron_expression": "*/5 * * * *"},
			map[string]any{"seconds": seconds},
		), catalog, true); err == nil || !strings.Contains(err.Error(), "seconds") {
			t.Fatalf("expected seconds=%v to be rejected, got %v", seconds, err)
		}
	}

	input := timerTestWorkflow(
		map[string]any{"cron_expression": "0 9 * * mon-fri"},
		map[string]any{"seconds": 1},
	)
	input.Nodes[1] = workflow.NodeInput{
		Ref:     "node_2",
		Kind:    workflow.KindReaction,
		Service: "webhook",
		Name:    "request",
		Params: map[string]any{
			"method": "POST",
			"url":    "https://example.com/hook",
			"body":   "{\"schedule\":\"{{ trigger.cron_expression }}\"}",
		},
	}
	if err := workflow.ValidateWorkflow(input, catalog, true); err != nil {
		t.Fatalf("expected cron reference to be accepted, got %v", err)
	}
}

func TestWaitReactionSuccess(t *testing.T) {
	fixed := time.Date(2024, time.January, 1, 12, 0, 0, 0, time.UTC)
	started := time.Now()
	output, err := waitReaction(context.Background(), workflow.NodeContext{
		Node: models.WorkflowNode{Params: map[string]any{"seconds": 0.1}},
		Now:  func() time.Time { return fixed },
	})
	if err != nil {
		t.Fatalf("wait reaction: %v", err)
	}
	if elapsed := time.Since(started); elapsed < 80*time.Millisecond {
		t.Fatalf("wait returned too early after %s", elapsed)
	}
	if output["waited_seconds"] != 0.1 {
		t.Fatalf("unexpected waited_seconds %v", output["waited_seconds"])
	}
	if output["resumed_at"] != "2024-01-01T12:00:00Z" {
		t.Fatalf("unexpected resumed_at %v", output["resumed_at"])
	}
}

func TestWaitReactionHonorsCancellation(t *testing.T) {
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		started := time.Now()
		_, err := waitReaction(ctx, workflow.NodeContext{
			Node: models.WorkflowNode{Params: map[string]any{"seconds": 5}},
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context cancellation, got %v", err)
		}
		if elapsed := time.Since(started); elapsed > time.Second {
			t.Fatalf("cancelled wait took %s", elapsed)
		}
	})

	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		_, err := waitReaction(ctx, workflow.NodeContext{
			Node: models.WorkflowNode{Params: map[string]any{"seconds": 5}},
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected deadline error, got %v", err)
		}
	})
}

func TestWaitReactionRejectsInvalidParams(t *testing.T) {
	cases := map[string]any{
		"missing":     nil,
		"not numeric": "soon",
		"zero":        0.0,
		"negative":    -1.0,
		"too short":   0.05,
		"too long":    120.1,
		"NaN":         math.NaN(),
		"infinite":    math.Inf(1),
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			params := map[string]any{}
			if value != nil {
				params["seconds"] = value
			}
			if _, err := waitReaction(context.Background(), workflow.NodeContext{
				Node: models.WorkflowNode{Params: params},
			}); err == nil {
				t.Fatal("expected invalid wait parameter to fail")
			}
		})
	}
}
