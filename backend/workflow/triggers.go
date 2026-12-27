package workflow

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/admin"
	"github.com/hugoschool/area/backend/models"
)

type triggerManager struct {
	db                *gorm.DB
	store             *Store
	catalog           *Catalog
	opts              Options
	feedFetcher       FeedFetcher
	triggerRun        func(ctx context.Context, graph *Graph, trigger *models.WorkflowNode, source, eventKey string, payload map[string]any, dedup bool) (*models.WorkflowRun, bool, error)
	checkAvailability func(context.Context, *Graph) error
}

func newTriggerManager(db *gorm.DB, store *Store, catalog *Catalog, opts Options, triggerRun func(context.Context, *Graph, *models.WorkflowNode, string, string, map[string]any, bool) (*models.WorkflowRun, bool, error), checkAvailability func(context.Context, *Graph) error) *triggerManager {
	return &triggerManager{
		db:                db,
		store:             store,
		catalog:           catalog,
		opts:              opts,
		feedFetcher:       opts.FeedFetcher,
		triggerRun:        triggerRun,
		checkAvailability: checkAvailability,
	}
}

type triggerClassification struct {
	definition        ActionDefinition
	known             bool
	hasWebhookHandler bool
	providerWebhook   bool
}

func (m *triggerManager) classifyTrigger(trigger *models.WorkflowNode) triggerClassification {
	def, known := m.catalog.Action(trigger.Service, trigger.Name)
	_, hasWebhookHandler := m.catalog.ActionWebhookHandler(trigger.Service, trigger.Name)
	return triggerClassification{
		definition:        def,
		known:             known,
		hasWebhookHandler: hasWebhookHandler,
		providerWebhook:   known && def.Trigger == TriggerWebhook && hasWebhookHandler,
	}
}

func (m *triggerManager) syncResources(ctx context.Context, graph *Graph) error {
	if err := m.validateProviderNodes(ctx, graph); err != nil {
		return err
	}

	trigger, ok := graph.TriggerNode()
	if !ok {
		_ = m.store.DeleteWebhookToken(ctx, graph.Workflow.ID)
		_ = m.store.DeleteTriggerStates(ctx, graph.Workflow.ID)
		return m.removeProviderWebhook(ctx, graph)
	}

	classification := m.classifyTrigger(trigger)
	def := classification.definition
	known := classification.known

	if known && def.Trigger == TriggerWebhook && !classification.hasWebhookHandler {
		if _, err := m.store.EnsureWebhookToken(ctx, graph.Workflow.ID, trigger.ID); err != nil {
			return err
		}
	} else if err := m.store.DeleteWebhookToken(ctx, graph.Workflow.ID); err != nil {
		return err
	}

	switch {
	case known && def.Trigger == TriggerTimer:
		next, err := nextTimerRun(trigger, time.Now())
		if err != nil {
			return invalid("timer trigger %q: %v", trigger.NodeRef, err)
		}
		if err := m.store.ReplaceTriggerStates(ctx, graph.Workflow.ID, trigger.ID, next); err != nil {
			return err
		}
	case known && def.Trigger == TriggerRSS:
		if !graph.Workflow.Enabled {
			return m.store.DeleteTriggerStates(ctx, graph.Workflow.ID)
		}
		if err := m.syncRSSState(ctx, graph, trigger); err != nil {
			return err
		}
	default:
		if err := m.store.DeleteTriggerStates(ctx, graph.Workflow.ID); err != nil {
			return err
		}
	}

	if classification.providerWebhook {
		return m.syncProviderWebhook(ctx, graph, trigger)
	}
	return m.removeProviderWebhook(ctx, graph)
}

