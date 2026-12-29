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

func richTestCatalog() *Catalog {
	catalog := NewCatalog()
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	must(catalog.RegisterAction(ActionDefinition{
		Service: "test", Name: "hook", DisplayName: "Hook", Trigger: TriggerWebhook,
		Params: []Param{
			{Key: "secret", Type: ParamString, Secret: true},
			{Key: "plain", Type: ParamString},
		},
		Publishes: []Publish{{Key: "ok", Type: PublishString}},
	}))
	must(catalog.RegisterAction(ActionDefinition{
		Service: "test", Name: "event", DisplayName: "Event", Trigger: TriggerEvent,
		Publishes: []Publish{{Key: "ok", Type: PublishString}},
	}))
	must(catalog.RegisterAction(ActionDefinition{
		Service: "test", Name: "timer", DisplayName: "Timer", Trigger: TriggerTimer,
		Params:    []Param{{Key: "interval_seconds", Type: ParamNumber, Required: true}},
		Publishes: []Publish{{Key: "ok", Type: PublishString}},
	}))
	must(catalog.RegisterReaction(ReactionDefinition{
		Service: "test", Name: "record", DisplayName: "Record",
		Params:    []Param{{Key: "value", Type: ParamText}},
		Publishes: []Publish{{Key: "result", Type: PublishString}},
	}, ReactionFunc(func(_ context.Context, node NodeContext) (map[string]any, error) {
		return map[string]any{"result": node.Node.Params["value"]}, nil
	})))
	return catalog
}

