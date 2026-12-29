package routes_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hugoschool/area/backend/workflow"
)

func TestWorkflowHandlerErrorBranches(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))

	// Auth middleware rejects missing tokens before handlers run.
	if w := doRequest(router, http.MethodGet, "/workflows", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("list without auth: %d", w.Code)
	}
	// Invalid JSON on create.
	w := doRequest(router, http.MethodPost, "/workflows", token, strings.NewReader("{"))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid request body") {
		t.Fatalf("create invalid json: %d %s", w.Code, w.Body.String())
	}
	// Validation error.
	w = doJSON(router, http.MethodPost, "/workflows", token, map[string]any{"name": ""})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid workflow") || !strings.Contains(w.Body.String(), "details") {
		t.Fatalf("create validation error: %d %s", w.Code, w.Body.String())
	}
	// Invalid workflow id paths.
	for _, path := range []string{"/workflows/notanid", "/workflows/0", "/workflows/-1"} {
		if w := doRequest(router, http.MethodGet, path, token, nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid workflow id") {
			t.Fatalf("get %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	if w := doRequest(router, http.MethodDelete, "/workflows/bad", token, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("delete invalid id: %d", w.Code)
	}
	if w := doRequest(router, http.MethodDelete, "/workflows/9999999", token, nil); w.Code != http.StatusNotFound {
		t.Fatalf("delete missing: %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPut, "/workflows/bad", token, map[string]any{}); w.Code != http.StatusBadRequest {
		t.Fatalf("replace invalid id: %d", w.Code)
	}
	if w := doRequest(router, http.MethodPut, "/workflows/1", token, strings.NewReader("{")); w.Code != http.StatusBadRequest {
		t.Fatalf("replace invalid json: %d", w.Code)
	}
	if w := doJSON(router, http.MethodPut, "/workflows/9999999", token, validWorkflowBody("missing replace")); w.Code != http.StatusNotFound {
		t.Fatalf("replace missing: %d %s", w.Code, w.Body.String())
	}

	// Valid workflow with a local reaction server for manual runs.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()
	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "routes extra",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    server.URL,
				"body":   "ok",
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})
	id := itoa(view.ID)

	// Replace success.
	w = doJSON(router, http.MethodPut, "/workflows/"+id, token, workflow.WorkflowInput{
		Name:    "routes extra replaced",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "webhook", "request", map[string]any{"method": "POST", "url": server.URL}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("replace success: %d %s", w.Code, w.Body.String())
	}

	// Patch errors and branches.
	if w := doRequest(router, http.MethodPatch, "/workflows/"+id, token, strings.NewReader("{")); w.Code != http.StatusBadRequest {
		t.Fatalf("patch invalid json: %d", w.Code)
	}
	if w := doJSON(router, http.MethodPatch, "/workflows/"+id, token, map[string]any{}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "name or enabled is required") {
		t.Fatalf("patch empty: %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPatch, "/workflows/"+id, token, map[string]any{"name": " "}); w.Code != http.StatusBadRequest {
		t.Fatalf("patch invalid name: %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPatch, "/workflows/"+id, token, map[string]any{"name": "renamed only"}); w.Code != http.StatusOK {
		t.Fatalf("patch name: %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPatch, "/workflows/"+id, token, map[string]any{"name": "both", "enabled": false}); w.Code != http.StatusOK {
		t.Fatalf("patch both: %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPatch, "/workflows/"+id, token, map[string]any{"enabled": true}); w.Code != http.StatusOK {
		t.Fatalf("patch enable: %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPatch, "/workflows/9999999", token, map[string]any{"name": "missing"}); w.Code != http.StatusNotFound {
		t.Fatalf("patch missing: %d %s", w.Code, w.Body.String())
	}

	// Manual run error branches.
	if w := doRequest(router, http.MethodPost, "/workflows/bad/runs", token, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("manual run invalid id: %d", w.Code)
	}
	if w := doRequest(router, http.MethodPost, "/workflows/"+id+"/runs", token, strings.NewReader("{")); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid request body") {
		t.Fatalf("manual run invalid body: %d %s", w.Code, w.Body.String())
	}
	w = doRequest(router, http.MethodPost, "/workflows/"+id+"/runs", token, nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("manual run empty body: %d %s", w.Code, w.Body.String())
	}
	w = doJSON(router, http.MethodPost, "/workflows/"+id+"/runs", token, map[string]any{"key": "value"})
	if w.Code != http.StatusAccepted {
		t.Fatalf("manual run payload: %d %s", w.Code, w.Body.String())
	}
	var runResp struct {
		Run struct {
			ID     int64  `json:"id"`
			Status string `json:"status"`
		} `json:"run"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &runResp); err != nil || runResp.Run.ID == 0 || runResp.Run.Status != "succeeded" {
		t.Fatalf("manual run response: %s err=%v", w.Body.String(), err)
	}
	if w := doJSON(router, http.MethodPost, "/workflows/9999999/runs", token, map[string]any{}); w.Code != http.StatusNotFound {
		t.Fatalf("manual run missing: %d %s", w.Code, w.Body.String())
	}
	// Disabled workflow returns 409.
	doJSON(router, http.MethodPatch, "/workflows/"+id, token, map[string]any{"enabled": false})
	if w := doJSON(router, http.MethodPost, "/workflows/"+id+"/runs", token, map[string]any{}); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "workflow is disabled") {
		t.Fatalf("manual run disabled: %d %s", w.Code, w.Body.String())
	}
	doJSON(router, http.MethodPatch, "/workflows/"+id, token, map[string]any{"enabled": true})

	// List runs branches.
	if w := doRequest(router, http.MethodGet, "/workflows/bad/runs", token, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("list runs invalid id: %d", w.Code)
	}
	for _, limit := range []string{"abc", "0", "-5"} {
		if w := doRequest(router, http.MethodGet, "/workflows/"+id+"/runs?limit="+limit, token, nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid limit") {
			t.Fatalf("list runs limit=%s: %d %s", limit, w.Code, w.Body.String())
		}
	}
	if w := doRequest(router, http.MethodGet, "/workflows/9999999/runs", token, nil); w.Code != http.StatusNotFound {
		t.Fatalf("list runs missing: %d %s", w.Code, w.Body.String())
	}
	w = doRequest(router, http.MethodGet, "/workflows/"+id+"/runs?limit=1", token, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"runs"`) {
		t.Fatalf("list runs: %d %s", w.Code, w.Body.String())
	}
	// Workflow without runs returns an empty array.
	emptyView := createWorkflow(t, router, token, validWorkflowBody("empty runs"))
	w = doRequest(router, http.MethodGet, "/workflows/"+itoa(emptyView.ID)+"/runs", token, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"runs":[]`) {
		t.Fatalf("list empty runs: %d %s", w.Code, w.Body.String())
	}

	// Get run branches.
	if w := doRequest(router, http.MethodGet, "/workflows/bad/runs/1", token, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("get run invalid workflow id: %d", w.Code)
	}
	if w := doRequest(router, http.MethodGet, "/workflows/"+id+"/runs/bad", token, nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid run id") {
		t.Fatalf("get run invalid run id: %d %s", w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodGet, "/workflows/"+id+"/runs/9999999", token, nil); w.Code != http.StatusNotFound {
		t.Fatalf("get run missing: %d %s", w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodGet, "/workflows/"+id+"/runs/"+itoa(runResp.Run.ID), token, nil); w.Code != http.StatusOK {
		t.Fatalf("get run success: %d %s", w.Code, w.Body.String())
	}

	// Delete success.
	if w := doRequest(router, http.MethodDelete, "/workflows/"+id, token, nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete success: %d %s", w.Code, w.Body.String())
	}
}

func validWorkflowBody(name string) workflow.WorkflowInput {
	return workflow.WorkflowInput{
		Name:    name,
		Enabled: false,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "timer", "wait", map[string]any{"seconds": 0.1}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
}
