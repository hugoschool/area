package workflow

import (
	"context"
	"strings"
	"testing"

	"github.com/hugoschool/area/backend/models"
)

func TestRefsRenderingHelpers(t *testing.T) {
	if _, err := ParsePath(""); err == nil {
		t.Fatal("expected empty path error")
	}
	if _, err := ParsePath("bad path"); err == nil {
		t.Fatal("expected invalid path error")
	}
	if _, err := ParseTemplate("{{ trigger.a"); err == nil {
		t.Fatal("expected invalid template syntax")
	}
	if _, err := ParseTemplate("{{ trigger.a }} extra }}"); err == nil {
		t.Fatal("expected unbalanced close")
	}
	data := map[string]map[string]any{
		"trigger": {
			"nil":    nil,
			"string": "s",
			"bool":   true,
			"float":  float64(1.5),
			"f32":    float32(2.5),
			"int":    3,
			"int64":  int64(4),
			"object": map[string]any{"k": "v"},
			"slice":  []any{"a", "b"},
			"bad":    make(chan int),
		},
	}
	if _, ok := LookupPath(data, "missing", []string{"x"}); ok {
		t.Fatal("missing root should not resolve")
	}
	if _, ok := LookupPath(data, "trigger", []string{"string", "child"}); ok {
		t.Fatal("scalar traversal should not resolve")
	}
	if _, ok := LookupPath(data, "trigger", []string{"slice", "bad"}); ok {
		t.Fatal("non-numeric index should not resolve")
	}
	if _, ok := LookupPath(data, "trigger", []string{"slice", "-1"}); ok {
		t.Fatal("negative index should not resolve")
	}
	if value, ok := LookupRef(data, DataRef{Root: "trigger", Path: []string{"object", "k"}}); !ok || value != "v" {
		t.Fatalf("LookupRef = %v %v", value, ok)
	}
	for input, want := range map[string]string{
		"{{ trigger.nil }}":    "",
		"{{ trigger.string }}": "s",
		"{{ trigger.bool }}":   "true",
		"{{ trigger.float }}":  "1.5",
		"{{ trigger.f32 }}":    "2.5",
		"{{ trigger.int }}":    "3",
		"{{ trigger.int64 }}":  "4",
		"{{ trigger.object }}": `{"k":"v"}`,
		"{{ trigger.slice }}":  `["a","b"]`,
		"{{ trigger.bad }}":    "",
		"no refs":              "no refs",
	} {
		got, err := RenderTemplate(data, input)
		if err != nil || got != want {
			t.Fatalf("RenderTemplate(%q) = %q err=%v, want %q", input, got, err, want)
		}
	}
	if _, err := RenderTemplate(data, "{{ bad path }}"); err == nil {
		t.Fatal("expected invalid reference error")
	}
	if _, err := RenderTemplate(data, "{{ trigger.string }} {{"); err == nil {
		t.Fatal("expected invalid syntax error")
	}
	if out, err := RenderParams(data, nil); err != nil || len(out) != 0 {
		t.Fatalf("RenderParams nil = %v err=%v", out, err)
	}
	params := map[string]any{
		"text":    "{{ trigger.string }}",
		"nested":  map[string]any{"value": "{{ trigger.int }}", "keep": "raw"},
		"list":    []any{"{{ trigger.bool }}", 5},
		"number":  7,
		"skipped": "{{ trigger.string }}",
	}
	out, err := RenderParams(data, params, "skipped")
	if err != nil {
		t.Fatal(err)
	}
	if out["text"] != "s" || out["nested"].(map[string]any)["value"] != "3" || out["nested"].(map[string]any)["keep"] != "raw" ||
		out["list"].([]any)[0] != "true" || out["list"].([]any)[1] != 5 || out["number"] != 7 || out["skipped"] != "{{ trigger.string }}" {
		t.Fatalf("rendered params = %#v", out)
	}
	if _, err := RenderParams(data, map[string]any{"bad": "{{ trigger.missing" + "}}", "nested": map[string]any{"x": "{{ no good }}"}}); err == nil {
		t.Fatal("expected nested rendering error")
	}
	if _, err := RenderParams(data, map[string]any{"bad": "{{ bad path }}"}); err == nil {
		t.Fatal("expected render error")
	}
	if _, err := renderValue(data, map[string]any{"x": "{{ bad path }}"}, map[string]bool{}); err == nil {
		t.Fatal("expected map render error")
	}
	if _, err := renderValue(data, []any{"{{ bad path }}"}, map[string]bool{}); err == nil {
		t.Fatal("expected slice render error")
	}
}

