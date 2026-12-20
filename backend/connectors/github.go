package connectors

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hugoschool/area/backend/workflow"
)

const (
	defaultGitHubAPIBaseURL = "https://api.github.com"
	githubRequestTimeout    = 15 * time.Second
	githubMaxResponseBytes  = 1 << 20
)

var githubRepoNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func registerGitHub(catalog *workflow.Catalog) error {
	repoParam := workflow.Param{
		Key:         "repo",
		Label:       "Repository",
		Type:        workflow.ParamString,
		Required:    true,
		Description: "Repository in owner/name format.",
	}
	branchParam := workflow.Param{
		Key:         "branch",
		Label:       "Branch",
		Type:        workflow.ParamString,
		Required:    true,
		Description: "Branch to watch for new commits.",
	}
	actions := []workflow.ActionDefinition{
		{
			Service:         "github",
			Name:            "new_issue",
			DisplayName:     "New issue",
			Description:     "Starts when a new issue is opened in a GitHub repository.",
			Trigger:         workflow.TriggerWebhook,
			RequiresAccount: true,
			Params:          []workflow.Param{repoParam},
			Publishes: []workflow.Publish{
				{Key: "repo", Type: workflow.PublishString, Description: "Repository in owner/name format."},
				{Key: "event", Type: workflow.PublishString, Description: "Event type (issue)."},
				{Key: "issue", Type: workflow.PublishObject, Description: "Raw GitHub issue object."},
				{Key: "issue_id", Type: workflow.PublishNumber, Description: "GitHub issue identifier."},
				{Key: "issue_number", Type: workflow.PublishNumber, Description: "Repository issue number."},
				{Key: "issue_title", Type: workflow.PublishString, Description: "Issue title."},
				{Key: "issue_body", Type: workflow.PublishString, Description: "Issue body."},
				{Key: "issue_url", Type: workflow.PublishString, Description: "Issue HTML URL."},
				{Key: "issue_author", Type: workflow.PublishString, Description: "Issue author login."},
				{Key: "created_at", Type: workflow.PublishString, Description: "Issue creation timestamp."},
			},
		},
		{
			Service:         "github",
			Name:            "new_pr",
			DisplayName:     "New pull request",
			Description:     "Starts when a new pull request is opened in a GitHub repository.",
			Trigger:         workflow.TriggerWebhook,
			RequiresAccount: true,
			Params:          []workflow.Param{repoParam},
			Publishes: []workflow.Publish{
				{Key: "repo", Type: workflow.PublishString, Description: "Repository in owner/name format."},
				{Key: "event", Type: workflow.PublishString, Description: "Event type (pull_request)."},
				{Key: "pull_request", Type: workflow.PublishObject, Description: "Raw GitHub pull request object."},
				{Key: "pr_id", Type: workflow.PublishNumber, Description: "GitHub pull request identifier."},
				{Key: "pr_number", Type: workflow.PublishNumber, Description: "Repository pull request number."},
				{Key: "pr_title", Type: workflow.PublishString, Description: "Pull request title."},
				{Key: "pr_body", Type: workflow.PublishString, Description: "Pull request body."},
				{Key: "pr_url", Type: workflow.PublishString, Description: "Pull request HTML URL."},
				{Key: "pr_author", Type: workflow.PublishString, Description: "Pull request author login."},
				{Key: "head_branch", Type: workflow.PublishString, Description: "Pull request source branch."},
				{Key: "base_branch", Type: workflow.PublishString, Description: "Pull request target branch."},
				{Key: "created_at", Type: workflow.PublishString, Description: "Pull request creation timestamp."},
			},
		},
		{
			Service:         "github",
			Name:            "push",
			DisplayName:     "New push",
			Description:     "Starts when commits are pushed to a GitHub branch.",
			Trigger:         workflow.TriggerWebhook,
			RequiresAccount: true,
			Params:          []workflow.Param{repoParam, branchParam},
			Publishes: []workflow.Publish{
				{Key: "repo", Type: workflow.PublishString, Description: "Repository in owner/name format."},
				{Key: "event", Type: workflow.PublishString, Description: "Event type (push)."},
				{Key: "branch", Type: workflow.PublishString, Description: "Watched branch."},
				{Key: "sha", Type: workflow.PublishString, Description: "Commit SHA."},
				{Key: "commit", Type: workflow.PublishObject, Description: "Raw GitHub commit object."},
				{Key: "message", Type: workflow.PublishString, Description: "Commit message."},
				{Key: "author", Type: workflow.PublishString, Description: "Commit author login or name."},
				{Key: "url", Type: workflow.PublishString, Description: "Commit HTML URL."},
				{Key: "created_at", Type: workflow.PublishString, Description: "Commit timestamp."},
			},
		},
	}
	for _, action := range actions {
		if err := catalog.RegisterAction(action); err != nil {
			return err
		}
	}

	if err := catalog.RegisterReaction(workflow.ReactionDefinition{
		Service:         "github",
		Name:            "create_issue",
		DisplayName:     "Create issue",
		Description:     "Creates an issue in a GitHub repository.",
		RequiresAccount: true,
		Params: []workflow.Param{
			repoParam,
			{
				Key:      "title",
				Label:    "Title",
				Type:     workflow.ParamString,
				Required: true,
			},
			{
				Key:      "body",
				Label:    "Body",
				Type:     workflow.ParamText,
				Required: false,
			},
		},
		Publishes: []workflow.Publish{
			{Key: "issue_id", Type: workflow.PublishNumber, Description: "GitHub issue identifier."},
			{Key: "issue_number", Type: workflow.PublishNumber, Description: "Repository issue number."},
			{Key: "issue_url", Type: workflow.PublishString, Description: "Issue HTML URL."},
			{Key: "title", Type: workflow.PublishString, Description: "Created issue title."},
		},
	}, workflow.ReactionFunc(createGitHubIssue)); err != nil {
		return err
	}

	if err := catalog.RegisterReaction(workflow.ReactionDefinition{
		Service:         "github",
		Name:            "add_comment",
		DisplayName:     "Add comment",
		Description:     "Adds a comment to a GitHub issue or pull request.",
		RequiresAccount: true,
		Params: []workflow.Param{
			repoParam,
			{
				Key:         "issue_number",
				Label:       "Issue or pull request number",
				Type:        workflow.ParamString,
				Required:    true,
				Description: "Positive issue or pull request number; references are supported.",
			},
			{
				Key:      "body",
				Label:    "Comment",
				Type:     workflow.ParamText,
				Required: true,
			},
		},
		Publishes: []workflow.Publish{
			{Key: "comment_id", Type: workflow.PublishNumber, Description: "GitHub comment identifier."},
			{Key: "comment_url", Type: workflow.PublishString, Description: "Comment HTML URL."},
		},
	}, workflow.ReactionFunc(addGitHubComment)); err != nil {
		return err
	}

	handler := workflow.WebhookFunc(handleGitHubWebhook)
	for _, name := range []string{"new_issue", "new_pr", "push"} {
		if err := catalog.RegisterActionWebhookHandler("github", name, handler); err != nil {
			return err
		}
	}
	return catalog.RegisterWebhookProvisioner("github", githubWebhookProvisioner{})
}

