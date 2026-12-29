package workflow

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/admin"
	"github.com/hugoschool/area/backend/models"
)

const (
	runRetention                = 30 * 24 * time.Hour
	eventRetention              = 7 * 24 * time.Hour
	defaultSchedulerInterval    = 10 * time.Second
	defaultPurgeInterval        = 6 * time.Hour
	defaultEventSourceHealth    = 5 * time.Second
	defaultEventSourceRetry     = time.Second
	rollbackTimeout             = 15 * time.Second
	timerLeaderLockKey          = "area:leader:timers"
	purgeLeaderLockKey          = "area:leader:purge"
	eventSourceLeaderLockPrefix = "area:leader:events:"
)

type Options struct {
	Sync                  bool
	PublicBaseURL         string
	QueueSize             int
	Workers               int
	FeedFetcher           FeedFetcher
	WorkerID              string
	LeaseDuration         time.Duration
	HeartbeatInterval     time.Duration
	StaleRecoveryInterval time.Duration
	SchedulerInterval     time.Duration
	PurgeInterval         time.Duration
	EventSourceHealth     time.Duration
	EventSourceRetry      time.Duration
	OutboxInterval        time.Duration
	OutboxLeaseDuration   time.Duration
	OutboxBatchSize       int
}

type TriggerRequest struct {
	WorkflowID    int64
	TriggerNodeID int64
	Source        string
	EventKey      string
	Payload       map[string]any
	Dedup         bool
}

type Service struct {
	store   *Store
	catalog *Catalog
	db      *gorm.DB
	opts    Options

	runner     *runner
	triggers   *triggerManager
	outboxWake chan struct{}

	// lockSlots bounds concurrent workflow lock holders so they cannot exhaust
	// the database pool that their own queries need.
	lockSlots chan struct{}

	timerKey string
	purgeKey string
}

func NewService(db *gorm.DB, catalog *Catalog, opts Options) *Service {
	if opts.QueueSize <= 0 {
		opts.QueueSize = 100
	}
	if opts.Workers <= 0 {
		opts.Workers = 4
	}
	if opts.WorkerID == "" {
		opts.WorkerID = defaultWorkerID()
	}
	if opts.LeaseDuration <= 0 {
		opts.LeaseDuration = defaultLeaseDuration
	}
	if opts.HeartbeatInterval <= 0 {
		opts.HeartbeatInterval = opts.LeaseDuration / 3
		if opts.HeartbeatInterval <= 0 {
			opts.HeartbeatInterval = opts.LeaseDuration
		}
	}
	if opts.HeartbeatInterval > opts.LeaseDuration {
		opts.HeartbeatInterval = opts.LeaseDuration
	}
	if opts.StaleRecoveryInterval <= 0 {
		opts.StaleRecoveryInterval = defaultStaleRecoveryInterval
	}
	if opts.SchedulerInterval <= 0 {
		opts.SchedulerInterval = defaultSchedulerInterval
	}
	if opts.PurgeInterval <= 0 {
		opts.PurgeInterval = defaultPurgeInterval
	}
	if opts.EventSourceHealth <= 0 {
		opts.EventSourceHealth = defaultEventSourceHealth
	}
	if opts.EventSourceRetry <= 0 {
		opts.EventSourceRetry = defaultEventSourceRetry
	}
	if opts.OutboxInterval <= 0 {
		opts.OutboxInterval = defaultOutboxInterval
	}
	if opts.OutboxLeaseDuration <= 0 {
		opts.OutboxLeaseDuration = defaultOutboxLeaseDuration
	}
	if opts.OutboxBatchSize <= 0 {
		opts.OutboxBatchSize = defaultOutboxBatchSize
	}
	opts.PublicBaseURL = strings.TrimRight(opts.PublicBaseURL, "/")
	store := NewStore(db)
	eventSources := 0
	if !opts.Sync {
		eventSources = configuredEventSourceCount(catalog)
	}
	engine := NewEngine(catalog, WithAccountResolver(serviceAccountResolver{store: store, catalog: catalog}))
	service := &Service{
		store:      store,
		catalog:    catalog,
		db:         db,
		opts:       opts,
		outboxWake: make(chan struct{}, 1),
		lockSlots:  newAdvisoryLockSlots(db, eventSources),
		timerKey:   timerLeaderLockKey,
		purgeKey:   purgeLeaderLockKey,
	}
	service.runner = newRunner(store, catalog, engine, opts, service.lockWorkflow, service.checkGraphAvailability)
	service.triggers = newTriggerManager(db, store, catalog, opts, service.triggerGraph, service.checkGraphAvailability)
	return service
}

type serviceAccountResolver struct {
	store   *Store
	catalog *Catalog
}

