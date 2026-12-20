package workflow_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hugoschool/area/backend/workflow"
)

func TestRegisterWebhookActionHandlerAndProvisioner(t *testing.T) {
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

	provisioner := &stubWebhookProvisioner{}
	if err := catalog.RegisterWebhookProvisioner("test", provisioner); err != nil {
		t.Fatalf("register provisioner: %v", err)
	}
	if _, ok := catalog.WebhookProvisioner("test"); !ok {
		t.Fatal("provisioner is missing after registration")
	}
	if err := catalog.RegisterWebhookProvisioner("test", provisioner); err == nil {
		t.Fatal("duplicate provisioner registration should fail")
	}
	if err := catalog.RegisterWebhookProvisioner("test", nil); err == nil {
		t.Fatal("nil provisioners should be rejected")
	}
}

type stubWebhookProvisioner struct{}

func (stubWebhookProvisioner) CreateWebhook(context.Context, workflow.WebhookProvisionRequest) (int64, error) {
	return 1, nil
}

func (stubWebhookProvisioner) UpdateWebhook(context.Context, workflow.WebhookProvisionRequest) error {
	return nil
}

func (stubWebhookProvisioner) DeleteWebhook(context.Context, workflow.WebhookProvisionRequest) error {
	return nil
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
