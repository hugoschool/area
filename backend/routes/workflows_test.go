package routes_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/routes"
	"github.com/hugoschool/area/backend/workflow"
)

func newWorkflowRouter(t *testing.T) (*gin.Engine, *workflow.Service) {
	t.Helper()
	setup(t)
	service := routes.NewWorkflowService(true)
	router := gin.New()
	routes.RegisterRoutes(router, routes.WithWorkflowService(service))
	return router, service
}

func createWorkflow(t *testing.T, router http.Handler, token string, input workflow.WorkflowInput) workflow.WorkflowView {
	t.Helper()
	w := doJSON(router, http.MethodPost, "/workflows", token, input)
	if w.Code != http.StatusCreated {
		t.Fatalf("create workflow: expected %d, got %d: %s", http.StatusCreated, w.Code, w.Body.String())
	}
	var response struct {
		Workflow workflow.WorkflowView `json:"workflow"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("create workflow: invalid response: %v", err)
	}
	return response.Workflow
}

func actionNode(ref, service, name string, params map[string]any) workflow.NodeInput {
	return workflow.NodeInput{
		Ref:     ref,
		Kind:    workflow.KindAction,
		Service: service,
		Name:    name,
		Params:  params,
	}
}

func conditionNode(ref, service, name string, params map[string]any) workflow.NodeInput {
	return workflow.NodeInput{
		Ref:     ref,
		Kind:    workflow.KindCondition,
		Service: service,
		Name:    name,
		Params:  params,
	}
}

func reactionNode(ref, service, name string, params map[string]any) workflow.NodeInput {
	return workflow.NodeInput{
		Ref:     ref,
		Kind:    workflow.KindReaction,
		Service: service,
		Name:    name,
		Params:  params,
	}
}

func TestWorkflowCRUDAndOwnership(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	ownerToken := register(t, router, testUsername(t))
	otherToken := register(t, router, testUsername(t))

	view := createWorkflow(t, router, ownerToken, workflow.WorkflowInput{
		Name:    "CRUD workflow",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    "http://127.0.0.1:1/never",
			}),
		},
		Edges: []workflow.EdgeInput{
			{Source: "trigger", Target: "node_2"},
		},
	})
	if view.ID == 0 || view.WebhookURL == "" {
		t.Fatalf("expected workflow id and webhook URL, got %+v", view)
	}

	w := doRequest(router, http.MethodGet, "/workflows", ownerToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list workflows: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	w = doRequest(router, http.MethodGet, "/workflows/"+itoa(view.ID), otherToken, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("other user get: expected %d, got %d: %s", http.StatusNotFound, w.Code, w.Body.String())
	}

	w = doJSON(router, http.MethodPatch, "/workflows/"+itoa(view.ID), ownerToken, map[string]any{"enabled": false})
	if w.Code != http.StatusOK {
		t.Fatalf("disable workflow: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	w = doRequest(router, http.MethodDelete, "/workflows/"+itoa(view.ID), ownerToken, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete workflow: expected %d, got %d: %s", http.StatusNoContent, w.Code, w.Body.String())
	}

	w = doRequest(router, http.MethodGet, "/workflows/"+itoa(view.ID), ownerToken, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("get deleted workflow: expected %d, got %d: %s", http.StatusNotFound, w.Code, w.Body.String())
	}
}

func TestWebhookRunsConditionAndReactions(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))

	var mu sync.Mutex
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(body))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "Webhook demo",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    server.URL,
				"body":   "{\"step\":\"before\",\"priority\":\"{{ trigger.body.priority }}\"}",
			}),
			conditionNode("node_3", "core", "equals", map[string]any{
				"path":  "trigger.body.priority",
				"value": "high",
			}),
			reactionNode("node_4", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    server.URL,
				"body":   "{\"step\":\"true\"}",
			}),
			reactionNode("node_5", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    server.URL,
				"body":   "{\"step\":\"false\"}",
			}),
		},
		Edges: []workflow.EdgeInput{
			{Source: "trigger", Target: "node_2"},
			{Source: "node_2", Target: "node_3"},
			{Source: "node_3", Target: "node_4", Branch: "true"},
			{Source: "node_3", Target: "node_5", Branch: "false"},
		},
	})

	webhookPath := view.WebhookURL[strings.LastIndex(view.WebhookURL, "/")+1:]
	if webhookPath == "" || webhookPath == view.WebhookURL {
		t.Fatalf("unexpected webhook URL %q", view.WebhookURL)
	}

	w := doJSON(router, http.MethodPost, "/webhooks/"+webhookPath, "", map[string]any{"priority": "high"})
	if w.Code != http.StatusAccepted {
		t.Fatalf("webhook: expected %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
	}
	var webhookResponse struct {
		RunID     int64 `json:"run_id"`
		Duplicate bool  `json:"duplicate"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &webhookResponse); err != nil || webhookResponse.RunID == 0 {
		t.Fatalf("webhook: invalid response %q: %v", w.Body.String(), err)
	}

	w = doRequest(router, http.MethodGet, "/workflows/"+itoa(view.ID)+"/runs/"+itoa(webhookResponse.RunID), token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get run: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var runResponse struct {
		Run struct {
			Status string `json:"status"`
		} `json:"run"`
		Steps []struct {
			NodeRef string `json:"node_ref"`
			Status  string `json:"status"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &runResponse); err != nil {
		t.Fatalf("get run: invalid response: %v", err)
	}
	if runResponse.Run.Status != "succeeded" {
		t.Fatalf("expected succeeded run, got %q", runResponse.Run.Status)
	}
	if len(runResponse.Steps) != 3 {
		t.Fatalf("expected 3 steps, got %d: %s", len(runResponse.Steps), w.Body.String())
	}

	mu.Lock()
	requestCount := len(bodies)
	requestBodies := append([]string(nil), bodies...)
	mu.Unlock()
	if requestCount != 2 {
		t.Fatalf("expected 2 HTTP reactions, got %d: %v", requestCount, requestBodies)
	}

	w = doJSON(router, http.MethodPost, "/webhooks/"+webhookPath, "", map[string]any{"priority": "high"})
	if w.Code != http.StatusAccepted {
		t.Fatalf("duplicate webhook: expected %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &webhookResponse); err != nil || !webhookResponse.Duplicate {
		t.Fatalf("expected duplicate response, got %q", w.Body.String())
	}

	w = doJSON(router, http.MethodPost, "/webhooks/"+webhookPath, "", map[string]any{"priority": "low"})
	if w.Code != http.StatusAccepted {
		t.Fatalf("low webhook: expected %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
	}
	mu.Lock()
	if len(bodies) != 4 {
		t.Fatalf("expected 4 HTTP reactions after both branches, got %d: %v", len(bodies), bodies)
	}
	mu.Unlock()
}

func TestTimerWorkflow(t *testing.T) {
	router, service := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))

	var count int
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		count++
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "Timer demo",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "timer", "every", map[string]any{"interval_seconds": 10}),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    server.URL,
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})

	if err := service.TickTimers(context.Background(), time.Now().Add(20*time.Second)); err != nil {
		t.Fatalf("tick timers: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if count != 1 {
		t.Fatalf("expected one timer reaction, got %d", count)
	}

	runs, err := service.ListRuns(context.Background(), 0, view.ID, 10)
	if err == nil {
		t.Fatalf("expected ownership failure, got runs %v", runs)
	}
}

func TestWorkflowValidationRejectsTwoConditions(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))

	input := workflow.WorkflowInput{
		Name:    "invalid",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			conditionNode("node_2", "core", "exists", map[string]any{"path": "trigger.body"}),
			conditionNode("node_3", "core", "exists", map[string]any{"path": "trigger.body"}),
			reactionNode("node_4", "webhook", "request", map[string]any{"method": "POST", "url": "http://127.0.0.1:1"}),
			reactionNode("node_5", "webhook", "request", map[string]any{"method": "POST", "url": "http://127.0.0.1:1"}),
			reactionNode("node_6", "webhook", "request", map[string]any{"method": "POST", "url": "http://127.0.0.1:1"}),
		},
		Edges: []workflow.EdgeInput{
			{Source: "trigger", Target: "node_2"},
			{Source: "node_2", Target: "node_3", Branch: "true"},
			{Source: "node_2", Target: "node_4", Branch: "false"},
			{Source: "node_3", Target: "node_5", Branch: "true"},
			{Source: "node_3", Target: "node_6", Branch: "false"},
		},
	}
	w := doJSON(router, http.MethodPost, "/workflows", token, input)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
}

func TestCatalogEndpoint(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	w := doRequest(router, http.MethodGet, "/catalog", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("catalog: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var response struct {
		Version  int `json:"version"`
		Services []struct {
			ID      string `json:"id"`
			Actions []struct {
				Name string `json:"name"`
			} `json:"actions"`
		} `json:"services"`
		Conditions []struct {
			Name string `json:"name"`
		} `json:"conditions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("catalog: invalid response: %v", err)
	}
	if response.Version != 1 || len(response.Services) == 0 || len(response.Conditions) == 0 {
		t.Fatalf("unexpected catalog: %s", w.Body.String())
	}
}

func itoa(value int64) string {
	if value == 0 {
		return "0"
	}
	var digits [20]byte
	index := len(digits)
	for value > 0 {
		index--
		digits[index] = byte('0' + value%10)
		value /= 10
	}
	return string(digits[index:])
}