func richWorkflowInput(name string, enabled bool, trigger string) WorkflowInput {
	params := map[string]any{"secret": "top-secret", "plain": "visible"}
	if trigger == "timer" {
		params = map[string]any{"interval_seconds": 60}
	}
	return WorkflowInput{
		Name:    name,
		Enabled: enabled,
		Nodes: []NodeInput{
			{Ref: "trigger", Kind: KindAction, Service: "test", Name: trigger, Params: params},
			{Ref: "node_2", Kind: KindReaction, Service: "test", Name: "record", Params: map[string]any{"value": "done"}},
		},
		Edges: []EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
}

func TestServiceLifecycleAdminAndRuns(t *testing.T) {
	db := workflowTestDB(t)
	user := createRollbackTestUser(t)
	other := createRollbackTestUser(t)
	catalog := richTestCatalog()
	service := NewService(db, catalog, Options{Sync: true, PublicBaseURL: "https://example.test/"})
	ctx := context.Background()

	view, err := service.CreateWorkflow(ctx, user.ID, richWorkflowInput("lifecycle", true, "hook"))
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}
	t.Cleanup(func() { _ = service.store.DeleteWorkflow(context.Background(), user.ID, view.ID) })
	if view.WebhookURL == "" {
		t.Fatal("expected webhook URL")
	}
	if got := service.Catalog(); got != catalog {
		t.Fatal("unexpected catalog")
	}
	adminView, err := service.AdminGetWorkflow(ctx, user.ID, view.ID)
	if err != nil {
		t.Fatalf("admin get workflow: %v", err)
	}
	if adminView.WebhookURL != "" || adminView.Nodes[0].Params["secret"] != "[redacted]" || adminView.Nodes[0].Params["plain"] != "visible" {
		t.Fatalf("admin view not redacted: %+v", adminView)
	}
	if _, err := service.AdminGetWorkflow(ctx, other.ID, view.ID); err == nil {
		t.Fatal("expected admin get for other user to fail")
	}

	summaries, err := service.ListWorkflows(ctx, user.ID)
	if err != nil || len(summaries) == 0 {
		t.Fatalf("list workflows: %v %v", summaries, err)
	}
	if _, err := service.GetWorkflow(ctx, user.ID, view.ID); err != nil {
		t.Fatalf("get workflow: %v", err)
	}
	if _, err := service.GetWorkflow(ctx, other.ID, view.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}

	if _, err := service.RenameWorkflow(ctx, user.ID, view.ID, " "); err == nil {
		t.Fatal("expected empty rename error")
	}
	if _, err := service.RenameWorkflow(ctx, user.ID, view.ID, strings.Repeat("x", maxWorkflowName+1)); err == nil {
		t.Fatal("expected long rename error")
	}
	if _, err := service.RenameWorkflow(ctx, other.ID, view.ID, "stolen"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected rename not found, got %v", err)
	}
	renamed, err := service.RenameWorkflow(ctx, user.ID, view.ID, "renamed")
	if err != nil || renamed.Name != "renamed" {
		t.Fatalf("rename view=%+v err=%v", renamed, err)
	}

	manual, err := service.ManualRun(ctx, user.ID, view.ID, map[string]any{"x": 1})
	if err != nil {
		t.Fatalf("manual run: %v", err)
	}
	if manual == nil || manual.Status != models.RunSucceeded {
		t.Fatalf("manual run = %+v", manual)
	}
	manualNoPayload, err := service.ManualRun(ctx, user.ID, view.ID, nil)
	if err != nil || manualNoPayload.Status != models.RunSucceeded {
		t.Fatalf("manual run without payload = %+v err=%v", manualNoPayload, err)
	}
	if _, err := service.ManualRun(ctx, other.ID, view.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected other user manual run not found, got %v", err)
	}

	triggerID := view.Nodes[0].ID
	triggered, duplicate, err := service.Trigger(ctx, TriggerRequest{
		WorkflowID: view.ID, TriggerNodeID: triggerID, Source: "custom", EventKey: "evt-1", Payload: map[string]any{"a": 1}, Dedup: true,
	})
	if err != nil || duplicate || triggered == nil || triggered.Status != models.RunSucceeded {
		t.Fatalf("trigger run=%+v duplicate=%v err=%v", triggered, duplicate, err)
	}
	_, duplicate, err = service.Trigger(ctx, TriggerRequest{
		WorkflowID: view.ID, TriggerNodeID: triggerID, Source: "custom", EventKey: "evt-1", Payload: map[string]any{"a": 1}, Dedup: true,
	})
	if err != nil || !duplicate {
		t.Fatalf("dedup trigger duplicate=%v err=%v", duplicate, err)
	}
	triggeredDefault, _, err := service.Trigger(ctx, TriggerRequest{WorkflowID: view.ID, Payload: map[string]any{"b": 2}})
	if err != nil || triggeredDefault == nil || triggeredDefault.Status != models.RunSucceeded {
		t.Fatalf("default trigger = %+v err=%v", triggeredDefault, err)
	}
	if _, _, err := service.Trigger(ctx, TriggerRequest{WorkflowID: view.ID, TriggerNodeID: 9999999}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected invalid node not found, got %v", err)
	}
	if _, _, err := service.Trigger(ctx, TriggerRequest{WorkflowID: 9999999}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected workflow not found, got %v", err)
	}

	token, ok, err := service.store.WebhookToken(ctx, view.ID)
	if err != nil || !ok || token == "" {
		t.Fatalf("webhook token=%q ok=%v err=%v", token, ok, err)
	}
	webhookRun, duplicate, err := service.TriggerWebhook(ctx, token, "hook-evt", map[string]any{"body": "x"})
	if err != nil || duplicate || webhookRun == nil {
		t.Fatalf("trigger webhook run=%+v duplicate=%v err=%v", webhookRun, duplicate, err)
	}
	if _, _, err := service.TriggerWebhook(ctx, "missing-token", "", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected missing token not found, got %v", err)
	}
	// Point the token at a non-action node so TriggerWebhook rejects it.
	if err := db.Model(&models.WorkflowWebhookToken{}).Where("workflow_id = ?", view.ID).Update("node_id", view.Nodes[1].ID).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.TriggerWebhook(ctx, token, "hook-evt", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected non-action trigger token not found, got %v", err)
	}

	runs, err := service.ListRuns(ctx, user.ID, view.ID, 0)
	if err != nil || len(runs) == 0 {
		t.Fatalf("list runs: %v %v", runs, err)
	}
	if _, err := service.ListRuns(ctx, other.ID, view.ID, 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected other list runs not found, got %v", err)
	}
	runView, err := service.GetRun(ctx, user.ID, view.ID, triggered.ID)
	if err != nil || runView == nil || len(runView.Steps) == 0 {
		t.Fatalf("get run = %+v err=%v", runView, err)
	}

	if _, err := service.SetEnabled(ctx, other.ID, view.ID, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected set enabled not found, got %v", err)
	}
	disabled, err := service.SetEnabled(ctx, user.ID, view.ID, false)
	if err != nil || disabled.Enabled {
		t.Fatalf("disable = %+v err=%v", disabled, err)
	}
	if _, _, err := service.Trigger(ctx, TriggerRequest{WorkflowID: view.ID}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("expected disabled trigger error, got %v", err)
	}
	enabled, err := service.SetEnabled(ctx, user.ID, view.ID, true)
	if err != nil || !enabled.Enabled {
		t.Fatalf("enable = %+v err=%v", enabled, err)
	}

	if err := service.DeleteWorkflow(ctx, other.ID, view.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected delete not found, got %v", err)
	}
	if err := service.DeleteWorkflow(ctx, user.ID, view.ID); err != nil {
		t.Fatalf("delete workflow: %v", err)
	}
	if _, err := service.GetWorkflow(ctx, user.ID, view.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected deleted workflow not found, got %v", err)
	}
	// Second mutation against a missing workflow fails before touching state.
	if _, err := service.SetEnabled(ctx, user.ID, view.ID, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected missing set enabled error, got %v", err)
	}
}

