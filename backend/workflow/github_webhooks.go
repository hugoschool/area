package workflow

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/models"
)

const githubWebhookPath = "/github/webhooks/"

func verifyGitHubSignature(secret, signature string, body []byte) bool {
	const prefix = "sha256="
	if secret == "" || !strings.HasPrefix(signature, prefix) {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(strings.ToLower(strings.TrimPrefix(signature, prefix))), []byte(expected))
}

func decodeWebhookPayload(body []byte) (map[string]any, error) {
	if len(body) == 0 {
		return nil, invalid("webhook request body must be valid JSON")
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil || payload == nil {
		return nil, invalid("webhook request body must be a JSON object")
	}
	return payload, nil
}

// HandleGitHubWebhook verifies a GitHub delivery, normalizes it through the
// registered connector handler, and starts matching workflow runs.
func (s *Service) HandleGitHubWebhook(ctx context.Context, token, eventName, signature string, body []byte) error {
	if strings.TrimSpace(token) == "" {
		return ErrNotFound
	}
	record, err := s.store.GitHubWebhookByToken(ctx, token)
	if err != nil {
		return err
	}
	if !verifyGitHubSignature(record.Secret, signature, body) {
		return ErrInvalidSignature
	}
	payload, err := decodeWebhookPayload(body)
	if err != nil {
		return err
	}

	graph, err := s.store.GetWorkflowByID(ctx, record.WorkflowID)
	if err != nil {
		return err
	}
	if !graph.Workflow.Enabled {
		return nil
	}
	node, ok := graph.NodeByID(record.NodeID)
	if !ok || node.Kind != KindAction || node.Service != "github" {
		return invalid("GitHub webhook trigger no longer exists")
	}
	handler, ok := s.catalog.ActionWebhookHandler(node.Service, node.Name)
	if !ok {
		return fmt.Errorf("workflow: no webhook handler for %s/%s", node.Service, node.Name)
	}
	events, err := handler.Handle(ctx, WebhookRequest{
		Node:    *node,
		Event:   strings.TrimSpace(eventName),
		Payload: payload,
	})
	if err != nil {
		return err
	}
	for _, event := range events {
		if _, _, err := s.triggerGraph(ctx, graph, node, SourceGitHub, event.EventKey, event.Payload, true); err != nil {
			if errors.Is(err, ErrDisabled) {
				continue
			}
			return err
		}
	}
	return nil
}

func webhookSyncError(action string, err error) error {
	return invalid("github: %s repository webhook failed (check repository access and relink GitHub with hook permissions if needed): %v", action, err)
}

func randomWebhookCredential() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func webhookParam(params map[string]any, key string) string {
	value, _ := params[key].(string)
	return strings.TrimSpace(value)
}

func (s *Service) providerAccessToken(ctx context.Context, userID int64, service string) (string, error) {
	account, err := s.store.AccountForService(ctx, userID, service)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", invalid("workflow requires a linked %s account", service)
		}
		return "", err
	}
	token, err := s.store.AccessToken(ctx, userID, account.ID, service)
	if err != nil {
		return "", invalid("%v", err)
	}
	return token, nil
}

