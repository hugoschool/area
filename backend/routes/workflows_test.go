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

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/routes"
	"github.com/hugoschool/area/backend/workflow"
)

func newWorkflowRouter(t *testing.T) (*gin.Engine, *workflow.Service) {
	t.Helper()
	setup(t)
	// The test reaction servers listen on loopback, which the SSRF guard blocks
	// by default.
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	cfg := testConfig()
	registry := testRegistry(cfg)
	service := routes.NewWorkflowService(testDB(t), registry, cfg, true)
	router := gin.New()
	routes.RegisterRoutes(router, routes.Dependencies{
		DB:        testDB(t),
		Config:    cfg,
		Registry:  registry,
		Workflows: service,
	})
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

	w = doRequest(router, http.MethodGet, "/workflows/"+itoa(view.ID)+"/runs/999999", ownerToken, nil)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "run not found") {
		t.Fatalf("missing run: expected run not found, got %d: %s", w.Code, w.Body.String())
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

func TestWebhookFiltersSensitiveDataAndCapsEventKey(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "Webhook filtering",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    server.URL,
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})

	webhookPath := view.WebhookURL[strings.LastIndex(view.WebhookURL, "/")+1:]
	req := httptest.NewRequest(http.MethodPost, "/webhooks/"+webhookPath+"?token=secret&page=2", strings.NewReader(`{"priority":"high"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("Cookie", "session=secret")
	req.Header.Set("X-Trace", "abc")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("webhook: expected %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
	}

	var webhookResponse struct {
		RunID int64 `json:"run_id"`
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
			Payload map[string]any `json:"payload"`
		} `json:"run"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &runResponse); err != nil {
		t.Fatalf("get run: invalid response: %v", err)
	}
	headers, _ := runResponse.Run.Payload["headers"].(map[string]any)
	for _, key := range []string{"Authorization", "Cookie"} {
		if _, present := headers[key]; present {
			t.Errorf("expected %q to be filtered from the run payload", key)
		}
	}
	if headers["X-Trace"] != "abc" {
		t.Errorf("expected safe header to be kept, got %v", headers)
	}
	query, _ := runResponse.Run.Payload["query"].(map[string]any)
	if _, present := query["token"]; present {
		t.Error("expected token query parameter to be filtered from the run payload")
	}
	if query["page"] != "2" {
		t.Errorf("expected safe query parameter to be kept, got %v", query)
	}

	req = httptest.NewRequest(http.MethodPost, "/webhooks/"+webhookPath, strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-AREA-Event-ID", strings.Repeat("x", 513))
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("oversized event id: expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
}

func TestCreateRunIfAbsentIsAtomicAndDeduplicates(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))
	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "Run transaction",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    "http://127.0.0.1:1/never",
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})
	t.Cleanup(func() {
		testDB(t).Where("workflow_id = ?", view.ID).Delete(&models.WorkflowEventKey{})
		testDB(t).Where("workflow_id = ?", view.ID).Delete(&models.WorkflowRun{})
	})

	store := workflow.NewStore(testDB(t))
	ctx := context.Background()
	triggerID := view.Nodes[0].ID
	eventKey := "dedupe-" + testUsername(t)
	run := &models.WorkflowRun{
		WorkflowID:    view.ID,
		TriggerNodeID: &triggerID,
		TriggerSource: workflow.SourceWebhook,
		EventKey:      eventKey,
		Payload:       map[string]any{},
	}
	duplicate, err := store.CreateRunIfAbsent(ctx, run, true)
	if err != nil || duplicate {
		t.Fatalf("first insert: duplicate=%v err=%v", duplicate, err)
	}
	if run.ID == 0 {
		t.Fatal("first insert did not assign a run id")
	}

	replay := &models.WorkflowRun{
		WorkflowID:    view.ID,
		TriggerNodeID: &triggerID,
		TriggerSource: workflow.SourceWebhook,
		EventKey:      eventKey,
		Payload:       map[string]any{},
	}
	duplicate, err = store.CreateRunIfAbsent(ctx, replay, true)
	if err != nil || !duplicate {
		t.Fatalf("replay: duplicate=%v err=%v", duplicate, err)
	}

	rollbackKey := "rollback-" + testUsername(t)
	invalid := &models.WorkflowRun{
		WorkflowID:    view.ID,
		TriggerNodeID: &triggerID,
		TriggerSource: "not-a-source",
		EventKey:      rollbackKey,
		Payload:       map[string]any{},
	}
	if _, err := store.CreateRunIfAbsent(ctx, invalid, true); err == nil {
		t.Fatal("expected invalid run insert to fail")
	}
	var count int64
	if err := testDB(t).Model(&models.WorkflowEventKey{}).
		Where("workflow_id = ? AND event_key = ?", view.ID, rollbackKey).
		Count(&count).Error; err != nil {
		t.Fatalf("count event keys: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected failed run insert to roll back the event key, found %d", count)
	}
}