func (m *triggerManager) validateProviderNodes(ctx context.Context, graph *Graph) error {
	for index := range graph.Nodes {
		node := &graph.Nodes[index]
		validator, ok := m.catalog.ProviderNodeValidator(node.Service)
		if !ok {
			continue
		}
		if err := validator.ValidateNode(ctx, ProviderNodeValidationRequest{
			UserID:  graph.Workflow.UserID,
			Node:    *node,
			Enabled: graph.Workflow.Enabled,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (m *triggerManager) reconcileProviderWebhook(ctx context.Context, graph *Graph) error {
	trigger, ok := graph.TriggerNode()
	if !ok {
		return m.removeProviderWebhook(ctx, graph)
	}
	if m.classifyTrigger(trigger).providerWebhook {
		return m.syncProviderWebhook(ctx, graph, trigger)
	}
	return m.removeProviderWebhook(ctx, graph)
}

type triggerSnapshot struct {
	webhookToken  *models.WorkflowWebhookToken
	triggerStates []models.WorkflowTriggerState
}

func (m *triggerManager) snapshotTriggers(ctx context.Context, workflowID int64) (triggerSnapshot, error) {
	token, err := m.store.WebhookTokenRecord(ctx, workflowID)
	if err != nil {
		return triggerSnapshot{}, err
	}
	states, err := m.store.TriggerStates(ctx, workflowID)
	if err != nil {
		return triggerSnapshot{}, err
	}
	return triggerSnapshot{webhookToken: token, triggerStates: states}, nil
}

func (m *triggerManager) restoreReplacedWorkflow(ctx context.Context, userID, workflowID int64, previous *Graph, snapshot triggerSnapshot) {
	rollbackCtx, cancel := rollbackContext(ctx)
	defer cancel()

	restoreInput := graphInput(previous)
	restoreNodes, restoreEdges := buildModels(restoreInput)
	if _, err := m.store.ReplaceWorkflow(rollbackCtx, userID, workflowID, previous.Workflow.Name, previous.Workflow.Enabled, restoreNodes, restoreEdges); err != nil {
		log.Printf("workflow: restoring workflow %d after trigger sync failure: %v", workflowID, err)
		return
	}
	if err := m.store.RestoreWebhookToken(rollbackCtx, workflowID, snapshot.webhookToken); err != nil {
		log.Printf("workflow: restoring webhook token for workflow %d: %v", workflowID, err)
	}
	if err := m.store.RestoreTriggerStates(rollbackCtx, workflowID, snapshot.triggerStates); err != nil {
		log.Printf("workflow: restoring trigger states for workflow %d: %v", workflowID, err)
	}
	restored, err := m.store.GetWorkflowByID(rollbackCtx, workflowID)
	if err != nil {
		log.Printf("workflow: reloading restored workflow %d after trigger sync failure: %v", workflowID, err)
		return
	}
	if err := m.reconcileProviderWebhook(rollbackCtx, restored); err != nil {
		log.Printf("workflow: reconciling provider webhook for restored workflow %d: %v", workflowID, err)
	}
}

func (m *triggerManager) restoreEnabledState(ctx context.Context, userID, workflowID int64, previousEnabled bool) {
	rollbackCtx, cancel := rollbackContext(ctx)
	defer cancel()

	if _, err := m.store.SetEnabled(rollbackCtx, userID, workflowID, previousEnabled); err != nil {
		log.Printf("workflow: restoring enabled state of workflow %d after trigger sync failure: %v", workflowID, err)
		return
	}
	restored, err := m.store.GetWorkflowByID(rollbackCtx, workflowID)
	if err != nil {
		log.Printf("workflow: reloading workflow %d after restoring enabled state: %v", workflowID, err)
		return
	}
	if err := m.syncResources(rollbackCtx, restored); err != nil {
		log.Printf("workflow: reconciling triggers for workflow %d after restoring enabled state: %v", workflowID, err)
	}
}

func (m *triggerManager) rollbackCreatedWorkflow(ctx context.Context, userID, workflowID int64) {
	rollbackCtx, cancel := rollbackContext(ctx)
	defer cancel()
	_ = m.store.DeleteWorkflow(rollbackCtx, userID, workflowID)
}

func (m *triggerManager) tickTimers(ctx context.Context, now time.Time) error {
	due, err := m.store.DueTimers(ctx, now, 100)
	if err != nil {
		return err
	}
	for _, timer := range due {
		graph, err := m.store.GetWorkflowByID(ctx, timer.WorkflowID)
		if err != nil {
			_ = m.store.DeleteTriggerStates(ctx, timer.WorkflowID)
			continue
		}
		node, ok := graph.NodeByID(timer.NodeID)
		if !ok || node.Kind != KindAction {
			_ = m.store.DeleteTriggerStates(ctx, timer.WorkflowID)
			continue
		}
		eventKey := fmt.Sprintf("timer:%d:%d", node.ID, timer.NextRunAt.Unix())
		_, _, _ = m.triggerRun(ctx, graph, node, SourceTimer, eventKey, timerPayload(node, timer.NextRunAt), true)
		next, err := nextTimerRun(node, now)
		if err != nil {
			log.Printf("workflow: scheduling timer for workflow %d node %d: %v", timer.WorkflowID, timer.NodeID, err)
			_ = m.store.DeleteTriggerStates(ctx, timer.WorkflowID)
			continue
		}
		_ = m.store.AdvanceTimer(ctx, timer.WorkflowID, timer.NodeID, timer.NextRunAt, now, next)
	}
	return nil
}

func (m *triggerManager) providerWebhookBodyLimit(provider string) (int64, bool) {
	receiver, ok := m.catalog.ProviderWebhookReceiver(provider)
	if !ok {
		return 0, false
	}
	limit := receiver.MaxBodyBytes()
	if limit <= 0 {
		limit = defaultProviderWebhookBodyLimit
	}
	return limit, true
}

func (m *triggerManager) handleProviderWebhook(ctx context.Context, provider, token string, delivery ProviderWebhookDelivery) (*ProviderWebhookResponse, error) {
	provider = strings.TrimSpace(provider)
	if provider == "" || strings.TrimSpace(token) == "" {
		return nil, ErrNotFound
	}
	receiver, ok := m.catalog.ProviderWebhookReceiver(provider)
	if !ok {
		return nil, ErrNotFound
	}
	record, err := m.store.ProviderWebhookByToken(ctx, provider, token)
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

	graph, err := m.store.GetWorkflowByID(ctx, record.WorkflowID)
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
	handler, ok := m.catalog.ActionWebhookHandler(node.Service, node.Name)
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
		if _, _, err := m.triggerRun(ctx, graph, node, provider, event.EventKey, event.Payload, true); err != nil {
			if errors.Is(err, ErrDisabled) || errors.Is(err, ErrServiceDisabled) || errors.Is(err, ErrUserDisabled) {
				continue
			}
			return nil, err
		}
	}
	return result.Response, nil
}

func (m *triggerManager) providerWebhookURL(provider, token string) string {
	return m.opts.PublicBaseURL + "/providers/" + provider + "/webhooks/" + token
}

func randomWebhookCredential() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func (m *triggerManager) providerAccessToken(ctx context.Context, userID int64, service string) (string, error) {
	account, err := m.store.AccountForService(ctx, userID, service)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", invalid("workflow requires a linked %s account", service)
		}
		return "", err
	}
	token, err := m.store.AccessToken(ctx, userID, account.ID, service)
	if err != nil {
		return "", invalid("%v", err)
	}
	return token, nil
}

func (m *triggerManager) syncProviderWebhook(ctx context.Context, graph *Graph, trigger *models.WorkflowNode) error {
	disabled, err := admin.IsServiceDisabled(ctx, m.db, trigger.Service)
	if err != nil {
		return err
	}
	if disabled {
		return nil
	}
	lifecycle, ok := m.catalog.ProviderWebhookLifecycle(trigger.Service)
	if !ok {
		return fmt.Errorf("workflow: webhook lifecycle for %s is not configured", trigger.Service)
	}
	existing, err := m.store.ProviderWebhook(ctx, graph.Workflow.ID)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		existing = nil
	}
	if existing != nil && existing.Provider != trigger.Service {
		if err := m.removeProviderWebhook(ctx, graph); err != nil {
			return err
		}
		existing = nil
	}

	if !graph.Workflow.Enabled {
		if existing == nil {
			return nil
		}
		token, err := m.providerAccessToken(ctx, graph.Workflow.UserID, trigger.Service)
		if err != nil {
			// Keep the local registration so the hook can be deactivated or
			// deleted once the linked account token is usable again. Disabled
			// workflows already ignore deliveries.
			log.Printf("workflow: cannot deactivate %s webhook for workflow %d: %v", existing.Provider, graph.Workflow.ID, err)
			return nil
		}
		metadata, err := lifecycle.SyncWebhook(ctx, ProviderWebhookSyncRequest{
			AccountToken:     token,
			PublicBaseURL:    m.opts.PublicBaseURL,
			URL:              m.providerWebhookURL(existing.Provider, existing.Token),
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
		return m.store.SaveProviderWebhook(ctx, existing)
	}

	if m.opts.PublicBaseURL == "" {
		return invalid("PUBLIC_BASE_URL is required for provider webhook triggers")
	}
	token, err := m.providerAccessToken(ctx, graph.Workflow.UserID, trigger.Service)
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
			PublicBaseURL: m.opts.PublicBaseURL,
			URL:           m.providerWebhookURL(trigger.Service, webhookToken),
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
		if err := m.store.SaveProviderWebhook(ctx, record); err != nil {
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
		PublicBaseURL:    m.opts.PublicBaseURL,
		URL:              m.providerWebhookURL(existing.Provider, existing.Token),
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
	return m.store.SaveProviderWebhook(ctx, existing)
}

func (m *triggerManager) removeProviderWebhook(ctx context.Context, graph *Graph) error {
	existing, err := m.store.ProviderWebhook(ctx, graph.Workflow.ID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	disabled, err := admin.IsServiceDisabled(ctx, m.db, existing.Provider)
	if err != nil {
		return err
	}
	if disabled {
		return m.store.DeleteProviderWebhook(ctx, graph.Workflow.ID)
	}
	lifecycle, ok := m.catalog.ProviderWebhookLifecycle(existing.Provider)
	if ok {
		token, tokenErr := m.providerAccessToken(ctx, graph.Workflow.UserID, existing.Provider)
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
	return m.store.DeleteProviderWebhook(ctx, graph.Workflow.ID)
}

func (m *triggerManager) cleanupProviderWebhooks(ctx context.Context, userID int64, service string) error {
	records, err := m.store.ProviderWebhooksForUser(ctx, userID, service)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return nil
	}
	disabled, err := admin.IsServiceDisabled(ctx, m.db, service)
	if err != nil {
		return err
	}
	if disabled {
		for _, record := range records {
			if err := m.store.DeleteProviderWebhook(ctx, record.WorkflowID); err != nil {
				return err
			}
		}
		return nil
	}
	account, _ := m.store.AccountForService(ctx, userID, service)
	token := strings.TrimSpace(account.AccessToken)
	lifecycle, _ := m.catalog.ProviderWebhookLifecycle(service)
	for _, record := range records {
		if token != "" && lifecycle != nil {
			if err := lifecycle.DeleteWebhook(ctx, ProviderWebhookRemoveRequest{
				AccountToken: token,
				Metadata:     record.Metadata,
			}); err != nil {
				log.Printf("workflow: deleting %s webhook for workflow %d: %v", service, record.WorkflowID, err)
			}
		}
		if err := m.store.DeleteProviderWebhook(ctx, record.WorkflowID); err != nil {
			return err
		}
	}
	return nil
}
