package admin_test

import (
	"context"
	"testing"

	"github.com/hugoschool/area/backend/admin"
)

func TestPromoteUserRequiresUsername(t *testing.T) {
	for _, username := range []string{"", "   "} {
		if _, _, err := admin.PromoteUser(context.Background(), nil, username, "test"); err == nil {
			t.Fatalf("expected error for username %q", username)
		}
	}
}
