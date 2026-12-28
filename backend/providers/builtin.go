package providers

import (
	"fmt"
	"strings"
)

// OAuth2Credentials holds the client credentials configured for a provider.
type OAuth2Credentials struct {
	ClientID     string
	ClientSecret string
}

// Load builds a registry from the built-in provider declarations and the
// OAuth 2.0 credentials keyed by provider ID.
func Load(credentials map[string]OAuth2Credentials) (*Registry, error) {
	registry := NewRegistry()
	for _, p := range builtins() {
		applyCredentials(&p, credentials[p.ID])
		if err := registry.Register(p); err != nil {
			return nil, err
		}
	}
	return registry, nil
}

// BuiltinOAuth2IDs returns the IDs of the built-in providers that use OAuth 2.0.
func BuiltinOAuth2IDs() []string {
	var ids []string
	for _, p := range builtins() {
		if p.OAuth2 != nil {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

func applyCredentials(p *Provider, credentials OAuth2Credentials) {
	if p.OAuth2 == nil {
		return
	}

	p.OAuth2.ClientID = credentials.ClientID
	p.OAuth2.ClientSecret = credentials.ClientSecret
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
			Description: "Gmail and Google Calendar events and actions.",
			Auth:        AuthOAuth2,
			OAuth2: &OAuth2Config{
				AuthURL:  "https://accounts.google.com/o/oauth2/v2/auth",
				TokenURL: "https://oauth2.googleapis.com/token",
				Scopes: []string{
					"openid",
					"email",
					"https://www.googleapis.com/auth/calendar.events",
					"https://www.googleapis.com/auth/gmail.readonly",
					"https://www.googleapis.com/auth/gmail.send",
				},
				// Google only returns a refresh token with offline access and a
				// fresh consent prompt.
				LoginAuthParams: map[string]string{
					"access_type": "offline",
					"prompt":      "consent",
				},
			},
		},
		{
			ID:          "discord",
			Name:        "Discord",
			Description: "Messages and reactions in Discord channels.",
			Auth:        AuthOAuth2,
			OAuth2: &OAuth2Config{
				AuthURL:  "https://discord.com/oauth2/authorize",
				TokenURL: "https://discord.com/api/oauth2/token",
				Scopes:   []string{"identify", "email", "guilds"},
				// Linking also prompts for the bot installation in the same
				// authorization flow: View Channel, Send Messages, Add
				// Reactions and Read Message History (permission integer 68672).
				LinkScopes: []string{"bot"},
				LinkAuthParams: map[string]string{
					"permissions": "68672",
				},
				Install: &InstallConfig{
					Scopes: []string{"bot"},
					AuthParams: map[string]string{
						"permissions": "68672",
					},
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
