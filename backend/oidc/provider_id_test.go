package oidc_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hugoschool/area/backend/oidc"
)

func TestValidateProviderID(t *testing.T) {
	valid := []string{"oidc", "company-idp", "idp2", "a"}
	for _, id := range valid {
		if err := oidc.ValidateProviderID(id); err != nil {
			t.Errorf("ValidateProviderID(%q) = %v, want nil", id, err)
		}
	}

	invalid := []string{
		"",
		"-idp",
		"idp-",
		"bad id",
		"bad/id",
		"bad_id",
		"BadIdp",
		"discord",
		"github",
		"google",
		"rss",
		"timer",
		"webhook",
		strings.Repeat("a", 65),
	}
	for _, id := range invalid {
		err := oidc.ValidateProviderID(id)
		if !errors.Is(err, oidc.ErrInvalidProviderID) {
			t.Errorf("ValidateProviderID(%q) = %v, want ErrInvalidProviderID", id, err)
		}
	}
}

func TestClientRefusesInvalidProviderID(t *testing.T) {
	for _, id := range []string{"", "github", "google", "bad id", "bad/id"} {
		client := oidc.NewClient(oidc.Config{
			ProviderID:   id,
			IssuerURL:    "https://id.example",
			ClientID:     "client",
			ClientSecret: "secret",
		})
		if client.Configured() {
			t.Errorf("client with provider ID %q should not be configured", id)
		}
	}

	valid := oidc.NewClient(oidc.Config{
		ProviderID:   "company-idp",
		IssuerURL:    "https://id.example",
		ClientID:     "client",
		ClientSecret: "secret",
	})
	if !valid.Configured() {
		t.Error("client with a valid provider ID should be configured")
	}

	whitespaceEnv := oidc.ConfigFromEnv(func(key string) string {
		switch key {
		case "OIDC_PROVIDER_ID":
			return "   "
		case "OIDC_ISSUER_URL":
			return "https://id.example"
		case "OIDC_CLIENT_ID":
			return "client"
		case "OIDC_CLIENT_SECRET":
			return "secret"
		}
		return ""
	})
	if oidc.NewClient(whitespaceEnv).Configured() {
		t.Error("explicit blank OIDC_PROVIDER_ID should refuse the provider")
	}
}
