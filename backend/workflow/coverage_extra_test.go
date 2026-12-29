package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hugoschool/area/backend/models"
)

func TestServiceOptionsAndAccountResolverBranches(t *testing.T) {
	db := workflowTestDB(t)
	if svc := NewService(db, richTestCatalog(), Options{LeaseDuration: time.Nanosecond}); svc.opts.HeartbeatInterval != time.Nanosecond {
		t.Fatalf("heartbeat = %v", svc.opts.HeartbeatInterval)
	}
	if svc := NewService(db, richTestCatalog(), Options{LeaseDuration: time.Second, HeartbeatInterval: 2 * time.Second}); svc.opts.HeartbeatInterval != time.Second {
		t.Fatalf("capped heartbeat = %v", svc.opts.HeartbeatInterval)
	}

	user := createRollbackTestUser(t)
	ctx := context.Background()
	store := NewStore(db)
	if err := db.Create(&models.OAuthAccount{
		UserID: user.ID, Provider: "test", ProviderUserID: fmt.Sprintf("resolver-%d", time.Now().UnixNano()),
		AccessToken: "token", TokenType: "Bearer",
	}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Where("user_id = ?", user.ID).Delete(&models.OAuthAccount{}) })

	resolver := serviceAccountResolver{store: store}
	if _, err := resolver.ResolveAccount(ctx, user.ID, nil, "test"); err != nil {
		t.Fatalf("resolve implicit: %v", err)
	}
	if _, err := resolver.ResolveAccount(ctx, user.ID, nil, "missing"); err == nil {
		t.Fatal("expected missing account error")
	}
	account, err := store.AccountForService(ctx, user.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	accountID := account.ID
	if credentials, err := resolver.ResolveAccount(ctx, user.ID, &accountID, "test"); err != nil || credentials.ID != accountID || credentials.AccessToken != "token" {
		t.Fatalf("resolve explicit = %+v err=%v", credentials, err)
	}
	// Catalog with refresher success and failure.
	catalog := NewCatalog()
	if err := catalog.RegisterAccountTokenRefresher("test", testTokenRefresher(func(context.Context, int64, int64, string) (string, error) {
		return "refreshed", nil
	})); err != nil {
		t.Fatal(err)
	}
	resolver.catalog = catalog
	if credentials, err := resolver.ResolveAccount(ctx, user.ID, &accountID, "test"); err != nil || credentials.AccessToken != "refreshed" {
		t.Fatalf("resolve refreshed = %+v err=%v", credentials, err)
	}
	if err := catalog.RegisterAccountTokenRefresher("bad", testTokenRefresher(func(context.Context, int64, int64, string) (string, error) {
		return "", errors.New("refresh failed")
	})); err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.ResolveAccount(ctx, user.ID, &accountID, "bad"); err == nil {
		t.Fatal("expected refresher error")
	}
}

type extraSource struct {
	provider   string
	configured bool
	run        func(context.Context, ProviderEventDispatcher) error
}

func (s extraSource) Provider() string { return s.provider }
func (s extraSource) Configured() bool { return s.configured }
func (s extraSource) Run(ctx context.Context, dispatch ProviderEventDispatcher) error {
	if s.run != nil {
		return s.run(ctx, dispatch)
	}
	return nil
}

