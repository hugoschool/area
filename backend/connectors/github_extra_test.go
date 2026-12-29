package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

func modelsWorkflowNode(ref, service, name string, params map[string]any) models.WorkflowNode {
	return models.WorkflowNode{NodeRef: ref, Kind: workflow.KindAction, Service: service, Name: name, Params: params}
}

func TestGitHubAPIHelpersAndErrors(t *testing.T) {
	if got, err := githubBaseURL(""); err != nil || got != defaultGitHubAPIBaseURL {
		t.Fatalf("default base = %q err=%v", got, err)
	}
	if got, err := githubBaseURL("https://api.example.com/"); err != nil || got != "https://api.example.com" {
		t.Fatalf("configured base = %q err=%v", got, err)
	}
	for _, raw := range []string{"ftp://example.com", "https:///path", "http://bad host"} {
		if _, err := githubBaseURL(raw); err == nil {
			t.Fatalf("expected invalid base URL %q", raw)
		}
	}
	runtime := NewRuntime(Dependencies{AllowPrivateTargets: true})
	if _, err := runtime.newGitHubAPI("  "); err == nil {
		t.Fatal("expected missing token error")
	}
	badRuntime := NewRuntime(Dependencies{GitHubAPIBaseURL: "ftp://bad"})
	if _, err := badRuntime.newGitHubAPI("token"); err == nil {
		t.Fatal("expected invalid API base URL error")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/status":
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"message":"slow"}`))
		case "/forbid-reset":
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "123")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{}`))
		case "/forbid-msg":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		case "/bad-json":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`not json`))
		case "/plural":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"` + strings.Repeat("x", 300) + `"}`))
		}
	}))
	defer server.Close()
	api, err := NewRuntime(Dependencies{GitHubAPIBaseURL: server.URL, AllowPrivateTargets: true}).newGitHubAPI("token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := api.do(context.Background(), http.MethodPost, "/ok", nil, map[string]any{"bad": make(chan int)}); err == nil {
		t.Fatal("expected marshal error")
	}
	api.baseURL = "http://bad host"
	if _, err := api.do(context.Background(), http.MethodGet, "/ok", nil, nil); err == nil {
		t.Fatal("expected request build error")
	}
	api.baseURL = server.URL
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := api.do(ctx, http.MethodGet, "/ok", nil, nil); err == nil {
		t.Fatal("expected context canceled request error")
	}
	api.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("network down")
	})}
	if _, err := api.do(context.Background(), http.MethodGet, "/ok", nil, nil); err == nil {
		t.Fatal("expected transport error")
	}
	api.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(errReader{}), Header: http.Header{}}, nil
	})}
	if _, err := api.do(context.Background(), http.MethodGet, "/ok", nil, nil); err == nil || !strings.Contains(err.Error(), "reading response") {
		t.Fatalf("expected read error, got %v", err)
	}
	api.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", githubMaxResponseBytes+1))), Header: http.Header{}}, nil
	})}
	if _, err := api.do(context.Background(), http.MethodGet, "/ok", nil, nil); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("expected size error, got %v", err)
	}
	api.client = server.Client()
	for _, path := range []string{"/status", "/forbid-reset", "/forbid-msg", "/bad-json", "/plural"} {
		_, err := api.do(context.Background(), http.MethodGet, path, nil, nil)
		var apiErr *githubAPIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("%s expected github API error, got %v", path, err)
		}
	}
	_, err = api.do(context.Background(), http.MethodGet, "/status", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "retry after 5s") {
		t.Fatalf("expected retry-after detail, got %v", err)
	}
	_, err = api.do(context.Background(), http.MethodGet, "/forbid-reset", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "reset at 123") {
		t.Fatalf("expected reset detail, got %v", err)
	}
	_, err = api.do(context.Background(), http.MethodGet, "/plural", nil, nil)
	if err == nil || len(err.Error()) > 400 {
		t.Fatalf("expected truncated message, got %v", err)
	}
	if _, err := api.do(context.Background(), http.MethodGet, "/ok", urlValues("a", "b"), nil); err != nil {
		t.Fatalf("successful do: %v", err)
	}
}

func urlValues(key, value string) url.Values {
	return url.Values{key: {value}}
}

func TestGitHubPayloadHelpers(t *testing.T) {
	jsonNumber := json.Number("42")
	invalidNumber := json.Number("bad")
	for _, tc := range []struct {
		input any
		want  int64
		ok    bool
	}{
		{float64(42), 42, true},
		{math.NaN(), 0, false},
		{math.Inf(1), 0, false},
		{1.5, 0, false},
		{int(7), 7, true},
		{int64(8), 8, true},
		{jsonNumber, 42, true},
		{invalidNumber, 0, false},
		{" 9 ", 9, true},
		{"bad", 0, false},
		{true, 0, false},
	} {
		got, ok := valueInt64(tc.input)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("valueInt64(%v) = %d %v, want %d %v", tc.input, got, ok, tc.want, tc.ok)
		}
	}
	if valueString(5) != "" || valueString("x") != "x" {
		t.Fatal("valueString failed")
	}
	if objectInt64(map[string]any{"id": "5"}, "id") != 5 || objectInt64(map[string]any{}, "id") != 0 {
		t.Fatal("objectInt64 failed")
	}
	if nestedString(map[string]any{"a": map[string]any{"b": "c"}}, "a", "b") != "c" ||
		nestedString(map[string]any{}, "a", "b") != "" ||
		nestedString(map[string]any{"a": "notmap"}, "a", "b") != "" ||
		nestedString(map[string]any{"a": "x"}) != "" {
		t.Fatal("nestedString failed")
	}

	if _, _, _, err := parseGitHubRepo(""); err == nil {
		t.Fatal("expected empty repo error")
	}
	if _, _, _, err := parseGitHubRepo("owner/name/extra"); err == nil {
		t.Fatal("expected invalid repo format error")
	}
	for _, raw := range []string{"/repo", "owner/", "./repo", "owner/..", "bad owner/repo", "owner/bad repo"} {
		if _, _, _, err := parseGitHubRepo(raw); err == nil {
			t.Fatalf("expected invalid repo %q", raw)
		}
	}
	if owner, repo, full, err := parseGitHubRepo(" Owner / Repo "); err != nil || owner != "Owner" || repo != "Repo" || full != "Owner/Repo" {
		t.Fatalf("parse repo = %q %q %q %v", owner, repo, full, err)
	}
	if _, err := accountToken(nil); err == nil {
		t.Fatal("expected nil account token error")
	}
	if _, err := accountToken(&workflow.AccountCredentials{AccessToken: " "}); err == nil {
		t.Fatal("expected blank token error")
	}
	if token, err := accountToken(&workflow.AccountCredentials{AccessToken: "tok"}); err != nil || token != "tok" {
		t.Fatalf("account token = %q err=%v", token, err)
	}
	for _, params := range []map[string]any{
		{},
		{"n": nil},
		{"n": "bad"},
		{"n": 0},
		{"n": 1.5},
	} {
		if _, err := positiveIntParam(params, "n"); err == nil {
			t.Fatalf("expected invalid positive int for %v", params)
		}
	}
	if number, err := positiveIntParam(map[string]any{"n": "2"}, "n"); err != nil || number != 2 {
		t.Fatalf("positive int = %d err=%v", number, err)
	}

	push := pushPayload("o/r", "main", map[string]any{
		"id":        "id-sha",
		"commit":    map[string]any{"message": "msg", "committer": map[string]any{"date": "2026-01-01"}, "author": map[string]any{"name": "Commit Author"}},
		"author":    map[string]any{"login": "login", "username": "username"},
		"html_url":  "https://example.com/commit",
		"timestamp": "2026-01-01T00:00:00Z",
	})
	if push["sha"] != "id-sha" || push["message"] != "msg" || push["author"] != "username" || push["url"] != "https://example.com/commit" || push["created_at"] != "2026-01-01T00:00:00Z" {
		t.Fatalf("push payload = %+v", push)
	}
	push = pushPayload("o/r", "main", map[string]any{
		"author": map[string]any{"name": "Name"},
		"commit": map[string]any{"committer": map[string]any{"date": "d1"}, "author": map[string]any{"name": "Commit Author", "date": "d2"}},
	})
	if push["author"] != "Name" || push["created_at"] != "d1" {
		t.Fatalf("push payload fallback = %+v", push)
	}
	push = pushPayload("o/r", "main", map[string]any{
		"commit": map[string]any{"author": map[string]any{"date": "d2"}},
	})
	_ = push
	push = pushPayload("o/r", "main", map[string]any{
		"author": map[string]any{"username": "u"},
		"commit": map[string]any{"author": map[string]any{"name": "Commit Author"}},
	})
	if push["author"] != "u" {
		t.Fatalf("push payload author username = %+v", push)
	}
	push = pushPayload("o/r", "main", map[string]any{
		"author": map[string]any{"login": "l"},
		"commit": map[string]any{"author": map[string]any{"name": "Commit Author"}},
	})
	if push["author"] != "l" {
		t.Fatalf("push payload author login = %+v", push)
	}
	_ = push
}

func TestGitHubWebhookHandlersBranches(t *testing.T) {
	base := func(serviceName string, params map[string]any) workflow.WebhookRequest {
		return workflow.WebhookRequest{
			Node:    modelsWorkflowNode("trigger", "github", serviceName, params),
			Payload: map[string]any{"repository": map[string]any{"full_name": "o/r"}},
		}
	}
	if events, err := handleGitHubWebhook(context.Background(), base("unknown", nil)); err == nil || events != nil {
		t.Fatalf("unknown webhook action = %v %v", events, err)
	}
	if _, err := handleGitHubIssueWebhook(base("new_issue", map[string]any{})); err != nil {
		t.Fatalf("issue wrong event: %v", err)
	}
	req := base("new_issue", map[string]any{"repo": "bad"})
	req.Event = "issues"
	req.Payload["action"] = "opened"
	if _, err := handleGitHubIssueWebhook(req); err == nil {
		t.Fatal("expected issue invalid repo error")
	}
	req = base("new_issue", map[string]any{"repo": "owner/repo"})
	req.Event = "issues"
	req.Payload["action"] = "opened"
	if events, err := handleGitHubIssueWebhook(req); err != nil || events != nil {
		t.Fatalf("issue wrong repo = %v %v", events, err)
	}
	req = base("new_issue", map[string]any{"repo": "o/r"})
	req.Event = "issues"
	req.Payload["action"] = "opened"
	if _, err := handleGitHubIssueWebhook(req); err == nil {
		t.Fatal("expected missing issue error")
	}
	req.Payload["issue"] = map[string]any{"id": float64(1), "pull_request": map[string]any{}}
	if events, err := handleGitHubIssueWebhook(req); err != nil || events != nil {
		t.Fatalf("issue pull request ignored = %v %v", events, err)
	}
	req.Payload["issue"] = map[string]any{"id": float64(0)}
	if _, err := handleGitHubIssueWebhook(req); err == nil {
		t.Fatal("expected missing issue id error")
	}
	req.Payload["issue"] = map[string]any{"id": float64(9), "title": "Title", "number": float64(1), "user": map[string]any{"login": "alice"}}
	events, err := handleGitHubIssueWebhook(req)
	if err != nil || len(events) != 1 || events[0].EventKey != "github:issue:o/r:9" {
		t.Fatalf("valid issue event = %+v err=%v", events, err)
	}

	// Pull request branches.
	prReq := base("new_pr", map[string]any{"repo": "o/r"})
	if events, err := handleGitHubPullRequestWebhook(prReq); err != nil || events != nil {
		t.Fatalf("pr wrong event = %v %v", events, err)
	}
	prReq.Event = "pull_request"
	prReq.Payload["action"] = "closed"
	if events, err := handleGitHubPullRequestWebhook(prReq); err != nil || events != nil {
		t.Fatalf("pr closed = %v %v", events, err)
	}
	prReq.Payload["action"] = "opened"
	if _, err := handleGitHubPullRequestWebhook(prReq); err == nil {
		t.Fatal("expected missing pull_request error")
	}
	prReq.Payload["pull_request"] = map[string]any{"id": float64(0)}
	if _, err := handleGitHubPullRequestWebhook(prReq); err == nil {
		t.Fatal("expected pull_request missing id error")
	}
	prReq.Payload["pull_request"] = map[string]any{"id": float64(5), "head": map[string]any{"ref": "feature"}, "base": map[string]any{"ref": "main"}, "user": map[string]any{"login": "bob"}}
	events, err = handleGitHubPullRequestWebhook(prReq)
	if err != nil || len(events) != 1 || events[0].EventKey != "github:pr:o/r:5" {
		t.Fatalf("valid pr event = %+v err=%v", events, err)
	}
	prReq.Node.Params["repo"] = "bad"
	if _, err := handleGitHubPullRequestWebhook(prReq); err == nil {
		t.Fatal("expected pr invalid repo error")
	}
	prReq.Node.Params["repo"] = "owner/repo"
	if events, err := handleGitHubPullRequestWebhook(prReq); err != nil || events != nil {
		t.Fatalf("pr wrong repo = %v %v", events, err)
	}

	// Push branches.
	pushReq := base("push", map[string]any{"repo": "o/r", "branch": "main"})
	if events, err := handleGitHubPushWebhook(pushReq); err != nil || events != nil {
		t.Fatalf("push wrong event = %v %v", events, err)
	}
	pushReq.Event = "push"
	pushReq.Payload["ref"] = "refs/heads/main"
	pushReq.Payload["commits"] = []any{
		map[string]any{"id": "sha1", "message": "first"},
		"ignored",
		map[string]any{},
	}
	events, err = handleGitHubPushWebhook(pushReq)
	if err != nil || len(events) != 1 || events[0].EventKey != "github:push:o/r:main:sha1" {
		t.Fatalf("push events = %+v err=%v", events, err)
	}
	pushReq.Payload["commits"] = nil
	pushReq.Payload["head_commit"] = map[string]any{"id": "sha2", "message": "head"}
	events, err = handleGitHubPushWebhook(pushReq)
	if err != nil || len(events) != 1 {
		t.Fatalf("push head commit events = %+v err=%v", events, err)
	}
	pushReq.Payload["commits"] = []any{}
	pushReq.Payload["head_commit"] = map[string]any{}
	if events, err := handleGitHubPushWebhook(pushReq); err != nil || len(events) != 0 {
		t.Fatalf("push no commits = %+v err=%v", events, err)
	}
	pushReq.Payload["ref"] = "refs/heads/other"
	if events, err := handleGitHubPushWebhook(pushReq); err != nil || events != nil {
		t.Fatalf("push other branch = %+v err=%v", events, err)
	}
	pushReq.Payload["ref"] = "refs/heads/main"
	pushReq.Node.Params["branch"] = ""
	if _, err := handleGitHubPushWebhook(pushReq); err == nil {
		t.Fatal("expected missing branch error")
	}
	pushReq.Node.Params = map[string]any{"repo": "bad", "branch": "main"}
	if _, err := handleGitHubPushWebhook(pushReq); err == nil {
		t.Fatal("expected push invalid repo error")
	}
	pushReq.Node.Params = map[string]any{"repo": "owner/repo", "branch": "main"}
	if events, err := handleGitHubPushWebhook(pushReq); err != nil || events != nil {
		t.Fatalf("push wrong repo = %v %v", events, err)
	}
	if expected, err := expectedGitHubWebhookRepo(workflow.WebhookRequest{Node: modelsWorkflowNode("trigger", "github", "push", map[string]any{"repo": "O/R"}), Payload: map[string]any{"repository": map[string]any{"full_name": "o/r"}}}); err != nil || expected != "" && expected != "O/R" {
		t.Fatalf("expected repo = %q err=%v", expected, err)
	}
	// Case-insensitive matching preserves configured casing.
	if expected, err := expectedGitHubWebhookRepo(workflow.WebhookRequest{Node: modelsWorkflowNode("trigger", "github", "push", map[string]any{"repo": "O/R"}), Payload: map[string]any{"repository": map[string]any{"full_name": "o/r"}}}); err != nil || expected != "O/R" {
		t.Fatalf("case-insensitive repo = %q err=%v", expected, err)
	}
}

func TestGitHubWebhookLifecycleBranches(t *testing.T) {
	if _, err := decodeGitHubWebhookMetadata(map[string]any{"bad": make(chan int)}); err == nil {
		t.Fatal("expected metadata encode error")
	}
	if _, err := decodeGitHubWebhookMetadata(map[string]any{"repo": map[string]any{}}); err == nil {
		t.Fatal("expected metadata decode error")
	}
	if _, err := decodeGitHubWebhookMetadata(map[string]any{"repo": "o/r"}); err == nil {
		t.Fatal("expected incomplete metadata error")
	}
	if names, err := githubWebhookEventNames("new_issue"); err != nil || len(names) != 1 || names[0] != "issues" {
		t.Fatalf("issue event names = %v err=%v", names, err)
	}
	if names, err := githubWebhookEventNames("new_pr"); err != nil || len(names) != 1 || names[0] != "pull_request" {
		t.Fatalf("pr event names = %v err=%v", names, err)
	}
	if names, err := githubWebhookEventNames("push"); err != nil || len(names) != 1 || names[0] != "push" {
		t.Fatalf("push event names = %v err=%v", names, err)
	}
	if _, err := githubWebhookEventNames("unknown"); err == nil {
		t.Fatal("expected unknown trigger error")
	}
	prov := githubWebhookProvisioner{runtime: NewRuntime(Dependencies{AllowPrivateTargets: true})}
	if _, err := prov.CreateWebhook(context.Background(), githubWebhookRequest{Repo: "bad"}); err == nil {
		t.Fatal("expected invalid repo error")
	}
	if _, err := prov.CreateWebhook(context.Background(), githubWebhookRequest{Repo: "o/r"}); err == nil {
		t.Fatal("expected missing URL error")
	}
	if _, err := prov.CreateWebhook(context.Background(), githubWebhookRequest{Repo: "o/r", URL: "https://x"}); err == nil {
		t.Fatal("expected missing secret error")
	}
	if _, err := prov.CreateWebhook(context.Background(), githubWebhookRequest{Repo: "o/r", URL: "https://x", Secret: "s", Trigger: "bad"}); err == nil {
		t.Fatal("expected invalid trigger error")
	}
	if _, err := prov.CreateWebhook(context.Background(), githubWebhookRequest{Repo: "o/r", URL: "https://x", Secret: "s", Trigger: "push", AccountToken: ""}); err == nil {
		t.Fatal("expected missing token error")
	}
	if err := prov.UpdateWebhook(context.Background(), githubWebhookRequest{}); err == nil {
		t.Fatal("expected missing hook id error")
	}
	if err := prov.UpdateWebhook(context.Background(), githubWebhookRequest{HookID: 1, Repo: "bad"}); err == nil {
		t.Fatal("expected update invalid repo error")
	}
	if err := prov.UpdateWebhook(context.Background(), githubWebhookRequest{HookID: 1, Repo: "o/r", Trigger: "bad"}); err == nil {
		t.Fatal("expected update invalid trigger error")
	}
	if err := prov.DeleteWebhook(context.Background(), githubWebhookRequest{}); err == nil {
		t.Fatal("expected delete missing hook id error")
	}
	if err := prov.DeleteWebhook(context.Background(), githubWebhookRequest{HookID: 1, Repo: "bad"}); err == nil {
		t.Fatal("expected delete invalid repo error")
	}
	if err := prov.DeleteWebhook(context.Background(), githubWebhookRequest{HookID: 1, Repo: "o/r"}); err == nil {
		t.Fatal("expected delete missing token error")
	}

	lifecycle := githubProviderWebhookLifecycle{runtime: NewRuntime(Dependencies{AllowPrivateTargets: true})}
	if _, err := lifecycle.SyncWebhook(context.Background(), workflow.ProviderWebhookSyncRequest{TriggerName: "push"}); err == nil {
		t.Fatal("expected missing repo error")
	}
	if _, err := lifecycle.SyncWebhook(context.Background(), workflow.ProviderWebhookSyncRequest{TriggerName: "push", Params: map[string]any{"repo": "bad"}}); err == nil {
		t.Fatal("expected invalid repo sync error")
	}
	if _, err := lifecycle.SyncWebhook(context.Background(), workflow.ProviderWebhookSyncRequest{TriggerName: "push", Params: map[string]any{"repo": "o/r"}, ExistingMetadata: map[string]any{}}); err == nil {
		t.Fatal("expected incomplete metadata sync error")
	}
	if err := lifecycle.DeleteWebhook(context.Background(), workflow.ProviderWebhookRemoveRequest{Metadata: map[string]any{}}); err == nil {
		t.Fatal("expected delete incomplete metadata error")
	}

	// HTTP response branches for create/update/delete and metadata lifecycle.
	var mode string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "bad-json":
			_, _ = w.Write([]byte(`{invalid`))
		case "no-id":
			_, _ = w.Write([]byte(`{}`))
		case "404":
			if r.Method == http.MethodPost {
				_, _ = w.Write([]byte(`{"id":123}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case "401":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"bad creds"}`))
		case "403-rate":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"rate limit"}`))
		case "403":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"forbidden"}`))
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"server"}`))
		default:
			if r.Method == http.MethodPost {
				_, _ = w.Write([]byte(`{"id":123}`))
			}
		}
	}))
	defer server.Close()
	runtime := NewRuntime(Dependencies{GitHubAPIBaseURL: server.URL, AllowPrivateTargets: true})
	prov = githubWebhookProvisioner{runtime: runtime}
	req := githubWebhookRequest{AccountToken: "token", Repo: "o/r", Trigger: "push", URL: "https://hook", Secret: "secret", Active: true, HookID: 1}
	mode = "bad-json"
	if _, err := prov.CreateWebhook(context.Background(), req); err == nil {
		t.Fatal("expected create decode error")
	}
	mode = "no-id"
	if _, err := prov.CreateWebhook(context.Background(), req); err == nil {
		t.Fatal("expected create missing id error")
	}
	mode = ""
	if id, err := prov.CreateWebhook(context.Background(), req); err != nil || id != 123 {
		t.Fatalf("create webhook id=%d err=%v", id, err)
	}
	for _, modeName := range []string{"404", "401", "403", "403-rate", "500"} {
		mode = modeName
		if err := prov.UpdateWebhook(context.Background(), req); err == nil {
			t.Fatalf("expected update error for %s", modeName)
		}
		err := prov.DeleteWebhook(context.Background(), req)
		if modeName == "404" {
			if err != nil {
				t.Fatalf("delete %s error = %v", modeName, err)
			}
		} else if err == nil {
			t.Fatalf("expected delete error for %s", modeName)
		}
	}
	mode = "404"
	if err := prov.DeleteWebhook(context.Background(), req); err != nil {
		t.Fatalf("delete 404 should succeed: %v", err)
	}
	mode = ""
	if err := prov.UpdateWebhook(context.Background(), req); err != nil {
		t.Fatalf("update success: %v", err)
	}
	if err := prov.DeleteWebhook(context.Background(), req); err != nil {
		t.Fatalf("delete success: %v", err)
	}

	// Sync lifecycle create success and update/recreate paths.
	lifecycle = githubProviderWebhookLifecycle{runtime: runtime}
	metadata, err := lifecycle.SyncWebhook(context.Background(), workflow.ProviderWebhookSyncRequest{
		AccountToken: "token", TriggerName: "push", URL: "https://hook", Secret: "secret",
		Params: map[string]any{"repo": "o/r"}, Enabled: true,
	})
	if err != nil || objectInt64(metadata, "hook_id") != 123 {
		t.Fatalf("sync create metadata=%v err=%v", metadata, err)
	}
	metadata, err = lifecycle.SyncWebhook(context.Background(), workflow.ProviderWebhookSyncRequest{
		AccountToken: "token", TriggerName: "push", URL: "https://hook", Secret: "secret",
		Params: map[string]any{"repo": "o/r"}, Enabled: false, ExistingMetadata: metadata,
	})
	if err != nil || metadata["repo"] != "o/r" {
		t.Fatalf("sync update metadata=%v err=%v", metadata, err)
	}
	// Repo change deletes old hook then creates new.
	mode = ""
	metadata, err = lifecycle.SyncWebhook(context.Background(), workflow.ProviderWebhookSyncRequest{
		AccountToken: "token", TriggerName: "push", URL: "https://hook", Secret: "secret",
		Params: map[string]any{"repo": "new/repo"}, Enabled: true,
		ExistingMetadata: map[string]any{"repo": "old/repo", "hook_id": float64(9)},
	})
	if err != nil || metadata["repo"] != "new/repo" {
		t.Fatalf("sync repo change metadata=%v err=%v", metadata, err)
	}
	// Update 404 recreates hook.
	mode = "404"
	metadata, err = lifecycle.SyncWebhook(context.Background(), workflow.ProviderWebhookSyncRequest{
		AccountToken: "token", TriggerName: "push", URL: "https://hook", Secret: "secret",
		Params: map[string]any{"repo": "o/r"}, Enabled: true,
		ExistingMetadata: map[string]any{"repo": "o/r", "hook_id": float64(9)},
	})
	if err != nil || objectInt64(metadata, "hook_id") != 123 {
		t.Fatalf("sync recreate metadata=%v err=%v", metadata, err)
	}
	if err := lifecycle.DeleteWebhook(context.Background(), workflow.ProviderWebhookRemoveRequest{
		AccountToken: "token", Metadata: map[string]any{"repo": "o/r", "hook_id": float64(9)},
	}); err != nil {
		t.Fatalf("lifecycle delete: %v", err)
	}
}