func (r serviceAccountResolver) ResolveAccount(ctx context.Context, userID int64, accountID *int64, provider string) (*AccountCredentials, error) {
	id := accountID
	if id == nil {
		account, err := r.store.AccountForService(ctx, userID, provider)
		if err != nil {
			return nil, err
		}
		id = &account.ID
	}
	var (
		token string
		err   error
	)
	if r.catalog != nil {
		if refresher, ok := r.catalog.AccountTokenRefresher(provider); ok && refresher != nil {
			token, err = refresher.RefreshAccountToken(ctx, userID, *id, provider)
		} else {
			token, err = r.store.AccessToken(ctx, userID, *id, provider)
		}
	} else {
		token, err = r.store.AccessToken(ctx, userID, *id, provider)
	}
	if err != nil {
		return nil, err
	}
	return &AccountCredentials{
		ID:          *id,
		Provider:    provider,
		AccessToken: token,
	}, nil
}

func configuredEventSourceCount(catalog *Catalog) int {
	if catalog == nil {
		return 0
	}
	count := 0
	for _, source := range catalog.ProviderEventSources() {
		if source.Configured() {
			count++
		}
	}
	return count
}

func rollbackContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
}

func defaultWorkerID() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "worker"
	}
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return fmt.Sprintf("%s-%d", host, os.Getpid())
	}
	return fmt.Sprintf("%s-%s", host, hex.EncodeToString(suffix[:]))
}

func (s *Service) Catalog() *Catalog {
	return s.catalog
}

// NotifyProviderAccountUnlinked invokes the provider's optional local cache
// invalidation hook after a linked account has been removed.
func (s *Service) NotifyProviderAccountUnlinked(userID int64, provider string) {
	if s == nil || s.catalog == nil || userID <= 0 || provider == "" {
		return
	}
	if hook, ok := s.catalog.AccountUnlinkHook(provider); ok && hook != nil {
		hook.AccountUnlinked(userID)
	}
}

func (s *Service) Start(ctx context.Context) {
	background := []func(context.Context){s.scheduler, s.purgeLoop, s.outboxLoop}
	for _, source := range sourceRegistry(s.catalog) {
		if !source.Configured() {
			continue
		}
		source := source
		background = append(background, func(ctx context.Context) {
			s.eventSourceLoop(ctx, source)
		})
	}
	s.runner.start(ctx, background...)
}

func sourceRegistry(catalog *Catalog) []ProviderEventSource {
	if catalog == nil {
		return nil
	}
	return catalog.ProviderEventSources()
}

// Stop signals in-flight dispatchers, cancels background work and waits for
// the workers and periodic loops to return. Runs that were created but never
// picked up stay pending and are recovered on the next Start.
func (s *Service) Stop() {
	s.runner.stop()
}

func (s *Service) scheduler(ctx context.Context) {
	s.leaderLoop(ctx, s.timerKey, s.opts.SchedulerInterval, func(ctx context.Context, now time.Time) {
		if err := s.TickTimers(ctx, now); err != nil {
			log.Printf("workflow: ticking timers: %v", err)
		}
		if err := s.TickRSS(ctx, now); err != nil {
			log.Printf("workflow: polling rss triggers: %v", err)
		}
	})
}

func (s *Service) purgeLoop(ctx context.Context) {
	s.leaderLoop(ctx, s.purgeKey, s.opts.PurgeInterval, func(ctx context.Context, now time.Time) {
		_ = s.store.PurgeEvents(ctx, now.Add(-eventRetention))
		_ = s.store.PurgeRuns(ctx, now.Add(-runRetention))
		if purged, err := s.store.PurgeProviderEvents(ctx, now.Add(-eventRetention)); err != nil {
			log.Printf("workflow: purging provider event outbox: %v", err)
		} else if purged > 0 {
			log.Printf("workflow: purged %d undelivered provider events older than retention", purged)
		}
	})
}

// leaderLoop runs task only while this replica holds the named PostgreSQL
// advisory lock. If the lock connection drops, the task stops and acquisition
// is retried so another replica can take over.
func (s *Service) leaderLoop(ctx context.Context, key string, interval time.Duration, task func(context.Context, time.Time)) {
	for ctx.Err() == nil {
		lock, err := acquireAdvisoryLock(ctx, s.db, key)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("workflow: acquiring leader lock %s: %v", key, err)
			if !sleepContext(ctx, time.Second) {
				return
			}
			continue
		}

		ticker := time.NewTicker(interval)
		lost := false
		for !lost {
			select {
			case <-ctx.Done():
				ticker.Stop()
				if err := lock.Release(context.Background()); err != nil {
					log.Printf("workflow: releasing leader lock %s: %v", key, err)
				}
				return
			case now := <-ticker.C:
				if !lock.Healthy(ctx) {
					lost = true
					break
				}
				task(ctx, now)
			}
		}
		ticker.Stop()
		if err := lock.Release(context.Background()); err != nil {
			log.Printf("workflow: releasing leader lock %s: %v", key, err)
		}
		if !sleepContext(ctx, time.Second) {
			return
		}
	}
}

