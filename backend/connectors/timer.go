package connectors

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/hugoschool/area/backend/workflow"
)

const (
	minWaitSeconds = 0.1
	maxWaitSeconds = 10.0
)

func registerTimer(catalog *workflow.Catalog) error {
	minInterval := 10.0
	maxInterval := 604800.0
	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service:     "timer",
		Name:        "every",
		DisplayName: "Every interval",
		Description: "Triggers the workflow every N seconds.",
		Trigger:     workflow.TriggerTimer,
		Params: []workflow.Param{
			{
				Key:      "interval_seconds",
				Label:    "Interval (seconds)",
				Type:     workflow.ParamNumber,
				Required: true,
				Default:  300.0,
				Min:      &minInterval,
				Max:      &maxInterval,
			},
		},
		Publishes: []workflow.Publish{
			{Key: "scheduled_at", Type: workflow.PublishString, Description: "Scheduled slot timestamp."},
			{Key: "interval_seconds", Type: workflow.PublishNumber, Description: "Configured interval."},
		},
	}); err != nil {
		return err
	}

	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service:     "timer",
		Name:        "cron",
		DisplayName: "Cron schedule",
		Description: "Triggers the workflow on a five-field cron schedule evaluated in UTC.",
		Trigger:     workflow.TriggerTimer,
		Params: []workflow.Param{
			{
				Key:         "cron_expression",
				Label:       "Cron expression",
				Type:        workflow.ParamString,
				Format:      workflow.ParamFormatCron,
				Required:    true,
				Default:     "0 * * * *",
				Description: "Five-field cron expression such as */15 * * * *.",
			},
		},
		Publishes: []workflow.Publish{
			{Key: "scheduled_at", Type: workflow.PublishString, Description: "Scheduled slot timestamp."},
			{Key: "cron_expression", Type: workflow.PublishString, Description: "Configured cron expression."},
		},
	}); err != nil {
		return err
	}

	minWait := minWaitSeconds
	maxWait := maxWaitSeconds
	return catalog.RegisterReaction(workflow.ReactionDefinition{
		Service:     "timer",
		Name:        "wait",
		DisplayName: "Wait",
		Description: "Waits for a number of seconds before continuing.",
		Params: []workflow.Param{
			{
				Key:         "seconds",
				Label:       "Delay (seconds)",
				Type:        workflow.ParamNumber,
				Required:    true,
				Default:     1.0,
				Min:         &minWait,
				Max:         &maxWait,
				Description: "Delay in seconds; the maximum fits inside the 15-second step timeout.",
			},
		},
		Publishes: []workflow.Publish{
			{Key: "waited_seconds", Type: workflow.PublishNumber, Description: "Delay that elapsed."},
			{Key: "resumed_at", Type: workflow.PublishString, Description: "Timestamp when the delay ended."},
		},
	}, workflow.ReactionFunc(waitReaction))
}

func waitReaction(ctx context.Context, node workflow.NodeContext) (map[string]any, error) {
	seconds, ok := asNumber(node.Node.Params["seconds"])
	if !ok {
		return nil, fmt.Errorf("timer: seconds must be a number")
	}
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < minWaitSeconds || seconds > maxWaitSeconds {
		return nil, fmt.Errorf("timer: seconds must be between %g and %g", minWaitSeconds, maxWaitSeconds)
	}

	delay := time.Duration(seconds * float64(time.Second))
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("timer: wait interrupted: %w", ctx.Err())
	case <-timer.C:
	}

	now := time.Now
	if node.Now != nil {
		now = node.Now
	}
	return map[string]any{
		"waited_seconds": seconds,
		"resumed_at":     now().UTC().Format(time.RFC3339),
	}, nil
}
