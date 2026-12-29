package models

import (
	"strings"
	"testing"
)

func TestUserIdentityString(t *testing.T) {
	identity := UserIdentity{ID: 7, UserID: 9, Provider: "oidc", Subject: "sub-123", Email: "private@example.com"}
	text := identity.String()
	if !strings.Contains(text, "ID:7") || !strings.Contains(text, "UserID:9") || !strings.Contains(text, "Provider:oidc") || strings.Contains(text, "private@example.com") {
		t.Fatalf("unexpected identity string: %s", text)
	}
}