func TestFailExpiredRunsKeepsPendingAndFreshRunning(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))
	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "Run recovery",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    "http://127.0.0.1:1/never",
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})
	t.Cleanup(func() {
		testDB(t).Where("workflow_id = ?", view.ID).Delete(&models.WorkflowEventKey{})
		testDB(t).Where("workflow_id = ?", view.ID).Delete(&models.WorkflowRun{})
	})

	store := workflow.NewStore(testDB(t))
	ctx := context.Background()
	triggerID := view.Nodes[0].ID
	newRun := func(prefix string) *models.WorkflowRun {
		run := &models.WorkflowRun{
			WorkflowID:    view.ID,
			TriggerNodeID: &triggerID,
			TriggerSource: workflow.SourceWebhook,
			EventKey:      prefix + "-" + testUsername(t),
			Payload:       map[string]any{},
			Status:        models.RunPending,
		}
		if _, err := store.CreateRunIfAbsent(ctx, run, false); err != nil {
			t.Fatalf("create %s run: %v", prefix, err)
		}
		return run
	}
	pending := newRun("pending")
	fresh := newRun("fresh")
	if _, claimed, err := store.ClaimRun(ctx, fresh.ID, "worker-fresh", time.Hour); err != nil || !claimed {
		t.Fatalf("claim fresh run: claimed=%v err=%v", claimed, err)
	}
	expired := newRun("expired")
	if _, claimed, err := store.ClaimRun(ctx, expired.ID, "worker-expired", time.Minute); err != nil || !claimed {
		t.Fatalf("claim expired run: claimed=%v err=%v", claimed, err)
	}
	if err := testDB(t).Model(&models.WorkflowRun{}).
		Where("id = ?", expired.ID).
		Update("lease_expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatalf("expire lease: %v", err)
	}

	if _, err := store.FailExpiredRuns(ctx, time.Now(), time.Minute); err != nil {
		t.Fatalf("fail expired runs: %v", err)
	}
	gotPending, err := store.GetRunByID(ctx, pending.ID)
	if err != nil {
		t.Fatalf("get pending run: %v", err)
	}
	if gotPending.Status != models.RunPending {
		t.Fatalf("expected pending run to stay pending, got %q", gotPending.Status)
	}
	gotFresh, err := store.GetRunByID(ctx, fresh.ID)
	if err != nil {
		t.Fatalf("get fresh run: %v", err)
	}
	if gotFresh.Status != models.RunRunning {
		t.Fatalf("expected fresh running run to stay running, got %q", gotFresh.Status)
	}
	gotExpired, err := store.GetRunByID(ctx, expired.ID)
	if err != nil {
		t.Fatalf("get expired run: %v", err)
	}
	if gotExpired.Status != models.RunFailed {
		t.Fatalf("expected expired run to be failed, got %q", gotExpired.Status)
	}
	ids, err := store.PendingRunIDs(ctx, time.Time{}, 500)
	if err != nil {
		t.Fatalf("list pending runs: %v", err)
	}
	found := false
	for _, id := range ids {
		if id == pending.ID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected pending run %d in %v", pending.ID, ids)
	}
}

