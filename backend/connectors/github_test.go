package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/hugoschool/area/backend/config"
	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

func testConnectorsRuntime(t *testing.T) *Runtime {
	t.Helper()
	cfg := config.Load(os.Getenv)
	return NewRuntime(Dependencies{
		GitHubAPIBaseURL:    cfg.Connectors.GitHubAPIBaseURL,
		AllowPrivateTargets: cfg.Connectors.AllowPrivateTargets,
	})
}

func setupGitHubServer(t *testing.T, handler http.Handler) *Runtime {
	t.Helper()
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	t.Setenv("GITHUB_API_BASE_URL", server.URL)
	return testConnectorsRuntime(t)
}

func githubAccount(token string) *workflow.AccountCredentials {
	return &workflow.AccountCredentials{ID: 1, Provider: "github", AccessToken: token}
}

func hasParam(params []workflow.Param, key string) bool {
	for _, param := range params {
		if param.Key == key {
			return true
		}
	}
	return false
}

func hasPublish(publishes []workflow.Publish, key string) bool {
	for _, publish := range publishes {
		if publish.Key == key {
			return true
		}
	}
	return false
}

func TestRegisterGitHubCapabilities(t *testing.T) {
	catalog := workflow.NewCatalog()
	if err := registerGitHub(catalog, NewRuntime(Dependencies{})); err != nil {
		t.Fatalf("register github: %v", err)
	}

	actions := map[string][]string{
		"new_issue": {"repo"},
		"new_pr":    {"repo"},
		"push":      {"repo", "branch"},
	}
	for name, wantParams := range actions {
		def, ok := catalog.Action("github", name)
		if !ok {
			t.Fatalf("missing github action %q", name)
		}
		if def.Trigger != workflow.TriggerWebhook {
			t.Errorf("action %q trigger = %q, want %q", name, def.Trigger, workflow.TriggerWebhook)
		}
		if !def.RequiresAccount {
			t.Errorf("action %q should require an account", name)
		}
		for _, key := range wantParams {
			if !hasParam(def.Params, key) {
				t.Errorf("action %q missing param %q", name, key)
			}
		}
		if !hasPublish(def.Publishes, "repo") || !hasPublish(def.Publishes, "event") {
			t.Errorf("action %q missing common published keys", name)
		}
		if _, ok := catalog.ActionWebhookHandler("github", name); !ok {
			t.Errorf("action %q has no webhook handler", name)
		}
	}
	if _, ok := catalog.ProviderWebhookLifecycle("github"); !ok {
		t.Error("github webhook lifecycle is missing")
	}
	if _, ok := catalog.ProviderWebhookReceiver("github"); !ok {
		t.Error("github provider webhook receiver is missing")
	}

	reactions := map[string][]string{
		"create_issue": {"repo", "title", "body"},
		"add_comment":  {"repo", "issue_number", "body"},
	}
	for name, wantParams := range reactions {
		def, ok := catalog.Reaction("github", name)
		if !ok {
			t.Fatalf("missing github reaction %q", name)
		}
		if !def.RequiresAccount {
			t.Errorf("reaction %q should require an account", name)
		}
		if _, ok := catalog.ReactionHandler("github", name); !ok {
			t.Errorf("reaction %q has no handler", name)
		}
		for _, key := range wantParams {
			if !hasParam(def.Params, key) {
				t.Errorf("reaction %q missing param %q", name, key)
			}
		}
		if len(def.Publishes) == 0 {
			t.Errorf("reaction %q should publish a result", name)
		}
	}
}

func TestCreateIssueReactionSuccess(t *testing.T) {
	runtime := setupGitHubServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/repos/octo/hello/issues" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret-token" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("Accept = %q", got)
		}
		if got := r.Header.Get("User-Agent"); got != "area-backend" {
			t.Errorf("User-Agent = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body["title"] != "Bug report" || body["body"] != "Details" {
			t.Errorf("unexpected body: %v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprint(w, `{"id":123,"number":7,"html_url":"https://github.com/octo/hello/issues/7","title":"Bug report"}`)
	}))

	output, err := runtime.createGitHubIssue(context.Background(), workflow.NodeContext{
		Node: models.WorkflowNode{Params: map[string]any{
			"repo": "octo/hello", "title": "Bug report", "body": "Details",
		}},
		Account: githubAccount("secret-token"),
	})
	if err != nil {
		t.Fatalf("create issue: %v", err)
	}
	if output["issue_id"] != int64(123) || output["issue_number"] != int64(7) ||
		output["issue_url"] != "https://github.com/octo/hello/issues/7" || output["title"] != "Bug report" {
		t.Fatalf("unexpected output: %+v", output)
	}
}

