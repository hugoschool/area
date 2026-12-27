package providers_test

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/hugoschool/area/backend/providers"
)

func TestLoadReadsCredentialsFromEnvironment(t *testing.T) {
	registry, err := providers.Load(map[string]providers.OAuth2Credentials{
		"github": {ClientID: "github-id", ClientSecret: "github-secret"},
	})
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
	registry, err := providers.Load(map[string]providers.OAuth2Credentials{
		"github": {ClientID: "id", ClientSecret: "secret"},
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
		"install on non-oauth": {
			ID:   "id",
			Name: "Name",
			Auth: providers.AuthNone,
			OAuth2: &providers.OAuth2Config{
				AuthURL:  "https://example.com/authorize",
				TokenURL: "https://example.com/token",
				Install: &providers.InstallConfig{
					Scopes: []string{"bot"},
				},
			},
		},
		"install without scopes": {
			ID:   "id",
			Name: "Name",
			Auth: providers.AuthOAuth2,
			OAuth2: &providers.OAuth2Config{
				AuthURL:  "https://example.com/authorize",
				TokenURL: "https://example.com/token",
				Install:  &providers.InstallConfig{},
			},
		},
		"install with blank scope": {
			ID:   "id",
			Name: "Name",
			Auth: providers.AuthOAuth2,
			OAuth2: &providers.OAuth2Config{
				AuthURL:  "https://example.com/authorize",
				TokenURL: "https://example.com/token",
				Install: &providers.InstallConfig{
					Scopes: []string{" "},
				},
			},
		},
		"install with client secret param": {
			ID:   "id",
			Name: "Name",
			Auth: providers.AuthOAuth2,
			OAuth2: &providers.OAuth2Config{
				AuthURL:  "https://example.com/authorize",
				TokenURL: "https://example.com/token",
				Install: &providers.InstallConfig{
					Scopes:     []string{"bot"},
					AuthParams: map[string]string{"client_secret": "nope"},
				},
			},
		},
		"blank link scope": {
			ID:   "id",
			Name: "Name",
			Auth: providers.AuthOAuth2,
			OAuth2: &providers.OAuth2Config{
				AuthURL:    "https://example.com/authorize",
				TokenURL:   "https://example.com/token",
				LinkScopes: []string{""},
			},
		},
		"base scope leading whitespace": {
			ID:   "id",
			Name: "Name",
			Auth: providers.AuthOAuth2,
			OAuth2: &providers.OAuth2Config{
				AuthURL:  "https://example.com/authorize",
				TokenURL: "https://example.com/token",
				Scopes:   []string{" identify"},
			},
		},
		"base scope trailing whitespace": {
			ID:   "id",
			Name: "Name",
			Auth: providers.AuthOAuth2,
			OAuth2: &providers.OAuth2Config{
				AuthURL:  "https://example.com/authorize",
				TokenURL: "https://example.com/token",
				Scopes:   []string{"identify "},
			},
		},
		"base scope embedded whitespace": {
			ID:   "id",
			Name: "Name",
			Auth: providers.AuthOAuth2,
			OAuth2: &providers.OAuth2Config{
				AuthURL:  "https://example.com/authorize",
				TokenURL: "https://example.com/token",
				Scopes:   []string{"identify email"},
			},
		},
		"link scope whitespace": {
			ID:   "id",
			Name: "Name",
			Auth: providers.AuthOAuth2,
			OAuth2: &providers.OAuth2Config{
				AuthURL:    "https://example.com/authorize",
				TokenURL:   "https://example.com/token",
				LinkScopes: []string{" bot "},
			},
		},
		"install scope whitespace": {
			ID:   "id",
			Name: "Name",
			Auth: providers.AuthOAuth2,
			OAuth2: &providers.OAuth2Config{
				AuthURL:  "https://example.com/authorize",
				TokenURL: "https://example.com/token",
				Install: &providers.InstallConfig{
					Scopes: []string{"\tbot"},
				},
			},
		},
		"install scope embedded whitespace": {
			ID:   "id",
			Name: "Name",
			Auth: providers.AuthOAuth2,
			OAuth2: &providers.OAuth2Config{
				AuthURL:  "https://example.com/authorize",
				TokenURL: "https://example.com/token",
				Install: &providers.InstallConfig{
					Scopes: []string{"bot applications.commands"},
				},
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

	valid := providers.Provider{
		ID:   "installable",
		Name: "Installable",
		Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			AuthURL:        "https://example.com/authorize",
			TokenURL:       "https://example.com/token",
			Scopes:         []string{"identify"},
			LinkScopes:     []string{"bot"},
			LinkAuthParams: map[string]string{"permissions": "68672"},
			Install: &providers.InstallConfig{
				Scopes:     []string{"bot"},
				AuthParams: map[string]string{"permissions": "68672"},
			},
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid provider rejected: %v", err)
	}
}

func TestLoginAuthParamsAreConfigAndCloned(t *testing.T) {
	registry, err := providers.Load(nil)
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
	registry, err := providers.Load(nil)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	for _, p := range registry.OAuth2Providers() {
		if p.Auth != providers.AuthOAuth2 {
			t.Errorf("%s is not an OAuth 2.0 provider", p.ID)
		}
	}
}

func TestDiscordProviderLoadsAndBuildsAuthURL(t *testing.T) {
	registry, err := providers.Load(map[string]providers.OAuth2Credentials{
		"discord": {ClientID: "discord-id", ClientSecret: "discord-secret"},
	})
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	discord, ok := registry.Get("discord")
	if !ok {
		t.Fatal("discord provider missing")
	}
	if discord.Name != "Discord" {
		t.Errorf("name = %q", discord.Name)
	}
	if !strings.Contains(strings.ToLower(discord.Description), "message") ||
		!strings.Contains(strings.ToLower(discord.Description), "reaction") {
		t.Errorf("description should mention messages and reactions: %q", discord.Description)
	}
	if discord.Auth != providers.AuthOAuth2 || discord.OAuth2 == nil {
		t.Fatalf("discord should be OAuth 2.0: %+v", discord)
	}
	if discord.OAuth2.AuthURL != "https://discord.com/oauth2/authorize" {
		t.Errorf("auth URL = %q", discord.OAuth2.AuthURL)
	}
	if discord.OAuth2.TokenURL != "https://discord.com/api/oauth2/token" {
		t.Errorf("token URL = %q", discord.OAuth2.TokenURL)
	}
	for _, scope := range []string{"identify", "email", "guilds"} {
		found := false
		for _, candidate := range discord.OAuth2.Scopes {
			if candidate == scope {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("scope %q missing from %v", scope, discord.OAuth2.Scopes)
		}
	}
	if len(discord.OAuth2.LinkScopes) != 1 || discord.OAuth2.LinkScopes[0] != "bot" {
		t.Errorf("discord link scopes = %v, want [bot]", discord.OAuth2.LinkScopes)
	}
	if discord.OAuth2.LinkAuthParams["permissions"] != "68672" {
		t.Errorf("discord link auth params = %+v", discord.OAuth2.LinkAuthParams)
	}
	if !discord.Installable() || discord.OAuth2.Install == nil {
		t.Fatalf("discord should be installable: %+v", discord.OAuth2)
	}
	if len(discord.OAuth2.Install.Scopes) != 1 || discord.OAuth2.Install.Scopes[0] != "bot" {
		t.Errorf("discord install scopes = %v, want [bot]", discord.OAuth2.Install.Scopes)
	}
	if discord.OAuth2.Install.AuthParams["permissions"] != "68672" {
		t.Errorf("discord install auth params = %+v", discord.OAuth2.Install.AuthParams)
	}
	installURL, err := discord.InstallURL()
	if err != nil {
		t.Fatalf("discord install URL: %v", err)
	}
	if strings.Contains(installURL, "discord-secret") || strings.Contains(installURL, "client_secret") {
		t.Fatalf("install URL leaks client secret: %s", installURL)
	}
	parsedInstall, err := url.Parse(installURL)
	if err != nil {
		t.Fatalf("parse install URL: %v", err)
	}
	if parsedInstall.Scheme != "https" || parsedInstall.Host != "discord.com" || parsedInstall.Path != "/oauth2/authorize" {
		t.Errorf("unexpected install URL: %s", installURL)
	}
	installQuery := parsedInstall.Query()
	if installQuery.Get("client_id") != "discord-id" {
		t.Errorf("install client_id = %q", installQuery.Get("client_id"))
	}
	if installQuery.Get("scope") != "bot" {
		t.Errorf("install scope = %q, want bot", installQuery.Get("scope"))
	}
	if installQuery.Get("permissions") != "68672" {
		t.Errorf("install permissions = %q, want 68672", installQuery.Get("permissions"))
	}
	if installQuery.Get("client_secret") != "" {
		t.Errorf("install URL contains client_secret: %s", installURL)
	}
	if !discord.Configured() {
		t.Error("discord should be configured")
	}

	cfg, err := discord.OAuth2Config("https://api.example.com/providers/discord/callback")
	if err != nil {
		t.Fatalf("oauth config: %v", err)
	}
	authURL, err := url.Parse(cfg.AuthCodeURL("state"))
	if err != nil {
		t.Fatalf("parse auth URL: %v", err)
	}
	if authURL.Scheme != "https" || authURL.Host != "discord.com" || authURL.Path != "/oauth2/authorize" {
		t.Errorf("unexpected auth URL: %s", authURL)
	}
	query := authURL.Query()
	if query.Get("client_id") != "discord-id" {
		t.Errorf("client_id = %q", query.Get("client_id"))
	}
	if query.Get("state") != "state" {
		t.Errorf("state = %q", query.Get("state"))
	}
	if query.Get("redirect_uri") != "https://api.example.com/providers/discord/callback" {
		t.Errorf("redirect_uri = %q", query.Get("redirect_uri"))
	}
	for _, scope := range []string{"identify", "email", "guilds"} {
		if !strings.Contains(query.Get("scope"), scope) {
			t.Errorf("scope %q missing from authorization URL: %q", scope, query.Get("scope"))
		}
	}

	unconfigured, err := providers.Load(nil)
	if err != nil {
		t.Fatalf("load empty: %v", err)
	}
	discord, _ = unconfigured.Get("discord")
	if discord.Configured() {
		t.Error("discord should not be configured without credentials")
	}
	if _, err := discord.OAuth2Config("https://example.com/callback"); !errors.Is(err, providers.ErrNotConfigured) {
		t.Errorf("expected ErrNotConfigured, got %v", err)
	}
	if _, err := discord.InstallURL(); !errors.Is(err, providers.ErrNotConfigured) {
		t.Errorf("install URL: expected ErrNotConfigured, got %v", err)
	}
}

func TestProviderClonesLinkAndInstallConfig(t *testing.T) {
	registry := providers.NewRegistry()
	original := providers.Provider{
		ID:   "custom",
		Name: "Custom",
		Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID:        "client",
			ClientSecret:    "secret",
			AuthURL:         "https://example.com/authorize",
			TokenURL:        "https://example.com/token",
			Scopes:          []string{"read"},
			LinkScopes:      []string{"bot"},
			LinkAuthParams:  map[string]string{"permissions": "8"},
			LoginAuthParams: map[string]string{"prompt": "consent"},
			Install: &providers.InstallConfig{
				Scopes:     []string{"bot"},
				AuthParams: map[string]string{"permissions": "8"},
			},
		},
	}
	if err := registry.Register(original); err != nil {
		t.Fatalf("register: %v", err)
	}

	first, ok := registry.Get("custom")
	if !ok {
		t.Fatal("provider missing")
	}
	first.OAuth2.LinkScopes[0] = "changed"
	first.OAuth2.LinkAuthParams["permissions"] = "0"
	first.OAuth2.Install.Scopes[0] = "changed"
	first.OAuth2.Install.AuthParams["permissions"] = "0"
	first.OAuth2.LoginAuthParams["prompt"] = "none"

	second, _ := registry.Get("custom")
	if second.OAuth2.LinkScopes[0] != "bot" {
		t.Errorf("link scopes shared: %v", second.OAuth2.LinkScopes)
	}
	if second.OAuth2.LinkAuthParams["permissions"] != "8" {
		t.Errorf("link auth params shared: %+v", second.OAuth2.LinkAuthParams)
	}
	if second.OAuth2.Install.Scopes[0] != "bot" {
		t.Errorf("install scopes shared: %v", second.OAuth2.Install.Scopes)
	}
	if second.OAuth2.Install.AuthParams["permissions"] != "8" {
		t.Errorf("install auth params shared: %+v", second.OAuth2.Install.AuthParams)
	}
	if second.OAuth2.LoginAuthParams["prompt"] != "consent" {
		t.Errorf("login auth params shared: %+v", second.OAuth2.LoginAuthParams)
	}
}

func TestInstallURLErrorsAndEncoding(t *testing.T) {
	webhook := providers.Provider{ID: "webhook", Name: "Webhook", Auth: providers.AuthNone}
	if _, err := webhook.InstallURL(); !errors.Is(err, providers.ErrNotOAuth2) {
		t.Errorf("non-oauth install: expected ErrNotOAuth2, got %v", err)
	}

	plain := providers.Provider{
		ID:   "plain",
		Name: "Plain",
		Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID:     "client",
			ClientSecret: "secret",
			AuthURL:      "https://example.com/authorize",
			TokenURL:     "https://example.com/token",
		},
	}
	if plain.Installable() {
		t.Error("plain provider should not be installable")
	}
	if _, err := plain.InstallURL(); !errors.Is(err, providers.ErrNotInstallable) {
		t.Errorf("plain install: expected ErrNotInstallable, got %v", err)
	}

	installable := providers.Provider{
		ID:   "installable",
		Name: "Installable",
		Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID:     "client id",
			ClientSecret: "top-secret",
			AuthURL:      "https://example.com/authorize?prompt=select_account&client_secret=leak",
			TokenURL:     "https://example.com/token",
			Install: &providers.InstallConfig{
				Scopes: []string{"bot", "applications.commands", "bot"},
				AuthParams: map[string]string{
					"permissions":   "68672",
					"guild_id":      "123 456",
					"client_secret": "also-nope",
				},
			},
		},
	}
	installURL, err := installable.InstallURL()
	if err != nil {
		t.Fatalf("install URL: %v", err)
	}
	if strings.Contains(installURL, "top-secret") || strings.Contains(installURL, "also-nope") || strings.Contains(installURL, "leak") {
		t.Fatalf("install URL leaks a secret: %s", installURL)
	}
	parsed, err := url.Parse(installURL)
	if err != nil {
		t.Fatalf("parse install URL: %v", err)
	}
	query := parsed.Query()
	if query.Get("client_id") != "client id" {
		t.Errorf("client_id = %q", query.Get("client_id"))
	}
	if query.Get("scope") != "bot applications.commands" {
		t.Errorf("scope = %q", query.Get("scope"))
	}
	if query.Get("permissions") != "68672" {
		t.Errorf("permissions = %q", query.Get("permissions"))
	}
	if query.Get("guild_id") != "123 456" {
		t.Errorf("guild_id = %q", query.Get("guild_id"))
	}
	if query.Get("prompt") != "select_account" {
		t.Errorf("prompt = %q", query.Get("prompt"))
	}
	if query.Get("client_secret") != "" {
		t.Errorf("client_secret present: %s", installURL)
	}
	if !strings.Contains(installURL, "scope=bot+applications.commands") {
		t.Errorf("scope is not URL-encoded as expected: %s", installURL)
	}
	if !strings.Contains(installURL, "guild_id=123+456") {
		t.Errorf("guild_id is not URL-encoded as expected: %s", installURL)
	}
}
