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
