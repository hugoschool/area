package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hugoschool/area/backend/models"
)

func outboxTestWorkflowInput(name string) WorkflowInput {
	return WorkflowInput{
		Name:    name,
		Enabled: true,
		Nodes: []NodeInput{
			{Ref: "trigger", Kind: KindAction, Service: "test", Name: "event", Params: map[string]any{}},
			{Ref: "node_2", Kind: KindReaction, Service: "test", Name: "record", Params: map[string]any{}},
		},
		Edges: []EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
}

func registerOutboxTestCatalog(catalog *Catalog, handler ProviderEventHandler, validator ProviderNodeValidator) {
	if err := catalog.RegisterAction(ActionDefinition{
		Service: "test", Name: "event", DisplayName: "Event", Trigger: TriggerEvent,
		Publishes: []Publish{{Key: "id", Type: PublishString}},
	}); err != nil {
		panic(err)
	}
	if err := catalog.RegisterReaction(ReactionDefinition{
		Service: "test", Name: "record", DisplayName: "Record", Publishes: []Publish{},
	}, ReactionFunc(func(context.Context, NodeContext) (map[string]any, error) {
		return map[string]any{}, nil
	})); err != nil {
		panic(err)
	}
	if handler != nil {
		if err := catalog.RegisterActionEventHandler("test", "event", handler); err != nil {
			panic(err)
		}
	}
	if validator != nil {
		if err := catalog.RegisterProviderNodeValidator("test", validator); err != nil {
			panic(err)
		}
	}
}

func TestProviderEventOutboxDurableBurst(t *testing.T) {
	db := workflowTestDB(t)
	prefix := fmt.Sprintf("outbox-%d-", time.Now().UnixNano())
	processed := make(chan string, 32)
	gate := make(chan struct{})
	firstStarted := make(chan struct{}, 1)
	var firstSeen atomic.Bool
	handler := ProviderEventHandlerFunc(func(ctx context.Context, request ProviderEventRequest) ([]ProviderEventMatch, error) {
		id, _ := request.Payload["id"].(string)
		if firstSeen.CompareAndSwap(false, true) {
			select {
			case firstStarted <- struct{}{}:
			default:
			}
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		processed <- id
		return []ProviderEventMatch{{
			EventKey: "test:event:" + id,
			Payload:  map[string]any{"id": id},
		}}, nil
	})
	catalog := NewCatalog()
	registerOutboxTestCatalog(catalog, handler, nil)
	service := NewService(db, catalog, Options{
		Sync:                false,
		Workers:             1,
		OutboxInterval:      10 * time.Millisecond,
		OutboxBatchSize:     3,
		OutboxLeaseDuration: time.Second,
	})
	user := createRollbackTestUser(t)
	view, err := service.CreateWorkflow(context.Background(), user.ID, outboxTestWorkflowInput("outbox burst "+prefix))
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}
	t.Cleanup(func() {
		_ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID)
		db.Where("occurrence LIKE ?", prefix+"%").Delete(&models.ProviderEventOutbox{})
	})

	const beforeStart = 8
	const afterStart = 12
	total := beforeStart + afterStart
	for i := 0; i < beforeStart; i++ {
		id := fmt.Sprintf("%s%02d", prefix, i)
		if err := service.EnqueueProviderEvent(context.Background(), ProviderEvent{
			Service: "test", Event: "EVENT", Occurrence: id, Payload: map[string]any{"id": id},
		}); err != nil {
			t.Fatalf("enqueue before start: %v", err)
		}
	}
	var stored int64
	if err := db.Model(&models.ProviderEventOutbox{}).Where("occurrence LIKE ?", prefix+"%").Count(&stored).Error; err != nil {
		t.Fatalf("count outbox: %v", err)
	}
	if stored != beforeStart {
		t.Fatalf("queued events before start = %d, want %d", stored, beforeStart)
	}

	ctx, cancel := context.WithCancel(context.Background())
	service.Start(ctx)
	defer service.Stop()

	select {
	case <-firstStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("outbox worker did not begin dispatch")
	}
	started := time.Now()
	for i := beforeStart; i < total; i++ {
		id := fmt.Sprintf("%s%02d", prefix, i)
		if err := service.EnqueueProviderEvent(context.Background(), ProviderEvent{
			Service: "test", Event: "EVENT", Occurrence: id, Payload: map[string]any{"id": id},
		}); err != nil {
			t.Fatalf("enqueue during blocked dispatch: %v", err)
		}
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("enqueue blocked on slow downstream dispatch for %s", elapsed)
	}
	close(gate)

	seen := make(map[string]bool, total)
	deadline := time.After(10 * time.Second)
	for len(seen) < total {
		select {
		case id := <-processed:
			if seen[id] {
				t.Fatalf("duplicate outbox dispatch for %q", id)
			}
			seen[id] = true
		case <-deadline:
			t.Fatalf("timed out waiting for outbox dispatch: got %d/%d", len(seen), total)
		}
	}
	deadline = time.After(5 * time.Second)
	for {
		if err := db.Model(&models.ProviderEventOutbox{}).Where("occurrence LIKE ?", prefix+"%").Count(&stored).Error; err != nil {
			t.Fatalf("count outbox after dispatch: %v", err)
		}
		if stored == 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("%d outbox rows remained after dispatch", stored)
		case <-time.After(20 * time.Millisecond):
		}
	}
	cancel()
}

