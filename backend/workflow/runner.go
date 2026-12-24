package workflow

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/hugoschool/area/backend/models"
)

const (
	pendingRecoveryInterval      = 30 * time.Second
	pendingRecoveryBatch         = 100
	defaultLeaseDuration         = 30 * time.Second
	defaultStaleRecoveryInterval = 30 * time.Second
)

type runner struct {
	store             *Store
	catalog           *Catalog
	engine            *Engine
	opts              Options
	lockWorkflow      func(context.Context, int64) (func(), error)
	checkAvailability func(context.Context, *Graph) error

	queue     chan int64
	startOnce sync.Once
	started   bool
	mu        sync.Mutex

	stopCh   chan struct{}
	stopOnce sync.Once
	cancel   context.CancelFunc
	wg       sync.WaitGroup

	activeMu sync.Mutex
	active   map[int64]bool
}

func newRunner(store *Store, catalog *Catalog, engine *Engine, opts Options, lockWorkflow func(context.Context, int64) (func(), error), checkAvailability func(context.Context, *Graph) error) *runner {
	return &runner{
		store:             store,
		catalog:           catalog,
		engine:            engine,
		opts:              opts,
		lockWorkflow:      lockWorkflow,
		checkAvailability: checkAvailability,
		queue:             make(chan int64, opts.QueueSize),
		stopCh:            make(chan struct{}),
		active:            map[int64]bool{},
	}
}

func (r *runner) start(ctx context.Context, background ...func(context.Context)) {
	r.startOnce.Do(func() {
		r.mu.Lock()
		r.started = true
		r.mu.Unlock()

		if r.opts.Sync {
			return
		}

		runCtx, cancel := context.WithCancel(ctx)
		r.mu.Lock()
		r.cancel = cancel
		r.mu.Unlock()

		// Close the stop channel as soon as the service context ends so any
		// handler blocked on the queue can return instead of waiting for a
		// worker that will never pick the run up.
		go func() {
			<-runCtx.Done()
			r.markStopped()
		}()

		for index := 0; index < r.opts.Workers; index++ {
			r.wg.Add(1)
			go func() {
				defer r.wg.Done()
				r.worker(runCtx)
			}()
		}
		for _, task := range background {
			r.wg.Add(1)
			go func(task func(context.Context)) {
				defer r.wg.Done()
				task(runCtx)
			}(task)
		}
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			r.pendingLoop(runCtx)
		}()
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			r.leaseLoop(runCtx)
		}()
	})
}

// stop signals in-flight dispatchers, cancels background work and waits for
// the workers and periodic loops to return. Runs that were created but never
// picked up stay pending and are recovered on the next Start.
func (r *runner) stop() {
	r.markStopped()
	r.mu.Lock()
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	r.wg.Wait()
	r.clearActiveRuns()
}

func (r *runner) markStopped() {
	r.stopOnce.Do(func() {
		close(r.stopCh)
	})
}

func (r *runner) activateRun(id int64) bool {
	r.activeMu.Lock()
	defer r.activeMu.Unlock()
	if r.active[id] {
		return false
	}
	r.active[id] = true
	return true
}

func (r *runner) deactivateRun(id int64) {
	r.activeMu.Lock()
	delete(r.active, id)
	r.activeMu.Unlock()
}

func (r *runner) activeRunSet() map[int64]bool {
	r.activeMu.Lock()
	defer r.activeMu.Unlock()
	out := make(map[int64]bool, len(r.active))
	for id := range r.active {
		out[id] = true
	}
	return out
}

func (r *runner) clearActiveRuns() {
	r.activeMu.Lock()
	r.active = map[int64]bool{}
	r.activeMu.Unlock()
}

func (r *runner) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case runID := <-r.queue:
			func() {
				defer r.deactivateRun(runID)
				_ = r.processRun(ctx, runID)
			}()
		}
	}
}

func (r *runner) dispatch(ctx context.Context, runID int64) {
	r.mu.Lock()
	started := r.started
	r.mu.Unlock()
	if !started {
		// The worker pool has not been started (for example in tests that use
		// Sync mode). Process in the background so the caller is not blocked.
		go func() {
			_ = r.processRun(context.Background(), runID)
		}()
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-r.stopCh:
		return
	default:
	}
	if !r.activateRun(runID) {
		return
	}
	// Block until a worker can take the run instead of spawning one goroutine
	// per overflow event. This applies backpressure and keeps the number of
	// concurrent database workers bounded. A cancelled request or a stopped
	// service leaves the run pending; pendingLoop or the next Start recovers it.
	select {
	case r.queue <- runID:
	case <-ctx.Done():
		r.deactivateRun(runID)
	case <-r.stopCh:
		r.deactivateRun(runID)
	}
}

