package providers

import (
	"fmt"
	"os"
	"strings"
	"sync"
)

var (
	defaultOnce     sync.Once
	defaultRegistry *Registry
	defaultErr      error
)

// Default returns the registry built from the process environment. The
// registry is loaded once, on first use.
func Default() *Registry {
	defaultOnce.Do(func() {
		defaultRegistry, defaultErr = Load(os.Getenv)
	})
	if defaultErr != nil {
		panic(defaultErr)
	}
	return defaultRegistry
}

// Load builds a registry from the built-in provider declarations and the OAuth
// 2.0 credentials returned by lookup.
func Load(lookup func(string) string) (*Registry, error) {
	registry := NewRegistry()
	for _, p := range builtins() {
		applyCredentials(&p, lookup)
		if err := registry.Register(p); err != nil {
			return nil, err
		}
	}
	return registry, nil
}

func applyCredentials(p *Provider, lookup func(string) string) {
	if p.OAuth2 == nil {
		return
	}

	p.OAuth2.ClientID = lookup(EnvName(p.ID, "CLIENT_ID"))
	p.OAuth2.ClientSecret = lookup(EnvName(p.ID, "CLIENT_SECRET"))
}

func builtins() []Provider {
	return []Provider{
		{
			ID:          "github",
			Name:        "GitHub",
			Description: "Repositories, issues and pull requests.",
			Auth:        AuthOAuth2,
			OAuth2: &OAuth2Config{
				AuthURL:  "https://github.com/login/oauth/authorize",
				TokenURL: "https://github.com/login/oauth/access_token",
				Scopes:   []string{"read:user", "repo", "admin:repo_hook"},
			},
		},
		{
			ID:          "google",
			Name:        "Google",
			Description: "Google account and calendar events.",
			Auth:        AuthOAuth2,
			OAuth2: &OAuth2Config{
				AuthURL:  "https://accounts.google.com/o/oauth2/v2/auth",
				TokenURL: "https://oauth2.googleapis.com/token",
				Scopes:   []string{"openid", "email", "https://www.googleapis.com/auth/calendar.events"},
				// Google only returns a refresh token with offline access and a
				// fresh consent prompt.
				LoginAuthParams: map[string]string{
					"access_type": "offline",
					"prompt":      "consent",
				},
			},
		},
		{
			ID:          "rss",
			Name:        "RSS / Atom",
			Description: "Public feeds and their new items.",
			Auth:        AuthNone,
		},
		{
			ID:          "timer",
			Name:        "Timer",
			Description: "Time-based triggers and delays.",
			Auth:        AuthNone,
		},
		{
			ID:          "webhook",
			Name:        "Webhook",
			Description: "Inbound webhooks and outbound HTTP requests.",
			Auth:        AuthNone,
		},
	}
}

// EnvName returns the environment variable holding a provider OAuth 2.0
// credential, for example EnvName("github", "CLIENT_ID").
func EnvName(providerID, credential string) string {
	return fmt.Sprintf("OAUTH_%s_%s", strings.ToUpper(strings.ReplaceAll(providerID, "-", "_")), credential)
}