func TestNumberValueAndValidateParams(t *testing.T) {
	numbers := []any{float64(1), float32(2), int(3), int32(4), int64(5), uint(6), uint32(7), uint64(8), " 9.5 "}
	for _, input := range numbers {
		if _, ok := numberValue(input); !ok {
			t.Fatalf("expected %v (%T) to be number", input, input)
		}
	}
	for _, input := range []any{"bad", true, []string{}, nil} {
		if _, ok := numberValue(input); ok {
			t.Fatalf("expected %v to not be number", input)
		}
	}
	min := 1.0
	max := 10.0
	defs := []Param{
		{Key: "required", Type: ParamString, Required: true},
		{Key: "text", Type: ParamText},
		{Key: "cron", Type: ParamString, Format: ParamFormatCron},
		{Key: "url", Type: ParamURL},
		{Key: "select", Type: ParamSelect, Options: []Option{{Value: "a", Label: "A"}}},
		{Key: "number", Type: ParamNumber, Min: &min, Max: &max},
		{Key: "boolean", Type: ParamBoolean},
		{Key: "json", Type: ParamJSON},
	}
	if problems := ValidateParams(defs, nil); len(problems) != 1 || !strings.Contains(problems[0], "required") {
		t.Fatalf("nil params problems = %v", problems)
	}
	valid := map[string]any{
		"required": "x",
		"text":     "text",
		"cron":     "*/5 * * * *",
		"url":      "https://example.com/path",
		"select":   "a",
		"number":   5,
		"boolean":  true,
		"json":     map[string]any{"any": "value"},
	}
	if problems := ValidateParams(defs, valid); len(problems) != 0 {
		t.Fatalf("valid params problems = %v", problems)
	}
	invalid := map[string]any{
		"required": "   ",
		"text":     5,
		"cron":     "not cron",
		"url":      "ftp://example.com",
		"select":   "b",
		"number":   "not-number",
		"boolean":  "yes",
		"unknown":  1,
	}
	problems := strings.Join(ValidateParams(defs, invalid), "|")
	for _, want := range []string{
		`parameter "required" is required`,
		`parameter "text" must be a string`,
		`parameter "cron":`,
		`parameter "url": unsupported URL scheme`,
		`parameter "select" has unsupported value`,
		`parameter "number" must be a number`,
		`parameter "boolean" must be a boolean`,
		`unknown parameter "unknown"`,
	} {
		if !strings.Contains(problems, want) {
			t.Fatalf("problems missing %q: %s", want, problems)
		}
	}
	dynamicURL := map[string]any{"required": "x", "url": "https://example.com/{{ trigger.id }}"}
	if problems := ValidateParams(defs, dynamicURL); !strings.Contains(strings.Join(problems, "|"), "static URL") {
		t.Fatalf("dynamic URL problems = %v", problems)
	}
	minViolation := map[string]any{"required": "x", "number": 0}
	maxViolation := map[string]any{"required": "x", "number": 11}
	if got := strings.Join(ValidateParams(defs, minViolation), "|"); !strings.Contains(got, "at least") {
		t.Fatalf("min violation = %v", got)
	}
	if got := strings.Join(ValidateParams(defs, maxViolation), "|"); !strings.Contains(got, "at most") {
		t.Fatalf("max violation = %v", got)
	}
	for _, input := range []string{"", "ftp://example.com", "https://", "http://example.com:bad"} {
		if err := validateURL(input); err == nil {
			t.Fatalf("expected invalid URL %q", input)
		}
	}
	if err := validateURL("https://example.com/x"); err != nil {
		t.Fatalf("valid URL: %v", err)
	}
	defaults := ApplyDefaults(defs, nil)
	if _, ok := defaults["required"]; ok {
		t.Fatal("required param without default should not get a default")
	}
}