func TestProviderEventOutboxRecoversExpiredLease(t *testing.T) {
	db := workflowTestDB(t)
	prefix := fmt.Sprintf("outbox-lease-%d-", time.Now().UnixNano())
	processed := make(chan string, 1)
	catalog := NewCatalog()
	registerOutboxTestCatalog(catalog, ProviderEventHandlerFunc(func(_ context.Context, request ProviderEventRequest) ([]ProviderEventMatch, error) {
		id, _ := request.Payload["id"].(string)
		processed <- id
		return []ProviderEventMatch{{EventKey: "test:event:" + id, Payload: map[string]any{"id": id}}}, nil
	}), nil)
	service := NewService(db, catalog, Options{
		Sync:                false,
		Workers:             1,
		WorkerID:            "live-worker",
		OutboxInterval:      10 * time.Millisecond,
		OutboxLeaseDuration: 50 * time.Millisecond,
		OutboxBatchSize:     5,
	})
	user := createRollbackTestUser(t)
	view, err := service.CreateWorkflow(context.Background(), user.ID, outboxTestWorkflowInput("outbox lease "+prefix))
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}
	t.Cleanup(func() {
		_ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID)
		db.Where("occurrence LIKE ?", prefix+"%").Delete(&models.ProviderEventOutbox{})
	})
	id := prefix + "1"
	if err := service.EnqueueProviderEvent(context.Background(), ProviderEvent{
		Service: "test", Event: "EVENT", Occurrence: id, Payload: map[string]any{"id": id},
	}); err != nil {
		t.Fatalf("enqueue event: %v", err)
	}
	claimed, err := service.store.ClaimProviderEvents(context.Background(), "dead-worker", 40*time.Millisecond, 1, time.Now())
	if err != nil {
		t.Fatalf("claim event: %v", err)
	}
	if len(claimed) != 1 {
		t.Fatalf("expected one claimed event, got %d", len(claimed))
	}
	time.Sleep(60 * time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	service.Start(ctx)
	defer service.Stop()
	select {
	case got := <-processed:
		if got != id {
			t.Fatalf("processed id = %q, want %q", got, id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("expired outbox lease was not recovered")
	}
	cancel()
}

type dedupCountingValidator struct {
	calls atomic.Int32
}

func (v *dedupCountingValidator) ValidateNode(context.Context, ProviderNodeValidationRequest) error {
	v.calls.Add(1)
	return nil
}

func TestDispatchProviderEventSkipsValidationForDuplicateEventKey(t *testing.T) {
	db := workflowTestDB(t)
	validator := &dedupCountingValidator{}
	handler := ProviderEventHandlerFunc(func(_ context.Context, request ProviderEventRequest) ([]ProviderEventMatch, error) {
		id, _ := request.Payload["id"].(string)
		return []ProviderEventMatch{{
			EventKey: "test:dedup:" + id,
			Payload:  map[string]any{"id": id},
		}}, nil
	})
	catalog := NewCatalog()
	registerOutboxTestCatalog(catalog, handler, validator)
	service := NewService(db, catalog, Options{Sync: true})
	user := createRollbackTestUser(t)
	view, err := service.CreateWorkflow(context.Background(), user.ID, outboxTestWorkflowInput(fmt.Sprintf("dedup validation %d", time.Now().UnixNano())))
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}
	t.Cleanup(func() {
		_ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID)
	})
	validator.calls.Store(0)
	event := ProviderEvent{
		Service: "test",
		Event:   "EVENT",
		Payload: map[string]any{"id": "same"},
	}
	if err := service.DispatchProviderEvent(context.Background(), event); err != nil {
		t.Fatalf("first dispatch: %v", err)
	}
	if got := validator.calls.Load(); got != 1 {
		t.Fatalf("validator calls after first dispatch = %d, want 1", got)
	}
	if err := service.DispatchProviderEvent(context.Background(), event); err != nil {
		t.Fatalf("duplicate dispatch: %v", err)
	}
	if got := validator.calls.Load(); got != 1 {
		t.Fatalf("duplicate event triggered provider validation again: calls = %d", got)
	}
	runs, err := service.ListRuns(context.Background(), user.ID, view.ID, 10)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected one run after duplicate dispatch, got %d", len(runs))
	}
}

