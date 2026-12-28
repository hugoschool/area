// Package config loads the backend configuration from the environment.
package config

import (
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/oidc"
	"github.com/hugoschool/area/backend/providers"
)

const defaultPort = "8080"

// Config holds all environment-backed settings of the backend.
type Config struct {
	Database       Database
	Server         Server
	Auth           Auth
	OIDC           oidc.Config
	OAuthProviders map[string]providers.OAuth2Credentials
	Connectors     Connectors
}

// Database holds the PostgreSQL connection string and pool settings.
type Database struct {
	URL             string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
}

// Options returns the connection pool settings for database.Connect.
func (d Database) Options() database.Options {
	return database.Options{
		MaxOpenConns:    d.MaxOpenConns,
		MaxIdleConns:    d.MaxIdleConns,
		ConnMaxLifetime: d.ConnMaxLifetime,
	}
}

// Server holds HTTP listener and CORS settings.
type Server struct {
	Port               string
	CORSAllowedOrigins []string
}

// Auth holds JWT, public URL and OAuth callback cookie settings.
type Auth struct {
	JWTSecret     string
	PublicBaseURL string
	FrontendURL   string
	CookieSecure  bool
}

// Connectors holds settings for outbound connector HTTP requests.
type Connectors struct {
	GitHubAPIBaseURL         string
	GoogleAPIBaseURL         string
	GoogleGmailAPIBaseURL    string
	GoogleCalendarAPIBaseURL string
	GooglePollInterval       time.Duration
	DiscordAPIBaseURL        string
	DiscordGatewayURL        string
	DiscordBotToken          string
	AllowPrivateTargets      bool
}

// Load reads the complete backend configuration from lookup.
func Load(lookup func(string) string) Config {
	if lookup == nil {
		lookup = func(string) string { return "" }
	}
	return Config{
		Database: Database{
			URL:             lookup("DATABASE_URL"),
			MaxOpenConns:    envInt(lookup, "DB_MAX_OPEN_CONNS", database.DefaultMaxOpenConns),
			MaxIdleConns:    envInt(lookup, "DB_MAX_IDLE_CONNS", database.DefaultMaxIdleConns),
			ConnMaxLifetime: envDuration(lookup, "DB_CONN_MAX_LIFETIME", database.DefaultConnMaxLifetime),
		},
		Server: Server{
			Port:               envPort(lookup),
			CORSAllowedOrigins: corsAllowedOrigins(lookup),
		},
		Auth: Auth{
			JWTSecret:     lookup("JWT_SECRET"),
			PublicBaseURL: strings.TrimRight(lookup("PUBLIC_BASE_URL"), "/"),
			FrontendURL:   strings.TrimRight(lookup("FRONTEND_URL"), "/"),
			CookieSecure:  oauthCookieSecure(lookup),
		},
		OIDC:           oidc.ConfigFromEnv(lookup),
		OAuthProviders: oauthProviders(lookup),
		Connectors: Connectors{
			GitHubAPIBaseURL:         lookup("GITHUB_API_BASE_URL"),
			GoogleAPIBaseURL:         lookup("GOOGLE_API_BASE_URL"),
			GoogleGmailAPIBaseURL:    lookup("GOOGLE_GMAIL_API_BASE_URL"),
			GoogleCalendarAPIBaseURL: lookup("GOOGLE_CALENDAR_API_BASE_URL"),
			GooglePollInterval:       envDuration(lookup, "GOOGLE_POLL_INTERVAL", 60*time.Second),
			DiscordAPIBaseURL:        lookup("DISCORD_API_BASE_URL"),
			DiscordGatewayURL:        lookup("DISCORD_GATEWAY_URL"),
			DiscordBotToken:          lookup("DISCORD_BOT_TOKEN"),
			AllowPrivateTargets:      strings.EqualFold(lookup("WEBHOOK_ALLOW_PRIVATE_TARGETS"), "true"),
		},
	}
}

func envPort(lookup func(string) string) string {
	if port := lookup("PORT"); port != "" {
		return port
	}
	return defaultPort
}

func corsAllowedOrigins(lookup func(string) string) []string {
	origins := []string{
		"http://localhost:5173", // local web dev server
		"http://localhost:3000", // docker web dev server
		"http://localhost",      // Capacitor Android (http scheme)
		"https://localhost",     // Capacitor Android (default https scheme)
	}
	if raw := lookup("CORS_ALLOWED_ORIGINS"); raw != "" {
		origins = nil
		for _, origin := range strings.Split(raw, ",") {
			if origin = strings.TrimSpace(origin); origin != "" {
				origins = append(origins, origin)
			}
		}
	}
	return origins
}

func oauthCookieSecure(lookup func(string) string) bool {
	value := lookup("OAUTH_COOKIE_SECURE")
	if value == "" {
		return true
	}
	secure, err := strconv.ParseBool(value)
	if err != nil {
		return true
	}
	return secure
}

func oauthProviders(lookup func(string) string) map[string]providers.OAuth2Credentials {
	ids := providers.BuiltinOAuth2IDs()
	credentials := make(map[string]providers.OAuth2Credentials, len(ids))
	for _, id := range ids {
		credentials[id] = providers.OAuth2Credentials{
			ClientID:     lookup(providers.EnvName(id, "CLIENT_ID")),
			ClientSecret: lookup(providers.EnvName(id, "CLIENT_SECRET")),
		}
	}
	return credentials
}

func envInt(lookup func(string) string, name string, fallback int) int {
	raw := lookup(name)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		log.Printf("database: invalid %s=%q, using %d", name, raw, fallback)
		return fallback
	}
	return value
}

func envDuration(lookup func(string) string, name string, fallback time.Duration) time.Duration {
	raw := lookup(name)
	if raw == "" {
		return fallback
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		log.Printf("database: invalid %s=%q, using %s", name, raw, fallback)
		return fallback
	}
	return value
}
