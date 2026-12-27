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
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/admin"
	"github.com/hugoschool/area/backend/models"
)

const (
	runRetention                 = 30 * 24 * time.Hour
	eventRetention               = 7 * 24 * time.Hour
	pendingRecoveryInterval      = 30 * time.Second
	pendingRecoveryBatch         = 100
	defaultLeaseDuration         = 30 * time.Second
	defaultStaleRecoveryInterval = 30 * time.Second
	defaultSchedulerInterval     = 10 * time.Second
	defaultPurgeInterval         = 6 * time.Hour
	timerLeaderLockKey           = "area:leader:timers"
	purgeLeaderLockKey           = "area:leader:purge"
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
	engine  *Engine
	db      *gorm.DB
	opts    Options

	queue     chan int64
	startOnce sync.Once
	started   bool
	mu        sync.Mutex

	stop     chan struct{}
	stopOnce sync.Once
	cancel   context.CancelFunc
	wg       sync.WaitGroup

	activeMu sync.Mutex
	active   map[int64]bool

	// lockSlots bounds concurrent workflow lock holders so they cannot exhaust
	// the database pool that their own queries need.
	lockSlots chan struct{}

	timerKey string
	purgeKey string

	feedFetcher FeedFetcher
}

func (s *Service) activateRun(id int64) bool {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	if s.active[id] {
		return false
	}
	s.active[id] = true
	return true
}

func (s *Service) deactivateRun(id int64) {
	s.activeMu.Lock()
	delete(s.active, id)
	s.activeMu.Unlock()
}

func (s *Service) activeRunSet() map[int64]bool {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	out := make(map[int64]bool, len(s.active))
	for id := range s.active {
		out[id] = true
	}
	return out
}

func (s *Service) clearActiveRuns() {
	s.activeMu.Lock()
	s.active = map[int64]bool{}
	s.activeMu.Unlock()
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
	opts.PublicBaseURL = strings.TrimRight(opts.PublicBaseURL, "/")
	store := NewStore(db)
	return &Service{
		store:       store,
		catalog:     catalog,
		engine:      NewEngine(catalog, WithAccountResolver(store)),
		db:          db,
		opts:        opts,
		queue:       make(chan int64, opts.QueueSize),
		stop:        make(chan struct{}),
		active:      map[int64]bool{},
		lockSlots:   newAdvisoryLockSlots(db),
		timerKey:    timerLeaderLockKey,
		purgeKey:    purgeLeaderLockKey,
		feedFetcher: opts.FeedFetcher,
	}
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

func (s *Service) Start(ctx context.Context) {
	s.startOnce.Do(func() {
		s.mu.Lock()
		s.started = true
		s.mu.Unlock()

		if s.opts.Sync {
			return
		}

		runCtx, cancel := context.WithCancel(ctx)
		s.mu.Lock()
		s.cancel = cancel
		s.mu.Unlock()

		// Close the stop channel as soon as the service context ends so any
		// handler blocked on the queue can return instead of waiting for a
		// worker that will never pick the run up.
		go func() {
			<-runCtx.Done()
			s.markStopped()
		}()

		for index := 0; index < s.opts.Workers; index++ {
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				s.worker(runCtx)
			}()
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.scheduler(runCtx)
		}()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.purgeLoop(runCtx)
		}()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.pendingLoop(runCtx)
		}()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.leaseLoop(runCtx)
		}()
	})
}

// Stop signals in-flight dispatchers, cancels background work and waits for
// the workers and periodic loops to return. Runs that were created but never
// picked up stay pending and are recovered on the next Start.
func (s *Service) Stop() {
	s.markStopped()
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
	s.clearActiveRuns()
}

func (s *Service) markStopped() {
	s.stopOnce.Do(func() {
		close(s.stop)
	})
}

func (s *Service) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case runID := <-s.queue:
			func() {
				defer s.deactivateRun(runID)
				_ = s.ProcessRun(ctx, runID)
			}()
		}
	}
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

// pendingLoop re-dispatches runs that were persisted but never picked up by a
// worker, for example because the request that created them was cancelled or
// because the service was stopped. Runs already queued or executing are skipped,
// and only older pending runs are retried so a run already waiting in the queue
// is not enqueued again on every tick.
func (s *Service) pendingLoop(ctx context.Context) {
	s.recoverPending(ctx, time.Time{})
	ticker := time.NewTicker(pendingRecoveryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.recoverPending(ctx, now.Add(-pendingRecoveryInterval))
		}
	}
}