func TestProviderEventOutboxHeartbeatRenewsWholeBatchDuringSlowDispatch(t *testing.T) {
	db := workflowTestDB(t)
	prefix := fmt.Sprintf("outbox-heartbeat-%d-", time.Now().UnixNano())
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseDispatch := func() { releaseOnce.Do(func() { close(release) }) }
	var blocked atomic.Bool
	var calls atomic.Int32
	handler := ProviderEventHandlerFunc(func(ctx context.Context, request ProviderEventRequest) ([]ProviderEventMatch, error) {
		calls.Add(1)
		if blocked.CompareAndSwap(false, true) {
			started <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		id, _ := request.Payload["id"].(string)
		return []ProviderEventMatch{{
			EventKey: "test:heartbeat:" + id,
			Payload:  map[string]any{"id": id},
		}}, nil
	})
	catalog := NewCatalog()
	registerOutboxTestCatalog(catalog, handler, nil)
	service := NewService(db, catalog, Options{
		Sync:                false,
		Workers:             1,
		WorkerID:            "heartbeat-owner",
		OutboxInterval:      10 * time.Millisecond,
		OutboxLeaseDuration: 180 * time.Millisecond,
		OutboxBatchSize:     5,
	})
	user := createRollbackTestUser(t)
	view, err := service.CreateWorkflow(context.Background(), user.ID, outboxTestWorkflowInput("outbox heartbeat "+prefix))
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}
	t.Cleanup(func() {
		_ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID)
		db.Where("occurrence LIKE ?", prefix+"%").Delete(&models.ProviderEventOutbox{})
	})
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("%s%02d", prefix, i)
		if err := service.EnqueueProviderEvent(context.Background(), ProviderEvent{
			Service: "test", Event: "EVENT", Occurrence: id, Payload: map[string]any{"id": id},
		}); err != nil {
			t.Fatalf("enqueue event: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	service.Start(ctx)
	defer func() {
		releaseDispatch()
		cancel()
		service.Stop()
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("slow handler did not start")
	}
	time.Sleep(320 * time.Millisecond) // clearly longer than the 180ms lease
	claimed, err := service.store.ClaimProviderEvents(context.Background(), "other-worker", 180*time.Millisecond, 10, time.Now())
	if err != nil {
		t.Fatalf("claim during slow dispatch: %v", err)
	}
	if len(claimed) != 0 {
		t.Fatalf("another worker claimed %d rows despite lease heartbeat: %+v", len(claimed), claimed)
	}
	releaseDispatch()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var remaining int64
		if err := db.Model(&models.ProviderEventOutbox{}).Where("occurrence LIKE ?", prefix+"%").Count(&remaining).Error; err != nil {
			t.Fatalf("count outbox rows: %v", err)
		}
		if remaining == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d outbox rows remained after slow dispatch", remaining)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("handler calls = %d, want 3", got)
	}
}