func TestCreateIssueReactionValidationAndProviderErrors(t *testing.T) {
	runtime := testConnectorsRuntime(t)
	cases := []struct {
		name    string
		params  map[string]any
		account *workflow.AccountCredentials
		want    string
	}{
		{"missing repo", map[string]any{"title": "T"}, githubAccount("token"), "repo is required"},
		{"invalid repo", map[string]any{"repo": "octo", "title": "T"}, githubAccount("token"), "owner/name"},
		{"traversal repo", map[string]any{"repo": "../hello", "title": "T"}, githubAccount("token"), "owner/name"},
		{"missing title", map[string]any{"repo": "octo/hello"}, githubAccount("token"), "title is required"},
		{"missing account", map[string]any{"repo": "octo/hello", "title": "T"}, nil, "linked GitHub account token is required"},
		{"empty token", map[string]any{"repo": "octo/hello", "title": "T"}, githubAccount(""), "linked GitHub account token is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runtime.createGitHubIssue(context.Background(), workflow.NodeContext{
				Node:    models.WorkflowNode{Params: tc.params},
				Account: tc.account,
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}

	t.Run("rate limited", func(t *testing.T) {
		runtime := setupGitHubServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `{"message":"API rate limit exceeded"}`)
		}))
		_, err := runtime.createGitHubIssue(context.Background(), workflow.NodeContext{
			Node:    models.WorkflowNode{Params: map[string]any{"repo": "octo/hello", "title": "T"}},
			Account: githubAccount("secret-token"),
		})
		if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "rate limited") {
			t.Fatalf("expected rate limit error, got %v", err)
		}
		if strings.Contains(err.Error(), "secret-token") {
			t.Fatalf("error leaks access token: %v", err)
		}
	})

	t.Run("provider validation error", func(t *testing.T) {
		runtime := setupGitHubServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = fmt.Fprint(w, `{"message":"Validation Failed"}`)
		}))
		_, err := runtime.createGitHubIssue(context.Background(), workflow.NodeContext{
			Node:    models.WorkflowNode{Params: map[string]any{"repo": "octo/hello", "title": "T"}},
			Account: githubAccount("secret-token"),
		})
		if err == nil || !strings.Contains(err.Error(), "422") || !strings.Contains(err.Error(), "Validation Failed") {
			t.Fatalf("expected provider error, got %v", err)
		}
	})

	t.Run("oversized response", func(t *testing.T) {
		runtime := setupGitHubServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(strings.Repeat("a", githubMaxResponseBytes+1)))
		}))
		_, err := runtime.createGitHubIssue(context.Background(), workflow.NodeContext{
			Node:    models.WorkflowNode{Params: map[string]any{"repo": "octo/hello", "title": "T"}},
			Account: githubAccount("secret-token"),
		})
		if err == nil || !strings.Contains(err.Error(), "size limit") {
			t.Fatalf("expected size limit error, got %v", err)
		}
	})

	t.Run("invalid base url", func(t *testing.T) {
		t.Setenv("GITHUB_API_BASE_URL", "ftp://example.com")
		runtime := testConnectorsRuntime(t)
		_, err := runtime.createGitHubIssue(context.Background(), workflow.NodeContext{
			Node:    models.WorkflowNode{Params: map[string]any{"repo": "octo/hello", "title": "T"}},
			Account: githubAccount("secret-token"),
		})
		if err == nil || !strings.Contains(err.Error(), "invalid API base URL") {
			t.Fatalf("expected invalid base URL error, got %v", err)
		}
	})
}