func eventSourceLockKey(provider string) string {
	return eventSourceLeaderLockPrefix + provider
}

func (s *Service) eventSourceLoop(ctx context.Context, source ProviderEventSource) {
	key := eventSourceLockKey(source.Provider())
	for ctx.Err() == nil {
		lock, err := acquireAdvisoryLock(ctx, s.db, key)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("workflow: acquiring event source lock %s: %v", key, err)
			if !sleepContext(ctx, s.opts.EventSourceRetry) {
				return
			}
			continue
		}
		runErr := s.runEventSource(ctx, source, lock)
		if err := lock.Release(context.Background()); err != nil {
			log.Printf("workflow: releasing event source lock %s: %v", key, err)
		}
		if ctx.Err() != nil {
			return
		}
		if runErr != nil && !errors.Is(runErr, context.Canceled) {
			log.Printf("workflow: provider event source %s stopped: %v", source.Provider(), runErr)
		}
		if !sleepContext(ctx, s.opts.EventSourceRetry) {
			return
		}
	}
}

func (s *Service) runEventSource(ctx context.Context, source ProviderEventSource, lock *advisoryLock) error {
	sourceCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- source.Run(sourceCtx, s.EnqueueProviderEvent)
	}()

	health := time.NewTicker(s.opts.EventSourceHealth)
	defer health.Stop()
	for {
		select {
		case <-ctx.Done():
			cancel()
			waitEventSource(done)
			return ctx.Err()
		case err := <-done:
			return err
		case <-health.C:
			if !lock.Healthy(ctx) {
				cancel()
				waitEventSource(done)
				return errors.New("provider event source lost leader lock")
			}
		}
	}
}

func waitEventSource(done <-chan error) {
	select {
	case <-done:
	case <-time.After(10 * time.Second):
	}
}

func isProviderValidationDenied(err error) bool {
	var validation *ValidationError
	return errors.As(err, &validation)
}