func TestProviderEventOutboxDeleteAndRenewRequireOwnership(t *testing.T) {
	db := workflowTestDB(t)
	prefix := fmt.Sprintf("outbox-owner-%d-", time.Now().UnixNano())
	store := NewStore(db)
	id := prefix + "1"
	if err := store.EnqueueProviderEvent(context.Background(), ProviderEvent{
		Service: "test", Event: "EVENT", Occurrence: id, Payload: map[string]any{"id": "1"},
	}); err != nil {
		t.Fatalf("enqueue event: %v", err)
	}
	t.Cleanup(func() {
		db.Where("occurrence LIKE ?", prefix+"%").Delete(&models.ProviderEventOutbox{})
	})
	claimed, err := store.ClaimProviderEvents(context.Background(), "worker-a", time.Minute, 1, time.Now())
	if err != nil {
		t.Fatalf("claim event: %v", err)
	}
	if len(claimed) != 1 || claimed[0].Occurrence != id {
		t.Fatalf("unexpected claimed events: %+v", claimed)
	}
	recordID := claimed[0].ID
	renewed, err := store.RenewProviderEvents(context.Background(), []int64{recordID}, "worker-b", time.Minute, time.Now())
	if err != nil || renewed != 0 {
		t.Fatalf("non-owner renew = %d, %v; want 0, nil", renewed, err)
	}
	deleted, err := store.DeleteProviderEvent(context.Background(), recordID, "worker-b")
	if err != nil || deleted {
		t.Fatalf("non-owner delete = %v, %v; want false, nil", deleted, err)
	}
	var count int64
	if err := db.Model(&models.ProviderEventOutbox{}).Where("id = ?", recordID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("row after non-owner delete count=%d err=%v", count, err)
	}
	renewed, err = store.RenewProviderEvents(context.Background(), []int64{recordID}, "worker-a", time.Minute, time.Now())
	if err != nil || renewed != 1 {
		t.Fatalf("owner renew = %d, %v; want 1, nil", renewed, err)
	}
	deleted, err = store.DeleteProviderEvent(context.Background(), recordID, "worker-a")
	if err != nil || !deleted {
		t.Fatalf("owner delete = %v, %v; want true, nil", deleted, err)
	}
	if err := db.Model(&models.ProviderEventOutbox{}).Where("id = ?", recordID).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("row after owner delete count=%d err=%v", count, err)
	}
}

