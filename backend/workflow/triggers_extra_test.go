package workflow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/hugoschool/area/backend/models"
)

func registerRSSAction(catalog *Catalog) {
	if err := catalog.RegisterAction(ActionDefinition{
		Service: "test", Name: "rss", DisplayName: "RSS", Trigger: TriggerRSS,
		Params: []Param{
			{Key: "url", Type: ParamURL, Required: true},
			{Key: "interval_seconds", Type: ParamNumber},
		},
		Publishes: []Publish{{Key: "id", Type: PublishString}},
	}); err != nil {
		panic(err)
	}
}

func TestRSSPollingLifecycleAndBranches(t *testing.T) {
	db := workflowTestDB(t)
	user := createRollbackTestUser(t)
	catalog := richTestCatalog()
	registerRSSAction(catalog)
	ctx := context.Background()

	feed := &Feed{Title: "Feed", Items: []FeedItem{{ID: "item-1", Title: "One"}}}
	var mu sync.Mutex
	var fetchErr error
	var fetched []string
	fetcher := func(_ context.Context, feedURL string) (*Feed, error) {
		mu.Lock()
		defer mu.Unlock()
		fetched = append(fetched, feedURL)
		if fetchErr != nil {
			return nil, fetchErr
		}
		copyFeed := *feed
		copyFeed.Items = append([]FeedItem(nil), feed.Items...)
		return &copyFeed, nil
	}
	service := NewService(db, catalog, Options{Sync: true, FeedFetcher: fetcher})
	input := WorkflowInput{
		Name:    "rss polling",
		Enabled: true,
		Nodes: []NodeInput{
			{Ref: "trigger", Kind: KindAction, Service: "test", Name: "rss", Params: map[string]any{"url": "https://example.com/feed", "interval_seconds": 60}},
			{Ref: "node_2", Kind: KindReaction, Service: "test", Name: "record", Params: map[string]any{"value": "done"}},
		},
		Edges: []EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
	view, err := service.CreateWorkflow(ctx, user.ID, input)
	if err != nil {
		t.Fatalf("create rss workflow: %v", err)
	}
	t.Cleanup(func() { _ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID) })

	// Baseline poll stores the existing item without triggering a run.
	if err := service.TickRSS(ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("baseline TickRSS: %v", err)
	}
	runs, err := service.ListRuns(ctx, user.ID, view.ID, 10)
	if err != nil || len(runs) != 0 {
		t.Fatalf("baseline runs = %+v err=%v", runs, err)
	}
	state, err := service.store.TriggerState(ctx, view.ID)
	if err != nil || state == nil {
		t.Fatalf("rss state = %+v err=%v", state, err)
	}
	if initialized, _ := state.Cursor[cursorRSSInitKey].(bool); !initialized {
		t.Fatalf("rss state not initialized: %+v", state.Cursor)
	}
	if generated := stringSlice([]string{"a", "b"}); len(generated) != 2 {
		t.Fatalf("stringSlice []string = %v", generated)
	}
	if stringSlice("bad") != nil {
		t.Fatal("stringSlice string should be nil")
	}

	// New items trigger once and are retained in seen state.
	mu.Lock()
	feed.Items = append(feed.Items, FeedItem{ID: "item-2", Title: "Two"}, FeedItem{ID: "", Title: "fallback"})
	mu.Unlock()
	if err := service.TickRSS(ctx, time.Now().Add(2*time.Hour)); err != nil {
		t.Fatalf("incremental TickRSS: %v", err)
	}
	runs, err = service.ListRuns(ctx, user.ID, view.ID, 10)
	if err != nil || len(runs) != 2 {
		t.Fatalf("incremental runs = %+v err=%v", runs, err)
	}
	if len(fetched) == 0 || fetched[0] != "https://example.com/feed" {
		t.Fatalf("fetched = %v", fetched)
	}

	// Feed errors reschedule without triggering.
	mu.Lock()
	fetchErr = errors.New("feed down")
	mu.Unlock()
	if err := service.TickRSS(ctx, time.Now().Add(3*time.Hour)); err != nil {
		t.Fatalf("error TickRSS: %v", err)
	}
	state, _ = service.store.TriggerState(ctx, view.ID)
	if state.NextRunAt == nil || !state.NextRunAt.After(time.Now().Add(2*time.Hour)) {
		t.Fatalf("error state not rescheduled: %+v", state)
	}

	// Nil feed reschedules too.
	mu.Lock()
	fetchErr = nil
	mu.Unlock()
	service.opts.FeedFetcher = func(context.Context, string) (*Feed, error) { return nil, nil }
	service.triggers.feedFetcher = service.opts.FeedFetcher
	if err := service.TickRSS(ctx, time.Now().Add(4*time.Hour)); err != nil {
		t.Fatalf("nil feed TickRSS: %v", err)
	}
	// Missing fetcher reschedules.
	service.opts.FeedFetcher = nil
	service.triggers.feedFetcher = nil
	if err := service.TickRSS(ctx, time.Now().Add(5*time.Hour)); err != nil {
		t.Fatalf("no fetcher TickRSS: %v", err)
	}
	service.opts.FeedFetcher = fetcher
	service.triggers.feedFetcher = fetcher

	// Missing URL reschedules.
	nodeID := view.Nodes[0].ID
	if err := db.Model(&models.WorkflowNode{}).Where("id = ?", nodeID).Update("params", map[string]any{"url": "   ", "interval_seconds": 60}).Error; err != nil {
		t.Fatal(err)
	}
	state, _ = service.store.TriggerState(ctx, view.ID)
	state.NextRunAt = ptrTime(time.Now().Add(-time.Minute))
	if err := service.store.SaveRSSTriggerState(ctx, state); err != nil {
		t.Fatal(err)
	}
	if err := service.TickRSS(ctx, time.Now().Add(6*time.Hour)); err != nil {
		t.Fatalf("empty url TickRSS: %v", err)
	}
	// Restore URL.
	if err := db.Model(&models.WorkflowNode{}).Where("id = ?", nodeID).Update("params", map[string]any{"url": "https://example.com/feed", "interval_seconds": 60}).Error; err != nil {
		t.Fatal(err)
	}

	// Disabled service availability failure reschedules.
	if err := db.Create(&models.DisabledService{Service: "test", DisabledAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Where("service = ?", "test").Delete(&models.DisabledService{}) })
	state, _ = service.store.TriggerState(ctx, view.ID)
	state.NextRunAt = ptrTime(time.Now().Add(-time.Minute))
	if err := service.store.SaveRSSTriggerState(ctx, state); err != nil {
		t.Fatal(err)
	}
	if err := service.TickRSS(ctx, time.Now().Add(7*time.Hour)); err != nil {
		t.Fatalf("disabled service TickRSS: %v", err)
	}

	// Trigger errors are logged and the state still advances.
	if err := db.Where("service = ?", "test").Delete(&models.DisabledService{}).Error; err != nil {
		t.Fatal(err)
	}
	state, _ = service.store.TriggerState(ctx, view.ID)
	state.Cursor[cursorRSSInitKey] = true
	state.NextRunAt = ptrTime(time.Now().Add(-time.Minute))
	if err := service.store.SaveRSSTriggerState(ctx, state); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	feed.Items = append(feed.Items, FeedItem{ID: "item-3", Title: "Three"})
	mu.Unlock()
	originalTrigger := service.triggers.triggerRun
	service.triggers.triggerRun = func(context.Context, *Graph, *models.WorkflowNode, string, string, map[string]any, bool) (*models.WorkflowRun, bool, error) {
		return nil, false, errors.New("trigger exploded")
	}
	if err := service.TickRSS(ctx, time.Now().Add(8*time.Hour)); err != nil {
		t.Fatalf("trigger error TickRSS: %v", err)
	}
	service.triggers.triggerRun = func(context.Context, *Graph, *models.WorkflowNode, string, string, map[string]any, bool) (*models.WorkflowRun, bool, error) {
		return nil, false, context.Canceled
	}
	state, _ = service.store.TriggerState(ctx, view.ID)
	state.NextRunAt = ptrTime(time.Now().Add(-time.Minute))
	if err := service.store.SaveRSSTriggerState(ctx, state); err != nil {
		t.Fatal(err)
	}
	if err := service.TickRSS(ctx, time.Now().Add(9*time.Hour)); err != nil {
		t.Fatalf("canceled trigger TickRSS: %v", err)
	}
	service.triggers.triggerRun = originalTrigger

	// pollRSS direct edge cases: missing workflow, disabled workflow, missing node, unknown action.
	missingState := models.WorkflowTriggerState{WorkflowID: 99999999, NodeID: 1, Cursor: map[string]any{}}
	service.triggers.pollRSS(ctx, missingState, time.Now())

	disabledWorkflow := models.Workflow{UserID: user.ID, Name: "rss disabled", Enabled: false}
	if err := db.Create(&disabledWorkflow).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("workflow_id = ?", disabledWorkflow.ID).Delete(&models.WorkflowNode{})
		db.Where("id = ?", disabledWorkflow.ID).Delete(&models.Workflow{})
	})
	disabledNode := models.WorkflowNode{WorkflowID: disabledWorkflow.ID, NodeRef: "trigger", Kind: KindAction, Service: "test", Name: "rss", Params: map[string]any{"url": "https://example.com/feed"}}
	if err := db.Create(&disabledNode).Error; err != nil {
		t.Fatal(err)
	}
	// state with missing node on a disabled workflow and on enabled workflow
	service.triggers.pollRSS(ctx, models.WorkflowTriggerState{WorkflowID: disabledWorkflow.ID, NodeID: 99999, Cursor: map[string]any{}}, time.Now())

	disabledWorkflow.Enabled = true
	if err := db.Model(&disabledWorkflow).Update("enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	service.triggers.pollRSS(ctx, models.WorkflowTriggerState{WorkflowID: disabledWorkflow.ID, NodeID: 99999, Cursor: map[string]any{}}, time.Now())
	service.triggers.pollRSS(ctx, models.WorkflowTriggerState{WorkflowID: disabledWorkflow.ID, NodeID: disabledNode.ID, Cursor: map[string]any{}}, time.Now())

	// Unknown action / wrong trigger type deletes state.
	unknownNode := models.WorkflowNode{WorkflowID: disabledWorkflow.ID, NodeRef: "node_2", Kind: KindAction, Service: "unknown", Name: "missing", Params: map[string]any{}}
	if err := db.Create(&unknownNode).Error; err != nil {
		t.Fatal(err)
	}
	service.triggers.pollRSS(ctx, models.WorkflowTriggerState{WorkflowID: disabledWorkflow.ID, NodeID: unknownNode.ID, Cursor: map[string]any{}}, time.Now())

	// Disabled workflow returns without touching state.
	if err := db.Model(&disabledWorkflow).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	service.triggers.pollRSS(ctx, models.WorkflowTriggerState{WorkflowID: disabledWorkflow.ID, NodeID: disabledNode.ID, Cursor: map[string]any{}}, time.Now())

	// Context canceled during availability check returns without rescheduling.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	service.triggers.pollRSS(canceled, models.WorkflowTriggerState{WorkflowID: view.ID, NodeID: nodeID, Cursor: map[string]any{}}, time.Now())
}

