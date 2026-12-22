package routes_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

func createGitHubAccount(t *testing.T, userID int64, accessToken string) models.OAuthAccount {
	t.Helper()
	account := models.OAuthAccount{
		UserID:         userID,
		Provider:       "github",
		ProviderUserID: testUsername(t),
		AccessToken:    accessToken,
		TokenType:      "bearer",
	}
	if err := database.DB().Create(&account).Error; err != nil {
		t.Fatalf("creating github account: %v", err)
	}
	t.Cleanup(func() {
		database.DB().Where("id = ?", account.ID).Delete(&models.OAuthAccount{})
	})
	return account
}

func githubWorkflowInput(triggerName, repo string, enabled bool) workflow.WorkflowInput {
	params := map[string]any{"repo": repo}
	if triggerName == "push" {
		params["branch"] = "main"
	}
	return workflow.WorkflowInput{
		Name:    "GitHub workflow",
		Enabled: enabled,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "github", triggerName, params),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    "http://127.0.0.1:1/never",
				"body":   `{"repo":"{{ trigger.repo }}"}`,
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
}

func signGitHubWebhook(secret string, payload map[string]any) ([]byte, string) {
	body, _ := json.Marshal(payload)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return body, "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func doGitHubWebhook(router http.Handler, token, event, signature string, body []byte) *httptest.ResponseRecorder {
	return doProviderWebhook(router, "github", token, map[string]string{
		"Content-Type":        "application/json",
		"X-GitHub-Event":      event,
		"X-Hub-Signature-256": signature,
	}, body)
}

func webhookRegistrationRepo(registration models.WorkflowProviderWebhook) string {
	repo, _ := registration.Metadata["repo"].(string)
	return repo
}

func webhookRegistrationHookID(registration models.WorkflowProviderWebhook) int64 {
	switch value := registration.Metadata["hook_id"].(type) {
	case float64:
		return int64(value)
	case int64:
		return value
	case int:
		return int64(value)
	default:
		return 0
	}
}

func issueOpenedPayload(repo string, id int64) map[string]any {
	return map[string]any{
		"action":     "opened",
		"repository": map[string]any{"full_name": repo},
		"issue": map[string]any{
			"id":         float64(id),
			"number":     float64(2),
			"title":      "New bug",
			"body":       "Details",
			"html_url":   "https://github.com/" + repo + "/issues/2",
			"user":       map[string]any{"login": "alice"},
			"created_at": "2026-01-02T00:00:00Z",
		},
	}
}

