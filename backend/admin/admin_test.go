package admin_test

import (
	"testing"

	"github.com/hugoschool/area/backend/admin"
)

func TestConfiguredAdminUsernames(t *testing.T) {
	t.Setenv("ADMIN_USERNAMES", " alice , bob,, ")
	names := admin.ConfiguredAdminUsernames()
	if len(names) != 2 || !names["alice"] || !names["bob"] {
		t.Fatalf("unexpected configured admins: %v", names)
	}
	if !admin.IsConfiguredAdmin("alice") || admin.IsConfiguredAdmin("charlie") {
		t.Fatal("unexpected IsConfiguredAdmin result")
	}
	if admin.IsConfiguredAdmin(" alice ") || admin.IsConfiguredAdmin(" alice") {
		t.Fatal("configured admin match must not accept a different padded username")
	}
}

func TestConfiguredAdminUsernamesEmpty(t *testing.T) {
	t.Setenv("ADMIN_USERNAMES", "")
	if names := admin.ConfiguredAdminUsernames(); len(names) != 0 {
		t.Fatalf("expected no configured admins, got %v", names)
	}
}