func ptrTime(value time.Time) *time.Time { return &value }

func registerTimerTestActions(catalog *Catalog) {
	if err := catalog.RegisterAction(ActionDefinition{
		Service: timerService, Name: timerActionCron, DisplayName: "Cron timer", Trigger: TriggerTimer,
		Params:    []Param{{Key: timerParamCron, Type: ParamString, Required: true}},
		Publishes: []Publish{},
	}); err != nil {
		panic(err)
	}
}

func TestTimerTriggersAndTickTimers(t *testing.T) {
	db := workflowTestDB(t)
	user := createRollbackTestUser(t)
	catalog := richTestCatalog()
	registerTimerTestActions(catalog)
	service := NewService(db, catalog, Options{Sync: true})
	ctx := context.Background()

	view, err := service.CreateWorkflow(ctx, user.ID, richWorkflowInput("timer workflow", true, "timer"))
	if err != nil {
		t.Fatalf("create timer workflow: %v", err)
	}
	t.Cleanup(func() { _ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID) })
	state, err := service.store.TriggerState(ctx, view.ID)
	if err != nil || state == nil || state.NextRunAt == nil {
		t.Fatalf("timer state = %+v err=%v", state, err)
	}
	if payload := timerPayload(&models.WorkflowNode{Params: map[string]any{"interval_seconds": 30}}, time.Unix(0, 0)); payload["interval_seconds"] == nil {
		t.Fatalf("timer payload = %+v", payload)
	}
	if err := service.TickTimers(ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("tick timers: %v", err)
	}
	runs, err := service.ListRuns(ctx, user.ID, view.ID, 10)
	if err != nil || len(runs) == 0 || runs[0].TriggerSource != SourceTimer {
		t.Fatalf("timer runs = %+v err=%v", runs, err)
	}
	// State advanced into the future.
	state, _ = service.store.TriggerState(ctx, view.ID)
	if state == nil || state.NextRunAt == nil || !state.NextRunAt.After(time.Now()) {
		t.Fatalf("timer state not advanced: %+v", state)
	}

	// Missing node deletes state.
	if err := db.Model(&models.WorkflowTriggerState{}).Where("workflow_id = ?", view.ID).Update("node_id", view.Nodes[1].ID).Error; err != nil {
		t.Fatal(err)
	}
	// node id FK still valid but points to reaction not action; also set NextRunAt due.
	if err := db.Model(&models.WorkflowTriggerState{}).Where("workflow_id = ?", view.ID).Update("next_run_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	if err := service.TickTimers(ctx, time.Now()); err != nil {
		t.Fatalf("tick timers missing node: %v", err)
	}

	// Invalid cron schedule created directly fails and removes state.
	badWorkflow := &models.Workflow{UserID: user.ID, Name: "bad cron", Enabled: true}
	if err := db.Create(badWorkflow).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("workflow_id = ?", badWorkflow.ID).Delete(&models.WorkflowTriggerState{})
		db.Where("workflow_id = ?", badWorkflow.ID).Delete(&models.WorkflowNode{})
		db.Where("id = ?", badWorkflow.ID).Delete(&models.Workflow{})
	})
	badNode := models.WorkflowNode{WorkflowID: badWorkflow.ID, NodeRef: "trigger", Kind: KindAction, Service: timerService, Name: timerActionCron, Params: map[string]any{timerParamCron: "not a cron"}}
	if err := db.Create(&badNode).Error; err != nil {
		t.Fatal(err)
	}
	badReaction := models.WorkflowNode{WorkflowID: badWorkflow.ID, NodeRef: "node_2", Kind: KindReaction, Service: "test", Name: "record", Params: map[string]any{}}
	if err := db.Create(&badReaction).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.WorkflowTriggerState{WorkflowID: badWorkflow.ID, NodeID: badNode.ID, Cursor: map[string]any{cursorTriggerKey: TriggerTimer}, NextRunAt: ptrTime(time.Now().Add(-time.Minute))}).Error; err != nil {
		t.Fatal(err)
	}
	if err := service.TickTimers(ctx, time.Now()); err != nil {
		t.Fatalf("tick timers invalid cron: %v", err)
	}
	if state, _ := service.store.TriggerState(ctx, badWorkflow.ID); state != nil {
		t.Fatalf("invalid cron state should be removed: %+v", state)
	}
}