type githubHTTPResponse struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

type githubAPI struct {
	baseURL string
	token   string
}

type githubAPIError struct {
	StatusCode int
	message    string
}

func (e *githubAPIError) Error() string {
	return e.message
}

func githubBaseURL() (string, error) {
	raw := strings.TrimSpace(os.Getenv("GITHUB_API_BASE_URL"))
	if raw == "" {
		raw = defaultGitHubAPIBaseURL
	}
	raw = strings.TrimRight(raw, "/")
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", errors.New("github: invalid API base URL")
	}
	return raw, nil
}

func newGitHubAPI(token string) (*githubAPI, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("github: a linked GitHub account token is required")
	}
	baseURL, err := githubBaseURL()
	if err != nil {
		return nil, err
	}
	return &githubAPI{baseURL: baseURL, token: token}, nil
}

func (g *githubAPI) do(ctx context.Context, method, path string, query url.Values, body any) (*githubHTTPResponse, error) {
	rawURL := g.baseURL + path
	if len(query) > 0 {
		rawURL += "?" + query.Encode()
	}

	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("github: encoding request: %w", err)
		}
		reader = bytes.NewReader(encoded)
	}

	ctx, cancel := context.WithTimeout(ctx, githubRequestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
	if err != nil {
		return nil, fmt.Errorf("github: building request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+g.token)
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	request.Header.Set("User-Agent", "area-backend")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := outboundClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("github: request failed: %w", err)
	}
	defer func() {
		_ = response.Body.Close()
	}()

	data, err := io.ReadAll(io.LimitReader(response.Body, githubMaxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("github: reading response: %w", err)
	}
	if len(data) > githubMaxResponseBytes {
		return nil, errors.New("github: response exceeded size limit")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, githubStatusError(response, data)
	}
	return &githubHTTPResponse{
		StatusCode: response.StatusCode,
		Header:     response.Header,
		Body:       data,
	}, nil
}

func githubStatusError(response *http.Response, body []byte) error {
	var payload struct {
		Message string `json:"message"`
	}
	message := ""
	if err := json.Unmarshal(body, &payload); err == nil {
		message = strings.TrimSpace(payload.Message)
		if len(message) > 200 {
			message = message[:200]
		}
	}
	detail := ""
	rateLimited := response.StatusCode == http.StatusTooManyRequests ||
		(response.StatusCode == http.StatusForbidden &&
			(response.Header.Get("X-RateLimit-Remaining") == "0" || strings.Contains(strings.ToLower(message), "rate limit")))
	if rateLimited {
		detail = " (rate limited"
		if retry := response.Header.Get("Retry-After"); retry != "" {
			detail += ", retry after " + retry + "s"
		} else if reset := response.Header.Get("X-RateLimit-Reset"); reset != "" {
			detail += ", reset at " + reset
		}
		detail += ")"
	}
	var text string
	if message != "" {
		text = fmt.Sprintf("github: API returned %s: %s%s", response.Status, message, detail)
	} else {
		text = fmt.Sprintf("github: API returned %s%s", response.Status, detail)
	}
	return &githubAPIError{StatusCode: response.StatusCode, message: text}
}

func parseGitHubRepo(raw string) (owner, repo, full string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", "", errors.New("github: repo is required")
	}
	parts := strings.Split(raw, "/")
	if len(parts) != 2 {
		return "", "", "", errors.New("github: repo must be in owner/name format")
	}
	owner = strings.TrimSpace(parts[0])
	repo = strings.TrimSpace(parts[1])
	if owner == "" || repo == "" || owner == "." || owner == ".." || repo == "." || repo == ".." ||
		!githubRepoNamePattern.MatchString(owner) || !githubRepoNamePattern.MatchString(repo) {
		return "", "", "", errors.New("github: repo must be in owner/name format")
	}
	return owner, repo, owner + "/" + repo, nil
}

func repoPath(owner, repo string) string {
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo)
}

