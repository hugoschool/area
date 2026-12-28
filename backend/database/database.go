package database

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

const (
	DefaultMaxOpenConns    = 20
	DefaultMaxIdleConns    = 5
	DefaultConnMaxLifetime = 30 * time.Minute
	// Effective minimum is 4 + configured provider event sources: two leader-loop
	// advisory lock connections, one workflow lock slot, one query connection,
	// and one long-lived leader connection per configured event source (none
	// when the workflow service runs in Sync mode).
	minMaxOpenConns = 4
)

// Options configures the PostgreSQL connection pool.
type Options struct {
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
}

func Connect(databaseURL string, options Options) (*gorm.DB, error) {
	// First, run migrations on the DB using golang-migrate
	if err := runMigrations(databaseURL); err != nil {
		return nil, err
	}

	// TranslateError is needed, it allows for errors to be unified across databases
	gormDB, err := gorm.Open(postgres.Open(databaseURL), &gorm.Config{TranslateError: true})
	if err != nil {
		return nil, fmt.Errorf("connecting to database: %w", err)
	}

	sqlDB, err := gormDB.DB()
	if err != nil {
		return nil, fmt.Errorf("accessing database handle: %w", err)
	}
	maxOpenConns := options.MaxOpenConns
	if maxOpenConns <= 0 {
		maxOpenConns = DefaultMaxOpenConns
	}
	if maxOpenConns < minMaxOpenConns {
		log.Printf("database: DB_MAX_OPEN_CONNS=%d is below the minimum %d, using %d", maxOpenConns, minMaxOpenConns, minMaxOpenConns)
		maxOpenConns = minMaxOpenConns
	}
	maxIdleConns := options.MaxIdleConns
	if maxIdleConns <= 0 {
		maxIdleConns = DefaultMaxIdleConns
	}
	connMaxLifetime := options.ConnMaxLifetime
	if connMaxLifetime <= 0 {
		connMaxLifetime = DefaultConnMaxLifetime
	}
	sqlDB.SetMaxOpenConns(maxOpenConns)
	sqlDB.SetMaxIdleConns(maxIdleConns)
	sqlDB.SetConnMaxLifetime(connMaxLifetime)

	return gormDB, nil
}

func Ping(ctx context.Context, db *gorm.DB) error {
	if db == nil {
		return errors.New("database not connected")
	}

	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.PingContext(ctx)
}
