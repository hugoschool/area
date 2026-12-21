package routes_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/routes"
	"github.com/hugoschool/area/backend/workflow"
)

func webhookWorkflowInput(name, reactionURL string) workflow.WorkflowInput {
	return workflow.WorkflowInput{
		Name:    name,
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    reactionURL,
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
}

func cleanupWorkflowRuns(t *testing.T, workflowID int64) {
	t.Helper()
	t.Cleanup(func() {
		database.DB().Where("workflow_id = ?", workflowID).Delete(&models.WorkflowEventKey{})
		database.DB().Where("workflow_id = ?", workflowID).Delete(&models.WorkflowRun{})
	})
}

func newPendingRun(t *testing.T, store *workflow.Store, view workflow.WorkflowView, key string) *models.WorkflowRun {
	t.Helper()
	triggerID := view.Nodes[0].ID
	run := &models.WorkflowRun{
		WorkflowID:    view.ID,
		TriggerNodeID: &triggerID,
		TriggerSource: workflow.SourceWebhook,
		EventKey:      key,
		Payload:       map[string]any{"body": map[string]any{}},
		Status:        models.RunPending,
	}
	if _, err := store.CreateRunIfAbsent(context.Background(), run, false); err != nil {
		t.Fatalf("create pending run: %v", err)
	}
	return run
}

func TestClaimRunIsAtomicAcrossWorkers(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))
	view := createWorkflow(t, router, token, webhookWorkflowInput("atomic claim", "http://127.0.0.1:1/never"))
	cleanupWorkflowRuns(t, view.ID)

	store := workflow.NewStore(database.DB())
	ctx := context.Background()
	run := newPendingRun(t, store, view, "atomic-"+testUsername(t))

	type claimResult struct {
		worker  string
		claimed bool
		err     error
	}
	start := make(chan struct{})
	results := make(chan claimResult, 2)
	workers := []string{"worker-a", "worker-b"}
	for _, worker := range workers {
		go func(worker string) {
			<-start
			_, claimed, err := store.ClaimRun(ctx, run.ID, worker, time.Minute)
			results <- claimResult{worker: worker, claimed: claimed, err: err}
		}(worker)
	}
	close(start)

	winner := ""
	claimedCount := 0
	for range workers {
		result := <-results
		if result.err != nil {
			t.Fatalf("claim by %s: %v", result.worker, result.err)
		}
		if result.claimed {
			claimedCount++
			winner = result.worker
		}
	}
	if claimedCount != 1 {
		t.Fatalf("expected exactly one winner, got %d", claimedCount)
	}

	got, err := store.GetRunByID(ctx, run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.Status != models.RunRunning || got.WorkerID != winner {
		t.Fatalf("expected running owned by %s, got status=%q worker=%q", winner, got.Status, got.WorkerID)
	}
	if _, claimed, err := store.ClaimRun(ctx, run.ID, "worker-c", time.Minute); err != nil || claimed {
		t.Fatalf("second claim: claimed=%v err=%v", claimed, err)
	}
}

func TestRunLeaseRenewalAndFinishOwnership(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))
	view := createWorkflow(t, router, token, webhookWorkflowInput("lease renewal", "http://127.0.0.1:1/never"))
	cleanupWorkflowRuns(t, view.ID)

	store := workflow.NewStore(database.DB())
	ctx := context.Background()
	run := newPendingRun(t, store, view, "lease-"+testUsername(t))
	if _, claimed, err := store.ClaimRun(ctx, run.ID, "worker-a", time.Minute); err != nil || !claimed {
		t.Fatalf("claim run: claimed=%v err=%v", claimed, err)
	}

	if renewed, err := store.RenewRunLease(ctx, run.ID, "worker-b", 2*time.Minute); err != nil || renewed {
		t.Fatalf("renew by wrong worker: renewed=%v err=%v", renewed, err)
	}
	if renewed, err := store.RenewRunLease(ctx, run.ID, "worker-a", 2*time.Minute); err != nil || !renewed {
		t.Fatalf("renew by owner: renewed=%v err=%v", renewed, err)
	}
	got, err := store.GetRunByID(ctx, run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.LeaseExpiresAt == nil || !got.LeaseExpiresAt.After(time.Now().Add(time.Minute)) {
		t.Fatalf("expected renewed lease in the future, got %v", got.LeaseExpiresAt)
	}

	if err := database.DB().Model(&models.WorkflowRun{}).
		Where("id = ?", run.ID).
		Update("lease_expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	if _, err := store.FailExpiredRuns(ctx, time.Now(), time.Minute); err != nil {
		t.Fatalf("fail expired runs: %v", err)
	}
	got, err = store.GetRunByID(ctx, run.ID)
	if err != nil {
		t.Fatalf("get failed run: %v", err)
	}
	if got.Status != models.RunFailed {
		t.Fatalf("expected failed run, got %q", got.Status)
	}

	if err := store.FinishRun(ctx, run.ID, "worker-a", models.RunSucceeded, ""); err != nil {
		t.Fatalf("late finish: %v", err)
	}
	got, err = store.GetRunByID(ctx, run.ID)
	if err != nil {
		t.Fatalf("get run after late finish: %v", err)
	}
	if got.Status != models.RunFailed {
		t.Fatalf("late finish overwrote recovered status: %q", got.Status)
	}
	if renewed, err := store.RenewRunLease(ctx, run.ID, "worker-a", time.Minute); err != nil || renewed {
		t.Fatalf("renew after failure: renewed=%v err=%v", renewed, err)
	}
}

