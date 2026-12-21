package database

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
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

	db = gormDB
	return nil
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