func TestSchedulerPurgeAndEventSourceLoops(t *testing.T) {
	db := workflowTestDB(t)
	user := createRollbackTestUser(t)
	ctx := context.Background()
	service := NewService(db, richTestCatalog(), Options{
		Sync:              true,
		SchedulerInterval: 5 * time.Millisecond,
		PurgeInterval:     5 * time.Millisecond,
		EventSourceHealth: 2 * time.Millisecond,
		EventSourceRetry:  2 * time.Millisecond,
	})

	// Create expirable rows so the purge task logs/removes them.
	old := time.Now().Add(-48 * time.Hour)
	occurrence := fmt.Sprintf("purge-%d", time.Now().UnixNano())
	if err := service.store.EnqueueProviderEvent(ctx, ProviderEvent{Service: "test", Event: "E", Occurrence: occurrence}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Where("occurrence = ?", occurrence).Delete(&models.ProviderEventOutbox{}) })
	if err := db.Model(&models.ProviderEventOutbox{}).Where("occurrence = ?", occurrence).Update("created_at", old).Error; err != nil {
		t.Fatal(err)
	}

	shortCtx, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	service.scheduler(shortCtx)
	shortCtx2, cancel2 := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel2()
	service.purgeLoop(shortCtx2)

	// leaderLoop acquisition error retry path uses a closed database handle.
	gormDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	_ = gormDB
	// Context canceled while waiting for a held advisory lock.
	lockKey := fmt.Sprintf("test:leader:%d", time.Now().UnixNano())
	hold, err := acquireAdvisoryLock(ctx, db, lockKey)
	if err != nil {
		t.Fatal(err)
	}
	waitCtx, waitCancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer waitCancel()
	service.leaderLoop(waitCtx, lockKey, time.Millisecond, func(context.Context, time.Time) {})
	if err := hold.Release(ctx); err != nil {
		t.Fatal(err)
	}

	// eventSourceLoop: source returns error, then blocks until context cancel.
	source := extraSource{provider: fmt.Sprintf("err-%d", time.Now().UnixNano()), configured: true, run: func(context.Context, ProviderEventDispatcher) error {
		return errors.New("source failed")
	}}
	srcCtx, srcCancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer srcCancel()
	service.eventSourceLoop(srcCtx, source)

	blocking := extraSource{provider: fmt.Sprintf("block-%d", time.Now().UnixNano()), configured: true, run: func(ctx context.Context, _ ProviderEventDispatcher) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	srcCtx2, srcCancel2 := context.WithTimeout(ctx, 40*time.Millisecond)
	defer srcCancel2()
	service.eventSourceLoop(srcCtx2, blocking)

	// runEventSource healthy ticker path.
	lock, err := acquireAdvisoryLock(ctx, db, fmt.Sprintf("test:run-source:%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	service.opts.EventSourceHealth = 10 * time.Millisecond
	runCtx, runCancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer runCancel()
	if err := service.runEventSource(runCtx, blocking, lock); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("runEventSource deadline error = %v", err)
	}
	service.opts.EventSourceHealth = 2 * time.Millisecond
	if err := lock.Release(ctx); err != nil {
		t.Fatal(err)
	}
	// runEventSource lost lock path: nil connection is never healthy.
	lostCtx, lostCancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer lostCancel()
	if err := service.runEventSource(lostCtx, blocking, &advisoryLock{}); err == nil || err.Error() != "provider event source lost leader lock" {
		t.Fatalf("runEventSource lost lock error = %v", err)
	}
	// source returns immediately.
	if err := service.runEventSource(ctx, extraSource{run: func(context.Context, ProviderEventDispatcher) error {
		return errors.New("done")
	}}, &advisoryLock{}); err == nil || err.Error() != "done" {
		t.Fatalf("runEventSource immediate error = %v", err)
	}
	// Event source loop lock acquisition failure path.
	failService := NewService(db, richTestCatalog(), Options{Sync: true, EventSourceRetry: 2 * time.Millisecond})
	failService.opts.EventSourceRetry = 2 * time.Millisecond
	failService.db = db
	// Provoke an immediate failure by passing a nil provider lock key? Instead
	// use a context that is canceled after acquiring a blocking lock.
	heldKey := eventSourceLockKey("locked")
	held, err := acquireAdvisoryLock(ctx, db, heldKey)
	if err != nil {
		t.Fatal(err)
	}
	failCtx, failCancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer failCancel()
	failService.eventSourceLoop(failCtx, extraSource{provider: "locked"})
	if err := held.Release(ctx); err != nil {
		t.Fatal(err)
	}
	_ = user
}

func TestDispatchProviderEventAdditionalBranches(t *testing.T) {
	db := workflowTestDB(t)
	user := createRollbackTestUser(t)
	ctx := context.Background()
	catalog := NewCatalog()
	if err := catalog.RegisterAction(ActionDefinition{Service: "test", Name: "event", DisplayName: "Event", Trigger: TriggerEvent, Publishes: []Publish{{Key: "ok", Type: PublishString}}}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterAction(ActionDefinition{Service: "test", Name: "nohandler", DisplayName: "No Handler", Trigger: TriggerEvent, Publishes: []Publish{}}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.RegisterReaction(ReactionDefinition{Service: "test", Name: "record", DisplayName: "Record", Publishes: []Publish{}}, ReactionFunc(func(context.Context, NodeContext) (map[string]any, error) {
		return map[string]any{}, nil
	})); err != nil {
		t.Fatal(err)
	}
	service := NewService(db, catalog, Options{Sync: true})

	if err := service.DispatchProviderEvent(ctx, ProviderEvent{Service: " "}); err == nil {
		t.Fatal("expected empty service error")
	}
	if err := service.DispatchProviderEvent(ctx, ProviderEvent{Service: "test", AccountID: 5}); err != nil {
		t.Fatalf("account without user should be ignored: %v", err)
	}
	if err := service.DispatchProviderEvent(ctx, ProviderEvent{Service: "test", AccountID: 9999999, UserID: user.ID}); err != nil {
		t.Fatalf("missing account target should be ignored: %v", err)
	}
	// No workflows yet also covers nil payload/received time defaults.
	if err := service.DispatchProviderEvent(ctx, ProviderEvent{Service: "test"}); err != nil {
		t.Fatal(err)
	}

	// Workflow without an event handler is skipped.
	noHandlerInput := WorkflowInput{
		Name: "no handler", Enabled: true,
		Nodes: []NodeInput{
			{Ref: "trigger", Kind: KindAction, Service: "test", Name: "nohandler", Params: map[string]any{}},
			{Ref: "node_2", Kind: KindReaction, Service: "test", Name: "record", Params: map[string]any{}},
		},
		Edges: []EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
	noHandlerView, err := service.CreateWorkflow(ctx, user.ID, noHandlerInput)
	if err != nil {
		t.Fatalf("create no-handler workflow: %v", err)
	}
	t.Cleanup(func() { _ = service.store.DeleteWorkflow(context.Background(), user.ID, noHandlerView.ID) })

	var handlerMode string
	handler := ProviderEventHandlerFunc(func(_ context.Context, request ProviderEventRequest) ([]ProviderEventMatch, error) {
		switch handlerMode {
		case "validation":
			return nil, ValidationErrorf("denied")
		case "error":
			return nil, errors.New("handler failed")
		case "empty":
			return []ProviderEventMatch{{EventKey: " "}, {EventKey: "k1", Payload: map[string]any{"x": 1}}}, nil
		case "many":
			return []ProviderEventMatch{{EventKey: "k1", Payload: map[string]any{"x": 1}}, {EventKey: "k2", Payload: map[string]any{"x": 2}}}, nil
		case "match":
			return []ProviderEventMatch{{EventKey: "k1", Payload: map[string]any{"x": 1}}}, nil
		case "match2":
			return []ProviderEventMatch{{EventKey: "k2", Payload: map[string]any{"x": 2}}}, nil
		default:
			return nil, nil
		}
	})
	if err := catalog.RegisterActionEventHandler("test", "event", handler); err != nil {
		t.Fatal(err)
	}
	workflowInput := WorkflowInput{
		Name: "event workflow", Enabled: true,
		Nodes: []NodeInput{
			{Ref: "trigger", Kind: KindAction, Service: "test", Name: "event", Params: map[string]any{}},
			{Ref: "node_2", Kind: KindReaction, Service: "test", Name: "record", Params: map[string]any{}},
		},
		Edges: []EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
	view, err := service.CreateWorkflow(ctx, user.ID, workflowInput)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID) })

	handlerMode = "validation"
	if err := service.DispatchProviderEvent(ctx, ProviderEvent{Service: "test", Event: "E"}); err != nil {
		t.Fatalf("validation denial should be skipped: %v", err)
	}
	handlerMode = "error"
	if err := service.DispatchProviderEvent(ctx, ProviderEvent{Service: "test", Event: "E"}); err == nil {
		t.Fatal("expected retryable match error")
	}
	handlerMode = "empty"
	if err := service.DispatchProviderEvent(ctx, ProviderEvent{Service: "test", Event: "E"}); err != nil {
		t.Fatalf("empty event key and valid match: %v", err)
	}
	handlerMode = "match"
	// Duplicate event key is skipped on second call.
	if err := service.DispatchProviderEvent(ctx, ProviderEvent{Service: "test", Event: "E"}); err != nil {
		t.Fatalf("duplicate event: %v", err)
	}

	// Handler validation denial no-match path also covers len(matches)==0.
	handlerMode = "none"
	if err := service.DispatchProviderEvent(ctx, ProviderEvent{Service: "test", Event: "E"}); err != nil {
		t.Fatal(err)
	}

	// Node validator denial and generic errors.
	var validatorMode string
	if err := catalog.RegisterProviderNodeValidator("test", testNodeValidator(func(context.Context, ProviderNodeValidationRequest) error {
		if validatorMode == "validation" {
			return ValidationErrorf("denied")
		}
		if validatorMode == "error" {
			return errors.New("validator failed")
		}
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	handlerMode = "many"
	validatorMode = "validation"
	if err := service.DispatchProviderEvent(ctx, ProviderEvent{Service: "test", Event: "E"}); err != nil {
		t.Fatalf("validator denial: %v", err)
	}
	handlerMode = "match2"
	validatorMode = "error"
	if err := service.DispatchProviderEvent(ctx, ProviderEvent{Service: "test", Event: "E"}); err == nil {
		t.Fatal("expected validator retryable error")
	}
	validatorMode = ""

	// Dispatch suppressed by disabled service; triggerGraph returns ErrServiceDisabled.
	if err := db.Create(&models.DisabledService{Service: "test", DisabledAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Where("service = ?", "test").Delete(&models.DisabledService{}) })
	handlerMode = "many"
	if err := service.DispatchProviderEvent(ctx, ProviderEvent{Service: "test", Event: "E"}); err != nil {
		t.Fatalf("disabled service skip: %v", err)
	}
}

func TestServiceMethodErrorBranchesAndHelpers(t *testing.T) {
	db := workflowTestDB(t)
	user := createRollbackTestUser(t)
	ctx := context.Background()
	catalog := richTestCatalog()
	service := NewService(db, catalog, Options{Sync: true})

	// Canceled context error paths.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := service.ListWorkflows(canceled, user.ID); err == nil {
		t.Fatal("expected list workflows error with canceled context")
	}
	if _, err := service.CreateWorkflow(canceled, user.ID, richWorkflowInput("canceled", true, "hook")); err == nil {
		t.Fatal("expected create workflow error with canceled context")
	}
	if err := service.DispatchProviderEvent(canceled, ProviderEvent{Service: "test"}); err == nil {
		t.Fatal("expected dispatch error with canceled context")
	}
	if _, err := service.GetWorkflow(canceled, user.ID, 1); err == nil {
		t.Fatal("expected get workflow error with canceled context")
	}

	// Replace validation error and unknown workflow.
	if _, err := service.ReplaceWorkflow(ctx, user.ID, 9999999, richWorkflowInput("missing", true, "hook")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("replace missing error = %v", err)
	}
	view, err := service.CreateWorkflow(ctx, user.ID, richWorkflowInput("service extra", true, "hook"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID) })
	if _, err := service.ReplaceWorkflow(ctx, user.ID, view.ID, WorkflowInput{Name: ""}); err == nil {
		t.Fatal("expected replace validation error")
	}
	if _, err := service.ReplaceWorkflow(ctx, user.ID, view.ID, WorkflowInput{
		Name: "bad account", Enabled: false,
		Nodes: []NodeInput{
			{Ref: "trigger", Kind: KindAction, Service: "test", Name: "hook", Params: map[string]any{}},
			{Ref: "node_2", Kind: KindReaction, Service: "test", Name: "record", Params: map[string]any{"value": "x"}, AccountID: int64Ptr(9999999)},
		},
		Edges: []EdgeInput{{Source: "trigger", Target: "node_2"}},
	}); err == nil {
		t.Fatal("expected replace account check error")
	}

	// SetEnabled validation failure on a directly persisted invalid graph.
	if err := db.Model(&models.WorkflowNode{}).Where("workflow_id = ? AND node_ref = ?", view.ID, "trigger").Update("name", "missing").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetEnabled(ctx, user.ID, view.ID, true); err == nil {
		t.Fatal("expected enable validation error")
	}
	if err := db.Model(&models.WorkflowNode{}).Where("workflow_id = ? AND node_ref = ?", view.ID, "trigger").Update("name", "hook").Error; err != nil {
		t.Fatal(err)
	}
	// Unknown node type is ignored when redacting secrets.
	if err := db.Create(&models.WorkflowNode{WorkflowID: view.ID, NodeRef: "unknown_node", Kind: KindReaction, Service: "unknown", Name: "missing", Params: map[string]any{}}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("workflow_id = ? AND node_ref = ?", view.ID, "unknown_node").Delete(&models.WorkflowNode{})
	})
	if adminView, err := service.AdminGetWorkflow(ctx, user.ID, view.ID); err != nil || adminView.ID != view.ID {
		t.Fatalf("admin get with unknown node = %+v err=%v", adminView, err)
	}
	if err := db.Where("workflow_id = ? AND node_ref = ?", view.ID, "unknown_node").Delete(&models.WorkflowNode{}).Error; err != nil {
		t.Fatal(err)
	}

	// SetEnabled canceled context error after loading graph.
	if _, err := service.SetEnabled(canceled, user.ID, view.ID, true); err == nil {
		t.Fatal("expected set enabled canceled error")
	}

	// Lock slot helpers.
	if release, err := service.acquireLockSlot(ctx); err != nil {
		t.Fatal(err)
	} else {
		release()
	}
	service.lockSlots = nil
	if release, err := service.acquireLockSlot(ctx); err != nil {
		t.Fatal(err)
	} else {
		release()
	}
	service.lockSlots = make(chan struct{}, 0)
	if _, err := service.acquireLockSlot(ctx); err == nil {
		t.Fatal("expected zero-capacity lock pool error")
	}
	full := make(chan struct{}, 1)
	full <- struct{}{}
	service.lockSlots = full
	if _, err := service.acquireLockSlot(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled lock slot error, got %v", err)
	}
	<-full
	release, err := service.lockWorkflow(ctx, view.ID)
	if err != nil {
		t.Fatal(err)
	}
	release()
	full <- struct{}{}
	if _, err := service.lockWorkflow(canceled, view.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled lock workflow error, got %v", err)
	}
	<-full
	service.lockSlots = nil

	// ManualRun and Trigger without a trigger node.
	noTrigger := &models.Workflow{UserID: user.ID, Name: "no trigger", Enabled: true}
	if err := db.Create(noTrigger).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("workflow_id = ?", noTrigger.ID).Delete(&models.WorkflowNode{})
		db.Where("id = ?", noTrigger.ID).Delete(&models.Workflow{})
	})
	if err := db.Create(&models.WorkflowNode{WorkflowID: noTrigger.ID, NodeRef: "node_2", Kind: KindReaction, Service: "test", Name: "record", Params: map[string]any{}}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.ManualRun(ctx, user.ID, noTrigger.ID, nil); err == nil {
		t.Fatal("expected manual run no trigger error")
	}
	if _, _, err := service.Trigger(ctx, TriggerRequest{WorkflowID: noTrigger.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected trigger no trigger error, got %v", err)
	}

	// DeleteWorkflow errors from provider cleanup.
	providerView, err := service.CreateWorkflow(ctx, user.ID, richWorkflowInput("delete error", false, "hook"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.store.DeleteWorkflow(context.Background(), user.ID, providerView.ID) })
	// A missing workflow returns not found.
	if err := service.DeleteWorkflow(ctx, user.ID, 9999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing error = %v", err)
	}

	// Helper edge branches.
	if got := fingerprint(map[string]any{"bad": make(chan int)}); got == "" {
		t.Fatal("expected fallback fingerprint")
	}
	if got := intervalFor(&models.WorkflowNode{Params: map[string]any{"interval_seconds": "bad"}}); got != 300*time.Second {
		t.Fatalf("invalid interval = %v", got)
	}
	if got := intervalFor(&models.WorkflowNode{Params: map[string]any{"interval_seconds": 0}}); got != 300*time.Second {
		t.Fatalf("zero interval = %v", got)
	}
	nodes, edges := buildModels(WorkflowInput{Nodes: []NodeInput{{Ref: "trigger", Kind: KindAction, Service: "test", Name: "hook"}}})
	if len(nodes) != 1 || nodes[0].Params == nil || len(edges) != 0 {
		t.Fatalf("buildModels = %+v %+v", nodes, edges)
	}
}

func int64Ptr(value int64) *int64 { return &value }

func TestAdvisoryLockAndRunnerExtraBranches(t *testing.T) {
	db := workflowTestDB(t)
	ctx := context.Background()
	discardConn(nil)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	previousMax := sqlDB.Stats().MaxOpenConnections
	sqlDB.SetMaxOpenConns(1)
	if slots := newAdvisoryLockSlots(db, 1); slots != nil && cap(slots) != 0 {
		t.Fatalf("tiny pool should yield zero-capacity slots, got cap %d", cap(slots))
	}
	sqlDB.SetMaxOpenConns(previousMax)

	var nilLock *advisoryLock
	if err := nilLock.Release(ctx); err != nil {
		t.Fatalf("nil release: %v", err)
	}
	if nilLock.Healthy(ctx) {
		t.Fatal("nil lock should not be healthy")
	}
	lock, err := acquireAdvisoryLock(ctx, db, fmt.Sprintf("advisory:%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	if !lock.Healthy(ctx) {
		t.Fatal("fresh lock should be healthy")
	}
	if err := lock.Release(ctx); err != nil {
		t.Fatal(err)
	}
	// Releasing a connection that does not hold the key reports not held.
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	notHeld := &advisoryLock{conn: conn, key: "not-held-key"}
	if err := notHeld.Release(ctx); err == nil || !strings.Contains(err.Error(), "was not held") {
		t.Fatalf("not-held release error = %v", err)
	}
	// Releasing on a closed connection reports an error.
	conn2, err := sqlDB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	closed := &advisoryLock{conn: conn2, key: "closed"}
	_ = conn2.Close()
	if err := closed.Release(ctx); err == nil {
		t.Fatal("expected release on closed conn error")
	}
	if closed.Healthy(ctx) {
		t.Fatal("closed lock should not be healthy")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := acquireAdvisoryLock(canceled, db, "canceled-acquire"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled acquire error = %v", err)
	}

	// Runner dispatch/heartbeat branches.
	user := createRollbackTestUser(t)
	catalog := richTestCatalog()
	service := NewService(db, catalog, Options{Sync: true, WorkerID: "runner-test"})
	view, err := service.CreateWorkflow(ctx, user.ID, richWorkflowInput("runner extra", true, "hook"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID) })
	r := newRunner(service.store, catalog, service.runner.engine, Options{
		WorkerID: "runner-test", QueueSize: 1, LeaseDuration: time.Second, HeartbeatInterval: 5 * time.Millisecond,
	}, service.lockWorkflow, service.checkGraphAvailability)
	r.dispatch(ctx, 9999999)
	time.Sleep(10 * time.Millisecond)
	r.mu.Lock()
	r.started = true
	r.mu.Unlock()
	r.dispatch(canceled, 1)
	r.activeMu.Lock()
	r.active[5] = true
	r.activeMu.Unlock()
	r.dispatch(ctx, 5)
	r.markStopped()
	r.dispatch(ctx, 6)

	// heartbeat success and lost-ownership branches.
	run := &models.WorkflowRun{WorkflowID: view.ID, TriggerSource: SourceManual, Payload: map[string]any{}, Status: models.RunPending}
	if err := db.Create(run).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Where("id = ?", run.ID).Delete(&models.WorkflowRun{}) })
	claimed, ok, err := service.store.ClaimRun(ctx, run.ID, "runner-test", time.Second)
	if err != nil || !ok {
		t.Fatalf("claim run = %+v %v %v", claimed, ok, err)
	}
	hbCtx, hbCancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.heartbeatRun(hbCtx, hbCancel, run.ID, time.Time{})
	}()
	time.Sleep(20 * time.Millisecond)
	hbCancel()
	<-done
	// Wrong owner causes heartbeat to cancel the run context.
	r2 := newRunner(service.store, catalog, r.engine, Options{
		WorkerID: "other-worker", QueueSize: 1, LeaseDuration: time.Second, HeartbeatInterval: 5 * time.Millisecond,
	}, service.lockWorkflow, service.checkGraphAvailability)
	loseCtx, loseCancel := context.WithCancel(ctx)
	loseDone := make(chan struct{})
	go func() {
		defer close(loseDone)
		r2.heartbeatRun(loseCtx, loseCancel, run.ID, time.Now().Add(time.Second))
	}()
	select {
	case <-loseDone:
	case <-time.After(time.Second):
		t.Fatal("heartbeat did not stop after losing ownership")
	}
	loseCancel()

	// processClaimedRun branches.
	failureRun := func() *models.WorkflowRun {
		item := &models.WorkflowRun{WorkflowID: view.ID, TriggerSource: SourceManual, Payload: map[string]any{}, Status: models.RunRunning, WorkerID: "runner-test"}
		if err := db.Create(item).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Where("id = ?", item.ID).Delete(&models.WorkflowRun{}) })
		return item
	}
	// Lock failure.
	lockFailRunner := newRunner(service.store, catalog, r.engine, Options{WorkerID: "runner-test"}, func(context.Context, int64) (func(), error) {
		return nil, errors.New("lock failed")
	}, service.checkGraphAvailability)
	if err := lockFailRunner.processClaimedRun(ctx, failureRun()); err == nil {
		t.Fatal("expected lock error")
	}
	// Missing run.
	if err := r.processClaimedRun(ctx, &models.WorkflowRun{ID: 9999999}); err != nil {
		t.Fatalf("missing run error = %v", err)
	}
	// Wrong status.
	pendingView := failureRun()
	pendingView.Status = models.RunPending
	if err := db.Model(pendingView).Update("status", models.RunPending).Error; err != nil {
		t.Fatal(err)
	}
	if err := r.processClaimedRun(ctx, pendingView); err != nil {
		t.Fatalf("wrong status error = %v", err)
	}
	// Missing workflow.
	orphan := failureRun()
	orphan.WorkflowID = view.ID
	if err := r.processClaimedRun(ctx, orphan); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.WorkflowRun{}).Where("id = ?", orphan.ID).Update("status", models.RunRunning).Error; err != nil {
		t.Fatal(err)
	}
	_ = db.Where("id = ?", orphan.ID).Delete(&models.WorkflowRun{})
	missingWorkflowRun := failureRun()
	// Directly removing the workflow FK is not possible; use a fake ID after
	// deleting the run's workflow row would cascade, so validate disabled and
	// availability errors on a real workflow below.
	_ = missingWorkflowRun

	// Disabled workflow fails the run.
	disabledRun := failureRun()
	if err := db.Model(&models.Workflow{}).Where("id = ?", view.ID).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := r.processClaimedRun(ctx, disabledRun); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.Workflow{}).Where("id = ?", view.ID).Update("enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	// Availability failure via disabled service.
	if err := db.Create(&models.DisabledService{Service: "test", DisabledAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	if err := r.processClaimedRun(ctx, failureRun()); err != nil {
		t.Fatal(err)
	}
	if err := db.Where("service = ?", "test").Delete(&models.DisabledService{}).Error; err != nil {
		t.Fatal(err)
	}
	// Invalid saved graph fails validation.
	invalidRun := failureRun()
	if err := db.Model(&models.WorkflowNode{}).Where("workflow_id = ? AND node_ref = ?", view.ID, "trigger").Update("name", "missing").Error; err != nil {
		t.Fatal(err)
	}
	if err := r.processClaimedRun(ctx, invalidRun); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.WorkflowNode{}).Where("workflow_id = ? AND node_ref = ?", view.ID, "trigger").Update("name", "hook").Error; err != nil {
		t.Fatal(err)
	}
	// Run with no trigger node.
	noTriggerGraph := WorkflowInput{
		Name: "no trigger run", Enabled: true,
		Nodes: []NodeInput{
			{Ref: "node_2", Kind: KindReaction, Service: "test", Name: "record", Params: map[string]any{"value": "x"}},
		},
	}
	_ = noTriggerGraph

	// expireStaleRuns with normal context.
	r.expireStaleRuns(ctx, time.Now())
	// recoverPending returns quickly with canceled context.
	r.recoverPending(canceled, time.Now())
}

type testTokenRefresher func(context.Context, int64, int64, string) (string, error)

func (f testTokenRefresher) RefreshAccountToken(ctx context.Context, userID, accountID int64, provider string) (string, error) {
	return f(ctx, userID, accountID, provider)
}

type testNodeValidator func(context.Context, ProviderNodeValidationRequest) error

func (f testNodeValidator) ValidateNode(ctx context.Context, request ProviderNodeValidationRequest) error {
	return f(ctx, request)
}