func TestServiceRecoversPendingRun(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "Pending recovery service",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    server.URL,
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})
	t.Cleanup(func() {
		testDB(t).Where("workflow_id = ?", view.ID).Delete(&models.WorkflowEventKey{})
		testDB(t).Where("workflow_id = ?", view.ID).Delete(&models.WorkflowRun{})
	})

	store := workflow.NewStore(testDB(t))
	ctx := context.Background()
	triggerID := view.Nodes[0].ID
	run := &models.WorkflowRun{
		WorkflowID:    view.ID,
		TriggerNodeID: &triggerID,
		TriggerSource: workflow.SourceWebhook,
		EventKey:      "recover-" + testUsername(t),
		Payload:       map[string]any{"body": map[string]any{}},
		Status:        models.RunPending,
	}
	if _, err := store.CreateRunIfAbsent(ctx, run, false); err != nil {
		t.Fatalf("create pending run: %v", err)
	}

	service := newTestWorkflowService(t, false)
	service.Start(context.Background())
	defer service.Stop()

	deadline := time.Now().Add(10 * time.Second)
	for {
		got, err := store.GetRunByID(ctx, run.ID)
		if err != nil {
			t.Fatalf("get run: %v", err)
		}
		switch got.Status {
		case models.RunSucceeded:
			return
		case models.RunFailed:
			t.Fatalf("pending run failed: %s", got.Error)
		}
		if time.Now().After(deadline) {
			t.Fatalf("pending run was not recovered before the deadline")
		}
		time.Sleep(20 * time.Millisecond)
	}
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

func TestCronTimerWorkflow(t *testing.T) {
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

	createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "Cron demo",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "timer", "cron", map[string]any{"cron_expression": "*/5 * * * *"}),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    server.URL,
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})

	now := time.Now().UTC().Add(24 * time.Hour)
	if err := service.TickTimers(context.Background(), now); err != nil {
		t.Fatalf("tick timers: %v", err)
	}
	mu.Lock()
	if count != 1 {
		mu.Unlock()
		t.Fatalf("expected one cron reaction, got %d", count)
	}
	mu.Unlock()

	if err := service.TickTimers(context.Background(), now); err != nil {
		t.Fatalf("tick timers again: %v", err)
	}
	mu.Lock()
	if count != 1 {
		mu.Unlock()
		t.Fatalf("expected no duplicate cron reaction, got %d", count)
	}
	mu.Unlock()

	if err := service.TickTimers(context.Background(), now.Add(48*time.Hour)); err != nil {
		t.Fatalf("tick timers later: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if count != 2 {
		t.Fatalf("expected missed slots to collapse into one more cron reaction, got %d", count)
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

func TestWorkflowRequiresLinkedAccountWithoutNodeAccountID(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	input := workflow.WorkflowInput{
		Name:    "Google event",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "google", "create_event", map[string]any{
				"summary": "Meeting",
				"start":   "2026-12-20T10:00:00Z",
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	}

	w := doJSON(router, http.MethodPost, "/workflows", token, input)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unlinked google: expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "requires a linked account") {
		t.Errorf("unexpected error body: %s", w.Body.String())
	}

	account := models.OAuthAccount{
		UserID:         userID,
		Provider:       "google",
		ProviderUserID: testUsername(t),
	}
	if err := testDB(t).Create(&account).Error; err != nil {
		t.Fatalf("creating google account: %v", err)
	}

	view := createWorkflow(t, router, token, input)
	if len(view.Nodes) != 2 || view.Nodes[1].AccountID != nil {
		t.Errorf("expected google reaction to save without account_id, got %+v", view.Nodes)
	}
}

func TestWorkflowEnableRequiresLinkedAccountForService(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	input := workflow.WorkflowInput{
		Name:    "Google event draft",
		Enabled: false,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "google", "create_event", map[string]any{
				"summary": "Meeting",
				"start":   "2026-12-20T10:00:00Z",
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
	view := createWorkflow(t, router, token, input)

	w := doJSON(router, http.MethodPatch, "/workflows/"+itoa(view.ID), token, map[string]any{"enabled": true})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("enable without linked account: expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}

	account := models.OAuthAccount{
		UserID:         userID,
		Provider:       "google",
		ProviderUserID: testUsername(t),
	}
	if err := testDB(t).Create(&account).Error; err != nil {
		t.Fatalf("creating google account: %v", err)
	}

	w = doJSON(router, http.MethodPatch, "/workflows/"+itoa(view.ID), token, map[string]any{"enabled": true})
	if w.Code != http.StatusOK {
		t.Fatalf("enable with linked account: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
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