type fakeProviderLifecycle struct {
	mu          sync.Mutex
	syncCalls   []ProviderWebhookSyncRequest
	deleteCalls []ProviderWebhookRemoveRequest
	syncFn      func(ProviderWebhookSyncRequest) (map[string]any, error)
	deleteFn    func(ProviderWebhookRemoveRequest) error
}

func (f *fakeProviderLifecycle) SyncWebhook(_ context.Context, request ProviderWebhookSyncRequest) (map[string]any, error) {
	f.mu.Lock()
	f.syncCalls = append(f.syncCalls, request)
	fn := f.syncFn
	f.mu.Unlock()
	if fn != nil {
		return fn(request)
	}
	return map[string]any{"remote": request.Enabled}, nil
}

func (f *fakeProviderLifecycle) DeleteWebhook(_ context.Context, request ProviderWebhookRemoveRequest) error {
	f.mu.Lock()
	f.deleteCalls = append(f.deleteCalls, request)
	fn := f.deleteFn
	f.mu.Unlock()
	if fn != nil {
		return fn(request)
	}
	return nil
}

type fakeProviderReceiver struct {
	maxBody int64
	result  ProviderWebhookResult
	err     error
}

func (f fakeProviderReceiver) MaxBodyBytes() int64 { return f.maxBody }
func (f fakeProviderReceiver) Receive(context.Context, ProviderWebhookDelivery, ProviderWebhookRegistration) (ProviderWebhookResult, error) {
	return f.result, f.err
}

