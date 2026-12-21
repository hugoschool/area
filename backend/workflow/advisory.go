package workflow

import (
	"context"
	"database/sql"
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
			_ = conn.Close()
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
	closeErr := conn.Close()
	if err != nil {
		return fmt.Errorf("workflow: releasing advisory lock %q: %w", l.key, err)
	}
	if closeErr != nil {
		return fmt.Errorf("workflow: closing advisory lock connection %q: %w", l.key, closeErr)
	}
	if !unlocked {
		return fmt.Errorf("workflow: advisory lock %q was not held", l.key)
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