func (s *Service) syncProviderWebhook(ctx context.Context, graph *Graph, trigger *models.WorkflowNode) error {
	provisioner, ok := s.catalog.WebhookProvisioner(trigger.Service)
	if !ok {
		return fmt.Errorf("workflow: webhook provisioner for %s is not configured", trigger.Service)
	}
	existing, err := s.store.GitHubWebhook(ctx, graph.Workflow.ID)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		existing = nil
	}

	if !graph.Workflow.Enabled {
		if existing == nil {
			return nil
		}
		token, err := s.providerAccessToken(ctx, graph.Workflow.UserID, trigger.Service)
		if err != nil {
			if deleteErr := s.store.DeleteGitHubWebhook(ctx, graph.Workflow.ID); deleteErr != nil {
				return deleteErr
			}
			return nil
		}
		request := WebhookProvisionRequest{
			AccountToken:  token,
			PublicBaseURL: s.opts.PublicBaseURL,
			Repo:          existing.Repo,
			Trigger:       trigger.Name,
			URL:           s.opts.PublicBaseURL + githubWebhookPath + existing.Token,
			Secret:        existing.Secret,
			HookID:        existing.HookID,
			Active:        false,
		}
		if err := provisioner.UpdateWebhook(ctx, request); err != nil {
			return webhookSyncError("deactivating", err)
		}
		existing.NodeID = trigger.ID
		return s.store.SaveGitHubWebhook(ctx, existing)
	}

	if s.opts.PublicBaseURL == "" {
		return invalid("PUBLIC_BASE_URL is required for GitHub webhook triggers")
	}
	repo := webhookParam(trigger.Params, "repo")
	if repo == "" {
		return invalid("github %q requires a repository", trigger.Name)
	}
	token, err := s.providerAccessToken(ctx, graph.Workflow.UserID, trigger.Service)
	if err != nil {
		return err
	}

	if existing == nil {
		secret, err := randomWebhookCredential()
		if err != nil {
			return err
		}
		webhookToken, err := randomWebhookCredential()
		if err != nil {
			return err
		}
		request := WebhookProvisionRequest{
			AccountToken:  token,
			PublicBaseURL: s.opts.PublicBaseURL,
			Repo:          repo,
			Trigger:       trigger.Name,
			URL:           s.opts.PublicBaseURL + githubWebhookPath + webhookToken,
			Secret:        secret,
			Active:        true,
		}
		hookID, err := provisioner.CreateWebhook(ctx, request)
		if err != nil {
			return webhookSyncError("creating", err)
		}
		record := &models.WorkflowGitHubWebhook{
			WorkflowID: graph.Workflow.ID,
			NodeID:     trigger.ID,
			Token:      webhookToken,
			Secret:     secret,
			Repo:       repo,
			HookID:     hookID,
		}
		if err := s.store.SaveGitHubWebhook(ctx, record); err != nil {
			_ = provisioner.DeleteWebhook(ctx, WebhookProvisionRequest{
				AccountToken: token,
				Repo:         repo,
				HookID:       hookID,
			})
			return err
		}
		return nil
	}

	webhookURL := s.opts.PublicBaseURL + githubWebhookPath + existing.Token
	if existing.Repo != repo {
		if err := provisioner.DeleteWebhook(ctx, WebhookProvisionRequest{
			AccountToken: token,
			Repo:         existing.Repo,
			HookID:       existing.HookID,
		}); err != nil {
			return webhookSyncError("deleting old", err)
		}
		hookID, err := provisioner.CreateWebhook(ctx, WebhookProvisionRequest{
			AccountToken:  token,
			PublicBaseURL: s.opts.PublicBaseURL,
			Repo:          repo,
			Trigger:       trigger.Name,
			URL:           webhookURL,
			Secret:        existing.Secret,
			Active:        true,
		})
		if err != nil {
			_ = s.store.DeleteGitHubWebhook(ctx, graph.Workflow.ID)
			return webhookSyncError("creating", err)
		}
		existing.Repo = repo
		existing.HookID = hookID
		existing.NodeID = trigger.ID
		return s.store.SaveGitHubWebhook(ctx, existing)
	}

	if err := provisioner.UpdateWebhook(ctx, WebhookProvisionRequest{
		AccountToken:  token,
		PublicBaseURL: s.opts.PublicBaseURL,
		Repo:          repo,
		Trigger:       trigger.Name,
		URL:           webhookURL,
		Secret:        existing.Secret,
		HookID:        existing.HookID,
		Active:        true,
	}); err != nil {
		return webhookSyncError("updating", err)
	}
	existing.NodeID = trigger.ID
	return s.store.SaveGitHubWebhook(ctx, existing)
}

func (s *Service) removeProviderWebhook(ctx context.Context, graph *Graph) error {
	existing, err := s.store.GitHubWebhook(ctx, graph.Workflow.ID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	provisioner, ok := s.catalog.WebhookProvisioner("github")
	if ok {
		account, accountErr := s.store.AccountForService(ctx, graph.Workflow.UserID, "github")
		if accountErr == nil && strings.TrimSpace(account.AccessToken) != "" {
			if err := provisioner.DeleteWebhook(ctx, WebhookProvisionRequest{
				AccountToken: account.AccessToken,
				Repo:         existing.Repo,
				HookID:       existing.HookID,
			}); err != nil {
				return err
			}
		} else {
			log.Printf("workflow: cannot delete GitHub webhook for workflow %d: linked account token unavailable", graph.Workflow.ID)
		}
	}
	return s.store.DeleteGitHubWebhook(ctx, graph.Workflow.ID)
}

// CleanupProviderWebhooks removes provider-registered webhooks before a linked
// account is deleted. Cleanup failures are logged so unlinking can still proceed.
func (s *Service) CleanupProviderWebhooks(ctx context.Context, userID int64, service string) error {
	if service != "github" {
		return nil
	}
	records, err := s.store.GitHubWebhooksForUser(ctx, userID)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return nil
	}
	account, _ := s.store.AccountForService(ctx, userID, service)
	token := strings.TrimSpace(account.AccessToken)
	provisioner, _ := s.catalog.WebhookProvisioner(service)
	for _, record := range records {
		if token != "" && provisioner != nil {
			if err := provisioner.DeleteWebhook(ctx, WebhookProvisionRequest{
				AccountToken: token,
				Repo:         record.Repo,
				HookID:       record.HookID,
			}); err != nil {
				log.Printf("workflow: deleting GitHub webhook for workflow %d: %v", record.WorkflowID, err)
			}
		}
		if err := s.store.DeleteGitHubWebhook(ctx, record.WorkflowID); err != nil {
			return err
		}
	}
	return nil
}