func TestAddCommentReactionSuccess(t *testing.T) {
	for _, issueNumber := range []any{"42", float64(42)} {
		t.Run(fmt.Sprintf("%T", issueNumber), func(t *testing.T) {
			runtime := setupGitHubServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/repos/octo/hello/issues/42/comments" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				if got := r.Header.Get("Authorization"); got != "Bearer secret-token" {
					t.Errorf("Authorization = %q", got)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
				}
				if body["body"] != "Looks good" {
					t.Errorf("unexpected body: %v", body)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				_, _ = fmt.Fprint(w, `{"id":999,"html_url":"https://github.com/octo/hello/issues/42#issuecomment-999"}`)
			}))

			output, err := runtime.addGitHubComment(context.Background(), workflow.NodeContext{
				Node: models.WorkflowNode{Params: map[string]any{
					"repo": "octo/hello", "issue_number": issueNumber, "body": "Looks good",
				}},
				Account: githubAccount("secret-token"),
			})
			if err != nil {
				t.Fatalf("add comment: %v", err)
			}
			if output["comment_id"] != int64(999) ||
				output["comment_url"] != "https://github.com/octo/hello/issues/42#issuecomment-999" {
				t.Fatalf("unexpected output: %+v", output)
			}
		})
	}
}

func TestAddCommentReactionValidationErrors(t *testing.T) {
	runtime := testConnectorsRuntime(t)
	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"missing repo", map[string]any{"issue_number": "42", "body": "x"}, "repo is required"},
		{"missing number", map[string]any{"repo": "octo/hello", "body": "x"}, "issue_number is required"},
		{"zero number", map[string]any{"repo": "octo/hello", "issue_number": "0", "body": "x"}, "positive integer"},
		{"fractional number", map[string]any{"repo": "octo/hello", "issue_number": 1.5, "body": "x"}, "positive integer"},
		{"missing body", map[string]any{"repo": "octo/hello", "issue_number": "42"}, "body is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runtime.addGitHubComment(context.Background(), workflow.NodeContext{
				Node:    models.WorkflowNode{Params: tc.params},
				Account: githubAccount("token"),
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}

	t.Run("provider error", func(t *testing.T) {
		runtime := setupGitHubServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"message":"Not Found"}`)
		}))
		_, err := runtime.addGitHubComment(context.Background(), workflow.NodeContext{
			Node:    models.WorkflowNode{Params: map[string]any{"repo": "octo/hello", "issue_number": "42", "body": "x"}},
			Account: githubAccount("token"),
		})
		if err == nil || !strings.Contains(err.Error(), "404") {
			t.Fatalf("expected provider error, got %v", err)
		}
	})
}

func TestGitHubIssueWebhook(t *testing.T) {
	request := workflow.WebhookRequest{
		Node:  models.WorkflowNode{Name: "new_issue", Params: map[string]any{"repo": "octo/hello"}},
		Event: "issues",
		Payload: map[string]any{
			"action":     "opened",
			"repository": map[string]any{"full_name": "octo/hello"},
			"issue": map[string]any{
				"id":         float64(106),
				"number":     float64(6),
				"title":      "new issue",
				"body":       "hello",
				"html_url":   "https://github.com/octo/hello/issues/6",
				"user":       map[string]any{"login": "alice"},
				"created_at": "2026-01-03T00:00:00Z",
			},
		},
	}
	events, err := handleGitHubWebhook(context.Background(), request)
	if err != nil {
		t.Fatalf("handle issue webhook: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected one event, got %+v", events)
	}
	event := events[0]
	if event.EventKey != "github:issue:octo/hello:106" {
		t.Errorf("event key = %q", event.EventKey)
	}
	if event.Payload["repo"] != "octo/hello" || event.Payload["event"] != "issue" ||
		event.Payload["issue_title"] != "new issue" || event.Payload["issue_body"] != "hello" ||
		event.Payload["issue_number"] != int64(6) || event.Payload["issue_author"] != "alice" ||
		event.Payload["issue_url"] != "https://github.com/octo/hello/issues/6" {
		t.Errorf("unexpected event payload: %+v", event.Payload)
	}
	if _, ok := event.Payload["issue"].(map[string]any); !ok {
		t.Errorf("event payload should include the raw issue object: %+v", event.Payload)
	}

	request.Payload["action"] = "closed"
	events, err = handleGitHubWebhook(context.Background(), request)
	if err != nil || len(events) != 0 {
		t.Fatalf("closed issue should be ignored, got %+v, %v", events, err)
	}

	request.Payload["action"] = "opened"
	request.Payload["repository"] = map[string]any{"full_name": "octo/other"}
	events, err = handleGitHubWebhook(context.Background(), request)
	if err != nil || len(events) != 0 {
		t.Fatalf("other repository should be ignored, got %+v, %v", events, err)
	}
}

func TestGitHubWebhookRepositoryMatchingIsCaseInsensitive(t *testing.T) {
	request := workflow.WebhookRequest{
		Node:  models.WorkflowNode{Name: "new_issue", Params: map[string]any{"repo": "Octo/Hello"}},
		Event: "issues",
		Payload: map[string]any{
			"action":     "opened",
			"repository": map[string]any{"full_name": "octo/hello"},
			"issue": map[string]any{
				"id":     float64(106),
				"number": float64(6),
				"title":  "new issue",
			},
		},
	}
	events, err := handleGitHubWebhook(context.Background(), request)
	if err != nil {
		t.Fatalf("handle issue webhook: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected one event for differently cased repository, got %+v", events)
	}
	if events[0].Payload["repo"] != "Octo/Hello" {
		t.Errorf("payload repo = %v, want configured repository", events[0].Payload["repo"])
	}
}

func TestGitHubPullRequestWebhook(t *testing.T) {
	request := workflow.WebhookRequest{
		Node:  models.WorkflowNode{Name: "new_pr", Params: map[string]any{"repo": "octo/hello"}},
		Event: "pull_request",
		Payload: map[string]any{
			"action":     "opened",
			"repository": map[string]any{"full_name": "octo/hello"},
			"pull_request": map[string]any{
				"id":         float64(201),
				"number":     float64(3),
				"title":      "New PR",
				"body":       "Description",
				"html_url":   "https://github.com/octo/hello/pull/3",
				"user":       map[string]any{"login": "alice"},
				"head":       map[string]any{"ref": "feature"},
				"base":       map[string]any{"ref": "main"},
				"created_at": "2026-01-04T00:00:00Z",
			},
		},
	}
	events, err := handleGitHubWebhook(context.Background(), request)
	if err != nil {
		t.Fatalf("handle pull request webhook: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected one event, got %+v", events)
	}
	event := events[0]
	if event.EventKey != "github:pr:octo/hello:201" {
		t.Errorf("event key = %q", event.EventKey)
	}
	if event.Payload["pr_number"] != int64(3) || event.Payload["pr_title"] != "New PR" ||
		event.Payload["pr_body"] != "Description" || event.Payload["pr_author"] != "alice" ||
		event.Payload["head_branch"] != "feature" || event.Payload["base_branch"] != "main" ||
		event.Payload["pr_url"] != "https://github.com/octo/hello/pull/3" {
		t.Errorf("unexpected payload: %+v", event.Payload)
	}

	request.Event = "issues"
	events, err = handleGitHubWebhook(context.Background(), request)
	if err != nil || len(events) != 0 {
		t.Fatalf("non-pull_request event should be ignored, got %+v, %v", events, err)
	}
}

func TestGitHubPushWebhook(t *testing.T) {
	request := workflow.WebhookRequest{
		Node:  models.WorkflowNode{Name: "push", Params: map[string]any{"repo": "octo/hello", "branch": "main"}},
		Event: "push",
		Payload: map[string]any{
			"ref":        "refs/heads/main",
			"repository": map[string]any{"full_name": "octo/hello"},
			"commits": []any{
				map[string]any{
					"id":        "bbb",
					"message":   "second",
					"timestamp": "2026-01-01T11:00:00Z",
					"url":       "https://github.com/octo/hello/commit/bbb",
					"author":    map[string]any{"name": "Bob", "username": "bob"},
				},
				map[string]any{
					"id":        "ccc",
					"message":   "third",
					"timestamp": "2026-01-01T12:00:00Z",
					"url":       "https://github.com/octo/hello/commit/ccc",
					"author":    map[string]any{"name": "Alice", "username": "alice"},
				},
			},
		},
	}
	events, err := handleGitHubWebhook(context.Background(), request)
	if err != nil {
		t.Fatalf("handle push webhook: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected two events, got %+v", events)
	}
	if events[0].EventKey != "github:push:octo/hello:main:bbb" ||
		events[1].EventKey != "github:push:octo/hello:main:ccc" {
		t.Fatalf("unexpected event keys: %+v", events)
	}
	payload := events[1].Payload
	if payload["repo"] != "octo/hello" || payload["branch"] != "main" || payload["sha"] != "ccc" ||
		payload["message"] != "third" || payload["author"] != "alice" ||
		payload["url"] != "https://github.com/octo/hello/commit/ccc" ||
		payload["created_at"] != "2026-01-01T12:00:00Z" {
		t.Errorf("unexpected push payload: %+v", payload)
	}

	request.Payload["ref"] = "refs/heads/other"
	events, err = handleGitHubWebhook(context.Background(), request)
	if err != nil || len(events) != 0 {
		t.Fatalf("other branch should be ignored, got %+v, %v", events, err)
	}
	request.Payload["ref"] = "refs/heads/main"
	request.Node.Params = map[string]any{"repo": "octo/hello"}
	if _, err := handleGitHubWebhook(context.Background(), request); err == nil || !strings.Contains(err.Error(), "branch is required") {
		t.Fatalf("expected branch error, got %v", err)
	}
}

func TestGitHubWebhookLifecycleMatchesRepositoryCaseInsensitively(t *testing.T) {
	var calls []string
	runtime := setupGitHubServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if r.Method != http.MethodPatch || r.URL.Path != "/repos/octo/hello/hooks/123" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{}`)
	}))

	lifecycle := githubProviderWebhookLifecycle{runtime: runtime}
	metadata, err := lifecycle.SyncWebhook(context.Background(), workflow.ProviderWebhookSyncRequest{
		AccountToken:     "hook-token",
		TriggerName:      "new_issue",
		Params:           map[string]any{"repo": "octo/hello"},
		URL:              "https://example.com/providers/github/webhooks/token",
		Secret:           "hook-secret",
		Enabled:          true,
		ExistingMetadata: encodeGitHubWebhookMetadata("Octo/Hello", 123),
	})
	if err != nil {
		t.Fatalf("sync webhook: %v", err)
	}
	hookID, _ := valueInt64(metadata["hook_id"])
	if hookID != 123 || metadata["repo"] != "octo/hello" {
		t.Fatalf("unexpected webhook metadata: %+v", metadata)
	}
	if len(calls) != 1 || calls[0] != "PATCH /repos/octo/hello/hooks/123" {
		t.Fatalf("expected in-place update, got calls: %v", calls)
	}
}

