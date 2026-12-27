package workflow

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/admin"
	"github.com/hugoschool/area/backend/models"
)

const defaultProviderWebhookBodyLimit int64 = 5 << 20

type ProviderWebhookDelivery struct {
	Headers    http.Header
	Body       []byte
	Query      url.Values
	ReceivedAt time.Time
}

type ProviderWebhookRegistration struct {
	WorkflowID int64
	NodeID     int64
	Provider   string
	Token      string
	Secret     string
	Metadata   map[string]any
	CreatedAt  time.Time
}

type ProviderWebhookResponse struct {
	StatusCode int
	Body       any
}

type ProviderWebhookResult struct {
	Event    string
	Payload  map[string]any
	Response *ProviderWebhookResponse
}

// ProviderWebhookReceiver verifies and decodes deliveries for one provider.
// Signature checks and protocol-specific payload parsing belong in the receiver;
// workflow matching, normalization, deduplication and triggering stay shared.
type ProviderWebhookReceiver interface {
	MaxBodyBytes() int64
	Receive(ctx context.Context, delivery ProviderWebhookDelivery, registration ProviderWebhookRegistration) (ProviderWebhookResult, error)
}

type ProviderWebhookSyncRequest struct {
	AccountToken     string
	PublicBaseURL    string
	URL              string
	Secret           string
	TriggerName      string
	Params           map[string]any
	Enabled          bool
	ExistingMetadata map[string]any
}

type ProviderWebhookRemoveRequest struct {
	AccountToken string
	Metadata     map[string]any
}

// ProviderWebhookLifecycle manages the external side of provider webhooks.
// The workflow service owns tokens, storage and record lifecycle; the provider
// owns external registration, metadata and cleanup through this interface.
type ProviderWebhookLifecycle interface {
	SyncWebhook(ctx context.Context, request ProviderWebhookSyncRequest) (map[string]any, error)
	DeleteWebhook(ctx context.Context, request ProviderWebhookRemoveRequest) error
}

func (s *Service) ProviderWebhookBodyLimit(provider string) (int64, bool) {
	receiver, ok := s.catalog.ProviderWebhookReceiver(provider)
	if !ok {
		return 0, false
	}
	limit := receiver.MaxBodyBytes()
	if limit <= 0 {
		limit = defaultProviderWebhookBodyLimit
	}
	return limit, true
}

func (s *Service) HandleProviderWebhook(ctx context.Context, provider, token string, delivery ProviderWebhookDelivery) (*ProviderWebhookResponse, error) {
	provider = strings.TrimSpace(provider)
	if provider == "" || strings.TrimSpace(token) == "" {
		return nil, ErrNotFound
	}
	receiver, ok := s.catalog.ProviderWebhookReceiver(provider)
	if !ok {
		return nil, ErrNotFound
	}
	record, err := s.store.ProviderWebhookByToken(ctx, provider, token)
	if err != nil {
		return nil, err
	}
	result, err := receiver.Receive(ctx, delivery, ProviderWebhookRegistration{
		WorkflowID: record.WorkflowID,
		NodeID:     record.NodeID,
		Provider:   record.Provider,
		Token:      record.Token,
		Secret:     record.Secret,
		Metadata:   record.Metadata,
		CreatedAt:  record.CreatedAt,
	})
	if err != nil {
		return nil, err
	}

	graph, err := s.store.GetWorkflowByID(ctx, record.WorkflowID)
	if err != nil {
		return nil, err
	}
	if !graph.Workflow.Enabled {
		return result.Response, nil
	}
	node, ok := graph.NodeByID(record.NodeID)
	if !ok || node.Kind != KindAction || node.Service != provider {
		return nil, invalid("webhook trigger no longer exists")
	}
	handler, ok := s.catalog.ActionWebhookHandler(node.Service, node.Name)
	if !ok {
		return nil, fmt.Errorf("workflow: no webhook handler for %s/%s", node.Service, node.Name)
	}
	events, err := handler.Handle(ctx, WebhookRequest{
		Node:    *node,
		Event:   result.Event,
		Payload: result.Payload,
	})
	if err != nil {
		return nil, err
	}
	for _, event := range events {
		if _, _, err := s.triggerGraph(ctx, graph, node, provider, event.EventKey, event.Payload, true); err != nil {
			if errors.Is(err, ErrDisabled) || errors.Is(err, ErrServiceDisabled) || errors.Is(err, ErrUserDisabled) {
				continue
			}
			return nil, err
		}
	}
	return result.Response, nil
}

func (s *Service) providerWebhookURL(provider, token string) string {
	return s.opts.PublicBaseURL + "/providers/" + provider + "/webhooks/" + token
}

