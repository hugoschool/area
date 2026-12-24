package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hugoschool/area/backend/workflow"
)

type githubWebhookMetadata struct {
	Repo   string `json:"repo"`
	HookID int64  `json:"hook_id"`
}

func encodeGitHubWebhookMetadata(repo string, hookID int64) map[string]any {
	return map[string]any{
		"repo":    repo,
		"hook_id": hookID,
	}
}

func decodeGitHubWebhookMetadata(metadata map[string]any) (githubWebhookMetadata, error) {
	raw, err := json.Marshal(metadata)
	if err != nil {
		return githubWebhookMetadata{}, fmt.Errorf("github: encoding webhook metadata: %w", err)
	}
	var decoded githubWebhookMetadata
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return githubWebhookMetadata{}, fmt.Errorf("github: decoding webhook metadata: %w", err)
	}
	if decoded.Repo == "" || decoded.HookID == 0 {
		return githubWebhookMetadata{}, workflow.ValidationErrorf("github: webhook registration has incomplete metadata")
	}
	return decoded, nil
}

func githubWebhookSyncError(action string, err error) error {
	return workflow.ValidationErrorf("github: %s repository webhook failed (check repository access and relink GitHub with hook permissions if needed): %v", action, err)
}

type githubWebhookRequest struct {
	AccountToken string
	Repo         string
	Trigger      string
	URL          string
	Secret       string
	HookID       int64
	Active       bool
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

func githubWebhookConfig(request githubWebhookRequest) map[string]any {
	return map[string]any{
		"url":          request.URL,
		"content_type": "json",
		"secret":       request.Secret,
		"insecure_ssl": "0",
	}
}

type githubWebhookProvisioner struct {
	runtime *Runtime
}

func (p githubWebhookProvisioner) CreateWebhook(ctx context.Context, request githubWebhookRequest) (int64, error) {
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
	api, err := p.runtime.newGitHubAPI(request.AccountToken)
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

func (p githubWebhookProvisioner) UpdateWebhook(ctx context.Context, request githubWebhookRequest) error {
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
	api, err := p.runtime.newGitHubAPI(request.AccountToken)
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

func (p githubWebhookProvisioner) DeleteWebhook(ctx context.Context, request githubWebhookRequest) error {
	if request.HookID <= 0 {
		return errors.New("github: webhook hook id is required")
	}
	owner, repo, _, err := parseGitHubRepo(request.Repo)
	if err != nil {
		return err
	}
	api, err := p.runtime.newGitHubAPI(request.AccountToken)
	if err != nil {
		return err
	}
	path := fmt.Sprintf("%s/hooks/%d", repoPath(owner, repo), request.HookID)
	_, err = api.do(ctx, http.MethodDelete, path, nil, nil)
	if err != nil {
		var apiErr *githubAPIError
		if errors.As(err, &apiErr) {
			switch {
			case apiErr.StatusCode == http.StatusNotFound:
				return nil
			case apiErr.StatusCode == http.StatusUnauthorized:
				return fmt.Errorf("%w: %v", workflow.ErrProviderAuth, err)
			case apiErr.StatusCode == http.StatusForbidden && !strings.Contains(apiErr.Error(), "rate limited"):
				return fmt.Errorf("%w: %v", workflow.ErrProviderAuth, err)
			}
		}
		return err
	}
	return nil
}

type githubProviderWebhookLifecycle struct {
	runtime *Runtime
}

func (l githubProviderWebhookLifecycle) SyncWebhook(ctx context.Context, request workflow.ProviderWebhookSyncRequest) (map[string]any, error) {
	repo := strings.TrimSpace(stringParam(request.Params, "repo"))
	if repo == "" {
		return nil, workflow.ValidationErrorf("github %q requires a repository", request.TriggerName)
	}
	_, _, full, err := parseGitHubRepo(repo)
	if err != nil {
		return nil, workflow.ValidationErrorf("%v", err)
	}
	provisioner := githubWebhookProvisioner{runtime: l.runtime}
	hookRequest := githubWebhookRequest{
		AccountToken: request.AccountToken,
		Repo:         full,
		Trigger:      request.TriggerName,
		URL:          request.URL,
		Secret:       request.Secret,
		Active:       request.Enabled,
	}
	if request.ExistingMetadata == nil {
		hookID, err := provisioner.CreateWebhook(ctx, hookRequest)
		if err != nil {
			return nil, githubWebhookSyncError("creating", err)
		}
		return encodeGitHubWebhookMetadata(full, hookID), nil
	}

	metadata, err := decodeGitHubWebhookMetadata(request.ExistingMetadata)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(metadata.Repo, full) {
		if err := provisioner.DeleteWebhook(ctx, githubWebhookRequest{
			AccountToken: request.AccountToken,
			Repo:         metadata.Repo,
			HookID:       metadata.HookID,
		}); err != nil {
			return nil, githubWebhookSyncError("deleting old", err)
		}
		hookID, err := provisioner.CreateWebhook(ctx, hookRequest)
		if err != nil {
			return nil, githubWebhookSyncError("creating", err)
		}
		return encodeGitHubWebhookMetadata(full, hookID), nil
	}

	hookRequest.HookID = metadata.HookID
	action := "updating"
	if !request.Enabled {
		action = "deactivating"
	}
	if err := provisioner.UpdateWebhook(ctx, hookRequest); err != nil {
		var apiErr *githubAPIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			hookID, createErr := provisioner.CreateWebhook(ctx, hookRequest)
			if createErr != nil {
				return nil, githubWebhookSyncError("recreating", createErr)
			}
			return encodeGitHubWebhookMetadata(full, hookID), nil
		}
		return nil, githubWebhookSyncError(action, err)
	}
	return encodeGitHubWebhookMetadata(full, metadata.HookID), nil
}

func (l githubProviderWebhookLifecycle) DeleteWebhook(ctx context.Context, request workflow.ProviderWebhookRemoveRequest) error {
	metadata, err := decodeGitHubWebhookMetadata(request.Metadata)
	if err != nil {
		return err
	}
	return githubWebhookProvisioner{runtime: l.runtime}.DeleteWebhook(ctx, githubWebhookRequest{
		AccountToken: request.AccountToken,
		Repo:         metadata.Repo,
		HookID:       metadata.HookID,
	})
}