func TestDispatchProviderEventClassifiesHandlerOutcomes(t *testing.T) {
	db := workflowTestDB(t)
	handler := ProviderEventHandlerFunc(func(_ context.Context, request ProviderEventRequest) ([]ProviderEventMatch, error) {
		id, _ := request.Payload["id"].(string)
		if request.Payload["mode"] == "unmatched" {
			return nil, nil
		}
		if request.Payload["mode"] == "denied" {
			return nil, ValidationErrorf("denied by provider")
		}
		if request.Payload["mode"] == "transient" {
			return nil, errors.New("temporary match failure")
		}
		return []ProviderEventMatch{{
			EventKey: "test:classify:" + id,
			Payload:  map[string]any{"id": id},
		}}, nil
	})
	catalog := NewCatalog()
	registerOutboxTestCatalog(catalog, handler, nil)
	service := NewService(db, catalog, Options{Sync: true})
	user := createRollbackTestUser(t)
	view, err := service.CreateWorkflow(context.Background(), user.ID, outboxTestWorkflowInput(fmt.Sprintf("classify handler %d", time.Now().UnixNano())))
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}
	t.Cleanup(func() { _ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID) })

	dispatch := func(id, mode string) error {
		return service.DispatchProviderEvent(context.Background(), ProviderEvent{
			Service: "test", Event: "EVENT", Payload: map[string]any{"id": id, "mode": mode},
		})
	}
	if err := dispatch("1", "unmatched"); err != nil {
		t.Fatalf("unmatched event should be a permanent skip, got %v", err)
	}
	if err := dispatch("2", "denied"); err != nil {
		t.Fatalf("validation-denied match should be a permanent skip, got %v", err)
	}
	err = dispatch("3", "transient")
	if err == nil || !strings.Contains(err.Error(), "temporary match failure") || !strings.Contains(err.Error(), "retryable") {
		t.Fatalf("transient match error = %v, want retryable error", err)
	}
	if err := dispatch("4", "normal"); err != nil {
		t.Fatalf("normal dispatch: %v", err)
	}
	if _, err := service.SetEnabled(context.Background(), user.ID, view.ID, false); err != nil {
		t.Fatalf("disable workflow: %v", err)
	}
	if err := dispatch("5", "normal"); err != nil {
		t.Fatalf("disabled workflow should be a permanent skip, got %v", err)
	}
}

type mutableTestValidator struct {
	mu  sync.Mutex
	err error
}

func (v *mutableTestValidator) set(err error) {
	v.mu.Lock()
	v.err = err
	v.mu.Unlock()
}

func (v *mutableTestValidator) ValidateNode(context.Context, ProviderNodeValidationRequest) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.err
}

func TestDispatchProviderEventClassifiesValidatorOutcomes(t *testing.T) {
	db := workflowTestDB(t)
	validator := &mutableTestValidator{}
	handler := ProviderEventHandlerFunc(func(_ context.Context, request ProviderEventRequest) ([]ProviderEventMatch, error) {
		id, _ := request.Payload["id"].(string)
		return []ProviderEventMatch{{
			EventKey: "test:validator:" + id,
			Payload:  map[string]any{"id": id},
		}}, nil
	})
	catalog := NewCatalog()
	registerOutboxTestCatalog(catalog, handler, validator)
	service := NewService(db, catalog, Options{Sync: true})
	user := createRollbackTestUser(t)
	view, err := service.CreateWorkflow(context.Background(), user.ID, outboxTestWorkflowInput(fmt.Sprintf("classify validator %d", time.Now().UnixNano())))
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}
	t.Cleanup(func() { _ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID) })

	dispatch := func(id string) error {
		return service.DispatchProviderEvent(context.Background(), ProviderEvent{
			Service: "test", Event: "EVENT", Payload: map[string]any{"id": id},
		})
	}
	validator.set(ValidationErrorf("provider access denied"))
	if err := dispatch("1"); err != nil {
		t.Fatalf("validation denial should be permanent skip, got %v", err)
	}
	validator.set(errors.New("temporary validation backend failure"))
	err = dispatch("2")
	if err == nil || !strings.Contains(err.Error(), "temporary validation backend failure") {
		t.Fatalf("transient validator error = %v, want retryable error", err)
	}
	validator.set(nil)
	if err := dispatch("3"); err != nil {
		t.Fatalf("valid dispatch: %v", err)
	}
	runs, err := service.ListRuns(context.Background(), user.ID, view.ID, 10)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs after classified dispatch = %d, want 1", len(runs))
	}
}