func (s *Service) recoverPending(ctx context.Context, createdBefore time.Time) {
	active := s.activeRunSet()
	ids, err := s.store.PendingRunIDs(ctx, createdBefore, pendingRecoveryBatch+len(active))
	if err != nil {
		log.Printf("workflow: recovering pending runs: %v", err)
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if active[id] {
			continue
		}
		s.dispatch(ctx, id)
	}
}

func (s *Service) leaseLoop(ctx context.Context) {
	s.expireStaleRuns(ctx, time.Now())
	ticker := time.NewTicker(s.opts.StaleRecoveryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.expireStaleRuns(ctx, now)
		}
	}
}

func (s *Service) expireStaleRuns(ctx context.Context, now time.Time) {
	if _, err := s.store.FailExpiredRuns(ctx, now, s.opts.LeaseDuration); err != nil && ctx.Err() == nil {
		log.Printf("workflow: expiring stale runs: %v", err)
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
	if err := s.syncTriggerResources(ctx, graph); err != nil {
		_ = s.store.DeleteWorkflow(ctx, userID, graph.Workflow.ID)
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
	previousToken, err := s.store.WebhookTokenRecord(ctx, workflowID)
	if err != nil {
		return WorkflowView{}, err
	}
	previousStates, err := s.store.TriggerStates(ctx, workflowID)
	if err != nil {
		return WorkflowView{}, err
	}

	nodes, edges := buildModels(input)
	graph, err := s.store.ReplaceWorkflow(ctx, userID, workflowID, strings.TrimSpace(input.Name), input.Enabled, nodes, edges)
	if err != nil {
		return WorkflowView{}, err
	}
	if err := s.syncTriggerResources(ctx, graph); err != nil {
		restoreInput := graphInput(previous)
		restoreNodes, restoreEdges := buildModels(restoreInput)
		if _, restoreErr := s.store.ReplaceWorkflow(ctx, userID, workflowID, previous.Workflow.Name, previous.Workflow.Enabled, restoreNodes, restoreEdges); restoreErr != nil {
			log.Printf("workflow: restoring workflow %d after trigger sync failure: %v", workflowID, restoreErr)
		} else {
			if restoreErr := s.store.RestoreWebhookToken(ctx, workflowID, previousToken); restoreErr != nil {
				log.Printf("workflow: restoring webhook token for workflow %d: %v", workflowID, restoreErr)
			}
			if restoreErr := s.store.RestoreTriggerStates(ctx, workflowID, previousStates); restoreErr != nil {
				log.Printf("workflow: restoring trigger states for workflow %d: %v", workflowID, restoreErr)
			}
			if restored, getErr := s.store.GetWorkflowByID(ctx, workflowID); getErr != nil {
				log.Printf("workflow: reloading restored workflow %d after trigger sync failure: %v", workflowID, getErr)
			} else if syncErr := s.reconcileProviderWebhook(ctx, restored); syncErr != nil {
				log.Printf("workflow: reconciling provider webhook for restored workflow %d: %v", workflowID, syncErr)
			}
		}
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
	if err := s.syncTriggerResources(ctx, graph); err != nil {
		if previousEnabled != enabled {
			if _, restoreErr := s.store.SetEnabled(ctx, userID, workflowID, previousEnabled); restoreErr != nil {
				log.Printf("workflow: restoring enabled state of workflow %d after trigger sync failure: %v", workflowID, restoreErr)
			} else if restored, getErr := s.store.GetWorkflowByID(ctx, workflowID); getErr != nil {
				log.Printf("workflow: reloading workflow %d after restoring enabled state: %v", workflowID, getErr)
			} else if syncErr := s.syncTriggerResources(ctx, restored); syncErr != nil {
				log.Printf("workflow: reconciling triggers for workflow %d after restoring enabled state: %v", workflowID, syncErr)
			}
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
	if err := s.removeProviderWebhook(ctx, graph); err != nil {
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
		_ = s.ProcessRun(ctx, run.ID)
		finished, err := s.store.GetRunByID(ctx, run.ID)
		if err != nil {
			return nil, false, err
		}
		return finished, false, nil
	}
	s.dispatch(ctx, run.ID)
	return run, false, nil
}

func (s *Service) dispatch(ctx context.Context, runID int64) {
	s.mu.Lock()
	started := s.started
	s.mu.Unlock()
	if !started {
		// The worker pool has not been started (for example in tests that use
		// Sync mode). Process in the background so the caller is not blocked.
		go func() {
			_ = s.ProcessRun(context.Background(), runID)
		}()
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-s.stop:
		return
	default:
	}
	if !s.activateRun(runID) {
		return
	}
	// Block until a worker can take the run instead of spawning one goroutine
	// per overflow event. This applies backpressure and keeps the number of
	// concurrent database workers bounded. A cancelled request or a stopped
	// service leaves the run pending; pendingLoop or the next Start recovers it.
	select {
	case s.queue <- runID:
	case <-ctx.Done():
		s.deactivateRun(runID)
	case <-s.stop:
		s.deactivateRun(runID)
	}
}

func (s *Service) ProcessRun(ctx context.Context, runID int64) error {
	run, claimed, err := s.store.ClaimRun(ctx, runID, s.opts.WorkerID, s.opts.LeaseDuration)
	if err != nil {
		return err
	}
	if !claimed {
		return nil
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	heartbeatDone := make(chan struct{})
	leaseUntil := time.Time{}
	if run.LeaseExpiresAt != nil {
		leaseUntil = *run.LeaseExpiresAt
	}
	go func() {
		defer close(heartbeatDone)
		s.heartbeatRun(runCtx, cancelRun, run.ID, leaseUntil)
	}()

	err = s.processClaimedRun(runCtx, run)
	cancelRun()
	<-heartbeatDone
	return err
}

func (s *Service) heartbeatRun(ctx context.Context, cancel context.CancelFunc, runID int64, leaseUntil time.Time) {
	if leaseUntil.IsZero() {
		leaseUntil = time.Now().Add(s.opts.LeaseDuration)
	}
	ticker := time.NewTicker(s.opts.HeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			renewStart := time.Now()
			owned, err := s.store.RenewRunLease(ctx, runID, s.opts.WorkerID, s.opts.LeaseDuration)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				log.Printf("workflow: renewing lease for run %d: %v", runID, err)
				// Retry on the next heartbeat only if it will still land before
				// the lease expires; otherwise stop before the lease is lost.
				if !time.Now().Add(s.opts.HeartbeatInterval).Before(leaseUntil) {
					cancel()
					return
				}
				continue
			}
			if !owned {
				cancel()
				return
			}
			// RenewRunLease writes expiration from a timestamp taken after
			// renewStart, so this local deadline is never later than the stored
			// lease.
			leaseUntil = renewStart.Add(s.opts.LeaseDuration)
		}
	}
}

func (s *Service) processClaimedRun(ctx context.Context, claimed *models.WorkflowRun) error {
	release, err := s.lockWorkflow(ctx, claimed.WorkflowID)
	if err != nil {
		_ = s.store.FinishRun(context.WithoutCancel(ctx), claimed.ID, s.opts.WorkerID, models.RunFailed, err.Error())
		return err
	}
	defer release()

	// Recording the final status must still happen when shutdown cancels the
	// run context, otherwise the row is left in "running".
	finalCtx := context.WithoutCancel(ctx)

	run, err := s.store.GetRunByID(ctx, claimed.ID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	if run.Status != models.RunRunning || run.WorkerID != s.opts.WorkerID {
		return nil
	}

	graph, err := s.store.GetWorkflowByID(ctx, run.WorkflowID)
	if err != nil {
		_ = s.store.FinishRun(finalCtx, run.ID, s.opts.WorkerID, models.RunFailed, "workflow no longer exists")
		return nil
	}
	if !graph.Workflow.Enabled {
		_ = s.store.FinishRun(finalCtx, run.ID, s.opts.WorkerID, models.RunFailed, "workflow is disabled")
		return nil
	}
	if err := s.checkGraphAvailability(ctx, graph); err != nil {
		_ = s.store.FinishRun(finalCtx, run.ID, s.opts.WorkerID, models.RunFailed, err.Error())
		return nil
	}
	if err := s.validateGraph(graph, true); err != nil {
		_ = s.store.FinishRun(finalCtx, run.ID, s.opts.WorkerID, models.RunFailed, err.Error())
		return nil
	}

	triggerID := int64(0)
	if run.TriggerNodeID != nil {
		triggerID = *run.TriggerNodeID
	} else if trigger, ok := graph.TriggerNode(); ok {
		triggerID = trigger.ID
	}
	if triggerID == 0 {
		_ = s.store.FinishRun(finalCtx, run.ID, s.opts.WorkerID, models.RunFailed, "workflow has no trigger")
		return nil
	}

	err = s.engine.Execute(ctx, ExecutionInput{
		WorkflowID:    graph.Workflow.ID,
		RunID:         run.ID,
		UserID:        graph.Workflow.UserID,
		TriggerNodeID: triggerID,
		Event: Event{
			Payload:    cloneMap(run.Payload),
			ReceivedAt: run.CreatedAt,
			EventKey:   run.EventKey,
			Source:     run.TriggerSource,
		},
		Graph: graph,
	}, s.store)
	if err != nil {
		_ = s.store.FinishRun(finalCtx, run.ID, s.opts.WorkerID, models.RunFailed, err.Error())
		return err
	}
	_ = s.store.FinishRun(finalCtx, run.ID, s.opts.WorkerID, models.RunSucceeded, "")
	return nil
}

func (s *Service) TickTimers(ctx context.Context, now time.Time) error {
	due, err := s.store.DueTimers(ctx, now, 100)
	if err != nil {
		return err
	}
	for _, timer := range due {
		graph, err := s.store.GetWorkflowByID(ctx, timer.WorkflowID)
		if err != nil {
			_ = s.store.DeleteTriggerStates(ctx, timer.WorkflowID)
			continue
		}
		node, ok := graph.NodeByID(timer.NodeID)
		if !ok || node.Kind != KindAction {
			_ = s.store.DeleteTriggerStates(ctx, timer.WorkflowID)
			continue
		}
		eventKey := fmt.Sprintf("timer:%d:%d", node.ID, timer.NextRunAt.Unix())
		_, _, _ = s.triggerGraph(ctx, graph, node, SourceTimer, eventKey, timerPayload(node, timer.NextRunAt), true)
		next, err := nextTimerRun(node, now)
		if err != nil {
			log.Printf("workflow: scheduling timer for workflow %d node %d: %v", timer.WorkflowID, timer.NodeID, err)
			_ = s.store.DeleteTriggerStates(ctx, timer.WorkflowID)
			continue
		}
		_ = s.store.AdvanceTimer(ctx, timer.WorkflowID, timer.NodeID, timer.NextRunAt, now, next)
	}
	return nil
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
	disabled, err := admin.IsUserDisabled(ctx, graph.Workflow.UserID)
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
	disabledServices, err := admin.DisabledServicesIn(ctx, services)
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

func (s *Service) syncTriggerResources(ctx context.Context, graph *Graph) error {
	trigger, ok := graph.TriggerNode()
	if !ok {
		_ = s.store.DeleteWebhookToken(ctx, graph.Workflow.ID)
		_ = s.store.DeleteTriggerStates(ctx, graph.Workflow.ID)
		return s.removeProviderWebhook(ctx, graph)
	}

	def, known := s.catalog.Action(trigger.Service, trigger.Name)
	_, hasWebhookHandler := s.catalog.ActionWebhookHandler(trigger.Service, trigger.Name)
	providerWebhook := known && def.Trigger == TriggerWebhook && hasWebhookHandler

	if known && def.Trigger == TriggerWebhook && !hasWebhookHandler {
		if _, err := s.store.EnsureWebhookToken(ctx, graph.Workflow.ID, trigger.ID); err != nil {
			return err
		}
	} else if err := s.store.DeleteWebhookToken(ctx, graph.Workflow.ID); err != nil {
		return err
	}

	switch {
	case known && def.Trigger == TriggerTimer:
		next, err := nextTimerRun(trigger, time.Now())
		if err != nil {
			return invalid("timer trigger %q: %v", trigger.NodeRef, err)
		}
		if err := s.store.ReplaceTriggerStates(ctx, graph.Workflow.ID, trigger.ID, next); err != nil {
			return err
		}
	case known && def.Trigger == TriggerRSS:
		if !graph.Workflow.Enabled {
			return s.store.DeleteTriggerStates(ctx, graph.Workflow.ID)
		}
		if err := s.syncRSSState(ctx, graph, trigger); err != nil {
			return err
		}
	default:
		if err := s.store.DeleteTriggerStates(ctx, graph.Workflow.ID); err != nil {
			return err
		}
	}

	if providerWebhook {
		return s.syncProviderWebhook(ctx, graph, trigger)
	}
	return s.removeProviderWebhook(ctx, graph)
}

func (s *Service) reconcileProviderWebhook(ctx context.Context, graph *Graph) error {
	trigger, ok := graph.TriggerNode()
	if !ok {
		return s.removeProviderWebhook(ctx, graph)
	}
	def, known := s.catalog.Action(trigger.Service, trigger.Name)
	_, hasWebhookHandler := s.catalog.ActionWebhookHandler(trigger.Service, trigger.Name)
	if known && def.Trigger == TriggerWebhook && hasWebhookHandler {
		return s.syncProviderWebhook(ctx, graph, trigger)
	}
	return s.removeProviderWebhook(ctx, graph)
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