func providerTestCatalog(lifecycle ProviderWebhookLifecycle, receiver ProviderWebhookReceiver, handler WebhookHandler) *Catalog {
	catalog := richTestCatalog()
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	must(catalog.RegisterAction(ActionDefinition{
		Service: "prov", Name: "hook", DisplayName: "Hook", Trigger: TriggerWebhook, Publishes: []Publish{},
	}))
	must(catalog.RegisterAction(ActionDefinition{
		Service: "prov", Name: "nohandler", DisplayName: "No Handler", Trigger: TriggerWebhook, Publishes: []Publish{},
	}))
	must(catalog.RegisterActionWebhookHandler("prov", "hook", handler))
	must(catalog.RegisterProviderWebhookLifecycle("prov", lifecycle))
	must(catalog.RegisterProviderWebhookReceiver("prov", receiver))
	return catalog
}

func providerTestInput(name string, enabled bool) WorkflowInput {
	return WorkflowInput{
		Name:    name,
		Enabled: enabled,
		Nodes: []NodeInput{
			{Ref: "trigger", Kind: KindAction, Service: "prov", Name: "hook", Params: map[string]any{}},
			{Ref: "node_2", Kind: KindReaction, Service: "test", Name: "record", Params: map[string]any{"value": "ok"}},
		},
		Edges: []EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
}

func TestProviderWebhookSyncLifecycleAndCleanup(t *testing.T) {
	db := workflowTestDB(t)
	user := createRollbackTestUser(t)
	ctx := context.Background()
	account := models.OAuthAccount{UserID: user.ID, Provider: "prov", ProviderUserID: fmt.Sprintf("prov-%d", time.Now().UnixNano()), AccessToken: "prov-token", TokenType: "Bearer"}
	if err := db.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Where("id = ?", account.ID).Delete(&models.OAuthAccount{}) })
	lifecycle := &fakeProviderLifecycle{}
	receiver := fakeProviderReceiver{maxBody: 123}
	handler := WebhookFunc(func(_ context.Context, request WebhookRequest) ([]WebhookEvent, error) {
		if request.Payload["fail"] == true {
			return nil, errors.New("handler failed")
		}
		return []WebhookEvent{{EventKey: fmt.Sprintf("evt-%v", request.Payload["id"]), Payload: request.Payload}}, nil
	})
	catalog := providerTestCatalog(lifecycle, receiver, handler)
	service := NewService(db, catalog, Options{Sync: true, PublicBaseURL: "https://public.example"})
	if limit, ok := service.ProviderWebhookBodyLimit("prov"); !ok || limit != 123 {
		t.Fatalf("body limit = %d ok=%v", limit, ok)
	}
	if _, ok := service.ProviderWebhookBodyLimit("missing"); ok {
		t.Fatal("unknown provider should not have body limit")
	}
	emptyReceiver := fakeProviderReceiver{maxBody: 0}
	trimCatalog := providerTestCatalog(lifecycle, emptyReceiver, handler)
	trimService := NewService(db, trimCatalog, Options{Sync: true})
	if limit, ok := trimService.ProviderWebhookBodyLimit("prov"); !ok || limit != defaultProviderWebhookBodyLimit {
		t.Fatalf("default body limit = %d ok=%v", limit, ok)
	}

	view, err := service.CreateWorkflow(ctx, user.ID, providerTestInput("provider hook", true))
	if err != nil {
		t.Fatalf("create provider workflow: %v", err)
	}
	lifecycle.mu.Lock()
	if len(lifecycle.syncCalls) != 1 || !lifecycle.syncCalls[0].Enabled || lifecycle.syncCalls[0].URL == "" || lifecycle.syncCalls[0].Secret == "" {
		t.Fatalf("sync calls after create = %+v", lifecycle.syncCalls)
	}
	lifecycle.mu.Unlock()
	record, err := service.store.ProviderWebhook(ctx, view.ID)
	if err != nil || record == nil || record.Metadata["remote"] != true {
		t.Fatalf("provider webhook record = %+v err=%v", record, err)
	}

	// Update existing registration.
	input := providerTestInput("provider hook updated", true)
	if _, err := service.ReplaceWorkflow(ctx, user.ID, view.ID, input); err != nil {
		t.Fatalf("replace provider workflow: %v", err)
	}
	lifecycle.mu.Lock()
	if len(lifecycle.syncCalls) != 2 || lifecycle.syncCalls[1].ExistingMetadata == nil {
		t.Fatalf("sync calls after replace = %+v", lifecycle.syncCalls)
	}
	lifecycle.mu.Unlock()

	// Disabling deactivates the existing remote webhook.
	if _, err := service.SetEnabled(ctx, user.ID, view.ID, false); err != nil {
		t.Fatalf("disable provider workflow: %v", err)
	}
	lifecycle.mu.Lock()
	if len(lifecycle.syncCalls) != 3 || lifecycle.syncCalls[2].Enabled {
		t.Fatalf("sync calls after disable = %+v", lifecycle.syncCalls)
	}
	lifecycle.mu.Unlock()

	// HandleProviderWebhook while workflow disabled returns the receiver response.
	receiverResult := ProviderWebhookResult{Event: "evt", Payload: map[string]any{"id": "disabled"}, Response: &ProviderWebhookResponse{StatusCode: http.StatusAccepted, Body: map[string]any{"ok": true}}}
	// Recreate catalog with mutable receiver result via closure receiver.
	var currentResult ProviderWebhookResult
	var currentErr error
	dynamicReceiver := providerFuncReceiver{
		maxBody: 10,
		receive: func(context.Context, ProviderWebhookDelivery, ProviderWebhookRegistration) (ProviderWebhookResult, error) {
			return currentResult, currentErr
		},
	}
	service.catalog = providerTestCatalog(lifecycle, dynamicReceiver, handler)
	service.triggers.catalog = service.catalog
	currentResult = receiverResult
	response, err := service.HandleProviderWebhook(ctx, "prov", record.Token, ProviderWebhookDelivery{})
	if err != nil || response == nil || response.StatusCode != http.StatusAccepted {
		t.Fatalf("disabled handle response=%+v err=%v", response, err)
	}

	// Re-enable and handle a matching event, then a duplicate delivery.
	if _, err := service.SetEnabled(ctx, user.ID, view.ID, true); err != nil {
		t.Fatalf("enable provider workflow: %v", err)
	}
	currentResult = ProviderWebhookResult{Event: "evt", Payload: map[string]any{"id": "1"}, Response: &ProviderWebhookResponse{StatusCode: http.StatusOK}}
	response, err = service.HandleProviderWebhook(ctx, "prov", record.Token, ProviderWebhookDelivery{})
	if err != nil || response == nil {
		t.Fatalf("handle response=%+v err=%v", response, err)
	}
	runs, _ := service.ListRuns(ctx, user.ID, view.ID, 10)
	if len(runs) != 1 {
		t.Fatalf("runs after provider webhook = %d, want 1", len(runs))
	}
	if _, err := service.HandleProviderWebhook(ctx, "prov", record.Token, ProviderWebhookDelivery{}); err != nil {
		t.Fatalf("duplicate handle: %v", err)
	}

	// Disabled service causes the event trigger to be skipped but response returned.
	if err := db.Create(&models.DisabledService{Service: "prov", DisabledAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	currentResult = ProviderWebhookResult{Event: "evt", Payload: map[string]any{"id": "disabled-service"}, Response: &ProviderWebhookResponse{StatusCode: http.StatusOK}}
	if _, err := service.HandleProviderWebhook(ctx, "prov", record.Token, ProviderWebhookDelivery{}); err != nil {
		t.Fatalf("disabled service handle: %v", err)
	}
	// Remove disabled service for remaining flows.
	if err := db.Where("service = ?", "prov").Delete(&models.DisabledService{}).Error; err != nil {
		t.Fatal(err)
	}

	// Error branches of handleProviderWebhook.
	if _, err := service.HandleProviderWebhook(ctx, " ", record.Token, ProviderWebhookDelivery{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty provider error = %v", err)
	}
	if _, err := service.HandleProviderWebhook(ctx, "prov", " ", ProviderWebhookDelivery{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty token error = %v", err)
	}
	if _, err := service.HandleProviderWebhook(ctx, "missing", "token", ProviderWebhookDelivery{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing receiver error = %v", err)
	}
	if _, err := service.HandleProviderWebhook(ctx, "prov", "bad-token", ProviderWebhookDelivery{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing record error = %v", err)
	}
	currentErr = errors.New("receive failed")
	if _, err := service.HandleProviderWebhook(ctx, "prov", record.Token, ProviderWebhookDelivery{}); err == nil {
		t.Fatal("expected receiver error")
	}
	currentErr = nil
	currentResult = ProviderWebhookResult{Event: "evt", Payload: map[string]any{"id": "2"}, Response: &ProviderWebhookResponse{StatusCode: http.StatusOK}}
	// Wrong node fails validation.
	if err := db.Model(&models.WorkflowProviderWebhook{}).Where("workflow_id = ?", view.ID).Update("node_id", view.Nodes[1].ID).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.HandleProviderWebhook(ctx, "prov", record.Token, ProviderWebhookDelivery{}); err == nil {
		t.Fatal("expected missing trigger node error")
	}
	if err := db.Model(&models.WorkflowProviderWebhook{}).Where("workflow_id = ?", view.ID).Update("node_id", view.Nodes[0].ID).Error; err != nil {
		t.Fatal(err)
	}
	// Missing action webhook handler.
	if err := db.Model(&models.WorkflowNode{}).Where("id = ?", view.Nodes[0].ID).Update("name", "nohandler").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.HandleProviderWebhook(ctx, "prov", record.Token, ProviderWebhookDelivery{}); err == nil {
		t.Fatal("expected missing handler error")
	}
	if err := db.Model(&models.WorkflowNode{}).Where("id = ?", view.Nodes[0].ID).Update("name", "hook").Error; err != nil {
		t.Fatal(err)
	}
	// Handler error.
	currentResult = ProviderWebhookResult{Event: "evt", Payload: map[string]any{"fail": true, "id": "3"}, Response: &ProviderWebhookResponse{StatusCode: http.StatusOK}}
	if _, err := service.HandleProviderWebhook(ctx, "prov", record.Token, ProviderWebhookDelivery{}); err == nil {
		t.Fatal("expected handler error")
	}
	// Withdrawal of trigger node causes triggerGraph trigger validation error; skip due to missing node invalid above covered.

	// Cleanup webhooks normal path: delete error is logged but local records are removed.
	lifecycle.deleteFn = func(ProviderWebhookRemoveRequest) error { return errors.New("delete failed") }
	if err := service.CleanupProviderWebhooks(ctx, user.ID, "prov"); err != nil {
		t.Fatalf("cleanup provider webhooks: %v", err)
	}
	if _, err := service.store.ProviderWebhook(ctx, view.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected webhook record removed, got %v", err)
	}
	lifecycle.deleteFn = nil
	if err := service.CleanupProviderWebhooks(ctx, user.ID, "prov"); err != nil {
		t.Fatalf("cleanup with no records: %v", err)
	}

	// Recreate record for disabled-service cleanup and auth-delete error handling.
	recreated, err := service.ReplaceWorkflow(ctx, user.ID, view.ID, providerTestInput("provider hook 2", true))
	if err != nil {
		t.Fatalf("recreate provider hook: %v", err)
	}
	_ = recreated
	if _, err := service.store.ProviderWebhook(ctx, view.ID); err != nil {
		t.Fatalf("recreated provider webhook missing: %v", err)
	}
	lifecycle.deleteFn = func(ProviderWebhookRemoveRequest) error { return ErrProviderAuth }
	if err := service.DeleteWorkflow(ctx, user.ID, view.ID); err != nil {
		t.Fatalf("delete with provider auth error: %v", err)
	}
	if _, err := service.store.ProviderWebhook(ctx, view.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected provider webhook deleted: %v", err)
	}

	// Disabled service DeleteWorkflow path removes record without calling lifecycle.
	lifecycle.deleteFn = nil
	view2, err := service.CreateWorkflow(ctx, user.ID, providerTestInput("provider disabled service", true))
	if err != nil {
		t.Fatalf("create second provider workflow: %v", err)
	}
	view3, err := service.CreateWorkflow(ctx, user.ID, providerTestInput("provider cleanup disabled", true))
	if err != nil {
		t.Fatalf("create third provider workflow: %v", err)
	}
	if _, err := service.store.ProviderWebhook(ctx, view3.ID); err != nil {
		t.Fatalf("third provider record missing: %v", err)
	}
	if err := db.Create(&models.DisabledService{Service: "prov", DisabledAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	lifecycle.mu.Lock()
	beforeDelete := len(lifecycle.deleteCalls)
	lifecycle.mu.Unlock()
	if err := service.DeleteWorkflow(ctx, user.ID, view2.ID); err != nil {
		t.Fatalf("delete with disabled service: %v", err)
	}
	lifecycle.mu.Lock()
	if len(lifecycle.deleteCalls) != beforeDelete {
		t.Fatal("lifecycle delete should not be called for disabled service")
	}
	lifecycle.mu.Unlock()
	if err := service.CleanupProviderWebhooks(ctx, user.ID, "prov"); err != nil {
		t.Fatalf("cleanup disabled service: %v", err)
	}
	if _, err := service.store.ProviderWebhook(ctx, view3.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("disabled cleanup should delete record: %v", err)
	}
	if err := db.Where("service = ?", "prov").Delete(&models.DisabledService{}).Error; err != nil {
		t.Fatal(err)
	}
	_ = service.store.DeleteWorkflow(ctx, user.ID, view3.ID)

	// Error branches on create: lifecycle failure.
	lifecycle.syncFn = func(ProviderWebhookSyncRequest) (map[string]any, error) { return nil, errors.New("sync failed") }
	if _, err := service.CreateWorkflow(ctx, user.ID, providerTestInput("sync failure", true)); err == nil {
		t.Fatal("expected sync failure")
	}
	lifecycle.syncFn = nil
	// Missing public base URL.
	noBaseService := NewService(db, service.catalog, Options{Sync: true})
	if _, err := noBaseService.CreateWorkflow(ctx, user.ID, providerTestInput("no base", true)); err == nil {
		t.Fatal("expected missing public base URL error")
	}
	// Missing linked account.
	otherUser := createRollbackTestUser(t)
	if _, err := service.CreateWorkflow(ctx, otherUser.ID, providerTestInput("no account", true)); err == nil {
		t.Fatal("expected missing linked account error")
	}
	// Disabled service during sync directly removes the record.
	disableLifecycle := &fakeProviderLifecycle{}
	disableService := NewService(db, providerTestCatalog(disableLifecycle, fakeProviderReceiver{}, handler), Options{Sync: true, PublicBaseURL: "https://public.example"})
	disabledWorkflow := &models.Workflow{UserID: user.ID, Name: "disabled direct", Enabled: false}
	if err := db.Create(disabledWorkflow).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("workflow_id = ?", disabledWorkflow.ID).Delete(&models.WorkflowProviderWebhook{})
		db.Where("workflow_id = ?", disabledWorkflow.ID).Delete(&models.WorkflowNode{})
		db.Where("id = ?", disabledWorkflow.ID).Delete(&models.Workflow{})
	})
	disabledTrigger := models.WorkflowNode{WorkflowID: disabledWorkflow.ID, NodeRef: "trigger", Kind: KindAction, Service: "prov", Name: "hook", Params: map[string]any{}}
	if err := db.Create(&disabledTrigger).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.WorkflowProviderWebhook{WorkflowID: disabledWorkflow.ID, NodeID: disabledTrigger.ID, Provider: "prov", Token: "tok-" + fmt.Sprint(time.Now().UnixNano()), Secret: "secret", Metadata: map[string]any{}}).Error; err != nil {
		t.Fatal(err)
	}
	// Disabled workflow branch without existing record does nothing.
	noRecordWorkflow := &models.Workflow{UserID: user.ID, Name: "disabled no record", Enabled: false}
	if err := db.Create(noRecordWorkflow).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("workflow_id = ?", noRecordWorkflow.ID).Delete(&models.WorkflowNode{})
		db.Where("id = ?", noRecordWorkflow.ID).Delete(&models.Workflow{})
	})
	noRecordTrigger := models.WorkflowNode{WorkflowID: noRecordWorkflow.ID, NodeRef: "trigger", Kind: KindAction, Service: "prov", Name: "hook", Params: map[string]any{}}
	if err := db.Create(&noRecordTrigger).Error; err != nil {
		t.Fatal(err)
	}
	noRecordGraph, err := disableService.store.GetWorkflowByID(ctx, noRecordWorkflow.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := disableService.triggers.syncResources(ctx, noRecordGraph); err != nil {
		t.Fatalf("disabled workflow without record: %v", err)
	}

	// Disabled workflow with existing record deactivates via lifecycle.
	if err := disableService.store.SaveProviderWebhook(ctx, &models.WorkflowProviderWebhook{
		WorkflowID: noRecordWorkflow.ID, NodeID: noRecordTrigger.ID, Provider: "prov", Token: fmt.Sprintf("deact-%d", time.Now().UnixNano()), Secret: "s", Metadata: map[string]any{"old": true},
	}); err != nil {
		t.Fatal(err)
	}
	if err := disableService.triggers.syncResources(ctx, noRecordGraph); err != nil {
		t.Fatalf("disabled workflow deactivate: %v", err)
	}
	// Missing account during deactivation is tolerated.
	if err := db.Where("user_id = ? AND provider = ?", user.ID, "prov").Delete(&models.OAuthAccount{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := disableService.triggers.syncResources(ctx, noRecordGraph); err != nil {
		t.Fatalf("deactivate without account: %v", err)
	}
	// Missing account during enabled sync fails.
	disableService.opts.PublicBaseURL = "https://public.example"
	enabledGraph := &Graph{Workflow: models.Workflow{ID: noRecordWorkflow.ID, UserID: user.ID, Enabled: true}, Nodes: []models.WorkflowNode{noRecordTrigger}}
	if err := disableService.triggers.syncProviderWebhook(ctx, enabledGraph, &noRecordTrigger); err == nil {
		t.Fatal("expected enabled sync without account to fail")
	}
}

type providerFuncReceiver struct {
	maxBody int64
	receive func(context.Context, ProviderWebhookDelivery, ProviderWebhookRegistration) (ProviderWebhookResult, error)
}

func (f providerFuncReceiver) MaxBodyBytes() int64 { return f.maxBody }
func (f providerFuncReceiver) Receive(ctx context.Context, delivery ProviderWebhookDelivery, registration ProviderWebhookRegistration) (ProviderWebhookResult, error) {
	return f.receive(ctx, delivery, registration)
}
