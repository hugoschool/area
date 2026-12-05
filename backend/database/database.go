package database

import (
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

	gormDB, err := gorm.Open(postgres.Open(databaseURL), &gorm.Config{})
	if err != nil {
		return fmt.Errorf("connecting to database: %w", err)
	}

	db = gormDB
	return nil
}

func DB() *gorm.DB {
	return db
}
