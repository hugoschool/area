package workflow

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hugoschool/area/backend/models"
)

type cancelBlockingValidator struct {
	block   atomic.Bool
	started chan struct{}
}

func (v *cancelBlockingValidator) ValidateNode(ctx context.Context, request ProviderNodeValidationRequest) error {
	if !v.block.Load() || !request.Enabled {
		return nil
	}
	select {
	case v.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return ctx.Err()
}

func rollbackTestCatalog(validator ProviderNodeValidator) *Catalog {
	catalog := NewCatalog()
	if err := catalog.RegisterAction(ActionDefinition{
		Service: "test", Name: "start", DisplayName: "Start", Trigger: TriggerEvent,
		Publishes: []Publish{},
	}); err != nil {
		panic(err)
	}
	if err := catalog.RegisterReaction(ReactionDefinition{
		Service: "test", Name: "record", DisplayName: "Record",
		Publishes: []Publish{},
	}, ReactionFunc(func(context.Context, NodeContext) (map[string]any, error) {
		return map[string]any{}, nil
	})); err != nil {
		panic(err)
	}
	if validator != nil {
		if err := catalog.RegisterProviderNodeValidator("test", validator); err != nil {
			panic(err)
		}
	}
	return catalog
}

func rollbackTestInput(name string, enabled bool) WorkflowInput {
	return WorkflowInput{
		Name:    name,
		Enabled: enabled,
		Nodes: []NodeInput{
			{Ref: "trigger", Kind: KindAction, Service: "test", Name: "start", Params: map[string]any{}},
			{Ref: "node_2", Kind: KindReaction, Service: "test", Name: "record", Params: map[string]any{}},
		},
		Edges: []EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
}

func createRollbackTestUser(t *testing.T) models.User {
	t.Helper()
	db := workflowTestDB(t)
	user := models.User{
		Username:     fmt.Sprintf("rollback_%d", time.Now().UnixNano()),
		PasswordHash: "hash",
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create test user: %v", err)
	}
	t.Cleanup(func() {
		db.Where("id = ?", user.ID).Delete(&models.User{})
	})
	return user
}

func runCanceledMutation(t *testing.T, validator *cancelBlockingValidator, fn func(context.Context) error) error {
	t.Helper()
	validator.block.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- fn(ctx) }()
	select {
	case <-validator.started:
	case err := <-done:
		t.Fatalf("mutation returned before validation blocked: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for provider validation")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected canceled mutation to return an error")
		}
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("mutation did not return after cancellation")
		return nil
	}
}

func TestCreateWorkflowRollsBackWithCanceledContext(t *testing.T) {
	validator := &cancelBlockingValidator{started: make(chan struct{}, 1)}
	service := NewService(workflowTestDB(t), rollbackTestCatalog(validator), Options{Sync: true})
	user := createRollbackTestUser(t)
	name := fmt.Sprintf("canceled create %d", time.Now().UnixNano())

	_ = runCanceledMutation(t, validator, func(ctx context.Context) error {
		_, err := service.CreateWorkflow(ctx, user.ID, rollbackTestInput(name, true))
		return err
	})

	workflows, err := service.store.ListWorkflows(context.Background(), user.ID)
	if err != nil {
		t.Fatalf("list workflows: %v", err)
	}
	for _, workflow := range workflows {
		if workflow.Name == name {
			t.Fatalf("canceled workflow create was not rolled back: %+v", workflow)
		}
	}
}

func TestReplaceWorkflowRollsBackWithCanceledContext(t *testing.T) {
	validator := &cancelBlockingValidator{started: make(chan struct{}, 1)}
	service := NewService(workflowTestDB(t), rollbackTestCatalog(validator), Options{Sync: true})
	user := createRollbackTestUser(t)
	originalName := fmt.Sprintf("original %d", time.Now().UnixNano())
	view, err := service.CreateWorkflow(context.Background(), user.ID, rollbackTestInput(originalName, true))
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}
	t.Cleanup(func() {
		_ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID)
	})

	newName := fmt.Sprintf("replacement %d", time.Now().UnixNano())
	_ = runCanceledMutation(t, validator, func(ctx context.Context) error {
		_, err := service.ReplaceWorkflow(ctx, user.ID, view.ID, rollbackTestInput(newName, true))
		return err
	})

	graph, err := service.store.GetWorkflow(context.Background(), user.ID, view.ID)
	if err != nil {
		t.Fatalf("reload workflow: %v", err)
	}
	if graph.Workflow.Name != originalName {
		t.Fatalf("workflow name after replacement rollback = %q, want %q", graph.Workflow.Name, originalName)
	}
	if len(graph.Nodes) != 2 {
		t.Fatalf("expected original 2 nodes after rollback, got %d", len(graph.Nodes))
	}
}

func TestSetEnabledRollsBackWithCanceledContext(t *testing.T) {
	validator := &cancelBlockingValidator{started: make(chan struct{}, 1)}
	service := NewService(workflowTestDB(t), rollbackTestCatalog(validator), Options{Sync: true})
	user := createRollbackTestUser(t)
	name := fmt.Sprintf("enable rollback %d", time.Now().UnixNano())
	view, err := service.CreateWorkflow(context.Background(), user.ID, rollbackTestInput(name, false))
	if err != nil {
		t.Fatalf("create draft workflow: %v", err)
	}
	t.Cleanup(func() {
		_ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID)
	})

	_ = runCanceledMutation(t, validator, func(ctx context.Context) error {
		_, err := service.SetEnabled(ctx, user.ID, view.ID, true)
		return err
	})

	graph, err := service.store.GetWorkflow(context.Background(), user.ID, view.ID)
	if err != nil {
		t.Fatalf("reload workflow: %v", err)
	}
	if graph.Workflow.Enabled {
		t.Fatal("workflow remained enabled after canceled enable rollback")
	}
}