func accountToken(account *workflow.AccountCredentials) (string, error) {
	if account == nil || strings.TrimSpace(account.AccessToken) == "" {
		return "", errors.New("github: a linked GitHub account token is required")
	}
	return account.AccessToken, nil
}

type githubIssueResponse struct {
	ID      int64  `json:"id"`
	Number  int64  `json:"number"`
	HTMLURL string `json:"html_url"`
	Title   string `json:"title"`
}

type githubCommentResponse struct {
	ID      int64  `json:"id"`
	HTMLURL string `json:"html_url"`
}

func createGitHubIssue(ctx context.Context, node workflow.NodeContext) (map[string]any, error) {
	owner, repo, _, err := parseGitHubRepo(stringParam(node.Node.Params, "repo"))
	if err != nil {
		return nil, err
	}
	title := stringParam(node.Node.Params, "title")
	if strings.TrimSpace(title) == "" {
		return nil, errors.New("github: title is required")
	}
	token, err := accountToken(node.Account)
	if err != nil {
		return nil, err
	}
	api, err := newGitHubAPI(token)
	if err != nil {
		return nil, err
	}

	payload := map[string]any{"title": title}
	if body := stringParam(node.Node.Params, "body"); body != "" {
		payload["body"] = body
	}
	response, err := api.do(ctx, http.MethodPost, repoPath(owner, repo)+"/issues", nil, payload)
	if err != nil {
		return nil, err
	}
	var issue githubIssueResponse
	if err := json.Unmarshal(response.Body, &issue); err != nil {
		return nil, fmt.Errorf("github: decoding issue response: %w", err)
	}
	return map[string]any{
		"issue_id":     issue.ID,
		"issue_number": issue.Number,
		"issue_url":    issue.HTMLURL,
		"title":        issue.Title,
	}, nil
}

