// Package providers describes the external services AREA can connect to and
// how a user grants access to them.
package providers

import (
	"errors"
	"fmt"
	"net/url"

	"golang.org/x/oauth2"
)

// AuthType is the mechanism used to authorize a provider.
type AuthType string

const (
	// AuthNone is used by providers that need no user credentials (webhooks,
	// timers, public feeds, …).
	AuthNone AuthType = "none"
	// AuthOAuth2 delegates access to the provider with the OAuth 2.0
	// authorization code flow.
	AuthOAuth2 AuthType = "oauth2"
	// AuthAPIKey is used by providers that only issue a static token.
	AuthAPIKey AuthType = "api_key"
)

var (
	// ErrNotOAuth2 is returned when OAuth 2.0 settings are requested from a
	// provider that does not use OAuth 2.0.
	ErrNotOAuth2 = errors.New("providers: not an OAuth 2.0 provider")
	// ErrNotConfigured is returned when a provider uses OAuth 2.0 but its
	// client ID or client secret is missing.
	ErrNotConfigured = errors.New("providers: OAuth 2.0 credentials are not configured")
)

// OAuth2Config holds the static OAuth 2.0 endpoints of a provider and the
// credentials read from the environment.
type OAuth2Config struct {
	ClientID     string
	ClientSecret string
	AuthURL      string
	TokenURL     string
	Scopes       []string
	// LoginAuthParams are extra authorization query parameters sent when the
	// provider is used for external login (for example offline access and a
	// consent prompt). They do not affect workflow provider linking.
	LoginAuthParams map[string]string
}

// Configured reports whether the provider has enough credentials to start an
// OAuth 2.0 flow.
func (c OAuth2Config) Configured() bool {
	return c.ClientID != "" && c.ClientSecret != ""
}

// Config builds an oauth2.Config for the given callback URL.
func (c OAuth2Config) Config(redirectURL string) (*oauth2.Config, error) {
	if c.AuthURL == "" || c.TokenURL == "" {
		return nil, ErrNotOAuth2
	}
	if !c.Configured() {
		return nil, ErrNotConfigured
	}

	return &oauth2.Config{
		ClientID:     c.ClientID,
		ClientSecret: c.ClientSecret,
		Endpoint: oauth2.Endpoint{
			AuthURL:  c.AuthURL,
			TokenURL: c.TokenURL,
		},
		RedirectURL: redirectURL,
		Scopes:      append([]string(nil), c.Scopes...),
	}, nil
}

// Provider is an external service known by the server.
type Provider struct {
	ID          string
	Name        string
	Description string
	Auth        AuthType
	OAuth2      *OAuth2Config
}

// Configured reports whether the provider can currently be used. Providers
// that need no credentials are always usable. API key providers stay
// unconfigured until API key storage is implemented.
func (p Provider) Configured() bool {
	switch p.Auth {
	case AuthNone:
		return true
	case AuthOAuth2:
		return p.OAuth2 != nil && p.OAuth2.Configured()
	default:
		return false
	}
}

// OAuth2Config builds the oauth2.Config of an OAuth 2.0 provider.
func (p Provider) OAuth2Config(redirectURL string) (*oauth2.Config, error) {
	if p.Auth != AuthOAuth2 || p.OAuth2 == nil {
		return nil, ErrNotOAuth2
	}
	return p.OAuth2.Config(redirectURL)
}

// Validate checks the static declaration of a provider.
func (p Provider) Validate() error {
	if p.ID == "" {
		return errors.New("providers: provider ID is empty")
	}
	if p.Name == "" {
		return fmt.Errorf("providers: %q has no name", p.ID)
	}

	switch p.Auth {
	case AuthNone, AuthAPIKey:
		if p.OAuth2 != nil {
			return fmt.Errorf("providers: %q has OAuth 2.0 settings but auth type %q", p.ID, p.Auth)
		}
	case AuthOAuth2:
		if p.OAuth2 == nil {
			return fmt.Errorf("providers: %q uses OAuth 2.0 but has no settings", p.ID)
		}
		if err := p.OAuth2.validate(); err != nil {
			return fmt.Errorf("providers: %q: %w", p.ID, err)
		}
	default:
		return fmt.Errorf("providers: %q has unknown auth type %q", p.ID, p.Auth)
	}

	return nil
}

func (c OAuth2Config) validate() error {
	endpoints := []struct {
		name string
		raw  string
	}{
		{"auth URL", c.AuthURL},
		{"token URL", c.TokenURL},
	}

	for _, endpoint := range endpoints {
		u, err := url.Parse(endpoint.raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("invalid %s %q", endpoint.name, endpoint.raw)
		}
	}
	return nil
}

func cloneProvider(p Provider) Provider {
	if p.OAuth2 != nil {
		oauth := *p.OAuth2
		oauth.Scopes = append([]string(nil), p.OAuth2.Scopes...)
		if p.OAuth2.LoginAuthParams != nil {
			oauth.LoginAuthParams = make(map[string]string, len(p.OAuth2.LoginAuthParams))
			for key, value := range p.OAuth2.LoginAuthParams {
				oauth.LoginAuthParams[key] = value
			}
		}
		p.OAuth2 = &oauth
	}
	return p
}
