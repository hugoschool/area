package workflow

import (
	"testing"
	"time"

	"github.com/hugoschool/area/backend/models"
)

func TestNextTimerRunEveryPreservesInterval(t *testing.T) {
	node := &models.WorkflowNode{
		Service: "timer",
		Name:    "every",
		Params:  map[string]any{"interval_seconds": 30},
	}
	after := time.Date(2024, time.January, 1, 12, 0, 0, 0, time.UTC)
	got, err := nextTimerRun(node, after)
	if err != nil {
		t.Fatalf("next timer run: %v", err)
	}
	want := after.Add(30 * time.Second)
	if !got.Equal(want) {
		t.Fatalf("next run = %s, want %s", got, want)
	}
}

func TestNextTimerRunCronUsesNextMatchingSlot(t *testing.T) {
	node := &models.WorkflowNode{
		Service: "timer",
		Name:    "cron",
		Params:  map[string]any{"cron_expression": "*/5 * * * *"},
	}
	after := time.Date(2024, time.January, 1, 12, 2, 30, 0, time.UTC)
	got, err := nextTimerRun(node, after)
	if err != nil {
		t.Fatalf("next timer run: %v", err)
	}
	want := time.Date(2024, time.January, 1, 12, 5, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("next run = %s, want %s", got, want)
	}
}

func TestNextTimerRunRejectsInvalidCron(t *testing.T) {
	for name, params := range map[string]map[string]any{
		"missing":   {},
		"not text":  {"cron_expression": 12},
		"malformed": {"cron_expression": "not a cron"},
	} {
		t.Run(name, func(t *testing.T) {
			node := &models.WorkflowNode{Service: "timer", Name: "cron", Params: params}
			if _, err := nextTimerRun(node, time.Now()); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestTimerPayloadPerAction(t *testing.T) {
	scheduledAt := time.Date(2024, time.January, 1, 12, 5, 0, 123, time.FixedZone("UTC+2", 2*60*60))

	everyPayload := timerPayload(&models.WorkflowNode{
		Service: "timer",
		Name:    "every",
		Params:  map[string]any{"interval_seconds": 10},
	}, scheduledAt)
	if everyPayload["scheduled_at"] != "2024-01-01T10:05:00Z" {
		t.Fatalf("unexpected scheduled_at %v", everyPayload["scheduled_at"])
	}
	if everyPayload["interval_seconds"] != 10.0 {
		t.Fatalf("unexpected interval_seconds %v", everyPayload["interval_seconds"])
	}
	if _, present := everyPayload["cron_expression"]; present {
		t.Fatal("every payload should not include cron_expression")
	}

	cronPayload := timerPayload(&models.WorkflowNode{
		Service: "timer",
		Name:    "cron",
		Params:  map[string]any{"cron_expression": "*/5 * * * *"},
	}, scheduledAt)
	if cronPayload["scheduled_at"] != "2024-01-01T10:05:00Z" {
		t.Fatalf("unexpected scheduled_at %v", cronPayload["scheduled_at"])
	}
	if cronPayload["cron_expression"] != "*/5 * * * *" {
		t.Fatalf("unexpected cron_expression %v", cronPayload["cron_expression"])
	}
	if _, present := cronPayload["interval_seconds"]; present {
		t.Fatal("cron payload should not include interval_seconds")
	}
}