func positiveIntParam(params map[string]any, key string) (int64, error) {
	value, present := params[key]
	if !present || value == nil {
		return 0, fmt.Errorf("github: %s is required", key)
	}
	number, ok := asNumber(value)
	if !ok || number < 1 || number != math.Trunc(number) {
		return 0, fmt.Errorf("github: %s must be a positive integer", key)
	}
	return int64(number), nil
}

func addGitHubComment(ctx context.Context, node workflow.NodeContext) (map[string]any, error) {
	owner, repo, _, err := parseGitHubRepo(stringParam(node.Node.Params, "repo"))
	if err != nil {
		return nil, err
	}
	issueNumber, err := positiveIntParam(node.Node.Params, "issue_number")
	if err != nil {
		return nil, err
	}
	body := stringParam(node.Node.Params, "body")
	if strings.TrimSpace(body) == "" {
		return nil, errors.New("github: body is required")
	}
	token, err := accountToken(node.Account)
	if err != nil {
		return nil, err
	}
	api, err := newGitHubAPI(token)
	if err != nil {
		return nil, err
	}

	path := fmt.Sprintf("%s/issues/%d/comments", repoPath(owner, repo), issueNumber)
	response, err := api.do(ctx, http.MethodPost, path, nil, map[string]any{"body": body})
	if err != nil {
		return nil, err
	}
	var comment githubCommentResponse
	if err := json.Unmarshal(response.Body, &comment); err != nil {
		return nil, fmt.Errorf("github: decoding comment response: %w", err)
	}
	return map[string]any{
		"comment_id":  comment.ID,
		"comment_url": comment.HTMLURL,
	}, nil
}

func valueString(value any) string {
	text, _ := value.(string)
	return text
}

func valueInt64(value any) (int64, bool) {
	switch number := value.(type) {
	case float64:
		if math.IsNaN(number) || math.IsInf(number, 0) || number != math.Trunc(number) {
			return 0, false
		}
		return int64(number), true
	case int:
		return int64(number), true
	case int64:
		return number, true
	case json.Number:
		parsed, err := number.Int64()
		return parsed, err == nil
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(number), 10, 64)
		return parsed, err == nil
	default:
		return 0, false
	}
}

func objectInt64(item map[string]any, key string) int64 {
	number, _ := valueInt64(item[key])
	return number
}

func nestedString(item map[string]any, keys ...string) string {
	if len(keys) == 0 {
		return ""
	}
	current := item
	for _, key := range keys[:len(keys)-1] {
		next, ok := current[key].(map[string]any)
		if !ok {
			return ""
		}
		current = next
	}
	return valueString(current[keys[len(keys)-1]])
}

func issuePayload(full string, raw map[string]any) map[string]any {
	return map[string]any{
		"repo":         full,
		"event":        "issue",
		"issue":        raw,
		"issue_id":     objectInt64(raw, "id"),
		"issue_number": objectInt64(raw, "number"),
		"issue_title":  valueString(raw["title"]),
		"issue_body":   valueString(raw["body"]),
		"issue_url":    valueString(raw["html_url"]),
		"issue_author": nestedString(raw, "user", "login"),
		"created_at":   valueString(raw["created_at"]),
	}
}

func pullRequestPayload(full string, raw map[string]any) map[string]any {
	return map[string]any{
		"repo":         full,
		"event":        "pull_request",
		"pull_request": raw,
		"pr_id":        objectInt64(raw, "id"),
		"pr_number":    objectInt64(raw, "number"),
		"pr_title":     valueString(raw["title"]),
		"pr_body":      valueString(raw["body"]),
		"pr_url":       valueString(raw["html_url"]),
		"pr_author":    nestedString(raw, "user", "login"),
		"head_branch":  nestedString(raw, "head", "ref"),
		"base_branch":  nestedString(raw, "base", "ref"),
		"created_at":   valueString(raw["created_at"]),
	}
}

