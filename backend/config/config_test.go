package config_test

import (
	"testing"
	"time"

	"github.com/hugoschool/area/backend/config"
)

func TestLoadReadsEnvironment(t *testing.T) {
	env := map[string]string{
		"DATABASE_URL":                  "postgres://example/db",
		"DB_MAX_OPEN_CONNS":             "30",
		"DB_MAX_IDLE_CONNS":             "8",
		"DB_CONN_MAX_LIFETIME":          "2h",
		"PORT":                          "9090",
		"CORS_ALLOWED_ORIGINS":          "https://web.example, https://admin.example",
		"JWT_SECRET":                    "secret",
		"PUBLIC_BASE_URL":               "https://api.example/",
		"FRONTEND_URL":                  "https://app.example/",
		"OAUTH_COOKIE_SECURE":           "false",
		"OAUTH_GITHUB_CLIENT_ID":        "github-id",
		"OAUTH_GITHUB_CLIENT_SECRET":    "github-secret",
		"OAUTH_GOOGLE_CLIENT_ID":        "google-id",
		"OAUTH_GOOGLE_CLIENT_SECRET":    "google-secret",
		"OIDC_PROVIDER_ID":              "company",
		"OIDC_ISSUER_URL":               "https://id.example/",
		"OIDC_CLIENT_ID":                "oidc-id",
		"OIDC_CLIENT_SECRET":            "oidc-secret",
		"GITHUB_API_BASE_URL":           "https://github.example",
		"GOOGLE_API_BASE_URL":           "https://google.example",
		"GOOGLE_GMAIL_API_BASE_URL":     "https://gmail.example",
		"GOOGLE_CALENDAR_API_BASE_URL":  "https://calendar.example",
		"GOOGLE_POLL_INTERVAL":          "45s",
		"DISCORD_API_BASE_URL":          "https://discord.example",
		"DISCORD_GATEWAY_URL":           "wss://gateway.example",
		"DISCORD_BOT_TOKEN":             "discord-bot-token",
		"WEBHOOK_ALLOW_PRIVATE_TARGETS": "TRUE",
	}

	cfg := config.Load(func(key string) string { return env[key] })
	if cfg.Database.URL != env["DATABASE_URL"] || cfg.Database.MaxOpenConns != 30 ||
		cfg.Database.MaxIdleConns != 8 || cfg.Database.ConnMaxLifetime != 2*time.Hour {
		t.Errorf("unexpected database config: %+v", cfg.Database)
	}
	if cfg.Server.Port != "9090" {
		t.Errorf("port = %q", cfg.Server.Port)
	}
	if len(cfg.Server.CORSAllowedOrigins) != 2 ||
		cfg.Server.CORSAllowedOrigins[0] != "https://web.example" ||
		cfg.Server.CORSAllowedOrigins[1] != "https://admin.example" {
		t.Errorf("unexpected CORS origins: %+v", cfg.Server.CORSAllowedOrigins)
	}
	if cfg.Auth.JWTSecret != "secret" || cfg.Auth.PublicBaseURL != "https://api.example" ||
		cfg.Auth.FrontendURL != "https://app.example" || cfg.Auth.CookieSecure {
		t.Errorf("unexpected auth config: %+v", cfg.Auth)
	}
	if cfg.OIDC.ProviderID != "company" || cfg.OIDC.IssuerURL != "https://id.example" ||
		cfg.OIDC.ClientID != "oidc-id" || cfg.OIDC.ClientSecret != "oidc-secret" {
		t.Errorf("unexpected OIDC config: %+v", cfg.OIDC)
	}
	if cfg.OAuthProviders["github"].ClientID != "github-id" ||
		cfg.OAuthProviders["github"].ClientSecret != "github-secret" ||
		cfg.OAuthProviders["google"].ClientID != "google-id" ||
		cfg.OAuthProviders["google"].ClientSecret != "google-secret" {
		t.Errorf("unexpected OAuth providers: %+v", cfg.OAuthProviders)
	}
	if cfg.Connectors.GitHubAPIBaseURL != "https://github.example" ||
		cfg.Connectors.GoogleAPIBaseURL != "https://google.example" ||
		cfg.Connectors.GoogleGmailAPIBaseURL != "https://gmail.example" ||
		cfg.Connectors.GoogleCalendarAPIBaseURL != "https://calendar.example" ||
		cfg.Connectors.GooglePollInterval != 45*time.Second ||
		cfg.Connectors.DiscordAPIBaseURL != "https://discord.example" ||
		cfg.Connectors.DiscordGatewayURL != "wss://gateway.example" ||
		cfg.Connectors.DiscordBotToken != "discord-bot-token" ||
		!cfg.Connectors.AllowPrivateTargets {
		t.Errorf("unexpected connector config: %+v", cfg.Connectors)
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg := config.Load(nil)
	if cfg.Server.Port != "8080" {
		t.Errorf("default port = %q", cfg.Server.Port)
	}
	if len(cfg.Server.CORSAllowedOrigins) != 4 {
		t.Errorf("unexpected default CORS origins: %+v", cfg.Server.CORSAllowedOrigins)
	}
	if !cfg.Auth.CookieSecure {
		t.Error("OAuth cookies should be secure by default")
	}
	if cfg.Database.MaxOpenConns != 20 || cfg.Database.MaxIdleConns != 5 ||
		cfg.Database.ConnMaxLifetime != 30*time.Minute {
		t.Errorf("unexpected default database config: %+v", cfg.Database)
	}
	if cfg.Connectors.AllowPrivateTargets {
		t.Error("private webhook targets must be blocked by default")
	}
	for _, id := range []string{"github", "google"} {
		if _, ok := cfg.OAuthProviders[id]; !ok {
			t.Errorf("missing OAuth provider credentials for %q", id)
		}
	}
}
