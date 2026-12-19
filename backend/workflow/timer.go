package workflow

import (
	"fmt"
	"strings"
	"time"

	"github.com/hugoschool/area/backend/models"
)

const (
	timerService    = "timer"
	timerActionCron = "cron"
	timerParamCron  = "cron_expression"
)

func isCronTimer(node *models.WorkflowNode) bool {
	return node.Service == timerService && node.Name == timerActionCron
}

func cronExpressionFor(node *models.WorkflowNode) (string, error) {
	raw, ok := node.Params[timerParamCron].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("timer: %s is required", timerParamCron)
	}
	return strings.TrimSpace(raw), nil
}

func nextTimerRun(node *models.WorkflowNode, after time.Time) (time.Time, error) {
	if !isCronTimer(node) {
		return after.Add(intervalFor(node)), nil
	}
	expression, err := cronExpressionFor(node)
	if err != nil {
		return time.Time{}, err
	}
	schedule, err := ParseCron(expression)
	if err != nil {
		return time.Time{}, fmt.Errorf("timer: %w", err)
	}
	next, ok := schedule.Next(after)
	if !ok {
		return time.Time{}, fmt.Errorf("timer: cron expression %q has no upcoming run", expression)
	}
	return next, nil
}

func timerPayload(node *models.WorkflowNode, scheduledAt time.Time) map[string]any {
	payload := map[string]any{
		"scheduled_at": scheduledAt.UTC().Format(time.RFC3339),
	}
	if isCronTimer(node) {
		expression, _ := cronExpressionFor(node)
		payload[timerParamCron] = expression
		return payload
	}
	payload["interval_seconds"] = intervalFor(node).Seconds()
	return payload
}