func pushPayload(full, branch string, raw map[string]any) map[string]any {
	sha := valueString(raw["sha"])
	if sha == "" {
		sha = valueString(raw["id"])
	}
	message := valueString(raw["message"])
	if message == "" {
		message = nestedString(raw, "commit", "message")
	}
	author := nestedString(raw, "author", "username")
	if author == "" {
		author = nestedString(raw, "author", "login")
	}
	if author == "" {
		author = nestedString(raw, "author", "name")
	}
	if author == "" {
		author = nestedString(raw, "commit", "author", "name")
	}
	commitURL := valueString(raw["url"])
	if commitURL == "" {
		commitURL = valueString(raw["html_url"])
	}
	createdAt := valueString(raw["timestamp"])
	if createdAt == "" {
		createdAt = nestedString(raw, "commit", "committer", "date")
	}
	if createdAt == "" {
		createdAt = nestedString(raw, "commit", "author", "date")
	}
	return map[string]any{
		"repo":       full,
		"event":      "push",
		"branch":     branch,
		"sha":        sha,
		"commit":     raw,
		"message":    message,
		"author":     author,
		"url":        commitURL,
		"created_at": createdAt,
	}
}

func handleGitHubWebhook(_ context.Context, request workflow.WebhookRequest) ([]workflow.WebhookEvent, error) {
	switch request.Node.Name {
	case "new_issue":
		return handleGitHubIssueWebhook(request)
	case "new_pr":
		return handleGitHubPullRequestWebhook(request)
	case "push":
		return handleGitHubPushWebhook(request)
	default:
		return nil, fmt.Errorf("github: unknown webhook action %q", request.Node.Name)
	}
}

func expectedGitHubWebhookRepo(request workflow.WebhookRequest) (string, error) {
	_, _, expectedFull, err := parseGitHubRepo(stringParam(request.Node.Params, "repo"))
	if err != nil {
		return "", err
	}
	actualFull := strings.TrimSpace(nestedString(request.Payload, "repository", "full_name"))
	if actualFull != expectedFull {
		return "", nil
	}
	return expectedFull, nil
}

func handleGitHubIssueWebhook(request workflow.WebhookRequest) ([]workflow.WebhookEvent, error) {
	if request.Event != "issues" {
		return nil, nil
	}
	if valueString(request.Payload["action"]) != "opened" {
		return nil, nil
	}
	expectedFull, err := expectedGitHubWebhookRepo(request)
	if err != nil {
		return nil, err
	}
	if expectedFull == "" {
		return nil, nil
	}
	issue, ok := request.Payload["issue"].(map[string]any)
	if !ok || len(issue) == 0 {
		return nil, errors.New("github: webhook payload has no issue object")
	}
	if _, isPullRequest := issue["pull_request"]; isPullRequest {
		return nil, nil
	}
	id := objectInt64(issue, "id")
	if id <= 0 {
		return nil, errors.New("github: issue webhook payload has no issue id")
	}
	return []workflow.WebhookEvent{{
		EventKey: fmt.Sprintf("github:issue:%s:%d", expectedFull, id),
		Payload:  issuePayload(expectedFull, issue),
	}}, nil
}

func handleGitHubPullRequestWebhook(request workflow.WebhookRequest) ([]workflow.WebhookEvent, error) {
	if request.Event != "pull_request" {
		return nil, nil
	}
	if valueString(request.Payload["action"]) != "opened" {
		return nil, nil
	}
	expectedFull, err := expectedGitHubWebhookRepo(request)
	if err != nil {
		return nil, err
	}
	if expectedFull == "" {
		return nil, nil
	}
	raw, ok := request.Payload["pull_request"].(map[string]any)
	if !ok || len(raw) == 0 {
		return nil, errors.New("github: webhook payload has no pull_request object")
	}
	id := objectInt64(raw, "id")
	if id <= 0 {
		return nil, errors.New("github: pull_request webhook payload has no id")
	}
	return []workflow.WebhookEvent{{
		EventKey: fmt.Sprintf("github:pr:%s:%d", expectedFull, id),
		Payload:  pullRequestPayload(expectedFull, raw),
	}}, nil
}

