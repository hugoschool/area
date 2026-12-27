package workflow_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hugoschool/area/backend/workflow"
)

func TestRegisterWebhookActionHandlerAndLifecycle(t *testing.T) {
	catalog := workflow.NewCatalog()
	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service:     "test",
		Name:        "hook",
		DisplayName: "Hook",
		Trigger:     workflow.TriggerWebhook,
		Publishes:   []workflow.Publish{},
	}); err != nil {
		t.Fatalf("register webhook action: %v", err)
	}
	if _, ok := catalog.ActionWebhookHandler("test", "hook"); ok {
		t.Fatal("webhook handler should not exist before registration")
	}

	handler := workflow.WebhookFunc(func(_ context.Context, _ workflow.WebhookRequest) ([]workflow.WebhookEvent, error) {
		return []workflow.WebhookEvent{}, nil
	})
	if err := catalog.RegisterActionWebhookHandler("test", "hook", handler); err != nil {
		t.Fatalf("register webhook handler: %v", err)
	}
	if _, ok := catalog.ActionWebhookHandler("test", "hook"); !ok {
		t.Fatal("webhook handler is missing after registration")
	}
	if err := catalog.RegisterActionWebhookHandler("test", "hook", handler); err == nil {
		t.Fatal("duplicate webhook handler registration should fail")
	}
	if err := catalog.RegisterActionWebhookHandler("test", "missing", handler); err == nil {
		t.Fatal("unknown actions should not accept a webhook handler")
	}

	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service:     "test",
		Name:        "timer",
		DisplayName: "Timer",
		Trigger:     workflow.TriggerTimer,
		Publishes:   []workflow.Publish{},
	}); err != nil {
		t.Fatalf("register timer action: %v", err)
	}
	if err := catalog.RegisterActionWebhookHandler("test", "timer", handler); err == nil {
		t.Fatal("non-webhook actions should not accept a webhook handler")
	}
	if err := catalog.RegisterActionWebhookHandler("test", "hook", nil); err == nil {
		t.Fatal("nil webhook handlers should be rejected")
	}

	lifecycle := stubProviderWebhookLifecycle{}
	if err := catalog.RegisterProviderWebhookLifecycle("test", lifecycle); err != nil {
		t.Fatalf("register lifecycle: %v", err)
	}
	if _, ok := catalog.ProviderWebhookLifecycle("test"); !ok {
		t.Fatal("lifecycle is missing after registration")
	}
	if err := catalog.RegisterProviderWebhookLifecycle("test", lifecycle); err == nil {
		t.Fatal("duplicate lifecycle registration should fail")
	}
	if err := catalog.RegisterProviderWebhookLifecycle("", lifecycle); err == nil {
		t.Fatal("lifecycles with an empty service should be rejected")
	}
	if err := catalog.RegisterProviderWebhookLifecycle("other", nil); err == nil {
		t.Fatal("nil lifecycles should be rejected")
	}

	receiver := stubProviderWebhookReceiver{}
	if err := catalog.RegisterProviderWebhookReceiver("test", receiver); err != nil {
		t.Fatalf("register receiver: %v", err)
	}
	if _, ok := catalog.ProviderWebhookReceiver("test"); !ok {
		t.Fatal("receiver is missing after registration")
	}
	if err := catalog.RegisterProviderWebhookReceiver("test", receiver); err == nil {
		t.Fatal("duplicate receiver registration should fail")
	}
	if err := catalog.RegisterProviderWebhookReceiver("", receiver); err == nil {
		t.Fatal("receivers with an empty service should be rejected")
	}
	if err := catalog.RegisterProviderWebhookReceiver("other", nil); err == nil {
		t.Fatal("nil receivers should be rejected")
	}
}