func TestDispatchProviderEventSkipsDisabledServiceAndUser(t *testing.T) {
	db := workflowTestDB(t)
	catalog := NewCatalog()
	registerOutboxTestCatalog(catalog, ProviderEventHandlerFunc(func(_ context.Context, request ProviderEventRequest) ([]ProviderEventMatch, error) {
		id, _ := request.Payload["id"].(string)
		return []ProviderEventMatch{{EventKey: "test:disabled:" + id, Payload: map[string]any{"id": id}}}, nil
	}), nil)
	service := NewService(db, catalog, Options{Sync: true})

	t.Run("disabled service is a permanent skip", func(t *testing.T) {
		user := createRollbackTestUser(t)
		view, err := service.CreateWorkflow(context.Background(), user.ID, outboxTestWorkflowInput(fmt.Sprintf("disabled service %d", time.Now().UnixNano())))
		if err != nil {
			t.Fatalf("create workflow: %v", err)
		}
		t.Cleanup(func() { _ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID) })
		if err := db.Where("service = ?", "test").Delete(&models.DisabledService{}).Error; err != nil {
			t.Fatalf("clear disabled service: %v", err)
		}
		t.Cleanup(func() { db.Where("service = ?", "test").Delete(&models.DisabledService{}) })
		if err := db.Create(&models.DisabledService{Service: "test", DisabledAt: time.Now().UTC()}).Error; err != nil {
			t.Fatalf("disable test service: %v", err)
		}
		if err := service.DispatchProviderEvent(context.Background(), ProviderEvent{
			Service: "test", Event: "EVENT", Payload: map[string]any{"id": "disabled-service"},
		}); err != nil {
			t.Fatalf("disabled service event should be skipped, got %v", err)
		}
		runs, err := service.ListRuns(context.Background(), user.ID, view.ID, 10)
		if err != nil {
			t.Fatalf("list runs: %v", err)
		}
		if len(runs) != 0 {
			t.Fatalf("disabled service created %d runs", len(runs))
		}
	})

	t.Run("disabled user is a permanent skip", func(t *testing.T) {
		user := createRollbackTestUser(t)
		view, err := service.CreateWorkflow(context.Background(), user.ID, outboxTestWorkflowInput(fmt.Sprintf("disabled user %d", time.Now().UnixNano())))
		if err != nil {
			t.Fatalf("create workflow: %v", err)
		}
		t.Cleanup(func() { _ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID) })
		if err := db.Model(&models.User{}).Where("id = ?", user.ID).Update("disabled", true).Error; err != nil {
			t.Fatalf("disable user: %v", err)
		}
		if err := service.DispatchProviderEvent(context.Background(), ProviderEvent{
			Service: "test", Event: "EVENT", Payload: map[string]any{"id": "disabled-user"},
		}); err != nil {
			t.Fatalf("disabled user event should be skipped, got %v", err)
		}
		runs, err := service.ListRuns(context.Background(), user.ID, view.ID, 10)
		if err != nil {
			t.Fatalf("list runs: %v", err)
		}
		if len(runs) != 0 {
			t.Fatalf("disabled user created %d runs", len(runs))
		}
	})
}