// DispatchProviderEvent sends a provider event to every enabled workflow whose
// TriggerEvent action uses the event's service. Disabled/deleted workflows,
// disabled users/services, unmatched events, duplicate events and
// ValidationError validation denials are permanent skips. Transient failures
// are aggregated and returned so the outbox retries them with backoff;
// workflow_event_keys makes retries safe.
func (s *Service) DispatchProviderEvent(ctx context.Context, event ProviderEvent) error {
	event.Service = strings.TrimSpace(event.Service)
	if event.Service == "" {
		return errors.New("workflow: provider event has no service")
	}
	if event.Payload == nil {
		event.Payload = map[string]any{}
	}
	if event.ReceivedAt.IsZero() {
		event.ReceivedAt = time.Now().UTC()
	}

	if event.AccountID > 0 && event.UserID <= 0 {
		return nil
	}
	if event.AccountID > 0 {
		var count int64
		if err := s.db.WithContext(ctx).Table("oauth_accounts").
			Where("id = ? AND user_id = ? AND provider = ?", event.AccountID, event.UserID, event.Service).
			Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return nil
		}
	}
	var (
		ids []int64
		err error
	)
	if event.UserID > 0 {
		ids, err = s.store.EnabledWorkflowIDsByTriggerServiceForUser(ctx, event.Service, event.UserID)
	} else {
		ids, err = s.store.EnabledWorkflowIDsByTriggerService(ctx, event.Service)
	}
	if err != nil {
		return err
	}
	var retryable []error
	for _, workflowID := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		graph, err := s.store.GetWorkflowByID(ctx, workflowID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("workflow: loading workflow %d for %s event: %v", workflowID, event.Service, err)
			retryable = append(retryable, fmt.Errorf("workflow %d graph load: %w", workflowID, err))
			continue
		}
		if !graph.Workflow.Enabled {
			continue
		}
		trigger, ok := graph.TriggerNode()
		if !ok || trigger.Kind != KindAction || trigger.Service != event.Service {
			continue
		}
		def, known := s.catalog.Action(trigger.Service, trigger.Name)
		if !known || def.Trigger != TriggerEvent {
			continue
		}
		handler, ok := s.catalog.ActionEventHandler(trigger.Service, trigger.Name)
		if !ok {
			continue
		}
		matches, err := handler.Match(ctx, ProviderEventRequest{
			Node:       *trigger,
			Event:      event.Event,
			Occurrence: event.Occurrence,
			Payload:    cloneMap(event.Payload),
			ReceivedAt: event.ReceivedAt,
			UserID:     event.UserID,
			AccountID:  event.AccountID,
		})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if isProviderValidationDenied(err) {
				log.Printf("workflow: ignoring invalid %s event for workflow %d: %v", event.Service, workflowID, err)
				continue
			}
			log.Printf("workflow: matching %s event for workflow %d failed: %v", event.Service, workflowID, err)
			retryable = append(retryable, fmt.Errorf("workflow %d event match: %w", workflowID, err))
			continue
		}
		if len(matches) == 0 {
			continue
		}
		unseen := make([]ProviderEventMatch, 0, len(matches))
		matchFailed := false
		for _, match := range matches {
			if strings.TrimSpace(match.EventKey) == "" {
				log.Printf("workflow: %s event for workflow %d has no event key", event.Service, workflowID)
				continue
			}
			seen, err := s.store.EventKeySeen(ctx, workflowID, trigger.ID, match.EventKey)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				log.Printf("workflow: checking %s event key for workflow %d: %v", event.Service, workflowID, err)
				retryable = append(retryable, fmt.Errorf("workflow %d event dedup: %w", workflowID, err))
				matchFailed = true
				break
			}
			if seen {
				continue
			}
			unseen = append(unseen, match)
		}
		if matchFailed || len(unseen) == 0 {
			continue
		}
		if validator, ok := s.catalog.ProviderNodeValidator(trigger.Service); ok {
			if err := validator.ValidateNode(ctx, ProviderNodeValidationRequest{
				UserID:  graph.Workflow.UserID,
				Node:    *trigger,
				Enabled: true,
			}); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if isProviderValidationDenied(err) {
					log.Printf("workflow: %s trigger validation denied for workflow %d: %v", event.Service, workflowID, err)
					continue
				}
				log.Printf("workflow: validating %s trigger for workflow %d failed: %v", event.Service, workflowID, err)
				retryable = append(retryable, fmt.Errorf("workflow %d trigger validation: %w", workflowID, err))
				continue
			}
		}
		for _, match := range unseen {
			if _, _, err := s.triggerGraph(ctx, graph, trigger, event.Service, match.EventKey, match.Payload, true); err != nil {
				if errors.Is(err, ErrDisabled) || errors.Is(err, ErrUserDisabled) || errors.Is(err, ErrServiceDisabled) {
					continue
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if isProviderValidationDenied(err) {
					log.Printf("workflow: skipping %s event for workflow %d after validation: %v", event.Service, workflowID, err)
					continue
				}
				log.Printf("workflow: dispatching %s event to workflow %d failed: %v", event.Service, workflowID, err)
				retryable = append(retryable, fmt.Errorf("workflow %d dispatch: %w", workflowID, err))
				continue
			}
		}
	}
	if len(retryable) > 0 {
		return fmt.Errorf("workflow: %s event had %d retryable failure(s): %w", event.Service, len(retryable), errors.Join(retryable...))
	}
	return nil
}