func TestRegisterEventActionInfrastructure(t *testing.T) {
	catalog := workflow.NewCatalog()
	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service:     "test",
		Name:        "message",
		DisplayName: "Message",
		Trigger:     workflow.TriggerEvent,
		Publishes:   []workflow.Publish{},
	}); err != nil {
		t.Fatalf("register event action: %v", err)
	}
	if _, ok := catalog.ActionEventHandler("test", "message"); ok {
		t.Fatal("event handler should not exist before registration")
	}

	handler := workflow.ProviderEventHandlerFunc(func(_ context.Context, _ workflow.ProviderEventRequest) ([]workflow.ProviderEventMatch, error) {
		return nil, nil
	})
	if err := catalog.RegisterActionEventHandler("test", "message", handler); err != nil {
		t.Fatalf("register event handler: %v", err)
	}
	if _, ok := catalog.ActionEventHandler("test", "message"); !ok {
		t.Fatal("event handler is missing after registration")
	}
	if err := catalog.RegisterActionEventHandler("test", "message", handler); err == nil {
		t.Fatal("duplicate event handler registration should fail")
	}
	if err := catalog.RegisterActionEventHandler("test", "missing", handler); err == nil {
		t.Fatal("unknown actions should not accept an event handler")
	}
	if err := catalog.RegisterActionEventHandler("test", "message", nil); err == nil {
		t.Fatal("nil event handlers should be rejected")
	}

	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service:     "test",
		Name:        "hook",
		DisplayName: "Hook",
		Trigger:     workflow.TriggerWebhook,
		Publishes:   []workflow.Publish{},
	}); err != nil {
		t.Fatalf("register webhook action: %v", err)
	}
	if err := catalog.RegisterActionEventHandler("test", "hook", handler); err == nil {
		t.Fatal("non-event actions should not accept an event handler")
	}

	source := stubProviderEventSource{provider: "test"}
	if err := catalog.RegisterProviderEventSource(source); err != nil {
		t.Fatalf("register event source: %v", err)
	}
	sources := catalog.ProviderEventSources()
	if len(sources) != 1 || sources[0].Provider() != "test" {
		t.Fatalf("unexpected event sources: %+v", sources)
	}
	if err := catalog.RegisterProviderEventSource(source); err == nil {
		t.Fatal("duplicate event source registration should fail")
	}
	if err := catalog.RegisterProviderEventSource(nil); err == nil {
		t.Fatal("nil event source should be rejected")
	}
	if err := catalog.RegisterProviderEventSource(stubProviderEventSource{}); err == nil {
		t.Fatal("event source with empty provider should be rejected")
	}

	validator := stubProviderNodeValidator{}
	if err := catalog.RegisterProviderNodeValidator("test", validator); err != nil {
		t.Fatalf("register node validator: %v", err)
	}
	if _, ok := catalog.ProviderNodeValidator("test"); !ok {
		t.Fatal("node validator is missing after registration")
	}
	if err := catalog.RegisterProviderNodeValidator("test", validator); err == nil {
		t.Fatal("duplicate node validator registration should fail")
	}
	if err := catalog.RegisterProviderNodeValidator("", validator); err == nil {
		t.Fatal("node validator with empty service should be rejected")
	}
	if err := catalog.RegisterProviderNodeValidator("other", nil); err == nil {
		t.Fatal("nil node validator should be rejected")
	}

	refresher := stubAccountTokenRefresher{}
	if err := catalog.RegisterAccountTokenRefresher("test", refresher); err != nil {
		t.Fatalf("register account refresher: %v", err)
	}
	if _, ok := catalog.AccountTokenRefresher("test"); !ok {
		t.Fatal("account refresher is missing after registration")
	}
	if err := catalog.RegisterAccountTokenRefresher("test", refresher); err == nil {
		t.Fatal("duplicate account refresher registration should fail")
	}
	if err := catalog.RegisterAccountTokenRefresher("", refresher); err == nil {
		t.Fatal("account refresher with empty service should be rejected")
	}
	if err := catalog.RegisterAccountTokenRefresher("other", nil); err == nil {
		t.Fatal("nil account refresher should be rejected")
	}

	unlinkHook := stubAccountUnlinkHook{}
	if err := catalog.RegisterAccountUnlinkHook("test", unlinkHook); err != nil {
		t.Fatalf("register account unlink hook: %v", err)
	}
	if _, ok := catalog.AccountUnlinkHook("test"); !ok {
		t.Fatal("account unlink hook is missing")
	}
	if err := catalog.RegisterAccountUnlinkHook("test", unlinkHook); err == nil {
		t.Fatal("duplicate account unlink hook registration should fail")
	}
	if err := catalog.RegisterAccountUnlinkHook("", unlinkHook); err == nil {
		t.Fatal("account unlink hook with empty service should be rejected")
	}
	if err := catalog.RegisterAccountUnlinkHook("other", nil); err == nil {
		t.Fatal("nil account unlink hook should be rejected")
	}
}

func TestRegisterActionRejectsUnknownTrigger(t *testing.T) {
	catalog := workflow.NewCatalog()
	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service: "test", Name: "bad", DisplayName: "Bad", Trigger: "unknown",
	}); err == nil {
		t.Fatal("expected unknown trigger to be rejected")
	}
	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service: "test", Name: "event", DisplayName: "Event", Trigger: workflow.TriggerEvent,
	}); err != nil {
		t.Fatalf("register event action: %v", err)
	}
}

type stubProviderEventSource struct {
	provider string
}

func (s stubProviderEventSource) Provider() string { return s.provider }

func (s stubProviderEventSource) Configured() bool { return true }

func (s stubProviderEventSource) Run(context.Context, workflow.ProviderEventDispatcher) error {
	return nil
}

type stubProviderNodeValidator struct{}

func (stubProviderNodeValidator) ValidateNode(context.Context, workflow.ProviderNodeValidationRequest) error {
	return nil
}

type stubAccountTokenRefresher struct{}

func (stubAccountTokenRefresher) RefreshAccountToken(context.Context, int64, int64, string) (string, error) {
	return "token", nil
}

type stubAccountUnlinkHook struct{}

func (stubAccountUnlinkHook) AccountUnlinked(int64) {}

type stubProviderWebhookLifecycle struct{}

func (stubProviderWebhookLifecycle) SyncWebhook(context.Context, workflow.ProviderWebhookSyncRequest) (map[string]any, error) {
	return map[string]any{}, nil
}

func (stubProviderWebhookLifecycle) DeleteWebhook(context.Context, workflow.ProviderWebhookRemoveRequest) error {
	return nil
}

type stubProviderWebhookReceiver struct{}

func (stubProviderWebhookReceiver) MaxBodyBytes() int64 {
	return 1024
}

func (stubProviderWebhookReceiver) Receive(context.Context, workflow.ProviderWebhookDelivery, workflow.ProviderWebhookRegistration) (workflow.ProviderWebhookResult, error) {
	return workflow.ProviderWebhookResult{}, nil
}

func TestDefinitionsAlwaysExposeRequiresAccount(t *testing.T) {
	action, err := json.Marshal(workflow.ActionDefinition{
		Service: "test", Name: "action", DisplayName: "Action", Trigger: workflow.TriggerWebhook,
	})
	if err != nil {
		t.Fatalf("marshal action: %v", err)
	}
	reaction, err := json.Marshal(workflow.ReactionDefinition{
		Service: "test", Name: "reaction", DisplayName: "Reaction",
	})
	if err != nil {
		t.Fatalf("marshal reaction: %v", err)
	}
	for name, encoded := range map[string][]byte{"action": action, "reaction": reaction} {
		if !strings.Contains(string(encoded), `"requires_account":false`) {
			t.Errorf("%s definition should include requires_account: %s", name, encoded)
		}
	}
}
