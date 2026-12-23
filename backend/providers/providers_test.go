package providers_test

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/hugoschool/area/backend/providers"
)

func TestLoadReadsCredentialsFromEnvironment(t *testing.T) {
	env := map[string]string{
		"OAUTH_GITHUB_CLIENT_ID":     "github-id",
		"OAUTH_GITHUB_CLIENT_SECRET": "github-secret",
	}

	registry, err := providers.Load(func(key string) string { return env[key] })
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	github, ok := registry.Get("github")
	if !ok {
		t.Fatal("github provider missing")
	}
	if github.OAuth2.ClientID != "github-id" || github.OAuth2.ClientSecret != "github-secret" {
		t.Errorf("github credentials not loaded: %+v", github.OAuth2)
	}
	if !github.Configured() {
		t.Error("github should be configured")
	}

	webhook, ok := registry.Get("webhook")
	if !ok {
		t.Fatal("webhook provider missing")
	}
	if webhook.Auth != providers.AuthNone || !webhook.Configured() {
		t.Errorf("webhook should be an always-available non-OAuth provider: %+v", webhook)
	}
}

func TestLoadRejectsDuplicateProviders(t *testing.T) {
	registry := providers.NewRegistry()
	p := providers.Provider{ID: "test", Name: "Test", Auth: providers.AuthNone}

	if err := registry.Register(p); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := registry.Register(p); err == nil {
		t.Fatal("registering the same provider twice should fail")
	}
}

func TestRegistryListIsSortedAndIsolated(t *testing.T) {
	registry := providers.NewRegistry()
	for _, p := range []providers.Provider{
		{ID: "zeta", Name: "Zeta", Auth: providers.AuthNone},
		{ID: "alpha", Name: "Alpha", Auth: providers.AuthNone},
	} {
		if err := registry.Register(p); err != nil {
			t.Fatalf("register %s: %v", p.ID, err)
		}
	}

	list := registry.List()
	if len(list) != 2 || list[0].ID != "alpha" || list[1].ID != "zeta" {
		t.Fatalf("unexpected order: %+v", list)
	}

	list[0].Name = "changed"
	again, _ := registry.Get("alpha")
	if again.Name != "Alpha" {
		t.Error("List returned a provider that shares state with the registry")
	}
}

func TestOAuth2Config(t *testing.T) {
	registry, err := providers.Load(func(key string) string {
		if key == providers.EnvName("github", "CLIENT_ID") {
			return "id"
		}
		if key == providers.EnvName("github", "CLIENT_SECRET") {
			return "secret"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	github, _ := registry.Get("github")
	cfg, err := github.OAuth2Config("http://localhost:8080/oauth/github/callback")
	if err != nil {
		t.Fatalf("oauth2 config: %v", err)
	}

	authURL, err := url.Parse(cfg.AuthCodeURL("state"))
	if err != nil {
		t.Fatalf("parse auth URL: %v", err)
	}
	query := authURL.Query()
	if query.Get("client_id") != "id" {
		t.Errorf("client_id = %q", query.Get("client_id"))
	}
	if query.Get("state") != "state" {
		t.Errorf("state = %q", query.Get("state"))
	}
	if query.Get("redirect_uri") != "http://localhost:8080/oauth/github/callback" {
		t.Errorf("redirect_uri = %q", query.Get("redirect_uri"))
	}
	if !strings.Contains(query.Get("scope"), "read:user") {
		t.Errorf("scope = %q", query.Get("scope"))
	}
	if !strings.Contains(query.Get("scope"), "repo") {
		t.Errorf("scope should include repo for GitHub workflow capabilities: %q", query.Get("scope"))
	}
	if !strings.Contains(query.Get("scope"), "admin:repo_hook") {
		t.Errorf("scope should include admin:repo_hook for GitHub webhook management: %q", query.Get("scope"))
	}

	unconfigured := providers.Provider{
		ID:   "unconfigured",
		Name: "Unconfigured",
		Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			AuthURL:  "https://example.com/authorize",
			TokenURL: "https://example.com/token",
		},
	}
	if err := registry.Register(unconfigured); err != nil {
		t.Fatalf("register unconfigured provider: %v", err)
	}
	if _, err := unconfigured.OAuth2Config("http://localhost/callback"); !errors.Is(err, providers.ErrNotConfigured) {
		t.Errorf("unconfigured provider config: expected ErrNotConfigured, got %v", err)
	}

	webhook, _ := registry.Get("webhook")
	if _, err := webhook.OAuth2Config("http://localhost/callback"); !errors.Is(err, providers.ErrNotOAuth2) {
		t.Errorf("webhook config: expected ErrNotOAuth2, got %v", err)
	}
}

func TestValidate(t *testing.T) {
	cases := map[string]providers.Provider{
		"missing id":    {Name: "Name", Auth: providers.AuthNone},
		"missing name":  {ID: "id", Auth: providers.AuthNone},
		"unknown auth":  {ID: "id", Name: "Name", Auth: "magic"},
		"missing oauth": {ID: "id", Name: "Name", Auth: providers.AuthOAuth2},
		"oauth url": {
			ID:   "id",
			Name: "Name",
			Auth: providers.AuthOAuth2,
			OAuth2: &providers.OAuth2Config{
				AuthURL:  "not a url",
				TokenURL: "https://example.com/token",
			},
		},
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			if err := p.Validate(); err == nil {
				t.Error("expected a validation error")
			}
		})
	}
}

func TestLoginAuthParamsAreConfigAndCloned(t *testing.T) {
	registry, err := providers.Load(func(string) string { return "" })
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	google, ok := registry.Get("google")
	if !ok {
		t.Fatal("google provider missing")
	}
	if google.OAuth2.LoginAuthParams["access_type"] != "offline" || google.OAuth2.LoginAuthParams["prompt"] != "consent" {
		t.Errorf("google login params = %+v", google.OAuth2.LoginAuthParams)
	}

	google.OAuth2.LoginAuthParams["prompt"] = "none"
	again, _ := registry.Get("google")
	if again.OAuth2.LoginAuthParams["prompt"] != "consent" {
		t.Errorf("registry returned shared login params map: %+v", again.OAuth2.LoginAuthParams)
	}
}

func TestOAuth2Providers(t *testing.T) {
	registry, err := providers.Load(func(string) string { return "" })
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	for _, p := range registry.OAuth2Providers() {
		if p.Auth != providers.AuthOAuth2 {
			t.Errorf("%s is not an OAuth 2.0 provider", p.ID)
		}
	}
}