func sleepContext(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (s *Service) ListWorkflows(ctx context.Context, userID int64) ([]WorkflowSummary, error) {
	workflows, err := s.store.ListWorkflows(ctx, userID)
	if err != nil {
		return nil, err
	}
	summaries := make([]WorkflowSummary, 0, len(workflows))
	for _, item := range workflows {
		summaries = append(summaries, WorkflowSummary{
			ID:        item.ID,
			Name:      item.Name,
			Enabled:   item.Enabled,
			CreatedAt: formatTime(item.CreatedAt),
			UpdatedAt: formatTime(item.UpdatedAt),
		})
	}
	return summaries, nil
}

func (s *Service) GetWorkflow(ctx context.Context, userID, workflowID int64) (WorkflowView, error) {
	graph, err := s.store.GetWorkflow(ctx, userID, workflowID)
	if err != nil {
		return WorkflowView{}, err
	}
	return s.view(ctx, graph)
}

// AdminGetWorkflow returns a user's workflow for the administration area. The
// webhook token URL and provider parameters marked secret are omitted so the
// graph can be inspected without exposing tokens or credentials.
func (s *Service) AdminGetWorkflow(ctx context.Context, userID, workflowID int64) (WorkflowView, error) {
	view, err := s.GetWorkflow(ctx, userID, workflowID)
	if err != nil {
		return WorkflowView{}, err
	}
	view.WebhookURL = ""
	for index := range view.Nodes {
		node := &view.Nodes[index]
		params, _, ok := definitionForNode(s.catalog, node.Kind, node.Service, node.Name)
		if !ok {
			continue
		}
		var redacted map[string]any
		for _, param := range params {
			if !param.Secret {
				continue
			}
			if _, present := node.Params[param.Key]; !present {
				continue
			}
			if redacted == nil {
				redacted = cloneMap(node.Params)
			}
			redacted[param.Key] = "[redacted]"
		}
		if redacted != nil {
			node.Params = redacted
		}
	}
	return view, nil
}

func (s *Service) CreateWorkflow(ctx context.Context, userID int64, input WorkflowInput) (WorkflowView, error) {
	input = s.normalizeInput(input)
	if err := ValidateWorkflow(input, s.catalog, input.Enabled); err != nil {
		return WorkflowView{}, err
	}
	if err := s.checkInputServices(ctx, input); err != nil {
		return WorkflowView{}, err
	}
	if err := s.checkAccounts(ctx, userID, input, input.Enabled); err != nil {
		return WorkflowView{}, err
	}

	workflow := &models.Workflow{
		UserID:  userID,
		Name:    strings.TrimSpace(input.Name),
		Enabled: input.Enabled,
	}
	nodes, edges := buildModels(input)
	graph, err := s.store.CreateWorkflow(ctx, workflow, nodes, edges)
	if err != nil {
		return WorkflowView{}, err
	}
	if err := s.triggers.syncResources(ctx, graph); err != nil {
		s.triggers.rollbackCreatedWorkflow(ctx, userID, graph.Workflow.ID)
		return WorkflowView{}, err
	}
	graph, err = s.store.GetWorkflowByID(ctx, graph.Workflow.ID)
	if err != nil {
		return WorkflowView{}, err
	}
	return s.view(ctx, graph)
}

func (s *Service) ReplaceWorkflow(ctx context.Context, userID, workflowID int64, input WorkflowInput) (WorkflowView, error) {
	// Serialize graph replacement with run execution so, within this process, a
	// run does not observe a graph whose nodes are being deleted underneath it.
	release, err := s.lockOwnedWorkflow(ctx, userID, workflowID)
	if err != nil {
		return WorkflowView{}, err
	}
	defer release()

	input = s.normalizeInput(input)
	if err := ValidateWorkflow(input, s.catalog, input.Enabled); err != nil {
		return WorkflowView{}, err
	}
	if err := s.checkInputServices(ctx, input); err != nil {
		return WorkflowView{}, err
	}
	if err := s.checkAccounts(ctx, userID, input, input.Enabled); err != nil {
		return WorkflowView{}, err
	}

	previous, err := s.store.GetWorkflow(ctx, userID, workflowID)
	if err != nil {
		return WorkflowView{}, err
	}
	snapshot, err := s.triggers.snapshotTriggers(ctx, workflowID)
	if err != nil {
		return WorkflowView{}, err
	}

	nodes, edges := buildModels(input)
	graph, err := s.store.ReplaceWorkflow(ctx, userID, workflowID, strings.TrimSpace(input.Name), input.Enabled, nodes, edges)
	if err != nil {
		return WorkflowView{}, err
	}
	if err := s.triggers.syncResources(ctx, graph); err != nil {
		s.triggers.restoreReplacedWorkflow(ctx, userID, workflowID, previous, snapshot)
		return WorkflowView{}, err
	}
	graph, err = s.store.GetWorkflowByID(ctx, graph.Workflow.ID)
	if err != nil {
		return WorkflowView{}, err
	}
	return s.view(ctx, graph)
}

func (s *Service) SetEnabled(ctx context.Context, userID, workflowID int64, enabled bool) (WorkflowView, error) {
	release, err := s.lockOwnedWorkflow(ctx, userID, workflowID)
	if err != nil {
		return WorkflowView{}, err
	}
	defer release()

	graph, err := s.store.GetWorkflow(ctx, userID, workflowID)
	if err != nil {
		return WorkflowView{}, err
	}
	if enabled {
		if err := s.validateGraph(graph, true); err != nil {
			return WorkflowView{}, err
		}
		if err := s.checkGraphServices(ctx, graph); err != nil {
			return WorkflowView{}, err
		}
		if err := s.checkGraphAccounts(ctx, userID, graph); err != nil {
			return WorkflowView{}, err
		}
	}
	previousEnabled := graph.Workflow.Enabled
	graph, err = s.store.SetEnabled(ctx, userID, workflowID, enabled)
	if err != nil {
		return WorkflowView{}, err
	}
	if err := s.triggers.syncResources(ctx, graph); err != nil {
		if previousEnabled != enabled {
			s.triggers.restoreEnabledState(ctx, userID, workflowID, previousEnabled)
		}
		return WorkflowView{}, err
	}
	return s.view(ctx, graph)
}

func (s *Service) RenameWorkflow(ctx context.Context, userID, workflowID int64, name string) (WorkflowView, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return WorkflowView{}, invalid("workflow name is required")
	}
	if len(name) > maxWorkflowName {
		return WorkflowView{}, invalid("workflow name must be at most %d characters", maxWorkflowName)
	}
	if err := s.store.UpdateName(ctx, userID, workflowID, name); err != nil {
		return WorkflowView{}, err
	}
	return s.GetWorkflow(ctx, userID, workflowID)
}

