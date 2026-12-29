package workflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/config"
	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/internal/testdb"
)

var (
	replicaDBOnce sync.Once
	replicaDB     *gorm.DB
	replicaDBErr  error
)

func workflowTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	if err := godotenv.Load("../.env"); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("load .env: %v", err)
	}
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL not set")
	}
	replicaDBOnce.Do(func() {
		cfg := config.Load(os.Getenv)
		replicaDB, replicaDBErr = database.Connect(url, cfg.Database.Options())
	})
	if replicaDBErr != nil {
		t.Fatalf("test database: %v", replicaDBErr)
	}
	testdb.Track(t, replicaDB)
	return replicaDB
}

func tryAcquireAdvisoryLock(ctx context.Context, db *gorm.DB, key string) bool {
	lockCtx, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer cancel()
	lock, err := acquireAdvisoryLock(lockCtx, db, key)
	if err != nil {
		return false
	}
	_ = lock.Release(ctx)
	return true
}

func waitForAdvisoryLockState(t *testing.T, db *gorm.DB, key string, held bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if tryAcquireAdvisoryLock(context.Background(), db, key) == !held {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for lock %q held=%v", key, held)
}

func TestAdvisoryLockMutualExclusion(t *testing.T) {
	db := workflowTestDB(t)
	ctx := context.Background()
	key := fmt.Sprintf("test:advisory:%d", time.Now().UnixNano())

	lock1, err := acquireAdvisoryLock(ctx, db, key)
	if err != nil {
		t.Fatalf("acquire first lock: %v", err)
	}

	acquired := make(chan *advisoryLock, 1)
	errs := make(chan error, 1)
	go func() {
		lockCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		lock, err := acquireAdvisoryLock(lockCtx, db, key)
		if err != nil {
			errs <- err
			return
		}
		acquired <- lock
	}()

	select {
	case <-acquired:
		t.Fatal("second connection acquired the lock while it was held")
	case err := <-errs:
		t.Fatalf("waiting acquisition failed early: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	if err := lock1.Release(ctx); err != nil {
		t.Fatalf("release first lock: %v", err)
	}
	select {
	case lock2 := <-acquired:
		if err := lock2.Release(ctx); err != nil {
			t.Fatalf("release second lock: %v", err)
		}
	case err := <-errs:
		t.Fatalf("acquire after release: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("second connection did not acquire the lock after release")
	}
}

type fakeEventSource struct {
	provider string
	mu       sync.Mutex
	running  bool
	starts   chan struct{}
}

func (s *fakeEventSource) Provider() string { return s.provider }

func (s *fakeEventSource) Configured() bool { return true }

func (s *fakeEventSource) Run(ctx context.Context, _ ProviderEventDispatcher) error {
	s.mu.Lock()
	s.running = true
	s.mu.Unlock()
	select {
	case s.starts <- struct{}{}:
	default:
	}
	<-ctx.Done()
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
	return ctx.Err()
}

func (s *fakeEventSource) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func waitForEventSourceRunning(t *testing.T, source *fakeEventSource, want bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if source.isRunning() == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for event source running=%v", want)
}

func TestEventSourceUsesLeaderElection(t *testing.T) {
	db := workflowTestDB(t)
	prefix := fmt.Sprintf("test:event-source:%d:%d", os.Getpid(), time.Now().UnixNano())
	provider := prefix
	sourceA := &fakeEventSource{provider: provider, starts: make(chan struct{}, 1)}
	sourceB := &fakeEventSource{provider: provider, starts: make(chan struct{}, 1)}
	newReplica := func(id string, source ProviderEventSource) *Service {
		catalog := NewCatalog()
		if err := catalog.RegisterProviderEventSource(source); err != nil {
			t.Fatalf("register event source: %v", err)
		}
		service := NewService(db, catalog, Options{
			Workers:           1,
			WorkerID:          id,
			SchedulerInterval: time.Hour,
			PurgeInterval:     time.Hour,
			EventSourceHealth: 50 * time.Millisecond,
			EventSourceRetry:  50 * time.Millisecond,
		})
		service.timerKey = prefix + ":timers"
		service.purgeKey = prefix + ":purge"
		return service
	}

	serviceA := newReplica("event-replica-a", sourceA)
	serviceA.Start(context.Background())
	defer serviceA.Stop()
	waitForEventSourceRunning(t, sourceA, true)
	waitForAdvisoryLockState(t, db, eventSourceLockKey(provider), true)

	serviceB := newReplica("event-replica-b", sourceB)
	serviceB.Start(context.Background())
	defer serviceB.Stop()
	time.Sleep(150 * time.Millisecond)
	if sourceB.isRunning() {
		t.Fatal("second replica connected while first replica held the event source lock")
	}

	serviceA.Stop()
	waitForEventSourceRunning(t, sourceB, true)
	select {
	case <-sourceB.starts:
	default:
	}

	serviceB.Stop()
	waitForEventSourceRunning(t, sourceB, false)
	waitForAdvisoryLockState(t, db, eventSourceLockKey(provider), false)
}

func TestLeaderElectionAcrossReplicas(t *testing.T) {
	db := workflowTestDB(t)
	prefix := fmt.Sprintf("test:leader:%d:%d", os.Getpid(), time.Now().UnixNano())
	timerKey := prefix + ":timers"
	purgeKey := prefix + ":purge"
	newReplica := func(id string) *Service {
		service := NewService(db, NewCatalog(), Options{
			Workers:           1,
			WorkerID:          id,
			SchedulerInterval: time.Hour,
			PurgeInterval:     time.Hour,
		})
		service.timerKey = timerKey
		service.purgeKey = purgeKey
		return service
	}

	serviceA := newReplica("replica-a")
	serviceA.Start(context.Background())
	defer serviceA.Stop()
	waitForAdvisoryLockState(t, db, timerKey, true)

	serviceB := newReplica("replica-b")
	serviceB.Start(context.Background())
	defer serviceB.Stop()
	time.Sleep(150 * time.Millisecond)
	waitForAdvisoryLockState(t, db, timerKey, true)

	serviceA.Stop()
	waitForAdvisoryLockState(t, db, timerKey, true)

	serviceB.Stop()
	waitForAdvisoryLockState(t, db, timerKey, false)
}
