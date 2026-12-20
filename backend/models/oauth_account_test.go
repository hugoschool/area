package models_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hugoschool/area/backend/models"
)

func TestOAuthAccountHidesTokensInJSONAndFormatting(t *testing.T) {
	expiry := time.Now().Add(time.Hour)
	account := models.OAuthAccount{
		ID:             1,
		UserID:         2,
		Provider:       "github",
		ProviderUserID: "42",
		AccessToken:    "secret-access-token",
		RefreshToken:   "secret-refresh-token",
		TokenType:      "bearer",
		TokenExpiry:    &expiry,
	}

	encoded, err := json.Marshal(account)
	if err != nil {
		t.Fatalf("marshal account: %v", err)
	}
	for _, secret := range []string{account.AccessToken, account.RefreshToken} {
		if strings.Contains(string(encoded), secret) {
			t.Errorf("JSON leaks token %q: %s", secret, encoded)
		}
		if strings.Contains(fmt.Sprintf("%+v", account), secret) {
			t.Errorf("formatting leaks token %q: %+v", secret, account)
		}
	}
	if !strings.Contains(string(encoded), `"provider":"github"`) {
		t.Errorf("JSON should keep non-secret fields: %s", encoded)
	}
}
