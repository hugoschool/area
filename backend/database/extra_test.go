package database

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPingAndConnectOptions(t *testing.T) {
	if err := Ping(context.Background(), nil); err == nil {
		t.Fatal("expected nil database error")
	}
	url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Connect(url, Options{}); err != nil {
		t.Fatalf("connect with default options: %v", err)
	}
	db, err := Connect(url, Options{MaxOpenConns: 1, MaxIdleConns: -1, ConnMaxLifetime: -time.Second})
	if err != nil {
		t.Fatalf("connect with small pool: %v", err)
	}
	if err := Ping(context.Background(), db); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if err := Ping(ctx, db); err == nil {
		t.Fatal("expected canceled ping error")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	_ = sqlDB.Close()
	if err := Ping(context.Background(), db); err == nil {
		t.Fatal("expected ping error on closed database")
	}
	if _, err := Connect("invalid-dsn", Options{}); err == nil {
		t.Fatal("expected connect error for invalid DSN")
	}
	if err := runMigrations("://invalid"); err == nil {
		t.Fatal("expected migration initialization error")
	}
}
