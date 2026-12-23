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