func TestGitHubWebhookLifecycleRecreatesMissingHook(t *testing.T) {
	var calls []string
	runtime := setupGitHubServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/octo/hello/hooks/123":
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"message":"Not Found"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/hello/hooks":
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprint(w, `{"id":456}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))

	metadata, err := githubProviderWebhookLifecycle{runtime: runtime}.SyncWebhook(context.Background(), workflow.ProviderWebhookSyncRequest{
		AccountToken:     "hook-token",
		TriggerName:      "new_issue",
		Params:           map[string]any{"repo": "octo/hello"},
		URL:              "https://example.com/providers/github/webhooks/token",
		Secret:           "hook-secret",
		Enabled:          true,
		ExistingMetadata: encodeGitHubWebhookMetadata("octo/hello", 123),
	})
	if err != nil {
		t.Fatalf("sync webhook: %v", err)
	}
	hookID, _ := valueInt64(metadata["hook_id"])
	if hookID != 456 {
		t.Fatalf("unexpected webhook metadata: %+v", metadata)
	}
	wantCalls := []string{
		"PATCH /repos/octo/hello/hooks/123",
		"POST /repos/octo/hello/hooks",
	}
	if len(calls) != len(wantCalls) {
		t.Fatalf("hook calls = %v, want %v", calls, wantCalls)
	}
	for index := range wantCalls {
		if calls[index] != wantCalls[index] {
			t.Errorf("hook call %d = %q, want %q", index, calls[index], wantCalls[index])
		}
	}
}

func TestGitHubWebhookDeleteSignalsAuthorizationFailure(t *testing.T) {
	runtime := setupGitHubServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, `{"message":"Bad credentials"}`)
	}))

	err := githubWebhookProvisioner{runtime: runtime}.DeleteWebhook(context.Background(), githubWebhookRequest{
		AccountToken: "revoked-token",
		Repo:         "octo/hello",
		HookID:       123,
	})
	if !errors.Is(err, workflow.ErrProviderAuth) {
		t.Fatalf("expected ErrProviderAuth, got %v", err)
	}
}

func TestGitHubWebhookLifecycle(t *testing.T) {
	var calls []string
	runtime := setupGitHubServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if got := r.Header.Get("Authorization"); got != "Bearer hook-token" {
			t.Errorf("Authorization = %q", got)
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/hello/hooks":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode create body: %v", err)
			}
			if body["name"] != "web" || body["active"] != true {
				t.Errorf("unexpected hook body: %+v", body)
			}
			events, _ := body["events"].([]any)
			if len(events) != 1 || events[0] != "issues" {
				t.Errorf("unexpected events: %+v", body["events"])
			}
			config, _ := body["config"].(map[string]any)
			if config["url"] != "https://example.com/providers/github/webhooks/token" ||
				config["content_type"] != "json" ||
				config["secret"] != "hook-secret" ||
				config["insecure_ssl"] != "0" {
				t.Errorf("unexpected config: %+v", config)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprint(w, `{"id":123}`)
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/octo/hello/hooks/123":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode patch body: %v", err)
			}
			if body["active"] != false {
				t.Errorf("expected inactive hook, got %+v", body)
			}
			events, _ := body["events"].([]any)
			if len(events) != 1 || events[0] != "pull_request" {
				t.Errorf("unexpected events: %+v", body["events"])
			}
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{}`)
		case r.Method == http.MethodDelete && r.URL.Path == "/repos/octo/hello/hooks/123":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	lifecycle := githubProviderWebhookLifecycle{runtime: runtime}
	metadata, err := lifecycle.SyncWebhook(context.Background(), workflow.ProviderWebhookSyncRequest{
		AccountToken:  "hook-token",
		PublicBaseURL: "https://example.com",
		TriggerName:   "new_issue",
		Params:        map[string]any{"repo": "octo/hello"},
		URL:           "https://example.com/providers/github/webhooks/token",
		Secret:        "hook-secret",
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("create webhook: %v", err)
	}
	hookID, _ := valueInt64(metadata["hook_id"])
	if metadata["repo"] != "octo/hello" || hookID != 123 {
		t.Fatalf("unexpected webhook metadata: %+v", metadata)
	}
	metadata, err = lifecycle.SyncWebhook(context.Background(), workflow.ProviderWebhookSyncRequest{
		AccountToken:     "hook-token",
		PublicBaseURL:    "https://example.com",
		TriggerName:      "new_pr",
		Params:           map[string]any{"repo": "octo/hello"},
		URL:              "https://example.com/providers/github/webhooks/token",
		Secret:           "hook-secret",
		Enabled:          false,
		ExistingMetadata: metadata,
	})
	if err != nil {
		t.Fatalf("update webhook: %v", err)
	}
	if err := lifecycle.DeleteWebhook(context.Background(), workflow.ProviderWebhookRemoveRequest{
		AccountToken: "hook-token",
		Metadata:     metadata,
	}); err != nil {
		t.Fatalf("delete webhook: %v", err)
	}
	if len(calls) != 3 {
		t.Fatalf("expected 3 API calls, got %v", calls)
	}

	t.Run("delete missing hook is idempotent", func(t *testing.T) {
		runtime := setupGitHubServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"message":"Not Found"}`)
		}))
		lifecycle := githubProviderWebhookLifecycle{runtime: runtime}
		if err := lifecycle.DeleteWebhook(context.Background(), workflow.ProviderWebhookRemoveRequest{
			AccountToken: "hook-token",
			Metadata:     encodeGitHubWebhookMetadata("octo/hello", 999),
		}); err != nil {
			t.Fatalf("missing hook should be ignored: %v", err)
		}
	})

	t.Run("rate limit error", func(t *testing.T) {
		runtime := setupGitHubServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `{"message":"API rate limit exceeded"}`)
		}))
		lifecycle := githubProviderWebhookLifecycle{runtime: runtime}
		_, err := lifecycle.SyncWebhook(context.Background(), workflow.ProviderWebhookSyncRequest{
			AccountToken: "hook-token", TriggerName: "new_issue", Params: map[string]any{"repo": "octo/hello"},
			URL: "https://example.com/providers/github/webhooks/token", Secret: "secret", Enabled: true,
		})
		if err == nil || !strings.Contains(err.Error(), "rate limited") {
			t.Fatalf("expected rate limit error, got %v", err)
		}
	})
}
