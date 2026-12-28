package workflow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"time"

	"gorm.io/gorm"
)

const (
	advisoryLockRetryInterval = 50 * time.Millisecond
	// Workflow lock holders are capped below the pool size so the two fixed
	// leader loops (timer/RSS and purge), every configured long-lived event
	// source leader connection, and at least one query connection keep pool
	// slots free.
	advisoryLockReserveConns = 3
)

// advisoryLock is a PostgreSQL session-level advisory lock held on a dedicated
// connection so it can span workflow execution without an open transaction.
type advisoryLock struct {
	conn *sql.Conn
	key  string
}

// discardConn marks the connection bad so database/sql closes the underlying
// session instead of returning it to the pool. Used when the session may still
// hold a PostgreSQL advisory lock.
func discardConn(conn *sql.Conn) {
	if conn == nil {
		return
	}
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}

// newAdvisoryLockSlots bounds concurrent workflow lock holders while leaving
// room in the pool for the fixed leader loops, configured event source leader
// connections, and query connections. It returns nil when the pool has no
// configured limit. A non-nil zero-capacity channel means the pool has no
// capacity for workflow locks; callers must fail fast instead of blocking.
func newAdvisoryLockSlots(db *gorm.DB, eventSourceCount ...int) chan struct{} {
	sqlDB, err := db.DB()
	if err != nil {
		return nil
	}
	maxOpen := sqlDB.Stats().MaxOpenConnections
	if maxOpen <= 0 {
		return nil
	}
	sources := 0
	if len(eventSourceCount) > 0 && eventSourceCount[0] > 0 {
		sources = eventSourceCount[0]
	}
	limit := maxOpen - advisoryLockReserveConns - sources
	if limit < 0 {
		limit = 0
	}
	return make(chan struct{}, limit)
}

func acquireAdvisoryLock(ctx context.Context, db *gorm.DB, key string) (*advisoryLock, error) {
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("workflow: accessing database handle: %w", err)
	}

	for {
		conn, err := sqlDB.Conn(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("workflow: reserving lock connection: %w", err)
		}

		var acquired bool
		if err := conn.QueryRowContext(ctx,
			"SELECT pg_try_advisory_lock(hashtextextended($1, 0))", key,
		).Scan(&acquired); err != nil {
			// A cancelled or failed query may still have acquired the lock on
			// the server, so do not return this session to the pool.
			discardConn(conn)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("workflow: acquiring advisory lock %q: %w", key, err)
		}
		if acquired {
			return &advisoryLock{conn: conn, key: key}, nil
		}
		// Nothing is locked on this session; return it to the pool while
		// backing off instead of pinning a connection for the whole wait.
		_ = conn.Close()

		timer := time.NewTimer(advisoryLockRetryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func (l *advisoryLock) Release(_ context.Context) error {
	if l == nil || l.conn == nil {
		return nil
	}
	conn := l.conn
	l.conn = nil

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var unlocked bool
	err := conn.QueryRowContext(ctx,
		"SELECT pg_advisory_unlock(hashtextextended($1, 0))", l.key,
	).Scan(&unlocked)
	if err != nil {
		discardConn(conn)
		return fmt.Errorf("workflow: releasing advisory lock %q: %w", l.key, err)
	}
	if !unlocked {
		discardConn(conn)
		return fmt.Errorf("workflow: advisory lock %q was not held", l.key)
	}
	if err := conn.Close(); err != nil {
		return fmt.Errorf("workflow: closing advisory lock connection %q: %w", l.key, err)
	}
	return nil
}

func (l *advisoryLock) Healthy(ctx context.Context) bool {
	if l == nil || l.conn == nil {
		return false
	}
	var ok int
	if err := l.conn.QueryRowContext(ctx, "SELECT 1").Scan(&ok); err != nil {
		return false
	}
	return true
}