func TestStoreMaintenanceAccountsAndOutbox(t *testing.T) {
	db := workflowTestDB(t)
	user := createRollbackTestUser(t)
	ctx := context.Background()
	store := NewStore(db)

	// Accounts and access tokens.
	expired := time.Now().Add(-time.Hour)
	valid := models.OAuthAccount{UserID: user.ID, Provider: "svc", ProviderUserID: fmt.Sprintf("valid-%d", time.Now().UnixNano()), AccessToken: "valid-token", TokenType: "Bearer"}
	empty := models.OAuthAccount{UserID: user.ID, Provider: "empty", ProviderUserID: fmt.Sprintf("empty-%d", time.Now().UnixNano()), AccessToken: "", TokenType: "Bearer"}
	expiredAccount := models.OAuthAccount{UserID: user.ID, Provider: "expired", ProviderUserID: fmt.Sprintf("expired-%d", time.Now().UnixNano()), AccessToken: "expired-token", TokenType: "Bearer", TokenExpiry: &expired}
	for _, account := range []*models.OAuthAccount{&valid, &empty, &expiredAccount} {
		if err := db.Create(account).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Where("id = ?", account.ID).Delete(&models.OAuthAccount{}) })
	}
	if err := store.CheckAccount(ctx, user.ID, valid.ID, "svc"); err != nil {
		t.Fatalf("check account: %v", err)
	}
	if err := store.CheckAccount(ctx, user.ID, valid.ID, "other"); err == nil {
		t.Fatal("expected mismatched account error")
	}
	if account, err := store.AccountForService(ctx, user.ID, "svc"); err != nil || account.ID != valid.ID {
		t.Fatalf("account for service = %+v err=%v", account, err)
	}
	if _, err := store.AccountForService(ctx, user.ID, "missing"); err == nil {
		t.Fatal("expected missing service account error")
	}
	if token, err := store.AccessToken(ctx, user.ID, valid.ID, "svc"); err != nil || token != "valid-token" {
		t.Fatalf("access token = %q err=%v", token, err)
	}
	if _, err := store.AccessToken(ctx, user.ID, valid.ID, "other"); err == nil {
		t.Fatal("expected unlinked access token error")
	}
	if _, err := store.AccessToken(ctx, user.ID, empty.ID, "empty"); err == nil {
		t.Fatal("expected empty access token error")
	}
	if _, err := store.AccessToken(ctx, user.ID, expiredAccount.ID, "expired"); err == nil {
		t.Fatal("expected expired access token error")
	}
	id := valid.ID
	if creds, err := store.ResolveAccount(ctx, user.ID, &id, "svc"); err != nil || creds.ID != valid.ID || creds.AccessToken != "valid-token" {
		t.Fatalf("resolve explicit account = %+v err=%v", creds, err)
	}
	if creds, err := store.ResolveAccount(ctx, user.ID, nil, "svc"); err != nil || creds.ID != valid.ID {
		t.Fatalf("resolve implicit account = %+v err=%v", creds, err)
	}
	if _, err := store.ResolveAccount(ctx, user.ID, nil, "missing"); err == nil {
		t.Fatal("expected resolve missing account error")
	}

	// Workflow CRUD and webhook tokens.
	disabledWorkflow := &models.Workflow{UserID: user.ID, Name: "disabled", Enabled: false}
	graph, err := store.CreateWorkflow(ctx, disabledWorkflow, []models.WorkflowNode{
		{NodeRef: "trigger", Kind: KindAction, Service: "test", Name: "hook", Params: map[string]any{}},
		{NodeRef: "node_2", Kind: KindReaction, Service: "test", Name: "record", Params: map[string]any{}},
	}, nil)
	if err != nil || graph.Workflow.Enabled {
		t.Fatalf("create disabled workflow = %+v err=%v", graph, err)
	}
	t.Cleanup(func() { _ = store.DeleteWorkflow(context.Background(), user.ID, disabledWorkflow.ID) })
	if _, err := store.CreateWorkflow(ctx, &models.Workflow{UserID: user.ID, Name: "bad edge", Enabled: true}, nil, []EdgeSpec{{SourceRef: "a", TargetRef: "b"}}); err == nil {
		t.Fatal("expected invalid edge create error")
	}
	if err := store.UpdateName(ctx, user.ID, disabledWorkflow.ID, "renamed"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateName(ctx, user.ID, 9999999, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected update name not found, got %v", err)
	}
	if _, err := store.SetEnabled(ctx, user.ID, 9999999, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected set enabled not found, got %v", err)
	}
	if _, _, err := store.WorkflowByToken(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected token not found, got %v", err)
	}
	if token, ok, err := store.WebhookToken(ctx, disabledWorkflow.ID); err != nil || ok || token != "" {
		t.Fatalf("unexpected existing token=%q ok=%v err=%v", token, ok, err)
	}
	if record, err := store.WebhookTokenRecord(ctx, disabledWorkflow.ID); err != nil || record != nil {
		t.Fatalf("unexpected token record=%+v err=%v", record, err)
	}
	nodeID := graph.Nodes[0].ID
	token, err := store.EnsureWebhookToken(ctx, disabledWorkflow.ID, nodeID)
	if err != nil || token == "" {
		t.Fatalf("ensure token=%q err=%v", token, err)
	}
	secondNodeID := graph.Nodes[1].ID
	token2, err := store.EnsureWebhookToken(ctx, disabledWorkflow.ID, secondNodeID)
	if err != nil || token2 != token {
		t.Fatalf("reuse token=%q want %q err=%v", token2, token, err)
	}
	record, err := store.WebhookTokenRecord(ctx, disabledWorkflow.ID)
	if err != nil || record == nil || record.NodeID != secondNodeID {
		t.Fatalf("token record = %+v err=%v", record, err)
	}
	if graphByToken, byTokenRecord, err := store.WorkflowByToken(ctx, token); err != nil || graphByToken == nil || byTokenRecord == nil {
		t.Fatalf("workflow by token graph=%v record=%v err=%v", graphByToken, byTokenRecord, err)
	}
	if err := store.RestoreWebhookToken(ctx, disabledWorkflow.ID, record); err != nil {
		t.Fatal(err)
	}
	if err := store.RestoreWebhookToken(ctx, disabledWorkflow.ID, nil); err != nil || func() bool { t, ok, _ := store.WebhookToken(ctx, disabledWorkflow.ID); return ok || t != "" }() {
		t.Fatal("expected restoring nil token to delete token")
	}
	if err := store.DeleteWebhookToken(ctx, disabledWorkflow.ID); err != nil {
		t.Fatal(err)
	}

	// Trigger states and timers.
	next := time.Now().Add(-time.Minute)
	if err := store.ReplaceTriggerStates(ctx, disabledWorkflow.ID, nodeID, next); err != nil {
		t.Fatal(err)
	}
	states, err := store.TriggerStates(ctx, disabledWorkflow.ID)
	if err != nil || len(states) != 1 {
		t.Fatalf("trigger states = %+v err=%v", states, err)
	}
	if err := store.RestoreTriggerStates(ctx, disabledWorkflow.ID, states); err != nil {
		t.Fatal(err)
	}
	if err := store.RestoreTriggerStates(ctx, disabledWorkflow.ID, nil); err != nil {
		t.Fatal(err)
	}
	if state, err := store.TriggerState(ctx, disabledWorkflow.ID); err != nil || state != nil {
		t.Fatalf("expected no trigger state, got %+v err=%v", state, err)
	}
	if err := store.SaveRSSTriggerState(ctx, &models.WorkflowTriggerState{
		WorkflowID: disabledWorkflow.ID, NodeID: nodeID, Cursor: map[string]any{cursorTriggerKey: TriggerRSS, cursorRSSURLKey: "https://example.com/feed"}, NextRunAt: &next,
	}); err != nil {
		t.Fatal(err)
	}
	// SaveRSSTriggerState with nil cursor and a different node replaces previous state.
	if err := store.SaveRSSTriggerState(ctx, &models.WorkflowTriggerState{
		WorkflowID: disabledWorkflow.ID, NodeID: nodeID + 1, NextRunAt: &next,
	}); err != nil {
		t.Fatal(err)
	}
	if states, err := store.TriggerStates(ctx, disabledWorkflow.ID); err != nil || len(states) != 1 {
		t.Fatalf("expected replaced trigger states, got %+v err=%v", states, err)
	}
	if _, err := store.SetEnabled(ctx, user.ID, disabledWorkflow.ID, true); err != nil {
		t.Fatal(err)
	}
	if due, err := store.DueTimers(ctx, time.Now().Add(time.Minute), 10); err != nil || len(due) == 0 {
		t.Fatalf("due timers = %+v err=%v", due, err)
	}
	if err := store.SaveRSSTriggerState(ctx, &models.WorkflowTriggerState{
		WorkflowID: disabledWorkflow.ID, NodeID: nodeID, Cursor: map[string]any{cursorTriggerKey: TriggerRSS}, NextRunAt: &next,
	}); err != nil {
		t.Fatal(err)
	}
	if due, err := store.DueRSS(ctx, time.Now().Add(time.Minute), 10); err != nil || len(due) == 0 {
		t.Fatalf("due rss = %+v err=%v", due, err)
	}
	if err := store.AdvanceTimer(ctx, disabledWorkflow.ID, nodeID, next, time.Now(), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteTriggerStates(ctx, disabledWorkflow.ID); err != nil {
		t.Fatal(err)
	}

	// Event keys and run cleanup.
	old := time.Now().Add(-48 * time.Hour)
	if err := db.Create(&models.WorkflowEventKey{WorkflowID: disabledWorkflow.ID, NodeID: nodeID, EventKey: "old", FirstSeenAt: old}).Error; err != nil {
		t.Fatal(err)
	}
	seen, err := store.EventKeySeen(ctx, disabledWorkflow.ID, nodeID, "old")
	if err != nil || !seen {
		t.Fatalf("event key seen=%v err=%v", seen, err)
	}
	if err := store.PurgeEvents(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	run := &models.WorkflowRun{WorkflowID: disabledWorkflow.ID, TriggerSource: SourceManual, Payload: map[string]any{}, Status: models.RunSucceeded, CreatedAt: old}
	if err := db.Create(run).Error; err != nil {
		t.Fatal(err)
	}
	if err := store.PurgeRuns(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetRunByID(ctx, run.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected purged run not found, got %v", err)
	}
	runningNoLease := &models.WorkflowRun{WorkflowID: disabledWorkflow.ID, TriggerSource: SourceManual, Payload: map[string]any{}, Status: models.RunRunning}
	runningExpired := &models.WorkflowRun{WorkflowID: disabledWorkflow.ID, TriggerSource: SourceManual, Payload: map[string]any{}, Status: models.RunRunning}
	if err := db.Create(runningNoLease).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(runningExpired).Error; err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	if err := db.Model(runningExpired).Update("lease_expires_at", past).Error; err != nil {
		t.Fatal(err)
	}
	failed, err := store.FailExpiredRuns(ctx, time.Now(), time.Minute)
	if err != nil || failed < 1 {
		t.Fatalf("fail expired runs failed=%d err=%v", failed, err)
	}
	// Newly adopted running row gets a lease, so it is not expired yet.
	if _, err := store.FailExpiredRuns(ctx, time.Now(), time.Minute); err != nil {
		t.Fatal(err)
	}
	pending := &models.WorkflowRun{WorkflowID: disabledWorkflow.ID, TriggerSource: SourceManual, Payload: map[string]any{}, Status: models.RunPending, CreatedAt: old}
	if err := db.Create(pending).Error; err != nil {
		t.Fatal(err)
	}
	ids, err := store.PendingRunIDs(ctx, time.Now(), 0)
	if err != nil || len(ids) == 0 {
		t.Fatalf("pending runs = %v err=%v", ids, err)
	}
	if _, err := store.PendingRunIDs(ctx, time.Now(), 10); err != nil {
		t.Fatal(err)
	}

	// Provider webhooks.
	if _, err := store.ProviderWebhook(ctx, disabledWorkflow.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected provider webhook not found, got %v", err)
	}
	if _, err := store.ProviderWebhookByToken(ctx, "prov", "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected provider webhook by token not found, got %v", err)
	}
	pw := &models.WorkflowProviderWebhook{WorkflowID: disabledWorkflow.ID, NodeID: nodeID, Provider: "prov", Token: fmt.Sprintf("pw-%d", time.Now().UnixNano()), Secret: "s", Metadata: map[string]any{"k": "v"}}
	if err := store.SaveProviderWebhook(ctx, pw); err != nil {
		t.Fatal(err)
	}
	if got, err := store.ProviderWebhook(ctx, disabledWorkflow.ID); err != nil || got.Token != pw.Token {
		t.Fatalf("provider webhook = %+v err=%v", got, err)
	}
	if got, err := store.ProviderWebhookByToken(ctx, "prov", pw.Token); err != nil || got.WorkflowID != disabledWorkflow.ID {
		t.Fatalf("provider webhook by token = %+v err=%v", got, err)
	}
	if list, err := store.ProviderWebhooksForUser(ctx, user.ID, "prov"); err != nil || len(list) == 0 {
		t.Fatalf("provider webhooks for user = %+v err=%v", list, err)
	}
	if err := store.DeleteProviderWebhook(ctx, disabledWorkflow.ID); err != nil {
		t.Fatal(err)
	}

	// Outbox helpers.
	occurrence := fmt.Sprintf("old-%d", time.Now().UnixNano())
	if err := store.EnqueueProviderEvent(ctx, ProviderEvent{Service: "test", Event: "E", Occurrence: occurrence, Payload: map[string]any{"x": 1}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Where("occurrence = ?", occurrence).Delete(&models.ProviderEventOutbox{}) })
	var oldEvent models.ProviderEventOutbox
	if err := db.Where("service = ? AND occurrence = ?", "test", occurrence).First(&oldEvent).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&oldEvent).Update("created_at", old).Error; err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimProviderEvents(ctx, "worker-x", 0, 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	foundOld := false
	for _, event := range claimed {
		if event.ID == oldEvent.ID {
			foundOld = true
		}
	}
	if !foundOld {
		t.Fatal("expected old event to be claimed")
	}
	if renewed, err := store.RenewProviderEvents(ctx, nil, "worker-x", 0, time.Now()); err != nil || renewed != 0 {
		t.Fatalf("empty renew = %d err=%v", renewed, err)
	}
	if renewed, err := store.RenewProviderEvents(ctx, []int64{oldEvent.ID}, "worker-x", 0, time.Now()); err != nil || renewed != 1 {
		t.Fatalf("renew = %d err=%v", renewed, err)
	}
	if err := store.FailProviderEvent(ctx, oldEvent.ID, "worker-x", strings.Repeat("x", 600), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	claimed, err = store.ClaimProviderEvents(ctx, "worker-x", time.Minute, 50, time.Now().Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReleaseProviderEvent(ctx, oldEvent.ID, "worker-x", time.Now()); err != nil {
		t.Fatal(err)
	}
	claimed, err = store.ClaimProviderEvents(ctx, "worker-y", time.Minute, 50, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	foundOld = false
	for _, event := range claimed {
		if event.ID == oldEvent.ID {
			foundOld = true
		}
	}
	if !foundOld {
		t.Fatal("expected released event to be claimable")
	}
	if deleted, err := store.DeleteProviderEvent(ctx, oldEvent.ID, "wrong-worker"); err != nil || deleted {
		t.Fatalf("delete wrong worker deleted=%v err=%v", deleted, err)
	}
	if purged, err := store.PurgeProviderEvents(ctx, time.Now().Add(time.Minute)); err != nil || purged == 0 {
		t.Fatalf("purge provider events = %d err=%v", purged, err)
	}
	if outboxRetryDelay(0) != time.Second || outboxRetryDelay(1) != 2*time.Second || outboxRetryDelay(100) != 5*time.Minute {
		t.Fatalf("unexpected retry delays: %v %v %v", outboxRetryDelay(0), outboxRetryDelay(1), outboxRetryDelay(100))
	}
	if sourceRegistry(nil) != nil {
		t.Fatal("nil catalog should have no event sources")
	}
	if configuredEventSourceCount(nil) != 0 {
		t.Fatal("nil catalog should have zero configured sources")
	}
	if !sleepContext(context.Background(), time.Millisecond) {
		t.Fatal("sleepContext should complete")
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if sleepContext(canceledCtx, time.Hour) {
		t.Fatal("sleepContext should return false on canceled context")
	}
	if defaultWorkerID() == "" {
		t.Fatal("expected default worker id")
	}
	if rollbackCtx, cancel := rollbackContext(context.Background()); rollbackCtx == nil {
		t.Fatal("expected rollback context")
	} else {
		cancel()
	}
}