func TestGitHubCapabilitiesRequireLinkedAccount(t *testing.T) {
	hookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/hooks") {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprint(w, `{"id":101}`)
	}))
	defer hookServer.Close()
	t.Setenv("GITHUB_API_BASE_URL", hookServer.URL)
	t.Setenv("PUBLIC_BASE_URL", "https://example.com")
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)

	githubInput := func(enabled bool, accountID *int64) workflow.WorkflowInput {
		action := actionNode("trigger", "github", "new_issue", map[string]any{"repo": "octo/hello"})
		action.AccountID = accountID
		reaction := reactionNode("node_2", "github", "create_issue", map[string]any{
			"repo": "octo/hello", "title": "Issue: {{ trigger.issue_title }}",
		})
		reaction.AccountID = accountID
		return workflow.WorkflowInput{
			Name:    "GitHub workflow",
			Enabled: enabled,
			Nodes:   []workflow.NodeInput{action, reaction},
			Edges:   []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
		}
	}

	w := doJSON(router, http.MethodPost, "/workflows", token, githubInput(true, nil))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "requires a linked account") {
		t.Fatalf("expected missing account validation, got %d: %s", w.Code, w.Body.String())
	}

	draft := createWorkflow(t, router, token, githubInput(false, nil))
	cleanupWorkflow(t, draft.ID)

	account := createGitHubAccount(t, userID, "creation-secret-token")
	accountID := account.ID
	view := createWorkflow(t, router, token, githubInput(true, &accountID))
	cleanupWorkflow(t, view.ID)
	if view.WebhookURL != "" {
		t.Errorf("GitHub workflow should not expose a generic webhook URL: %q", view.WebhookURL)
	}
	if strings.Contains(fmt.Sprint(view), "creation-secret-token") {
		t.Fatal("workflow view leaks account token")
	}

	w = doJSON(router, http.MethodPost, "/workflows", token, githubInput(true, &accountID))
	if w.Code != http.StatusCreated {
		t.Fatalf("expected linked account workflow to be accepted, got %d: %s", w.Code, w.Body.String())
	}
	var response struct {
		Workflow workflow.WorkflowView `json:"workflow"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("invalid workflow response: %v", err)
	}
	cleanupWorkflow(t, response.Workflow.ID)
	if strings.Contains(w.Body.String(), "creation-secret-token") {
		t.Fatalf("workflow response leaks account token: %s", w.Body.String())
	}
}

func TestGitHubReactionUsesLinkedAccountToken(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	account := createGitHubAccount(t, userID, "reaction-secret-token")

	titles := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/repos/octo/hello/issues" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer reaction-secret-token" {
			t.Errorf("Authorization = %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		title, _ := body["title"].(string)
		titles <- title
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprint(w, `{"id":555,"number":9,"html_url":"https://github.com/octo/hello/issues/9","title":"Issue: World"}`)
	}))
	defer server.Close()
	t.Setenv("GITHUB_API_BASE_URL", server.URL)

	accountID := account.ID
	reaction := reactionNode("node_2", "github", "create_issue", map[string]any{
		"repo":  "octo/hello",
		"title": "Issue: {{ trigger.body.name }}",
		"body":  "Created by {{ trigger.body.name }}",
	})
	reaction.AccountID = &accountID
	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "GitHub reaction",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reaction,
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})
	cleanupWorkflow(t, view.ID)

	webhookPath := view.WebhookURL[strings.LastIndex(view.WebhookURL, "/")+1:]
	w := doJSON(router, http.MethodPost, "/webhooks/"+webhookPath, "", map[string]any{"name": "World"})
	if w.Code != http.StatusAccepted {
		t.Fatalf("webhook: expected %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
	}
	var webhookResponse struct {
		RunID int64 `json:"run_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &webhookResponse); err != nil || webhookResponse.RunID == 0 {
		t.Fatalf("invalid webhook response %q: %v", w.Body.String(), err)
	}
	select {
	case title := <-titles:
		if title != "Issue: World" {
			t.Errorf("created issue title = %q", title)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("GitHub create issue reaction was not called")
	}

	runResponse := doRequest(router, http.MethodGet, "/workflows/"+itoa(view.ID)+"/runs/"+itoa(webhookResponse.RunID), token, nil)
	if runResponse.Code != http.StatusOK {
		t.Fatalf("get run: expected %d, got %d: %s", http.StatusOK, runResponse.Code, runResponse.Body.String())
	}
	if strings.Contains(runResponse.Body.String(), "reaction-secret-token") {
		t.Fatalf("run response leaks account token: %s", runResponse.Body.String())
	}
	var runView struct {
		Run struct {
			Status string `json:"status"`
		} `json:"run"`
		Steps []struct {
			Service string         `json:"service"`
			Status  string         `json:"status"`
			Output  map[string]any `json:"output"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(runResponse.Body.Bytes(), &runView); err != nil {
		t.Fatalf("invalid run response: %v", err)
	}
	if runView.Run.Status != models.RunSucceeded {
		t.Fatalf("run status = %q", runView.Run.Status)
	}
	if len(runView.Steps) != 1 || runView.Steps[0].Service != "github" || runView.Steps[0].Status != models.StepSucceeded {
		t.Fatalf("unexpected steps: %+v", runView.Steps)
	}
}

func TestGitHubWebhookTriggersWorkflowAndVerifiesSignature(t *testing.T) {
	hookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/repos/octo/hello/hooks" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprint(w, `{"id":321}`)
	}))
	defer hookServer.Close()
	t.Setenv("GITHUB_API_BASE_URL", hookServer.URL)
	t.Setenv("PUBLIC_BASE_URL", "https://example.com")
	router, service := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	createGitHubAccount(t, userID, "webhook-account-token")

	requests := make(chan string, 10)
	reactionServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- string(body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer reactionServer.Close()

	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "GitHub webhook trigger",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "github", "new_issue", map[string]any{"repo": "octo/hello"}),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    reactionServer.URL,
				"body":   `{"title":"{{ trigger.issue_title }}"}`,
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})
	cleanupWorkflow(t, view.ID)

	var registration models.WorkflowProviderWebhook
	if err := database.DB().Where("workflow_id = ?", view.ID).First(&registration).Error; err != nil {
		t.Fatalf("loading GitHub webhook registration: %v", err)
	}
	if registration.Token == "" || registration.Secret == "" || registration.Provider != "github" ||
		webhookRegistrationRepo(registration) != "octo/hello" || webhookRegistrationHookID(registration) != 321 {
		t.Fatalf("unexpected registration: %+v", registration)
	}
	if strings.Contains(fmt.Sprint(registration), registration.Secret) || strings.Contains(fmt.Sprint(registration), registration.Token) {
		t.Fatal("webhook registration formatting leaks credentials")
	}

	payload := issueOpenedPayload("octo/hello", 106)
	body, signature := signGitHubWebhook(registration.Secret, payload)
	w := doGitHubWebhook(router, registration.Token, "issues", signature, body)
	if w.Code != http.StatusNoContent {
		t.Fatalf("valid GitHub webhook: expected %d, got %d: %s", http.StatusNoContent, w.Code, w.Body.String())
	}
	select {
	case reactionBody := <-requests:
		if !strings.Contains(reactionBody, "New bug") {
			t.Errorf("reaction body = %q", reactionBody)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("GitHub webhook did not trigger the reaction")
	}

	runs, err := service.ListRuns(context.Background(), userID, view.ID, 10)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected one run, got %d", len(runs))
	}
	if runs[0].TriggerSource != workflow.SourceGitHub {
		t.Errorf("trigger source = %q, want %q", runs[0].TriggerSource, workflow.SourceGitHub)
	}
	if runs[0].Payload["issue_title"] != "New bug" || runs[0].Payload["issue_body"] != "Details" {
		t.Errorf("unexpected run payload: %+v", runs[0].Payload)
	}

	w = doGitHubWebhook(router, registration.Token, "issues", "sha256=bad", body)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("invalid signature: expected %d, got %d", http.StatusUnauthorized, w.Code)
	}
	w = doGitHubWebhook(router, "missing-token", "issues", signature, body)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown token: expected %d, got %d", http.StatusNotFound, w.Code)
	}
	w = doProviderWebhook(router, "gitlab", registration.Token, map[string]string{
		"X-GitHub-Event":      "issues",
		"X-Hub-Signature-256": signature,
	}, body)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unsupported provider: expected %d, got %d", http.StatusNotFound, w.Code)
	}
	w = doGitHubWebhook(router, registration.Token, "issues", signature, body)
	if w.Code != http.StatusNoContent {
		t.Fatalf("duplicate delivery: expected %d, got %d", http.StatusNoContent, w.Code)
	}
	select {
	case reactionBody := <-requests:
		t.Fatalf("duplicate delivery triggered reaction: %s", reactionBody)
	default:
	}

	ignored := issueOpenedPayload("octo/hello", 107)
	ignored["action"] = "closed"
	body, signature = signGitHubWebhook(registration.Secret, ignored)
	w = doGitHubWebhook(router, registration.Token, "issues", signature, body)
	if w.Code != http.StatusNoContent {
		t.Fatalf("ignored event: expected %d, got %d: %s", http.StatusNoContent, w.Code, w.Body.String())
	}

	w = doGitHubWebhook(router, registration.Token, "issues", "sha256=bad", []byte(`{not-json`))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("malformed body with invalid signature: expected %d, got %d", http.StatusUnauthorized, w.Code)
	}
	badBody := []byte(`{not-json`)
	mac := hmac.New(sha256.New, []byte(registration.Secret))
	_, _ = mac.Write(badBody)
	w = doGitHubWebhook(router, registration.Token, "issues", "sha256="+hex.EncodeToString(mac.Sum(nil)), badBody)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("malformed body with valid signature: expected %d, got %d", http.StatusBadRequest, w.Code)
	}
}

func TestGitHubWebhookLifecycleManagesRepositoryHooks(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	nextHookID := int64(500)
	hookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodPost:
			nextHookID++
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode hook create: %v", err)
			}
			if body["name"] != "web" || body["active"] != true {
				t.Errorf("unexpected hook create: %+v", body)
			}
			config, _ := body["config"].(map[string]any)
			url, _ := config["url"].(string)
			if !strings.HasPrefix(url, "https://example.com/providers/github/webhooks/") {
				t.Errorf("unexpected hook URL: %q", url)
			}
			if config["content_type"] != "json" || config["secret"] == "" || config["insecure_ssl"] != "0" {
				t.Errorf("unexpected hook config: %+v", config)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"id":%d}`, nextHookID)
		case http.MethodPatch:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode hook update: %v", err)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{}`)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer hookServer.Close()
	t.Setenv("GITHUB_API_BASE_URL", hookServer.URL)
	t.Setenv("PUBLIC_BASE_URL", "https://example.com")
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	createGitHubAccount(t, userID, "lifecycle-token")

	view := createWorkflow(t, router, token, githubWorkflowInput("new_issue", "octo/hello", true))
	t.Cleanup(func() {
		database.DB().Where("id = ?", view.ID).Delete(&models.Workflow{})
	})
	var registration models.WorkflowProviderWebhook
	if err := database.DB().Where("workflow_id = ?", view.ID).First(&registration).Error; err != nil {
		t.Fatalf("loading registration: %v", err)
	}
	if registration.Provider != "github" || webhookRegistrationHookID(registration) != 501 || webhookRegistrationRepo(registration) != "octo/hello" {
		t.Fatalf("unexpected registration after create: %+v", registration)
	}

	input := githubWorkflowInput("new_pr", "octo/hello", true)
	w := doJSON(router, http.MethodPut, "/workflows/"+itoa(view.ID), token, input)
	if w.Code != http.StatusOK {
		t.Fatalf("replace workflow: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	input = githubWorkflowInput("new_pr", "octo/other", true)
	w = doJSON(router, http.MethodPut, "/workflows/"+itoa(view.ID), token, input)
	if w.Code != http.StatusOK {
		t.Fatalf("replace repo workflow: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if err := database.DB().Where("workflow_id = ?", view.ID).First(&registration).Error; err != nil {
		t.Fatalf("reloading registration: %v", err)
	}
	if webhookRegistrationHookID(registration) != 502 || webhookRegistrationRepo(registration) != "octo/other" {
		t.Fatalf("unexpected registration after repo change: %+v", registration)
	}

	w = doJSON(router, http.MethodPatch, "/workflows/"+itoa(view.ID), token, map[string]any{"enabled": false})
	if w.Code != http.StatusOK {
		t.Fatalf("disable workflow: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	w = doJSON(router, http.MethodPatch, "/workflows/"+itoa(view.ID), token, map[string]any{"enabled": true})
	if w.Code != http.StatusOK {
		t.Fatalf("enable workflow: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	w = doRequest(router, http.MethodDelete, "/workflows/"+itoa(view.ID), token, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete workflow: expected %d, got %d: %s", http.StatusNoContent, w.Code, w.Body.String())
	}
	var count int64
	if err := database.DB().Model(&models.WorkflowProviderWebhook{}).Where("workflow_id = ?", view.ID).Count(&count).Error; err != nil {
		t.Fatalf("counting registrations: %v", err)
	}
	if count != 0 {
		t.Fatalf("registration was not deleted")
	}

	mu.Lock()
	gotCalls := append([]string(nil), calls...)
	mu.Unlock()
	wantCalls := []string{
		"POST /repos/octo/hello/hooks",
		"PATCH /repos/octo/hello/hooks/501",
		"DELETE /repos/octo/hello/hooks/501",
		"POST /repos/octo/other/hooks",
		"PATCH /repos/octo/other/hooks/502",
		"PATCH /repos/octo/other/hooks/502",
		"DELETE /repos/octo/other/hooks/502",
	}
	if len(gotCalls) != len(wantCalls) {
		t.Fatalf("hook calls = %v, want %v", gotCalls, wantCalls)
	}
	for index := range wantCalls {
		if gotCalls[index] != wantCalls[index] {
			t.Errorf("hook call %d = %q, want %q", index, gotCalls[index], wantCalls[index])
		}
	}
}

func TestGitHubWebhookSyncFailureRollsBackWorkflowReplace(t *testing.T) {
	var mu sync.Mutex
	failRequests := false
	hookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		shouldFail := failRequests
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if shouldFail {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprint(w, `{"message":"boom"}`)
			return
		}
		switch r.Method {
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprint(w, `{"id":501}`)
		case http.MethodPatch:
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{}`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer hookServer.Close()
	t.Setenv("GITHUB_API_BASE_URL", hookServer.URL)
	t.Setenv("PUBLIC_BASE_URL", "https://example.com")
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	createGitHubAccount(t, userID, "rollback-replace-token")

	view := createWorkflow(t, router, token, githubWorkflowInput("new_issue", "octo/hello", true))
	t.Cleanup(func() {
		database.DB().Where("id = ?", view.ID).Delete(&models.Workflow{})
	})

	mu.Lock()
	failRequests = true
	mu.Unlock()

	replacement := githubWorkflowInput("new_pr", "octo/hello", true)
	replacement.Name = "Changed GitHub workflow"
	w := doJSON(router, http.MethodPut, "/workflows/"+itoa(view.ID), token, replacement)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("replace with failing GitHub API: expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}

	w = doRequest(router, http.MethodGet, "/workflows/"+itoa(view.ID), token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get workflow: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var response struct {
		Workflow workflow.WorkflowView `json:"workflow"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("invalid workflow response: %v", err)
	}
	if response.Workflow.Name != view.Name {
		t.Errorf("workflow name = %q, want original %q", response.Workflow.Name, view.Name)
	}
	var trigger *workflow.NodeView
	for index := range response.Workflow.Nodes {
		if response.Workflow.Nodes[index].Ref == "trigger" {
			trigger = &response.Workflow.Nodes[index]
			break
		}
	}
	if trigger == nil || trigger.Name != "new_issue" || trigger.Params["repo"] != "octo/hello" {
		t.Fatalf("workflow trigger was not restored: %+v", trigger)
	}
}

func TestFailedReplacePreservesGenericWebhookURL(t *testing.T) {
	hookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprint(w, `{"message":"boom"}`)
	}))
	defer hookServer.Close()
	t.Setenv("GITHUB_API_BASE_URL", hookServer.URL)
	t.Setenv("PUBLIC_BASE_URL", "https://example.com")
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	createGitHubAccount(t, userID, "failed-replace-token")

	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "Generic webhook workflow",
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
		database.DB().Where("id = ?", view.ID).Delete(&models.Workflow{})
	})
	if view.WebhookURL == "" {
		t.Fatal("expected a generic webhook URL")
	}

	w := doJSON(router, http.MethodPut, "/workflows/"+itoa(view.ID), token, githubWorkflowInput("new_issue", "octo/hello", true))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("replace with failing GitHub API: expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	w = doRequest(router, http.MethodGet, "/workflows/"+itoa(view.ID), token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get workflow: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var response struct {
		Workflow workflow.WorkflowView `json:"workflow"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("invalid workflow response: %v", err)
	}
	if response.Workflow.WebhookURL != view.WebhookURL {
		t.Fatalf("webhook URL changed after failed replace: got %q, want %q", response.Workflow.WebhookURL, view.WebhookURL)
	}
}

func TestGitHubWebhookSyncFailureRollsBackEnable(t *testing.T) {
	hookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprint(w, `{"message":"boom"}`)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer hookServer.Close()
	t.Setenv("GITHUB_API_BASE_URL", hookServer.URL)
	t.Setenv("PUBLIC_BASE_URL", "https://example.com")
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	createGitHubAccount(t, userID, "rollback-enable-token")

	view := createWorkflow(t, router, token, githubWorkflowInput("new_issue", "octo/hello", false))
	t.Cleanup(func() {
		database.DB().Where("id = ?", view.ID).Delete(&models.Workflow{})
	})

	w := doJSON(router, http.MethodPatch, "/workflows/"+itoa(view.ID), token, map[string]any{"enabled": true})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("enable with failing GitHub API: expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}

	w = doRequest(router, http.MethodGet, "/workflows/"+itoa(view.ID), token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get workflow: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var response struct {
		Workflow workflow.WorkflowView `json:"workflow"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("invalid workflow response: %v", err)
	}
	if response.Workflow.Enabled {
		t.Fatal("workflow should remain disabled after failed webhook registration")
	}
	var count int64
	if err := database.DB().Model(&models.WorkflowProviderWebhook{}).Where("workflow_id = ?", view.ID).Count(&count).Error; err != nil {
		t.Fatalf("counting webhook registrations: %v", err)
	}
	if count != 0 {
		t.Fatalf("failed enable should not leave a webhook registration")
	}
}

func TestGitHubWebhookRepoChangeFailureRollbackRecreatesHook(t *testing.T) {
	var mu sync.Mutex
	helloCreates := 0
	hookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/hello/hooks":
			mu.Lock()
			helloCreates++
			hookID := 800 + helloCreates
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"id":%d}`, hookID)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/other/hooks":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprint(w, `{"message":"boom"}`)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/octo/hello/hooks/801":
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"message":"Not Found"}`)
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/octo/hello/hooks/802":
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer hookServer.Close()
	t.Setenv("GITHUB_API_BASE_URL", hookServer.URL)
	t.Setenv("PUBLIC_BASE_URL", "https://example.com")
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	createGitHubAccount(t, userID, "repo-change-token")

	view := createWorkflow(t, router, token, githubWorkflowInput("new_issue", "octo/hello", true))
	t.Cleanup(func() {
		database.DB().Where("id = ?", view.ID).Delete(&models.Workflow{})
	})

	replacement := githubWorkflowInput("new_issue", "octo/other", true)
	w := doJSON(router, http.MethodPut, "/workflows/"+itoa(view.ID), token, replacement)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("replace with failing hook creation: expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	var registration models.WorkflowProviderWebhook
	if err := database.DB().Where("workflow_id = ?", view.ID).First(&registration).Error; err != nil {
		t.Fatalf("reloading registration: %v", err)
	}
	if webhookRegistrationHookID(registration) != 802 || webhookRegistrationRepo(registration) != "octo/hello" {
		t.Fatalf("unexpected registration after rollback: %+v", registration)
	}

	w = doJSON(router, http.MethodPatch, "/workflows/"+itoa(view.ID), token, map[string]any{"enabled": false})
	if w.Code != http.StatusOK {
		t.Fatalf("disable after rollback: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
}

func TestDeleteWorkflowProceedsWhenGitHubTokenIsRevoked(t *testing.T) {
	hookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprint(w, `{"id":701}`)
		case http.MethodDelete:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"message":"Bad credentials"}`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer hookServer.Close()
	t.Setenv("GITHUB_API_BASE_URL", hookServer.URL)
	t.Setenv("PUBLIC_BASE_URL", "https://example.com")
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	createGitHubAccount(t, userID, "revoked-delete-token")

	view := createWorkflow(t, router, token, githubWorkflowInput("new_issue", "octo/hello", true))
	t.Cleanup(func() {
		database.DB().Where("id = ?", view.ID).Delete(&models.Workflow{})
	})

	w := doRequest(router, http.MethodDelete, "/workflows/"+itoa(view.ID), token, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete workflow with revoked token: expected %d, got %d: %s", http.StatusNoContent, w.Code, w.Body.String())
	}
	var count int64
	if err := database.DB().Model(&models.WorkflowProviderWebhook{}).Where("workflow_id = ?", view.ID).Count(&count).Error; err != nil {
		t.Fatalf("counting webhook registrations: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected webhook registration to be deleted, got %d", count)
	}
}

func TestDisableWorkflowKeepsProviderWebhookWhenTokenUnavailable(t *testing.T) {
	var mu sync.Mutex
	patchCalls := 0
	hookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprint(w, `{"id":601}`)
		case http.MethodPatch:
			mu.Lock()
			patchCalls++
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{}`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer hookServer.Close()
	t.Setenv("GITHUB_API_BASE_URL", hookServer.URL)
	t.Setenv("PUBLIC_BASE_URL", "https://example.com")
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	account := createGitHubAccount(t, userID, "disable-token")

	view := createWorkflow(t, router, token, githubWorkflowInput("new_issue", "octo/hello", true))
	t.Cleanup(func() {
		database.DB().Where("id = ?", view.ID).Delete(&models.Workflow{})
	})
	if err := database.DB().Model(&models.OAuthAccount{}).
		Where("id = ?", account.ID).
		Updates(map[string]any{"token_expiry": time.Now().Add(-time.Hour)}).Error; err != nil {
		t.Fatalf("expiring account token: %v", err)
	}

	w := doJSON(router, http.MethodPatch, "/workflows/"+itoa(view.ID), token, map[string]any{"enabled": false})
	if w.Code != http.StatusOK {
		t.Fatalf("disable with expired token: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var registration models.WorkflowProviderWebhook
	if err := database.DB().Where("workflow_id = ?", view.ID).First(&registration).Error; err != nil {
		t.Fatalf("webhook registration should be retained while disabled: %v", err)
	}
	if webhookRegistrationHookID(registration) != 601 {
		t.Fatalf("unexpected registration after disable: %+v", registration)
	}

	if err := database.DB().Model(&models.OAuthAccount{}).
		Where("id = ?", account.ID).
		Updates(map[string]any{"token_expiry": nil}).Error; err != nil {
		t.Fatalf("clearing account token expiry: %v", err)
	}
	w = doJSON(router, http.MethodPatch, "/workflows/"+itoa(view.ID), token, map[string]any{"enabled": true})
	if w.Code != http.StatusOK {
		t.Fatalf("enable after relink: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	mu.Lock()
	gotPatchCalls := patchCalls
	mu.Unlock()
	if gotPatchCalls != 1 {
		t.Fatalf("expected one hook reactivation call, got %d", gotPatchCalls)
	}
	var count int64
	if err := database.DB().Model(&models.WorkflowProviderWebhook{}).Where("workflow_id = ?", view.ID).Count(&count).Error; err != nil {
		t.Fatalf("counting webhook registrations: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected the existing registration to be reused, got %d registrations", count)
	}
}