func (s *Service) DeleteWorkflow(ctx context.Context, userID, workflowID int64) error {
	release, err := s.lockOwnedWorkflow(ctx, userID, workflowID)
	if err != nil {
		return err
	}
	defer release()

	graph, err := s.store.GetWorkflow(ctx, userID, workflowID)
	if err != nil {
		return err
	}
	if err := s.triggers.removeProviderWebhook(ctx, graph); err != nil {
		return err
	}
	return s.store.DeleteWorkflow(ctx, userID, workflowID)
}

// lockOwnedWorkflow checks ownership before taking the advisory lock so an
// authenticated caller cannot briefly block a workflow owned by someone else.
func (s *Service) lockOwnedWorkflow(ctx context.Context, userID, workflowID int64) (func(), error) {
	if _, err := s.store.GetWorkflow(ctx, userID, workflowID); err != nil {
		return nil, err
	}
	return s.lockWorkflow(ctx, workflowID)
}

func (s *Service) lockWorkflow(ctx context.Context, workflowID int64) (func(), error) {
	releaseSlot, err := s.acquireLockSlot(ctx)
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("area:workflow:%d", workflowID)
	lock, err := acquireAdvisoryLock(ctx, s.db, key)
	if err != nil {
		releaseSlot()
		return nil, err
	}
	return func() {
		if err := lock.Release(context.Background()); err != nil {
			log.Printf("workflow: releasing advisory lock %s: %v", key, err)
		}
		releaseSlot()
	}, nil
}