func TestConcurrentReplicaServicesExecuteRunOnce(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))

	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	view := createWorkflow(t, router, token, webhookWorkflowInput("replica dedup", server.URL))
	cleanupWorkflowRuns(t, view.ID)

	store := workflow.NewStore(database.DB())
	run := newPendingRun(t, store, view, "replica-"+testUsername(t))

	serviceA := routes.NewWorkflowService(false)
	serviceB := routes.NewWorkflowService(false)
	defer serviceA.Stop()
	defer serviceB.Stop()

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, service := range []*workflow.Service{serviceA, serviceB} {
		wg.Add(1)
		go func(service *workflow.Service) {
			defer wg.Done()
			errs <- service.ProcessRun(context.Background(), run.ID)
		}(service)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("process run: %v", err)
		}
	}

	if got := hits.Load(); got != 1 {
		t.Fatalf("expected one reaction execution, got %d", got)
	}
	got, err := store.GetRunByID(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.Status != models.RunSucceeded {
		t.Fatalf("expected succeeded run, got %q (%s)", got.Status, got.Error)
	}
}

func TestStartingReplicaKeepsLiveRun(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))
	view := createWorkflow(t, router, token, webhookWorkflowInput("live run", "http://127.0.0.1:1/never"))
	cleanupWorkflowRuns(t, view.ID)

	store := workflow.NewStore(database.DB())
	ctx := context.Background()
	run := newPendingRun(t, store, view, "live-"+testUsername(t))
	if _, claimed, err := store.ClaimRun(ctx, run.ID, "worker-a", time.Hour); err != nil || !claimed {
		t.Fatalf("claim run: claimed=%v err=%v", claimed, err)
	}

	service := routes.NewWorkflowService(false)
	serviceCtx, cancel := context.WithCancel(context.Background())
	service.Start(serviceCtx)
	time.Sleep(100 * time.Millisecond)
	cancel()
	service.Stop()

	got, err := store.GetRunByID(ctx, run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.Status != models.RunRunning {
		t.Fatalf("starting another replica changed live run status to %q", got.Status)
	}
}

func TestWorkflowReplacementWaitsForRunningReplica(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)

	hit := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		once.Do(func() { close(hit) })
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	input := webhookWorkflowInput("locked workflow", server.URL)
	view := createWorkflow(t, router, token, input)
	cleanupWorkflowRuns(t, view.ID)

	store := workflow.NewStore(database.DB())
	run := newPendingRun(t, store, view, "locked-"+testUsername(t))

	serviceA := routes.NewWorkflowService(false)
	serviceB := routes.NewWorkflowService(false)
	defer serviceA.Stop()
	defer serviceB.Stop()

	runDone := make(chan error, 1)
	go func() {
		runDone <- serviceA.ProcessRun(context.Background(), run.ID)
	}()
	select {
	case <-hit:
	case <-time.After(3 * time.Second):
		t.Fatal("reaction was not reached")
	}

	replaceDone := make(chan error, 1)
	go func() {
		_, err := serviceB.ReplaceWorkflow(context.Background(), userID, view.ID, input)
		replaceDone <- err
	}()
	select {
	case err := <-replaceDone:
		t.Fatalf("workflow replacement finished while another replica ran it: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	close(release)
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("process run: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("run did not finish")
	}
	select {
	case err := <-replaceDone:
		if err != nil {
			t.Fatalf("replace workflow: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("replacement did not finish after the run released the lock")
	}
}
