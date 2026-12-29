package workflow

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/hugoschool/area/backend/models"
)

func TestDispatchTargetedProviderEventOnlyReachesOwner(t *testing.T) {
	db := workflowTestDB(t)
	handler := ProviderEventHandlerFunc(func(_ context.Context, request ProviderEventRequest) ([]ProviderEventMatch, error) {
		return []ProviderEventMatch{{
			EventKey: "test:target:" + request.Occurrence,
			Payload:  request.Payload,
		}}, nil
	})
	catalog := NewCatalog()
	registerOutboxTestCatalog(catalog, handler, nil)
	service := NewService(db, catalog, Options{Sync: true, Workers: 1})
	owner := createRollbackTestUser(t)
	other := createRollbackTestUser(t)
	name := fmt.Sprintf("targeted event %d", time.Now().UnixNano())
	view, err := service.CreateWorkflow(context.Background(), owner.ID, outboxTestWorkflowInput(name))
	if err != nil {
		t.Fatalf("create workflow: %v", err)
	}
	t.Cleanup(func() {
		_ = service.store.DeleteWorkflow(context.Background(), owner.ID, view.ID)
		db.Where("event_key LIKE ?", "test:target:%").Delete(&models.WorkflowEventKey{})
	})

	occurrence := fmt.Sprintf("occurrence-%d", time.Now().UnixNano())
	if err := service.DispatchProviderEvent(context.Background(), ProviderEvent{
		Service: "test", Event: "EVENT", Occurrence: occurrence,
		Payload: map[string]any{"id": occurrence}, UserID: other.ID,
	}); err != nil {
		t.Fatalf("dispatch other user: %v", err)
	}
	var count int64
	if err := db.Model(&models.WorkflowRun{}).Where("workflow_id = ?", view.ID).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("event targeted at another user created %d runs", count)
	}
	if err := service.DispatchProviderEvent(context.Background(), ProviderEvent{
		Service: "test", Event: "EVENT", Occurrence: occurrence,
		Payload: map[string]any{"id": occurrence}, UserID: owner.ID,
	}); err != nil {
		t.Fatalf("dispatch owner: %v", err)
	}
	if err := db.Model(&models.WorkflowRun{}).Where("workflow_id = ?", view.ID).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("event targeted at owner created %d runs, want 1", count)
	}
}

func TestProviderEventOutboxPersistsAccountTargetAndCascadesOnUnlink(t *testing.T) {
	db := workflowTestDB(t)
	user := createRollbackTestUser(t)
	account := models.OAuthAccount{
		UserID:         user.ID,
		Provider:       "google",
		ProviderUserID: fmt.Sprintf("target-account-%d", time.Now().UnixNano()),
		AccessToken:    "token",
		TokenType:      "Bearer",
	}
	if err := db.Create(&account).Error; err != nil {
		t.Fatalf("create account: %v", err)
	}
	t.Cleanup(func() {
		db.Where("id = ?", account.ID).Delete(&models.OAuthAccount{})
		db.Where("occurrence LIKE ?", "target-account-outbox-%").Delete(&models.ProviderEventOutbox{})
	})
	service := NewService(db, NewCatalog(), Options{Sync: true})
	occurrence := fmt.Sprintf("target-account-outbox-%d", time.Now().UnixNano())
	if err := service.EnqueueProviderEvent(context.Background(), ProviderEvent{
		Service: "google", Event: "EMAIL_RECEIVED", Occurrence: occurrence,
		Payload: map[string]any{}, UserID: user.ID, AccountID: account.ID,
	}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	var record models.ProviderEventOutbox
	if err := db.Where("occurrence = ?", occurrence).First(&record).Error; err != nil {
		t.Fatalf("load outbox: %v", err)
	}
	if record.TargetUserID == nil || *record.TargetUserID != user.ID ||
		record.TargetAccountID == nil || *record.TargetAccountID != account.ID {
		t.Fatalf("unexpected outbox targets user=%v account=%v", record.TargetUserID, record.TargetAccountID)
	}
	if err := db.Delete(&account).Error; err != nil {
		t.Fatalf("delete account: %v", err)
	}
	var count int64
	if err := db.Model(&models.ProviderEventOutbox{}).Where("occurrence = ?", occurrence).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("pending event count after unlink = %d, want 0", count)
	}
}
