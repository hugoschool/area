package routes_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/routes"
	"github.com/hugoschool/area/backend/workflow"
)

func cleanupWorkflow(t *testing.T, workflowID int64) {
	t.Helper()
	t.Cleanup(func() {
		testDB(t).Where("id = ?", workflowID).Delete(&models.Workflow{})
	})
}

func doProviderWebhook(router http.Handler, provider, token string, headers map[string]string, body []byte) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/providers/"+provider+"/webhooks/"+token, bytes.NewReader(body))
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, request)
	return w
}

type testProviderReceiver struct{}

func (testProviderReceiver) MaxBodyBytes() int64 {
	return 1024
}

func (testProviderReceiver) Receive(_ context.Context, delivery workflow.ProviderWebhookDelivery, registration workflow.ProviderWebhookRegistration) (workflow.ProviderWebhookResult, error) {
	if delivery.Headers.Get("X-Test-Signature") != registration.Secret {
		return workflow.ProviderWebhookResult{}, workflow.ErrInvalidSignature
	}
	if delivery.Headers.Get("X-Test-Event") == "ping" {
		return workflow.ProviderWebhookResult{
			Response: &workflow.ProviderWebhookResponse{
				StatusCode: http.StatusOK,
				Body:       map[string]any{"type": 1},
			},
		}, nil
	}
	var payload map[string]any
	if err := json.Unmarshal(delivery.Body, &payload); err != nil {
		return workflow.ProviderWebhookResult{}, workflow.ErrInvalidPayload
	}
	return workflow.ProviderWebhookResult{Event: "message", Payload: payload}, nil
}

type testProviderLifecycle struct{}

func (testProviderLifecycle) SyncWebhook(context.Context, workflow.ProviderWebhookSyncRequest) (map[string]any, error) {
	return map[string]any{}, nil
}

func (testProviderLifecycle) DeleteWebhook(context.Context, workflow.ProviderWebhookRemoveRequest) error {
	return nil
}

func TestProviderWebhookRouteDispatchesToRegisteredProvider(t *testing.T) {
	setup(t)
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")

	catalog := workflow.NewCatalog()
	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service: "test", Name: "event", DisplayName: "Test event", Trigger: workflow.TriggerWebhook,
		Publishes: []workflow.Publish{{Key: "message", Type: workflow.PublishString}},
	}); err != nil {
		t.Fatalf("register action: %v", err)
	}
	if err := catalog.RegisterActionWebhookHandler("test", "event", workflow.WebhookFunc(func(_ context.Context, request workflow.WebhookRequest) ([]workflow.WebhookEvent, error) {
		if request.Event != "message" {
			return nil, nil
		}
		message, _ := request.Payload["message"].(string)
		return []workflow.WebhookEvent{{
			EventKey: "test:" + message,
			Payload:  map[string]any{"message": message},
		}}, nil
	})); err != nil {
		t.Fatalf("register action handler: %v", err)
	}
	if err := catalog.RegisterReaction(workflow.ReactionDefinition{
		Service: "test", Name: "capture", DisplayName: "Capture",
	}, workflow.ReactionFunc(func(context.Context, workflow.NodeContext) (map[string]any, error) {
		return map[string]any{"captured": true}, nil
	})); err != nil {
		t.Fatalf("register reaction: %v", err)
	}
	if err := catalog.RegisterProviderWebhookReceiver("test", testProviderReceiver{}); err != nil {
		t.Fatalf("register receiver: %v", err)
	}
	if err := catalog.RegisterProviderWebhookLifecycle("test", testProviderLifecycle{}); err != nil {
		t.Fatalf("register lifecycle: %v", err)
	}

	service := workflow.NewService(testDB(t), catalog, workflow.Options{Sync: true, PublicBaseURL: "https://example.com"})
	cfg := testConfig()
	registry := testRegistry(cfg)
	router := gin.New()
	routes.RegisterRoutes(router, routes.Dependencies{
		DB:        testDB(t),
		Config:    cfg,
		Registry:  registry,
		Workflows: service,
	})
	token, userID := registerLocalUser(t)

	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "Provider webhook",
		Enabled: false,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "test", "event", nil),
			reactionNode("node_2", "test", "capture", nil),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})
	cleanupWorkflow(t, view.ID)

	var trigger models.WorkflowNode
	if err := testDB(t).Where("workflow_id = ? AND kind = ?", view.ID, workflow.KindAction).First(&trigger).Error; err != nil {
		t.Fatalf("load trigger node: %v", err)
	}
	if err := testDB(t).Create(&models.WorkflowProviderWebhook{
		WorkflowID: view.ID,
		NodeID:     trigger.ID,
		Provider:   "test",
		Token:      "test-token",
		Secret:     "test-secret",
		Metadata:   map[string]any{"channel": "general"},
	}).Error; err != nil {
		t.Fatalf("create provider webhook: %v", err)
	}
	if err := testDB(t).Model(&models.Workflow{}).Where("id = ?", view.ID).Update("enabled", true).Error; err != nil {
		t.Fatalf("enable workflow: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/providers/test/webhooks/test-token", strings.NewReader(`{"message":"hello"}`))
	request.Header.Set("X-Test-Signature", "test-secret")
	request.Header.Set("X-Test-Event", "message")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, request)
	if w.Code != http.StatusNoContent {
		t.Fatalf("provider webhook: expected %d, got %d: %s", http.StatusNoContent, w.Code, w.Body.String())
	}
	runs, err := service.ListRuns(context.Background(), userID, view.ID, 10)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 1 || runs[0].TriggerSource != "test" || runs[0].Payload["message"] != "hello" {
		t.Fatalf("unexpected runs: %+v", runs)
	}

	request = httptest.NewRequest(http.MethodPost, "/providers/test/webhooks/test-token", strings.NewReader(`{}`))
	request.Header.Set("X-Test-Signature", "wrong")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, request)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("invalid signature: expected %d, got %d: %s", http.StatusUnauthorized, w.Code, w.Body.String())
	}

	request = httptest.NewRequest(http.MethodPost, "/providers/test/webhooks/test-token", strings.NewReader(`{}`))
	request.Header.Set("X-Test-Signature", "test-secret")
	request.Header.Set("X-Test-Event", "ping")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, request)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"type":1`) {
		t.Fatalf("custom provider response: got %d: %s", w.Code, w.Body.String())
	}
}