func handleGitHubPushWebhook(request workflow.WebhookRequest) ([]workflow.WebhookEvent, error) {
	if request.Event != "push" {
		return nil, nil
	}
	expectedFull, err := expectedGitHubWebhookRepo(request)
	if err != nil {
		return nil, err
	}
	if expectedFull == "" {
		return nil, nil
	}
	branch := strings.TrimSpace(stringParam(request.Node.Params, "branch"))
	if branch == "" {
		return nil, errors.New("github: branch is required")
	}
	if valueString(request.Payload["ref"]) != "refs/heads/"+branch {
		return nil, nil
	}

	var commits []map[string]any
	if rawCommits, ok := request.Payload["commits"].([]any); ok {
		for _, entry := range rawCommits {
			if commit, ok := entry.(map[string]any); ok {
				commits = append(commits, commit)
			}
		}
	}
	if len(commits) == 0 {
		if head, ok := request.Payload["head_commit"].(map[string]any); ok && len(head) > 0 {
			commits = append(commits, head)
		}
	}
	events := make([]workflow.WebhookEvent, 0, len(commits))
	for _, commit := range commits {
		payload := pushPayload(expectedFull, branch, commit)
		sha := valueString(payload["sha"])
		if sha == "" {
			continue
		}
		events = append(events, workflow.WebhookEvent{
			EventKey: fmt.Sprintf("github:push:%s:%s:%s", expectedFull, branch, sha),
			Payload:  payload,
		})
	}
	return events, nil
}

func githubWebhookEventNames(trigger string) ([]string, error) {
	switch trigger {
	case "new_issue":
		return []string{"issues"}, nil
	case "new_pr":
		return []string{"pull_request"}, nil
	case "push":
		return []string{"push"}, nil
	default:
		return nil, fmt.Errorf("github: unsupported webhook trigger %q", trigger)
	}
}

func githubWebhookConfig(request workflow.WebhookProvisionRequest) map[string]any {
	return map[string]any{
		"url":          request.URL,
		"content_type": "json",
		"secret":       request.Secret,
		"insecure_ssl": "0",
	}
}

type githubWebhookProvisioner struct{}

func (githubWebhookProvisioner) CreateWebhook(ctx context.Context, request workflow.WebhookProvisionRequest) (int64, error) {
	owner, repo, _, err := parseGitHubRepo(request.Repo)
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(request.URL) == "" {
		return 0, errors.New("github: webhook URL is required")
	}
	if strings.TrimSpace(request.Secret) == "" {
		return 0, errors.New("github: webhook secret is required")
	}
	events, err := githubWebhookEventNames(request.Trigger)
	if err != nil {
		return 0, err
	}
	api, err := newGitHubAPI(request.AccountToken)
	if err != nil {
		return 0, err
	}
	response, err := api.do(ctx, http.MethodPost, repoPath(owner, repo)+"/hooks", nil, map[string]any{
		"name":   "web",
		"active": request.Active,
		"events": events,
		"config": githubWebhookConfig(request),
	})
	if err != nil {
		return 0, err
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(response.Body, &created); err != nil {
		return 0, fmt.Errorf("github: decoding webhook response: %w", err)
	}
	if created.ID <= 0 {
		return 0, errors.New("github: webhook response has no hook id")
	}
	return created.ID, nil
}

func (githubWebhookProvisioner) UpdateWebhook(ctx context.Context, request workflow.WebhookProvisionRequest) error {
	if request.HookID <= 0 {
		return errors.New("github: webhook hook id is required")
	}
	owner, repo, _, err := parseGitHubRepo(request.Repo)
	if err != nil {
		return err
	}
	events, err := githubWebhookEventNames(request.Trigger)
	if err != nil {
		return err
	}
	api, err := newGitHubAPI(request.AccountToken)
	if err != nil {
		return err
	}
	path := fmt.Sprintf("%s/hooks/%d", repoPath(owner, repo), request.HookID)
	_, err = api.do(ctx, http.MethodPatch, path, nil, map[string]any{
		"active": request.Active,
		"events": events,
		"config": githubWebhookConfig(request),
	})
	return err
}

func (githubWebhookProvisioner) DeleteWebhook(ctx context.Context, request workflow.WebhookProvisionRequest) error {
	if request.HookID <= 0 {
		return errors.New("github: webhook hook id is required")
	}
	owner, repo, _, err := parseGitHubRepo(request.Repo)
	if err != nil {
		return err
	}
	api, err := newGitHubAPI(request.AccountToken)
	if err != nil {
		return err
	}
	path := fmt.Sprintf("%s/hooks/%d", repoPath(owner, repo), request.HookID)
	_, err = api.do(ctx, http.MethodDelete, path, nil, nil)
	if err != nil {
		var apiErr *githubAPIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			return nil
		}
		return err
	}
	return nil
}