func randomWebhookCredential() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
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
	disabled, err := admin.IsServiceDisabled(ctx, trigger.Service)
	if err != nil {
		return err
	}
	if disabled {
		return nil
	}
	lifecycle, ok := s.catalog.ProviderWebhookLifecycle(trigger.Service)
	if !ok {
		return fmt.Errorf("workflow: webhook lifecycle for %s is not configured", trigger.Service)
	}
	existing, err := s.store.ProviderWebhook(ctx, graph.Workflow.ID)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		existing = nil
	}
	if existing != nil && existing.Provider != trigger.Service {
		if err := s.removeProviderWebhook(ctx, graph); err != nil {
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
			// Keep the local registration so the hook can be deactivated or
			// deleted once the linked account token is usable again. Disabled
			// workflows already ignore deliveries.
			log.Printf("workflow: cannot deactivate %s webhook for workflow %d: %v", existing.Provider, graph.Workflow.ID, err)
			return nil
		}
		metadata, err := lifecycle.SyncWebhook(ctx, ProviderWebhookSyncRequest{
			AccountToken:     token,
			PublicBaseURL:    s.opts.PublicBaseURL,
			URL:              s.providerWebhookURL(existing.Provider, existing.Token),
			Secret:           existing.Secret,
			TriggerName:      trigger.Name,
			Params:           trigger.Params,
			Enabled:          false,
			ExistingMetadata: existing.Metadata,
		})
		if err != nil {
			return err
		}
		if metadata != nil {
			existing.Metadata = metadata
		}
		existing.NodeID = trigger.ID
		return s.store.SaveProviderWebhook(ctx, existing)
	}

	if s.opts.PublicBaseURL == "" {
		return invalid("PUBLIC_BASE_URL is required for provider webhook triggers")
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
		metadata, err := lifecycle.SyncWebhook(ctx, ProviderWebhookSyncRequest{
			AccountToken:  token,
			PublicBaseURL: s.opts.PublicBaseURL,
			URL:           s.providerWebhookURL(trigger.Service, webhookToken),
			Secret:        secret,
			TriggerName:   trigger.Name,
			Params:        trigger.Params,
			Enabled:       true,
		})
		if err != nil {
			return err
		}
		if metadata == nil {
			metadata = map[string]any{}
		}
		record := &models.WorkflowProviderWebhook{
			WorkflowID: graph.Workflow.ID,
			NodeID:     trigger.ID,
			Provider:   trigger.Service,
			Token:      webhookToken,
			Secret:     secret,
			Metadata:   metadata,
		}
		if err := s.store.SaveProviderWebhook(ctx, record); err != nil {
			_ = lifecycle.DeleteWebhook(ctx, ProviderWebhookRemoveRequest{
				AccountToken: token,
				Metadata:     metadata,
			})
			return err
		}
		return nil
	}

	metadata, err := lifecycle.SyncWebhook(ctx, ProviderWebhookSyncRequest{
		AccountToken:     token,
		PublicBaseURL:    s.opts.PublicBaseURL,
		URL:              s.providerWebhookURL(existing.Provider, existing.Token),
		Secret:           existing.Secret,
		TriggerName:      trigger.Name,
		Params:           trigger.Params,
		Enabled:          true,
		ExistingMetadata: existing.Metadata,
	})
	if err != nil {
		return err
	}
	if metadata == nil {
		metadata = map[string]any{}
	}
	existing.Metadata = metadata
	existing.NodeID = trigger.ID
	return s.store.SaveProviderWebhook(ctx, existing)
}

func (s *Service) removeProviderWebhook(ctx context.Context, graph *Graph) error {
	existing, err := s.store.ProviderWebhook(ctx, graph.Workflow.ID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	disabled, err := admin.IsServiceDisabled(ctx, existing.Provider)
	if err != nil {
		return err
	}
	if disabled {
		return s.store.DeleteProviderWebhook(ctx, graph.Workflow.ID)
	}
	lifecycle, ok := s.catalog.ProviderWebhookLifecycle(existing.Provider)
	if ok {
		token, tokenErr := s.providerAccessToken(ctx, graph.Workflow.UserID, existing.Provider)
		if tokenErr != nil {
			log.Printf("workflow: cannot delete %s webhook for workflow %d: %v", existing.Provider, graph.Workflow.ID, tokenErr)
		} else if err := lifecycle.DeleteWebhook(ctx, ProviderWebhookRemoveRequest{
			AccountToken: token,
			Metadata:     existing.Metadata,
		}); err != nil {
			if errors.Is(err, ErrProviderAuth) {
				log.Printf("workflow: cannot delete %s webhook for workflow %d: %v", existing.Provider, graph.Workflow.ID, err)
			} else {
				return err
			}
		}
	}
	return s.store.DeleteProviderWebhook(ctx, graph.Workflow.ID)
}

// CleanupProviderWebhooks removes provider-registered webhooks before a linked
// account is deleted. Cleanup failures are logged so unlinking can still proceed.
func (s *Service) CleanupProviderWebhooks(ctx context.Context, userID int64, service string) error {
	records, err := s.store.ProviderWebhooksForUser(ctx, userID, service)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return nil
	}
	disabled, err := admin.IsServiceDisabled(ctx, service)
	if err != nil {
		return err
	}
	if disabled {
		for _, record := range records {
			if err := s.store.DeleteProviderWebhook(ctx, record.WorkflowID); err != nil {
				return err
			}
		}
		return nil
	}
	account, _ := s.store.AccountForService(ctx, userID, service)
	token := strings.TrimSpace(account.AccessToken)
	lifecycle, _ := s.catalog.ProviderWebhookLifecycle(service)
	for _, record := range records {
		if token != "" && lifecycle != nil {
			if err := lifecycle.DeleteWebhook(ctx, ProviderWebhookRemoveRequest{
				AccountToken: token,
				Metadata:     record.Metadata,
			}); err != nil {
				log.Printf("workflow: deleting %s webhook for workflow %d: %v", service, record.WorkflowID, err)
			}
		}
		if err := s.store.DeleteProviderWebhook(ctx, record.WorkflowID); err != nil {
			return err
		}
	}
	return nil
}