func TestHTTPGuardExtraBranches(t *testing.T) {
	client := newOutboundClient(true)
	if client.Timeout <= 0 || client.Transport == nil {
		t.Fatal("expected configured outbound client")
	}
	redirect := httptest.NewRequest(http.MethodGet, "ftp://example.com", nil)
	if err := client.CheckRedirect(redirect, make([]*http.Request, 5)); err == nil {
		t.Fatal("expected too many redirects error")
	}
	if err := client.CheckRedirect(redirect, nil); err == nil {
		t.Fatal("expected unsupported redirect scheme error")
	}
	if err := client.CheckRedirect(httptest.NewRequest(http.MethodGet, "https://example.com", nil), nil); err != nil {
		t.Fatalf("valid redirect: %v", err)
	}
	if _, err := guardDialContext(context.Background(), "tcp", "bad-address", false); err == nil {
		t.Fatal("expected invalid address error")
	}
	if _, err := guardDialContext(context.Background(), "tcp", ":80", false); err == nil {
		t.Fatal("expected empty host error")
	}
	if _, err := guardDialContext(context.Background(), "tcp", "example.com:", false); err == nil {
		t.Fatal("expected empty port error")
	}
	if !isBlockedIP(nil) {
		t.Fatal("nil IP should be blocked")
	}
}