func TestProviderEventOutboxRetriesTransientFailure(t *testing.T) {
	db := workflowTestDB(t)
	prefix := fmt.Sprintf("outbox-retry-%d-", time.Now().UnixNano())
	var calls atomic.Int32
	catalog := NewCatalog()
	registerOutboxTestCatalog(catalog, ProviderEventHandlerFunc(func(_ context.Context, request ProviderEventRequest) ([]ProviderEventMatch, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("temporary dispatch failure")
		}
		id, _ := request.Payload["id"].(string)
		return []ProviderEventMatch{{
			EventKey: "test:retry:" + id,
			Payload:  map[string]any{"id": id},
		}}, nil
	}), nil)
	service := NewService(db, catalog, Options{
		Sync:                false,
		Workers:             1,
		OutboxInterval:      10 * time.Millisecond,
		OutboxLeaseDuration: time.Second,
		OutboxBatchSize:     5,
	})
	user := createRollbackTestUser(t)
	view, err := service.CreateWorkflow(context.Background(), user.ID, outboxTestWorkflowInput("retry transient "+prefix))
	if err != nil {
		t.Fatalf("create transient workflow: %v", err)
	}
	t.Cleanup(func() {
		_ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID)
		db.Where("occurrence LIKE ?", prefix+"%").Delete(&models.ProviderEventOutbox{})
	})
	eventID := prefix + "transient"
	if err := service.EnqueueProviderEvent(context.Background(), ProviderEvent{
		Service: "test", Event: "EVENT", Occurrence: eventID, Payload: map[string]any{"id": eventID},
	}); err != nil {
		t.Fatalf("enqueue transient event: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	service.Start(ctx)
	defer func() {
		cancel()
		service.Stop()
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var count int64
		if err := db.Model(&models.ProviderEventOutbox{}).Where("occurrence = ?", eventID).Count(&count).Error; err != nil {
			t.Fatalf("count transient outbox row: %v", err)
		}
		if count == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("transient outbox failure was not retried to success")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("transient handler calls = %d, want 2", got)
	}
}

func TestProviderEventOutboxDeletesPermanentValidationSkip(t *testing.T) {
	db := workflowTestDB(t)
	prefix := fmt.Sprintf("outbox-permanent-%d-", time.Now().UnixNano())
	var calls atomic.Int32
	catalog := NewCatalog()
	registerOutboxTestCatalog(catalog, ProviderEventHandlerFunc(func(context.Context, ProviderEventRequest) ([]ProviderEventMatch, error) {
		calls.Add(1)
		return nil, ValidationErrorf("permanently denied")
	}), nil)
	service := NewService(db, catalog, Options{
		Sync:                false,
		Workers:             1,
		OutboxInterval:      10 * time.Millisecond,
		OutboxLeaseDuration: time.Second,
		OutboxBatchSize:     5,
	})
	user := createRollbackTestUser(t)
	view, err := service.CreateWorkflow(context.Background(), user.ID, outboxTestWorkflowInput("permanent skip "+prefix))
	if err != nil {
		t.Fatalf("create permanent workflow: %v", err)
	}
	t.Cleanup(func() {
		_ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID)
		db.Where("occurrence LIKE ?", prefix+"%").Delete(&models.ProviderEventOutbox{})
	})
	eventID := prefix + "permanent"
	if err := service.EnqueueProviderEvent(context.Background(), ProviderEvent{
		Service: "test", Event: "EVENT", Occurrence: eventID, Payload: map[string]any{"id": eventID},
	}); err != nil {
		t.Fatalf("enqueue permanent event: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	service.Start(ctx)
	defer func() {
		cancel()
		service.Stop()
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		var count int64
		if err := db.Model(&models.ProviderEventOutbox{}).Where("occurrence = ?", eventID).Count(&count).Error; err != nil {
			t.Fatalf("count permanent outbox row: %v", err)
		}
		if count == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("permanent skip was not deleted from outbox")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("permanent skip handler calls = %d, want 1", got)
	}
}

func TestNotifyProviderAccountUnlinkedInvokesHook(t *testing.T) {
	catalog := NewCatalog()
	var gotUserID int64
	if err := catalog.RegisterAccountUnlinkHook("test", AccountUnlinkHookFunc(func(userID int64) {
		gotUserID = userID
	})); err != nil {
		t.Fatalf("register hook: %v", err)
	}
	service := &Service{catalog: catalog}
	service.NotifyProviderAccountUnlinked(42, "test")
	if gotUserID != 42 {
		t.Fatalf("hook userID = %d, want 42", gotUserID)
	}
	service.NotifyProviderAccountUnlinked(42, "missing")
	service.NotifyProviderAccountUnlinked(0, "test")
}
