package workflow

import (
	"context"
	"net/http"
	"net/url"
	"time"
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
	return s.triggers.providerWebhookBodyLimit(provider)
}

func (s *Service) HandleProviderWebhook(ctx context.Context, provider, token string, delivery ProviderWebhookDelivery) (*ProviderWebhookResponse, error) {
	return s.triggers.handleProviderWebhook(ctx, provider, token, delivery)
}

// CleanupProviderWebhooks removes provider-registered webhooks before a linked
// account is deleted. Cleanup failures are logged so unlinking can still proceed.
func (s *Service) CleanupProviderWebhooks(ctx context.Context, userID int64, service string) error {
	return s.triggers.cleanupProviderWebhooks(ctx, userID, service)
}