func (s *Service) acquireLockSlot(ctx context.Context) (func(), error) {
	if s.lockSlots == nil {
		return func() {}, nil
	}
	if cap(s.lockSlots) == 0 {
		return nil, errors.New("workflow: database connection pool is too small for workflow locks")
	}
	select {
	case s.lockSlots <- struct{}{}:
		return func() { <-s.lockSlots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Service) ManualRun(ctx context.Context, userID, workflowID int64, payload map[string]any) (*models.WorkflowRun, error) {
	graph, err := s.store.GetWorkflow(ctx, userID, workflowID)
	if err != nil {
		return nil, err
	}
	trigger, ok := graph.TriggerNode()
	if !ok {
		return nil, invalid("workflow has no trigger")
	}
	if payload == nil {
		payload = map[string]any{}
	}
	event := map[string]any{
		"body":        payload,
		"headers":     map[string]any{},
		"query":       map[string]any{},
		"received_at": time.Now().UTC().Format(time.RFC3339),
	}
	run, _, err := s.triggerGraph(ctx, graph, trigger, SourceManual, "", event, false)
	return run, err
}

func (s *Service) TriggerWebhook(ctx context.Context, token, eventKey string, payload map[string]any) (*models.WorkflowRun, bool, error) {
	graph, record, err := s.store.WorkflowByToken(ctx, token)
	if err != nil {
		return nil, false, err
	}
	trigger, ok := graph.NodeByID(record.NodeID)
	if !ok || trigger.Kind != KindAction {
		return nil, false, ErrNotFound
	}
	run, duplicate, err := s.triggerGraph(ctx, graph, trigger, SourceWebhook, eventKey, payload, true)
	return run, duplicate, err
}

func (s *Service) Trigger(ctx context.Context, request TriggerRequest) (*models.WorkflowRun, bool, error) {
	graph, err := s.store.GetWorkflowByID(ctx, request.WorkflowID)
	if err != nil {
		return nil, false, err
	}
	var trigger *models.WorkflowNode
	if request.TriggerNodeID != 0 {
		node, ok := graph.NodeByID(request.TriggerNodeID)
		if !ok || node.Kind != KindAction {
			return nil, false, ErrNotFound
		}
		trigger = node
	} else {
		node, ok := graph.TriggerNode()
		if !ok {
			return nil, false, ErrNotFound
		}
		trigger = node
	}
	return s.triggerGraph(ctx, graph, trigger, request.Source, request.EventKey, request.Payload, request.Dedup)
}

func (s *Service) triggerGraph(ctx context.Context, graph *Graph, trigger *models.WorkflowNode, source, eventKey string, payload map[string]any, dedup bool) (*models.WorkflowRun, bool, error) {
	if !graph.Workflow.Enabled {
		return nil, false, ErrDisabled
	}
	if err := s.checkGraphAvailability(ctx, graph); err != nil {
		return nil, false, err
	}
	if err := s.validateGraph(graph, true); err != nil {
		return nil, false, err
	}
	if err := s.checkGraphAccounts(ctx, graph.Workflow.UserID, graph); err != nil {
		return nil, false, err
	}
	if payload == nil {
		payload = map[string]any{}
	}
	if source == "" {
		source = SourceManual
	}
	if eventKey == "" && dedup {
		eventKey = fingerprint(payload)
	}

	triggerID := trigger.ID
	run := &models.WorkflowRun{
		WorkflowID:    graph.Workflow.ID,
		TriggerNodeID: &triggerID,
		TriggerSource: source,
		EventKey:      eventKey,
		Payload:       cloneMap(payload),
		Status:        models.RunPending,
	}
	duplicate, err := s.store.CreateRunIfAbsent(ctx, run, dedup)
	if err != nil {
		return nil, false, err
	}
	if duplicate {
		return nil, true, nil
	}

	if s.opts.Sync {
		_ = s.runner.processRun(ctx, run.ID)
		finished, err := s.store.GetRunByID(ctx, run.ID)
		if err != nil {
			return nil, false, err
		}
		return finished, false, nil
	}
	s.runner.dispatch(ctx, run.ID)
	return run, false, nil
}

func (s *Service) ProcessRun(ctx context.Context, runID int64) error {
	return s.runner.processRun(ctx, runID)
}

func (s *Service) TickTimers(ctx context.Context, now time.Time) error {
	return s.triggers.tickTimers(ctx, now)
}

func (s *Service) ListRuns(ctx context.Context, userID, workflowID int64, limit int) ([]models.WorkflowRun, error) {
	if _, err := s.store.GetWorkflow(ctx, userID, workflowID); err != nil {
		return nil, err
	}
	return s.store.ListRuns(ctx, userID, workflowID, limit)
}

func (s *Service) GetRun(ctx context.Context, userID, workflowID, runID int64) (*RunView, error) {
	return s.store.GetRun(ctx, userID, workflowID, runID)
}

func (s *Service) view(ctx context.Context, graph *Graph) (WorkflowView, error) {
	token, _, err := s.store.WebhookToken(ctx, graph.Workflow.ID)
	if err != nil {
		return WorkflowView{}, err
	}
	return graph.View(s.opts.PublicBaseURL, token), nil
}

func (s *Service) validateGraph(graph *Graph, executable bool) error {
	return ValidateWorkflow(graphInput(graph), s.catalog, executable)
}

func (s *Service) checkAccounts(ctx context.Context, userID int64, input WorkflowInput, requireLinked bool) error {
	for _, node := range input.Nodes {
		if node.AccountID != nil {
			if err := s.store.CheckAccount(ctx, userID, *node.AccountID, node.Service); err != nil {
				return err
			}
			continue
		}
		if requireLinked && s.requiresAccount(node.Kind, node.Service, node.Name) {
			if err := s.requireLinkedAccount(ctx, userID, node.Kind, node.Ref, node.Service); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) checkGraphAccounts(ctx context.Context, userID int64, graph *Graph) error {
	for _, node := range graph.Nodes {
		if node.AccountID != nil {
			if err := s.store.CheckAccount(ctx, userID, *node.AccountID, node.Service); err != nil {
				return err
			}
			continue
		}
		if s.requiresAccount(node.Kind, node.Service, node.Name) {
			if err := s.requireLinkedAccount(ctx, userID, node.Kind, node.NodeRef, node.Service); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkGraphAvailability refuses to trigger a workflow owned by a disabled
// user or containing any node that depends on a disabled service.
func (s *Service) checkGraphAvailability(ctx context.Context, graph *Graph) error {
	disabled, err := admin.IsUserDisabled(ctx, s.db, graph.Workflow.UserID)
	if err != nil {
		return err
	}
	if disabled {
		return ErrUserDisabled
	}
	return s.checkGraphServices(ctx, graph)
}

func (s *Service) checkGraphServices(ctx context.Context, graph *Graph) error {
	services := make([]string, 0, len(graph.Nodes))
	for _, node := range graph.Nodes {
		services = append(services, node.Service)
	}
	return s.checkServicesAvailability(ctx, services)
}

func (s *Service) checkInputServices(ctx context.Context, input WorkflowInput) error {
	services := make([]string, 0, len(input.Nodes))
	for _, node := range input.Nodes {
		services = append(services, node.Service)
	}
	return s.checkServicesAvailability(ctx, services)
}

func (s *Service) checkServicesAvailability(ctx context.Context, services []string) error {
	disabledServices, err := admin.DisabledServicesIn(ctx, s.db, services)
	if err != nil {
		return err
	}
	if len(disabledServices) > 0 {
		return fmt.Errorf("%w: %s", ErrServiceDisabled, strings.Join(disabledServices, ", "))
	}
	return nil
}

func (s *Service) requireLinkedAccount(ctx context.Context, userID int64, kind, ref, service string) error {
	_, err := s.store.AccountForService(ctx, userID, service)
	if err == nil {
		return nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return invalid("%s %q requires a linked account", kind, ref)
	}
	return err
}

func (s *Service) requiresAccount(kind, service, name string) bool {
	switch kind {
	case KindAction:
		def, ok := s.catalog.Action(service, name)
		return ok && def.RequiresAccount
	case KindReaction:
		def, ok := s.catalog.Reaction(service, name)
		return ok && def.RequiresAccount
	default:
		return false
	}
}

func (s *Service) normalizeInput(input WorkflowInput) WorkflowInput {
	input.Name = strings.TrimSpace(input.Name)
	for index := range input.Nodes {
		node := &input.Nodes[index]
		node.Ref = strings.TrimSpace(node.Ref)
		node.Service = strings.TrimSpace(node.Service)
		node.Name = strings.TrimSpace(node.Name)
		if node.Params == nil {
			node.Params = map[string]any{}
		}
		params, _, ok := definitionForNode(s.catalog, node.Kind, node.Service, node.Name)
		if ok {
			node.Params = ApplyDefaults(params, node.Params)
		}
	}
	for index := range input.Edges {
		edge := &input.Edges[index]
		edge.Source = strings.TrimSpace(edge.Source)
		edge.Target = strings.TrimSpace(edge.Target)
		edge.Branch = strings.TrimSpace(edge.Branch)
	}
	return input
}

func graphInput(graph *Graph) WorkflowInput {
	input := WorkflowInput{
		Name:    graph.Workflow.Name,
		Enabled: graph.Workflow.Enabled,
		Nodes:   make([]NodeInput, 0, len(graph.Nodes)),
		Edges:   make([]EdgeInput, 0, len(graph.Edges)),
	}
	for _, node := range graph.Nodes {
		input.Nodes = append(input.Nodes, NodeInput{
			Ref:       node.NodeRef,
			Kind:      node.Kind,
			Service:   node.Service,
			Name:      node.Name,
			Params:    node.Params,
			Position:  Position{X: node.PositionX, Y: node.PositionY},
			AccountID: node.AccountID,
		})
	}
	byID := make(map[int64]string, len(graph.Nodes))
	for _, node := range graph.Nodes {
		byID[node.ID] = node.NodeRef
	}
	for _, edge := range graph.Edges {
		input.Edges = append(input.Edges, EdgeInput{
			Source: byID[edge.SourceNodeID],
			Target: byID[edge.TargetNodeID],
			Branch: edge.Branch,
		})
	}
	return input
}

func buildModels(input WorkflowInput) ([]models.WorkflowNode, []EdgeSpec) {
	nodes := make([]models.WorkflowNode, 0, len(input.Nodes))
	for _, node := range input.Nodes {
		params := node.Params
		if params == nil {
			params = map[string]any{}
		}
		accountID := node.AccountID
		nodes = append(nodes, models.WorkflowNode{
			NodeRef:   node.Ref,
			Kind:      node.Kind,
			Service:   node.Service,
			Name:      node.Name,
			Params:    params,
			PositionX: node.Position.X,
			PositionY: node.Position.Y,
			AccountID: accountID,
		})
	}
	edges := make([]EdgeSpec, 0, len(input.Edges))
	for _, edge := range input.Edges {
		edges = append(edges, EdgeSpec{
			SourceRef: edge.Source,
			TargetRef: edge.Target,
			Branch:    edge.Branch,
		})
	}
	return nodes, edges
}

func intervalFor(node *models.WorkflowNode) time.Duration {
	value, present := node.Params["interval_seconds"]
	if !present {
		value = 300
	}
	seconds, ok := numberValue(value)
	if !ok || seconds < 1 {
		seconds = 300
	}
	return time.Duration(seconds * float64(time.Second))
}

func fingerprint(payload map[string]any) string {
	encoded, err := json.Marshal(payload)
	if err != nil {
		encoded = []byte(fmt.Sprint(payload))
	}
	sum := sha256.Sum256(encoded)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// FingerprintPayload returns a stable key for a JSON payload. It is used by
// webhook triggers that do not provide an explicit event ID.
func FingerprintPayload(payload map[string]any) string {
	return fingerprint(payload)
}

func formatTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339)
}