func (r *runner) processRun(ctx context.Context, runID int64) error {
	run, claimed, err := r.store.ClaimRun(ctx, runID, r.opts.WorkerID, r.opts.LeaseDuration)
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
		r.heartbeatRun(runCtx, cancelRun, run.ID, leaseUntil)
	}()

	err = r.processClaimedRun(runCtx, run)
	cancelRun()
	<-heartbeatDone
	return err
}

func (r *runner) heartbeatRun(ctx context.Context, cancel context.CancelFunc, runID int64, leaseUntil time.Time) {
	if leaseUntil.IsZero() {
		leaseUntil = time.Now().Add(r.opts.LeaseDuration)
	}
	ticker := time.NewTicker(r.opts.HeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			renewStart := time.Now()
			owned, err := r.store.RenewRunLease(ctx, runID, r.opts.WorkerID, r.opts.LeaseDuration)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				log.Printf("workflow: renewing lease for run %d: %v", runID, err)
				// Retry on the next heartbeat only if it will still land before
				// the lease expires; otherwise stop before the lease is lost.
				if !time.Now().Add(r.opts.HeartbeatInterval).Before(leaseUntil) {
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
			leaseUntil = renewStart.Add(r.opts.LeaseDuration)
		}
	}
}

func (r *runner) processClaimedRun(ctx context.Context, claimed *models.WorkflowRun) error {
	release, err := r.lockWorkflow(ctx, claimed.WorkflowID)
	if err != nil {
		_ = r.store.FinishRun(context.WithoutCancel(ctx), claimed.ID, r.opts.WorkerID, models.RunFailed, err.Error())
		return err
	}
	defer release()

	// Recording the final status must still happen when shutdown cancels the
	// run context, otherwise the row is left in "running".
	finalCtx := context.WithoutCancel(ctx)

	run, err := r.store.GetRunByID(ctx, claimed.ID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	if run.Status != models.RunRunning || run.WorkerID != r.opts.WorkerID {
		return nil
	}

	graph, err := r.store.GetWorkflowByID(ctx, run.WorkflowID)
	if err != nil {
		_ = r.store.FinishRun(finalCtx, run.ID, r.opts.WorkerID, models.RunFailed, "workflow no longer exists")
		return nil
	}
	if !graph.Workflow.Enabled {
		_ = r.store.FinishRun(finalCtx, run.ID, r.opts.WorkerID, models.RunFailed, "workflow is disabled")
		return nil
	}
	if err := r.checkAvailability(ctx, graph); err != nil {
		_ = r.store.FinishRun(finalCtx, run.ID, r.opts.WorkerID, models.RunFailed, err.Error())
		return nil
	}
	if err := ValidateWorkflow(graphInput(graph), r.catalog, true); err != nil {
		_ = r.store.FinishRun(finalCtx, run.ID, r.opts.WorkerID, models.RunFailed, err.Error())
		return nil
	}

	triggerID := int64(0)
	if run.TriggerNodeID != nil {
		triggerID = *run.TriggerNodeID
	} else if trigger, ok := graph.TriggerNode(); ok {
		triggerID = trigger.ID
	}
	if triggerID == 0 {
		_ = r.store.FinishRun(finalCtx, run.ID, r.opts.WorkerID, models.RunFailed, "workflow has no trigger")
		return nil
	}

	err = r.engine.Execute(ctx, ExecutionInput{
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
	}, r.store)
	if err != nil {
		_ = r.store.FinishRun(finalCtx, run.ID, r.opts.WorkerID, models.RunFailed, err.Error())
		return err
	}
	_ = r.store.FinishRun(finalCtx, run.ID, r.opts.WorkerID, models.RunSucceeded, "")
	return nil
}

// pendingLoop re-dispatches runs that were persisted but never picked up by a
// worker, for example because the request that created them was cancelled or
// because the service was stopped. Runs already queued or executing are skipped,
// and only older pending runs are retried so a run already waiting in the queue
// is not enqueued again on every tick.
func (r *runner) pendingLoop(ctx context.Context) {
	r.recoverPending(ctx, time.Time{})
	ticker := time.NewTicker(pendingRecoveryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			r.recoverPending(ctx, now.Add(-pendingRecoveryInterval))
		}
	}
}

func (r *runner) recoverPending(ctx context.Context, createdBefore time.Time) {
	active := r.activeRunSet()
	ids, err := r.store.PendingRunIDs(ctx, createdBefore, pendingRecoveryBatch+len(active))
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
		r.dispatch(ctx, id)
	}
}

func (r *runner) leaseLoop(ctx context.Context) {
	r.expireStaleRuns(ctx, time.Now())
	ticker := time.NewTicker(r.opts.StaleRecoveryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			r.expireStaleRuns(ctx, now)
		}
	}
}

func (r *runner) expireStaleRuns(ctx context.Context, now time.Time) {
	if _, err := r.store.FailExpiredRuns(ctx, now, r.opts.LeaseDuration); err != nil && ctx.Err() == nil {
		log.Printf("workflow: expiring stale runs: %v", err)
	}
}
