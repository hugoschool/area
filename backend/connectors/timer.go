package connectors

import "github.com/hugoschool/area/backend/workflow"

func registerTimer(catalog *workflow.Catalog) error {
	minInterval := 10.0
	maxInterval := 604800.0
	return catalog.RegisterAction(workflow.ActionDefinition{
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
	})
}
