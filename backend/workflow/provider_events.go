package workflow

import (
	"context"
	"time"

	"github.com/hugoschool/area/backend/models"
)

// ProviderEvent is a normalized event emitted by a provider event source.
// Occurrence identifies the source-side occurrence (for example a Gateway
// sequence or reconnect session) so handlers can build stable deduplication
// keys for events that otherwise have identical payloads.
type ProviderEvent struct {
	Service    string
	Event      string
	Occurrence string
	Payload    map[string]any
	ReceivedAt time.Time
	// UserID optionally restricts the event to workflows owned by that user.
	// Providers with account-private events (such as email) set it; public
	// events such as Discord gateway messages leave it zero.
	UserID int64
	// AccountID optionally identifies the linked provider account that produced
	// an account-private event. It is validated during dispatch and removed
	// with the OAuth account when the user unlinks it.
	AccountID int64
}

// ProviderEventRequest is passed to a trigger handler to decide whether a
// provider event matches a workflow node and to build its payload/key.
type ProviderEventRequest struct {
	Node       models.WorkflowNode
	Event      string
	Occurrence string
	Payload    map[string]any
	ReceivedAt time.Time
	UserID     int64
	AccountID  int64
}

// ProviderEventMatch is the normalized event to trigger a workflow with.
type ProviderEventMatch struct {
	EventKey string
	Payload  map[string]any
}

// ProviderEventHandler filters and normalizes provider events for one
// TriggerEvent action.
type ProviderEventHandler interface {
	Match(ctx context.Context, request ProviderEventRequest) ([]ProviderEventMatch, error)
}

// ProviderEventHandlerFunc adapts a function to ProviderEventHandler.
type ProviderEventHandlerFunc func(ctx context.Context, request ProviderEventRequest) ([]ProviderEventMatch, error)

func (f ProviderEventHandlerFunc) Match(ctx context.Context, request ProviderEventRequest) ([]ProviderEventMatch, error) {
	return f(ctx, request)
}

// ProviderEventDispatcher delivers a provider event to the workflow service.
type ProviderEventDispatcher func(ctx context.Context, event ProviderEvent) error

// ProviderEventSource is a long-lived external event stream (for example a
// provider Gateway connection). The workflow service runs configured sources
// under a PostgreSQL advisory leader lock so only one replica connects.
type ProviderEventSource interface {
	Provider() string
	Configured() bool
	Run(ctx context.Context, dispatch ProviderEventDispatcher) error
}

// ProviderNodeValidationRequest asks a provider to validate a workflow node's
// provider-specific parameters and, when Enabled is true, any remote access
// requirements.
type ProviderNodeValidationRequest struct {
	UserID  int64
	Node    models.WorkflowNode
	Enabled bool
}

// ProviderNodeValidator validates provider-specific node configuration during
// workflow save/enable/sync.
type ProviderNodeValidator interface {
	ValidateNode(ctx context.Context, request ProviderNodeValidationRequest) error
}

// AccountTokenRefresher resolves a usable access token for a linked provider
// account. It lets a provider refresh expired tokens before the engine validates
// and injects account credentials, without changing other providers' behavior.
type AccountTokenRefresher interface {
	RefreshAccountToken(ctx context.Context, userID, accountID int64, provider string) (string, error)
}

// AccountUnlinkHook lets a provider invalidate per-user local caches after the
// user unlinks its account for that provider.
type AccountUnlinkHook interface {
	AccountUnlinked(userID int64)
}

// AccountUnlinkHookFunc adapts a function to an AccountUnlinkHook.
type AccountUnlinkHookFunc func(userID int64)

func (f AccountUnlinkHookFunc) AccountUnlinked(userID int64) {
	f(userID)
}
