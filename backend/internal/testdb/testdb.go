package testdb

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"

	"github.com/joho/godotenv"
	_ "github.com/lib/pq"
	"gorm.io/gorm"
)

// advisoryLockKey is "AREA" in ASCII; all DB-backed test packages share this
// session advisory lock so they do not run concurrently against the same DB.
const advisoryLockKey int64 = 0x41524541

func databaseURL() string {
	if url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL")); url != "" {
		return url
	}
	env, err := godotenv.Read("../.env")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(env["TEST_DATABASE_URL"])
}

// Main loads TEST_DATABASE_URL from backend/.env and serializes test packages
// that share the database. Only that variable is loaded so a local .env cannot
// leak unrelated settings (such as real provider tokens) into tests. Test
// binaries run from their package directory, so ../.env is backend/.env for
// every package that uses this helper.
func Main(m *testing.M) int {
	url := databaseURL()
	if url == "" {
		return m.Run()
	}
	if strings.TrimSpace(os.Getenv("TEST_DATABASE_URL")) == "" {
		_ = os.Setenv("TEST_DATABASE_URL", url)
	}

	db, err := sql.Open("postgres", url)
	if err != nil {
		return m.Run()
	}
	defer func() { _ = db.Close() }()

	conn, err := db.Conn(context.Background())
	if err != nil {
		return m.Run()
	}
	var ignored any
	if err := conn.QueryRowContext(context.Background(), "SELECT pg_advisory_lock($1)", advisoryLockKey).Scan(&ignored); err != nil {
		_ = conn.Close()
		return m.Run()
	}
	defer func() {
		_ = conn.QueryRowContext(context.Background(), "SELECT pg_advisory_unlock($1)", advisoryLockKey).Scan(&ignored)
		_ = conn.Close()
	}()

	return m.Run()
}

type baseline struct {
	users          int64
	oauthAccounts  int64
	workflows      int64
	outbox         int64
	auditLogs      int64
	disabledLookup map[string]struct{}
}

func maxID(db *gorm.DB, table string) int64 {
	var id int64
	if err := db.Raw("SELECT COALESCE(MAX(id), 0) FROM " + table).Scan(&id).Error; err != nil {
		return 0
	}
	return id
}

// Track removes rows created during the test so repeated runs start clean.
func Track(t *testing.T, db *gorm.DB) {
	t.Helper()
	if db == nil {
		return
	}
	current := baseline{
		users:          maxID(db, "users"),
		oauthAccounts:  maxID(db, "oauth_accounts"),
		workflows:      maxID(db, "workflows"),
		outbox:         maxID(db, "workflow_provider_event_outbox"),
		auditLogs:      maxID(db, "admin_audit_logs"),
		disabledLookup: map[string]struct{}{},
	}
	var services []string
	if err := db.Raw("SELECT service FROM disabled_services").Scan(&services).Error; err == nil {
		for _, service := range services {
			current.disabledLookup[service] = struct{}{}
		}
	}

	t.Cleanup(func() {
		db.Exec("DELETE FROM workflow_provider_event_outbox WHERE id > ?", current.outbox)
		db.Exec("DELETE FROM workflows WHERE id > ?", current.workflows)
		db.Exec("DELETE FROM oauth_accounts WHERE id > ?", current.oauthAccounts)
		db.Exec("DELETE FROM users WHERE id > ?", current.users)
		db.Exec("DELETE FROM admin_audit_logs WHERE id > ?", current.auditLogs)

		var services []string
		if err := db.Raw("SELECT service FROM disabled_services").Scan(&services).Error; err == nil {
			for _, service := range services {
				if _, ok := current.disabledLookup[service]; !ok {
					db.Exec("DELETE FROM disabled_services WHERE service = ?", service)
				}
			}
		}
	})
}
