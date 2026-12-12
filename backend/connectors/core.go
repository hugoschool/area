package connectors

import (
	"context"
	"reflect"
	"strconv"
	"strings"

	"github.com/hugoschool/area/backend/workflow"
)

func registerCoreConditions(catalog *workflow.Catalog) error {
	type condition struct {
		name        string
		display     string
		description string
		params      []workflow.Param
		handler     workflow.ConditionHandler
	}
	conditions := []condition{
		{
			name:        "equals",
			display:     "Equals",
			description: "True when the value at the path equals the expected value.",
			params:      []workflow.Param{pathParam(), valueJSONParam()},
			handler:     workflow.ConditionFunc(conditionEquals),
		},
		{
			name:        "not_equals",
			display:     "Does not equal",
			description: "True when the value at the path is different from the expected value.",
			params:      []workflow.Param{pathParam(), valueJSONParam()},
			handler:     workflow.ConditionFunc(conditionNotEquals),
		},
		{
			name:        "contains",
			display:     "Contains",
			description: "True when the text at the path contains the expected text.",
			params:      []workflow.Param{pathParam(), valueStringParam()},
			handler:     workflow.ConditionFunc(conditionContains),
		},
		{
			name:        "starts_with",
			display:     "Starts with",
			description: "True when the text at the path starts with the expected text.",
			params:      []workflow.Param{pathParam(), valueStringParam()},
			handler:     workflow.ConditionFunc(conditionStartsWith),
		},
		{
			name:        "ends_with",
			display:     "Ends with",
			description: "True when the text at the path ends with the expected text.",
			params:      []workflow.Param{pathParam(), valueStringParam()},
			handler:     workflow.ConditionFunc(conditionEndsWith),
		},
		{
			name:        "exists",
			display:     "Exists",
			description: "True when the path resolves to a value.",
			params:      []workflow.Param{pathParam()},
			handler:     workflow.ConditionFunc(conditionExists),
		},
		{
			name:        "greater_than",
			display:     "Greater than",
			description: "True when the number at the path is greater than the expected number.",
			params:      []workflow.Param{pathParam(), valueNumberParam()},
			handler:     workflow.ConditionFunc(conditionGreaterThan),
		},
		{
			name:        "less_than",
			display:     "Less than",
			description: "True when the number at the path is less than the expected number.",
			params:      []workflow.Param{pathParam(), valueNumberParam()},
			handler:     workflow.ConditionFunc(conditionLessThan),
		},
	}

	for _, item := range conditions {
		if err := catalog.RegisterCondition(workflow.ConditionDefinition{
			Service:     "core",
			Name:        item.name,
			DisplayName: item.display,
			Description: item.description,
			Params:      item.params,
			Publishes: []workflow.Publish{
				{Key: "result", Type: workflow.PublishBoolean, Description: "Condition result."},
			},
		}, item.handler); err != nil {
			return err
		}
	}
	return nil
}

func pathParam() workflow.Param {
	return workflow.Param{
		Key:         "path",
		Label:       "Value path",
		Type:        workflow.ParamString,
		Required:    true,
		Description: "Path such as trigger.body.subject.",
	}
}

func valueJSONParam() workflow.Param {
	return workflow.Param{
		Key:      "value",
		Label:    "Value",
		Type:     workflow.ParamJSON,
		Required: true,
	}
}

func valueStringParam() workflow.Param {
	return workflow.Param{
		Key:      "value",
		Label:    "Value",
		Type:     workflow.ParamString,
		Required: true,
	}
}

func valueNumberParam() workflow.Param {
	return workflow.Param{
		Key:      "value",
		Label:    "Value",
		Type:     workflow.ParamNumber,
		Required: true,
	}
}

func conditionEquals(_ context.Context, node workflow.NodeContext) (bool, error) {
	actual, found := conditionValue(node)
	if !found {
		return false, nil
	}
	return equalValues(actual, node.Node.Params["value"]), nil
}

func conditionNotEquals(_ context.Context, node workflow.NodeContext) (bool, error) {
	actual, found := conditionValue(node)
	if !found {
		return false, nil
	}
	return !equalValues(actual, node.Node.Params["value"]), nil
}

func conditionContains(_ context.Context, node workflow.NodeContext) (bool, error) {
	actual, found := conditionValue(node)
	if !found {
		return false, nil
	}
	expected := stringParam(node.Node.Params, "value")
	switch typed := actual.(type) {
	case string:
		return strings.Contains(typed, expected), nil
	case []any:
		for _, item := range typed {
			if equalValues(item, expected) {
				return true, nil
			}
		}
	}
	return false, nil
}

func conditionStartsWith(_ context.Context, node workflow.NodeContext) (bool, error) {
	actual, found := conditionValue(node)
	if !found {
		return false, nil
	}
	text, ok := actual.(string)
	if !ok {
		return false, nil
	}
	return strings.HasPrefix(text, stringParam(node.Node.Params, "value")), nil
}

func conditionEndsWith(_ context.Context, node workflow.NodeContext) (bool, error) {
	actual, found := conditionValue(node)
	if !found {
		return false, nil
	}
	text, ok := actual.(string)
	if !ok {
		return false, nil
	}
	return strings.HasSuffix(text, stringParam(node.Node.Params, "value")), nil
}

func conditionExists(_ context.Context, node workflow.NodeContext) (bool, error) {
	_, found := conditionValue(node)
	return found, nil
}

func conditionGreaterThan(_ context.Context, node workflow.NodeContext) (bool, error) {
	actual, found := conditionValue(node)
	if !found {
		return false, nil
	}
	left, leftOK := asNumber(actual)
	right, rightOK := asNumber(node.Node.Params["value"])
	if !leftOK || !rightOK {
		return false, nil
	}
	return left > right, nil
}

func conditionLessThan(_ context.Context, node workflow.NodeContext) (bool, error) {
	actual, found := conditionValue(node)
	if !found {
		return false, nil
	}
	left, leftOK := asNumber(actual)
	right, rightOK := asNumber(node.Node.Params["value"])
	if !leftOK || !rightOK {
		return false, nil
	}
	return left < right, nil
}

func conditionValue(node workflow.NodeContext) (any, bool) {
	raw, ok := node.Node.Params["path"].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return nil, false
	}
	path, err := workflow.ParsePath(raw)
	if err != nil {
		return nil, false
	}
	return workflow.LookupPath(node.Data, path[0], path[1:])
}

func equalValues(left, right any) bool {
	leftNumber, leftOK := asNumber(left)
	rightNumber, rightOK := asNumber(right)
	if leftOK && rightOK {
		return leftNumber == rightNumber
	}
	return reflect.DeepEqual(left, right)
}

func asNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case int32:
		return float64(typed), true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}
