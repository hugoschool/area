package connectors

import (
	"context"
	"testing"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

func coreConditionNode(params map[string]any, data map[string]map[string]any) workflow.NodeContext {
	return workflow.NodeContext{
		Node: models.WorkflowNode{Params: params},
		Data: data,
	}
}

func TestCoreConditions(t *testing.T) {
	data := map[string]map[string]any{
		"trigger": {
			"text":   "Hello World",
			"number": "42.5",
			"count":  float64(10),
			"list":   []any{"one", "two", "three"},
			"nested": map[string]any{"flag": true},
		},
	}
	tests := []struct {
		name    string
		handler func(context.Context, workflow.NodeContext) (bool, error)
		params  map[string]any
		want    bool
	}{
		{name: "equals string", handler: conditionEquals, params: map[string]any{"path": "trigger.text", "value": "Hello World"}, want: true},
		{name: "equals number coercion", handler: conditionEquals, params: map[string]any{"path": "trigger.number", "value": float64(42.5)}, want: true},
		{name: "equals missing", handler: conditionEquals, params: map[string]any{"path": "trigger.missing", "value": "x"}, want: false},
		{name: "equals invalid path", handler: conditionEquals, params: map[string]any{"path": "bad path!", "value": "x"}, want: false},
		{name: "equals empty path", handler: conditionEquals, params: map[string]any{"path": " ", "value": "x"}, want: false},
		{name: "not equals", handler: conditionNotEquals, params: map[string]any{"path": "trigger.text", "value": "Other"}, want: true},
		{name: "not equals false", handler: conditionNotEquals, params: map[string]any{"path": "trigger.text", "value": "Hello World"}, want: false},
		{name: "not equals missing", handler: conditionNotEquals, params: map[string]any{"path": "trigger.missing", "value": "x"}, want: false},
		{name: "contains string", handler: conditionContains, params: map[string]any{"path": "trigger.text", "value": "lo Wo"}, want: true},
		{name: "contains string miss", handler: conditionContains, params: map[string]any{"path": "trigger.text", "value": "zzz"}, want: false},
		{name: "contains list", handler: conditionContains, params: map[string]any{"path": "trigger.list", "value": "two"}, want: true},
		{name: "contains list miss", handler: conditionContains, params: map[string]any{"path": "trigger.list", "value": "nine"}, want: false},
		{name: "contains unsupported type", handler: conditionContains, params: map[string]any{"path": "trigger.count", "value": "10"}, want: false},
		{name: "contains missing", handler: conditionContains, params: map[string]any{"path": "trigger.missing", "value": "x"}, want: false},
		{name: "starts with", handler: conditionStartsWith, params: map[string]any{"path": "trigger.text", "value": "Hello"}, want: true},
		{name: "starts with miss", handler: conditionStartsWith, params: map[string]any{"path": "trigger.text", "value": "World"}, want: false},
		{name: "starts with non-string", handler: conditionStartsWith, params: map[string]any{"path": "trigger.count", "value": "1"}, want: false},
		{name: "starts with missing", handler: conditionStartsWith, params: map[string]any{"path": "trigger.missing", "value": "x"}, want: false},
		{name: "ends with", handler: conditionEndsWith, params: map[string]any{"path": "trigger.text", "value": "World"}, want: true},
		{name: "ends with miss", handler: conditionEndsWith, params: map[string]any{"path": "trigger.text", "value": "Hello"}, want: false},
		{name: "ends with non-string", handler: conditionEndsWith, params: map[string]any{"path": "trigger.count", "value": "0"}, want: false},
		{name: "ends with missing", handler: conditionEndsWith, params: map[string]any{"path": "trigger.missing", "value": "x"}, want: false},
		{name: "exists", handler: conditionExists, params: map[string]any{"path": "trigger.nested.flag"}, want: true},
		{name: "exists missing", handler: conditionExists, params: map[string]any{"path": "trigger.nested.nope"}, want: false},
		{name: "greater than", handler: conditionGreaterThan, params: map[string]any{"path": "trigger.count", "value": float64(9)}, want: true},
		{name: "greater than equal", handler: conditionGreaterThan, params: map[string]any{"path": "trigger.count", "value": float64(10)}, want: false},
		{name: "greater than non-number", handler: conditionGreaterThan, params: map[string]any{"path": "trigger.text", "value": float64(1)}, want: false},
		{name: "greater than missing", handler: conditionGreaterThan, params: map[string]any{"path": "trigger.missing", "value": float64(1)}, want: false},
		{name: "less than", handler: conditionLessThan, params: map[string]any{"path": "trigger.count", "value": float64(11)}, want: true},
		{name: "less than equal", handler: conditionLessThan, params: map[string]any{"path": "trigger.count", "value": float64(10)}, want: false},
		{name: "less than non-number", handler: conditionLessThan, params: map[string]any{"path": "trigger.text", "value": "5"}, want: false},
		{name: "less than missing", handler: conditionLessThan, params: map[string]any{"path": "trigger.missing", "value": float64(1)}, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.handler(context.Background(), coreConditionNode(test.params, data))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != test.want {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestAsNumberAndEqualValues(t *testing.T) {
	numbers := []any{float64(2.5), float32(2.5), int(2), int32(2), int64(2), "2"}
	for _, value := range numbers {
		number, ok := asNumber(value)
		if !ok {
			t.Fatalf("expected %v (%T) to be a number", value, value)
		}
		if number <= 0 {
			t.Fatalf("unexpected number %v from %v", number, value)
		}
	}
	if _, ok := asNumber("not-a-number"); ok {
		t.Fatal("expected invalid string to fail number conversion")
	}
	if _, ok := asNumber([]string{"x"}); ok {
		t.Fatal("expected slice to fail number conversion")
	}
	if !equalValues("2", 2.0) {
		t.Fatal("expected numeric string and number to be equal")
	}
	if !equalValues([]any{"a"}, []any{"a"}) {
		t.Fatal("expected deep equal slices")
	}
	if equalValues("2", "two") {
		t.Fatal("expected different values not equal")
	}
}

func TestCoreConditionRegistration(t *testing.T) {
	catalog := workflow.NewCatalog()
	if err := registerCoreConditions(catalog); err != nil {
		t.Fatalf("register core conditions: %v", err)
	}
	for _, name := range []string{"equals", "not_equals", "contains", "starts_with", "ends_with", "exists", "greater_than", "less_than"} {
		if _, ok := catalog.Condition("core", name); !ok {
			t.Fatalf("missing core condition %q", name)
		}
		if _, ok := catalog.ConditionHandler("core", name); !ok {
			t.Fatalf("missing core condition handler %q", name)
		}
	}
	if err := registerCoreConditions(catalog); err == nil {
		t.Fatal("expected duplicate condition registration to fail")
	}
}
