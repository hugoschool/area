package providers

import (
	"errors"
	"testing"
)

func TestProviderValidationExtraBranches(t *testing.T) {
	if _, err := (OAuth2Config{}).Config(""); !errors.Is(err, ErrNotOAuth2) {
		t.Fatalf("missing endpoints error = %v", err)
	}
	if got := MergeScopes([]string{"", " a ", "a"}, []string{"b"}); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("merged scopes = %v", got)
	}
	if (Provider{Auth: AuthAPIKey}).Configured() {
		t.Fatal("API key provider should not be configured")
	}
	provider := Provider{
		ID: "p", Name: "P", Auth: AuthOAuth2,
		OAuth2: &OAuth2Config{
			ClientID: "id", ClientSecret: "secret", AuthURL: "ftp://example.com/auth", TokenURL: "https://example.com/token",
			Install: &InstallConfig{Scopes: []string{"bot"}},
		},
	}
	if _, err := provider.InstallURL(); !errors.Is(err, ErrNotOAuth2) {
		t.Fatalf("invalid install auth URL error = %v", err)
	}
	provider.OAuth2.AuthURL = "https://example.com/auth"
	if _, err := provider.InstallURL(); err != nil {
		t.Fatalf("valid install URL: %v", err)
	}
	// Auth parameter validation branches.
	for _, params := range []map[string]string{
		{"bad key": "x"},
		{"client_secret": "x"},
		{"CLIENT_SECRET": "x"},
	} {
		c := &OAuth2Config{
			ClientID: "id", ClientSecret: "secret",
			AuthURL: "https://example.com/auth", TokenURL: "https://example.com/token",
			LoginAuthParams: params,
		}
		if err := c.validate(); err == nil {
			t.Fatalf("expected login param validation error for %v", params)
		}
		c.LoginAuthParams = nil
		c.LinkAuthParams = params
		if err := c.validate(); err == nil {
			t.Fatalf("expected link param validation error for %v", params)
		}
	}
	// Install auth parameter validation and empty scopes.
	c := &OAuth2Config{
		ClientID: "id", ClientSecret: "secret",
		AuthURL: "https://example.com/auth", TokenURL: "https://example.com/token",
		Install: &InstallConfig{Scopes: []string{"bot"}, AuthParams: map[string]string{"bad key": "x"}},
	}
	if err := c.validate(); err == nil {
		t.Fatal("expected install auth param validation error")
	}
	c.Install.AuthParams = nil
	c.Install.Scopes = []string{"bot"}
	if err := c.validate(); err != nil {
		t.Fatalf("valid install config: %v", err)
	}
	c.Install.Scopes = []string{" "}
	if err := c.validate(); err == nil {
		t.Fatal("expected install scope validation error")
	}
	registry := NewRegistry()
	valid := Provider{ID: "p", Name: "P", Auth: AuthNone}
	if err := registry.Register(valid); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(valid); err == nil {
		t.Fatal("expected duplicate provider error")
	}
	if err := registry.Register(Provider{}); err == nil {
		t.Fatal("expected invalid provider error")
	}
}
