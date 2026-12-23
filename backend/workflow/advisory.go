package workflow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"time"

	"gorm.io/gorm"
)

const advisoryLockRetryInterval = 50 * time.Millisecond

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

func acquireAdvisoryLock(ctx context.Context, db *gorm.DB, key string) (*advisoryLock, error) {
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("workflow: accessing database handle: %w", err)
	}
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("workflow: reserving lock connection: %w", err)
	}

	for {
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

		timer := time.NewTimer(advisoryLockRetryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = conn.Close()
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
