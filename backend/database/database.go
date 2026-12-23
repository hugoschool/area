package database

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

const (
	defaultMaxOpenConns    = 20
	defaultMaxIdleConns    = 5
	defaultConnMaxLifetime = 30 * time.Minute
	// Leave room for the two leader-loop advisory lock connections and at least
	// one query connection for workflow/task progress.
	minMaxOpenConns = 4
)

var db *gorm.DB

func Connect(databaseURL string) error {
	// First, run migrations on the DB using golang-migrate
	if err := runMigrations(databaseURL); err != nil {
		return err
	}

	// TranslateError is needed, it allows for errors to be unified across databases
	gormDB, err := gorm.Open(postgres.Open(databaseURL), &gorm.Config{TranslateError: true})
	if err != nil {
		return fmt.Errorf("connecting to database: %w", err)
	}

	sqlDB, err := gormDB.DB()
	if err != nil {
		return fmt.Errorf("accessing database handle: %w", err)
	}
	maxOpenConns := envInt("DB_MAX_OPEN_CONNS", defaultMaxOpenConns)
	if maxOpenConns < minMaxOpenConns {
		log.Printf("database: DB_MAX_OPEN_CONNS=%d is below the minimum %d, using %d", maxOpenConns, minMaxOpenConns, minMaxOpenConns)
		maxOpenConns = minMaxOpenConns
	}
	sqlDB.SetMaxOpenConns(maxOpenConns)
	sqlDB.SetMaxIdleConns(envInt("DB_MAX_IDLE_CONNS", defaultMaxIdleConns))
	sqlDB.SetConnMaxLifetime(envDuration("DB_CONN_MAX_LIFETIME", defaultConnMaxLifetime))

	db = gormDB
	return nil
}

func envInt(name string, fallback int) int {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		log.Printf("database: invalid %s=%q, using %d", name, raw, fallback)
		return fallback
	}
	return value
}

func envDuration(name string, fallback time.Duration) time.Duration {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		log.Printf("database: invalid %s=%q, using %s", name, raw, fallback)
		return fallback
	}
	return value
}

func DB() *gorm.DB {
	return db
}

func Ping(ctx context.Context) error {
	if db == nil {
		return errors.New("database not connected")
	}

	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.PingContext(ctx)
}