func TestGraphAndValidationErrorHelpers(t *testing.T) {
	nodes := []models.WorkflowNode{
		{ID: 1, NodeRef: "trigger"},
		{ID: 2, NodeRef: "node_2"},
	}
	edges := []models.WorkflowEdge{
		{ID: 1, SourceNodeID: 1, TargetNodeID: 2},
		{ID: 2, SourceNodeID: 2, TargetNodeID: 1},
	}
	graph := NewGraph(models.Workflow{ID: 1}, nodes, edges)
	if node, ok := graph.NodeByRef("node_2"); !ok || node.ID != 2 {
		t.Fatalf("NodeByRef = %v %v", node, ok)
	}
	if _, ok := graph.NodeByRef("missing"); ok {
		t.Fatal("missing ref should not resolve")
	}
	if incoming := graph.Incoming(2); len(incoming) != 1 || incoming[0].ID != 1 {
		t.Fatalf("Incoming(2) = %v", incoming)
	}
	if incoming := graph.Incoming(99); len(incoming) != 0 {
		t.Fatalf("Incoming(99) = %v", incoming)
	}
	err := invalid("a %d", 1)
	if err.Problem() != "a 1" || err.Error() != "workflow: invalid: a 1" {
		t.Fatalf("problem=%q error=%q", err.Problem(), err.Error())
	}
}

func TestCatalogValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		service string
		capName string
		display string
		params  []Param
		publish []Publish
		want    string
	}{
		{name: "empty service", want: "empty service"},
		{name: "empty name", service: "svc", want: "empty name"},
		{name: "empty display", service: "svc", capName: "name", want: "no display name"},
		{name: "empty param key", service: "svc", capName: "name", display: "N", params: []Param{{Type: ParamString}}, want: "empty key"},
		{name: "duplicate param", service: "svc", capName: "name", display: "N", params: []Param{{Key: "k", Type: ParamString}, {Key: "k", Type: ParamString}}, want: "duplicate parameter"},
		{name: "unknown param type", service: "svc", capName: "name", display: "N", params: []Param{{Key: "k", Type: "weird"}}, want: "unknown parameter type"},
		{name: "select no options", service: "svc", capName: "name", display: "N", params: []Param{{Key: "k", Type: ParamSelect}}, want: "has no options"},
		{name: "unknown format", service: "svc", capName: "name", display: "N", params: []Param{{Key: "k", Type: ParamString, Format: "xml"}}, want: "unknown format"},
		{name: "format wrong type", service: "svc", capName: "name", display: "N", params: []Param{{Key: "k", Type: ParamNumber, Format: ParamFormatCron}}, want: "cannot use format"},
		{name: "empty publish key", service: "svc", capName: "name", display: "N", publish: []Publish{{Type: PublishString}}, want: "empty name"},
		{name: "duplicate publish", service: "svc", capName: "name", display: "N", publish: []Publish{{Key: "k", Type: PublishString}, {Key: "k", Type: PublishString}}, want: "publishes"},
		{name: "unknown publish type", service: "svc", capName: "name", display: "N", publish: []Publish{{Key: "k", Type: "weird"}}, want: "unknown publish type"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateCapability(tc.service, tc.capName, tc.display, tc.params, tc.publish)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
	if err := validateCapability("svc", "name", "N", []Param{{Key: "k", Type: ParamString, Format: ParamFormatCron}}, []Publish{{Key: "out", Type: PublishAny}}); err != nil {
		t.Fatalf("valid capability: %v", err)
	}

	catalog := NewCatalog()
	conditionHandler := ConditionFunc(func(context.Context, NodeContext) (bool, error) { return true, nil })
	reactionHandler := ReactionFunc(func(context.Context, NodeContext) (map[string]any, error) { return nil, nil })
	webhookHandler := WebhookFunc(func(context.Context, WebhookRequest) ([]WebhookEvent, error) { return nil, nil })
	eventHandler := ProviderEventHandlerFunc(func(context.Context, ProviderEventRequest) ([]ProviderEventMatch, error) { return nil, nil })
	eventSource := extraEventSource{provider: "svc"}
	validator := fakeNodeValidator{}
	refresher := fakeTokenRefresher{}
	unlinkHook := AccountUnlinkHookFunc(func(int64) {})
	lifecycle := fakeLifecycle{}
	receiver := fakeReceiver{}

	if err := catalog.RegisterReaction(ReactionDefinition{Service: "svc", Name: "r", DisplayName: "R"}, nil); err == nil {
		t.Fatal("expected nil reaction handler error")
	}
	if err := catalog.RegisterCondition(ConditionDefinition{Service: "svc", Name: "c", DisplayName: "C"}, nil); err == nil {
		t.Fatal("expected nil condition handler error")
	}
	action := ActionDefinition{Service: "svc", Name: "a", DisplayName: "A", Trigger: TriggerEvent, Publishes: []Publish{}}
	if err := catalog.RegisterAction(action); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterAction(action); err == nil {
		t.Fatal("expected duplicate action error")
	}
	if err := catalog.RegisterAction(ActionDefinition{Service: "svc", Name: "bad", DisplayName: "B", Trigger: "weird"}); err == nil {
		t.Fatal("expected invalid trigger error")
	}
	if err := catalog.RegisterActionWebhookHandler("missing", "a", webhookHandler); err == nil {
		t.Fatal("expected unregistered action webhook error")
	}
	if err := catalog.RegisterActionWebhookHandler("svc", "a", webhookHandler); err == nil {
		t.Fatal("expected non-webhook action error")
	}
	if err := catalog.RegisterActionWebhookHandler("svc", "w", nil); err == nil {
		t.Fatal("expected nil webhook handler error")
	}
	webhookAction := ActionDefinition{Service: "svc", Name: "w", DisplayName: "W", Trigger: TriggerWebhook, Publishes: []Publish{}}
	if err := catalog.RegisterAction(webhookAction); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterActionWebhookHandler("svc", "w", webhookHandler); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterActionWebhookHandler("svc", "w", webhookHandler); err == nil {
		t.Fatal("expected duplicate webhook handler error")
	}
	if err := catalog.RegisterActionEventHandler("missing", "a", eventHandler); err == nil {
		t.Fatal("expected unregistered action event error")
	}
	if err := catalog.RegisterActionEventHandler("svc", "w", eventHandler); err == nil {
		t.Fatal("expected non-event action error")
	}
	if err := catalog.RegisterActionEventHandler("svc", "a", nil); err == nil {
		t.Fatal("expected empty event handler error")
	}
	if err := catalog.RegisterActionEventHandler("svc", "a", eventHandler); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterActionEventHandler("svc", "a", eventHandler); err == nil {
		t.Fatal("expected duplicate event handler error")
	}
	reaction := ReactionDefinition{Service: "svc", Name: "r", DisplayName: "R", Publishes: []Publish{}}
	if err := catalog.RegisterReaction(reaction, reactionHandler); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterReaction(reaction, reactionHandler); err == nil {
		t.Fatal("expected duplicate reaction error")
	}
	condition := ConditionDefinition{Service: "svc", Name: "c", DisplayName: "C", Publishes: []Publish{}}
	if err := catalog.RegisterCondition(condition, conditionHandler); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterCondition(condition, conditionHandler); err == nil {
		t.Fatal("expected duplicate condition error")
	}
	if err := catalog.RegisterProviderEventSource(nil); err == nil {
		t.Fatal("expected nil event source error")
	}
	if err := catalog.RegisterProviderEventSource(emptyProviderEventSource{}); err == nil {
		t.Fatal("expected empty provider error")
	}
	if err := catalog.RegisterProviderEventSource(eventSource); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterProviderEventSource(eventSource); err == nil {
		t.Fatal("expected duplicate event source error")
	}
	if err := catalog.RegisterProviderNodeValidator("", validator); err == nil {
		t.Fatal("expected empty validator service error")
	}
	if err := catalog.RegisterProviderNodeValidator("svc", nil); err == nil {
		t.Fatal("expected nil validator error")
	}
	if err := catalog.RegisterProviderNodeValidator("svc", validator); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterProviderNodeValidator("svc", validator); err == nil {
		t.Fatal("expected duplicate validator error")
	}
	if err := catalog.RegisterAccountTokenRefresher("", refresher); err == nil {
		t.Fatal("expected empty refresher service error")
	}
	if err := catalog.RegisterAccountTokenRefresher("svc", nil); err == nil {
		t.Fatal("expected nil refresher error")
	}
	if err := catalog.RegisterAccountTokenRefresher("svc", refresher); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterAccountTokenRefresher("svc", refresher); err == nil {
		t.Fatal("expected duplicate refresher error")
	}
	if err := catalog.RegisterAccountUnlinkHook("", unlinkHook); err == nil {
		t.Fatal("expected empty unlink hook service error")
	}
	if err := catalog.RegisterAccountUnlinkHook("svc", nil); err == nil {
		t.Fatal("expected nil unlink hook error")
	}
	if err := catalog.RegisterAccountUnlinkHook("svc", unlinkHook); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterAccountUnlinkHook("svc", unlinkHook); err == nil {
		t.Fatal("expected duplicate unlink hook error")
	}
	if err := catalog.RegisterProviderWebhookLifecycle("", lifecycle); err == nil {
		t.Fatal("expected empty lifecycle service error")
	}
	if err := catalog.RegisterProviderWebhookLifecycle("svc", nil); err == nil {
		t.Fatal("expected nil lifecycle error")
	}
	if err := catalog.RegisterProviderWebhookLifecycle("svc", lifecycle); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterProviderWebhookLifecycle("svc", lifecycle); err == nil {
		t.Fatal("expected duplicate lifecycle error")
	}
	if err := catalog.RegisterProviderWebhookReceiver("", receiver); err == nil {
		t.Fatal("expected empty receiver service error")
	}
	if err := catalog.RegisterProviderWebhookReceiver("svc", nil); err == nil {
		t.Fatal("expected nil receiver error")
	}
	if err := catalog.RegisterProviderWebhookReceiver("svc", receiver); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterProviderWebhookReceiver("svc", receiver); err == nil {
		t.Fatal("expected duplicate receiver error")
	}
	if _, _, ok := definitionForNode(catalog, KindAction, "svc", "a"); !ok {
		t.Fatal("action definition missing")
	}
	if _, _, ok := definitionForNode(catalog, KindCondition, "svc", "c"); !ok {
		t.Fatal("condition definition missing")
	}
	if _, _, ok := definitionForNode(catalog, KindReaction, "svc", "r"); !ok {
		t.Fatal("reaction definition missing")
	}
	if _, _, ok := definitionForNode(catalog, "weird", "svc", "a"); ok {
		t.Fatal("unknown kind should not resolve")
	}
}

type extraEventSource struct{ provider string }

func (f extraEventSource) Provider() string                                   { return f.provider }
func (f extraEventSource) Configured() bool                                   { return true }
func (f extraEventSource) Run(context.Context, ProviderEventDispatcher) error { return nil }

type emptyProviderEventSource struct{}

func (emptyProviderEventSource) Provider() string { return "" }
func (emptyProviderEventSource) Configured() bool { return true }
func (emptyProviderEventSource) Run(context.Context, ProviderEventDispatcher) error {
	return nil
}

type fakeNodeValidator struct{}

func (fakeNodeValidator) ValidateNode(context.Context, ProviderNodeValidationRequest) error {
	return nil
}

type fakeTokenRefresher struct{}

func (fakeTokenRefresher) RefreshAccountToken(context.Context, int64, int64, string) (string, error) {
	return "", nil
}

type fakeLifecycle struct{}

func (fakeLifecycle) SyncWebhook(context.Context, ProviderWebhookSyncRequest) (map[string]any, error) {
	return nil, nil
}
func (fakeLifecycle) DeleteWebhook(context.Context, ProviderWebhookRemoveRequest) error { return nil }

type fakeReceiver struct{}

func (fakeReceiver) MaxBodyBytes() int64 { return 1 }
func (fakeReceiver) Receive(context.Context, ProviderWebhookDelivery, ProviderWebhookRegistration) (ProviderWebhookResult, error) {
	return ProviderWebhookResult{}, nil
}