type recordingValidator struct {
	mu    sync.Mutex
	calls []ProviderNodeValidationRequest
}

func (v *recordingValidator) ValidateNode(_ context.Context, request ProviderNodeValidationRequest) error {
	v.mu.Lock()
	v.calls = append(v.calls, request)
	v.mu.Unlock()
	return nil
}

func (v *recordingValidator) snapshot() []ProviderNodeValidationRequest {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]ProviderNodeValidationRequest(nil), v.calls...)
}

func TestDisabledDraftsValidateAllSavedNodes(t *testing.T) {
	validator := &recordingValidator{}
	catalog := rollbackTestCatalog(validator)
	if err := catalog.RegisterAction(ActionDefinition{
		Service: "test", Name: "rss", DisplayName: "RSS", Trigger: TriggerRSS,
		Params:    []Param{{Key: "url", Type: ParamURL, Required: true}},
		Publishes: []Publish{},
	}); err != nil {
		t.Fatalf("register rss action: %v", err)
	}
	service := NewService(workflowTestDB(t), catalog, Options{Sync: true})
	user := createRollbackTestUser(t)

	rssInput := WorkflowInput{
		Name:    fmt.Sprintf("disabled rss draft %d", time.Now().UnixNano()),
		Enabled: false,
		Nodes: []NodeInput{
			{Ref: "trigger", Kind: KindAction, Service: "test", Name: "rss", Params: map[string]any{"url": "https://example.com/feed.xml"}},
			{Ref: "node_2", Kind: KindReaction, Service: "test", Name: "record", Params: map[string]any{}},
		},
		Edges: []EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
	rssView, err := service.CreateWorkflow(context.Background(), user.ID, rssInput)
	if err != nil {
		t.Fatalf("create disabled rss draft: %v", err)
	}
	t.Cleanup(func() { _ = service.store.DeleteWorkflow(context.Background(), user.ID, rssView.ID) })
	calls := validator.snapshot()
	if len(calls) < 2 {
		t.Fatalf("expected validator to run for disabled rss nodes, got %d calls", len(calls))
	}
	for _, call := range calls {
		if call.Enabled {
			t.Fatalf("disabled draft was validated as enabled: %+v", call)
		}
	}

	validator.mu.Lock()
	validator.calls = nil
	validator.mu.Unlock()
	reactionOnly := WorkflowInput{
		Name:    fmt.Sprintf("disabled reaction-only draft %d", time.Now().UnixNano()),
		Enabled: false,
		Nodes: []NodeInput{
			{Ref: "node_2", Kind: KindReaction, Service: "test", Name: "record", Params: map[string]any{}},
		},
	}
	reactionView, err := service.CreateWorkflow(context.Background(), user.ID, reactionOnly)
	if err != nil {
		t.Fatalf("create reaction-only draft: %v", err)
	}
	t.Cleanup(func() { _ = service.store.DeleteWorkflow(context.Background(), user.ID, reactionView.ID) })
	calls = validator.snapshot()
	if len(calls) != 1 || calls[0].Enabled || calls[0].Node.NodeRef != "node_2" {
		t.Fatalf("expected reaction-only draft node validation, got %+v", calls)
	}
}

func TestAdvisoryLockSlotsReserveConfiguredEventSources(t *testing.T) {
	db := workflowTestDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("database handle: %v", err)
	}
	previousMaxOpen := sqlDB.Stats().MaxOpenConnections
	t.Cleanup(func() { sqlDB.SetMaxOpenConns(previousMaxOpen) })

	sqlDB.SetMaxOpenConns(4)
	if got := cap(newAdvisoryLockSlots(db, 0)); got != 1 {
		t.Fatalf("cap with no event sources = %d, want 1", got)
	}
	for _, sources := range []int{1, 2} {
		slots := newAdvisoryLockSlots(db, sources)
		if slots == nil || cap(slots) != 0 {
			t.Fatalf("cap with %d configured event sources = %v, want non-nil zero capacity", sources, cap(slots))
		}
	}
	sqlDB.SetMaxOpenConns(10)
	if got := cap(newAdvisoryLockSlots(db, 2)); got != 5 {
		t.Fatalf("cap with 2 event sources on 10 connections = %d, want 5", got)
	}

	sqlDB.SetMaxOpenConns(4)
	provider := fmt.Sprintf("test-slot-source-%d", time.Now().UnixNano())
	source := &fakeEventSource{provider: provider, starts: make(chan struct{}, 1)}
	catalog := rollbackTestCatalog(nil)
	if err := catalog.RegisterProviderEventSource(source); err != nil {
		t.Fatalf("register event source: %v", err)
	}
	service := NewService(db, catalog, Options{Sync: false})
	if service.lockSlots == nil || cap(service.lockSlots) != 0 {
		t.Fatalf("service with event source on 4 connections has slots cap %v", cap(service.lockSlots))
	}
	if _, err := service.acquireLockSlot(context.Background()); err == nil {
		t.Fatal("expected workflow lock acquisition to fail fast with no available pool capacity")
	}
	syncService := NewService(db, catalog, Options{Sync: true})
	if syncService.lockSlots == nil || cap(syncService.lockSlots) != 1 {
		t.Fatalf("sync service should not reserve event sources, slots cap %v", cap(syncService.lockSlots))
	}
}
