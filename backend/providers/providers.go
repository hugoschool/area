// Package providers describes the external services AREA can connect to and
// how a user grants access to them.
package providers

import (
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"unicode"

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
	// ErrNotInstallable is returned when a provider does not declare a bot
	// installation flow.
	ErrNotInstallable = errors.New("providers: provider does not support installation")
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
	// LinkScopes are additional scopes requested only when linking a provider
	// account to an existing user. They apply only to provider account linking
	// and not to external login, token refresh, or bot installation.
	LinkScopes []string
	// LinkAuthParams are extra authorization query parameters sent only when
	// linking a provider account. They apply only to provider account linking
	// and not to external login, token refresh, or bot installation.
	LinkAuthParams map[string]string
	// Install configures an optional bot-only authorization/install flow that
	// reuses AuthURL and ClientID. It is never used for user login or account
	// linking and never includes the client secret.
	Install *InstallConfig
}

// InstallConfig describes a bot-only authorization/install flow.
type InstallConfig struct {
	// Scopes are requested when installing the application, for example "bot".
	Scopes []string
	// AuthParams are extra authorization query parameters such as "permissions".
	AuthParams map[string]string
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

// MergeScopes returns unique non-empty OAuth scopes in first-seen order.
func MergeScopes(groups ...[]string) []string {
	merged := make([]string, 0)
	seen := make(map[string]struct{})
	for _, group := range groups {
		for _, scope := range group {
			scope = strings.TrimSpace(scope)
			if scope == "" {
				continue
			}
			if _, ok := seen[scope]; ok {
				continue
			}
			seen[scope] = struct{}{}
			merged = append(merged, scope)
		}
	}
	return merged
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

// Installable reports whether the provider declares a bot-only install flow.
func (p Provider) Installable() bool {
	return p.Auth == AuthOAuth2 && p.OAuth2 != nil && p.OAuth2.Install != nil
}

// InstallURL builds the bot-only authorization/install URL declared by the
// provider. It uses the provider's AuthURL and client ID, encodes the install
// scopes and sorted auth parameters, and never includes the client secret.
func (p Provider) InstallURL() (string, error) {
	if p.Auth != AuthOAuth2 || p.OAuth2 == nil {
		return "", ErrNotOAuth2
	}
	if p.OAuth2.Install == nil {
		return "", ErrNotInstallable
	}
	if !p.OAuth2.Configured() {
		return "", ErrNotConfigured
	}

	u, err := url.Parse(p.OAuth2.AuthURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", ErrNotOAuth2
	}
	query := u.Query()
	keys := make([]string, 0, len(p.OAuth2.Install.AuthParams))
	for key := range p.OAuth2.Install.AuthParams {
		if strings.EqualFold(key, "client_secret") {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		query.Set(key, p.OAuth2.Install.AuthParams[key])
	}
	query.Set("client_id", p.OAuth2.ClientID)
	query.Set("scope", strings.Join(MergeScopes(p.OAuth2.Install.Scopes), " "))
	for key := range query {
		if strings.EqualFold(key, "client_secret") {
			query.Del(key)
		}
	}
	u.RawQuery = query.Encode()
	return u.String(), nil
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
	if err := validateScopes("scope", c.Scopes); err != nil {
		return err
	}
	if err := validateScopes("link scope", c.LinkScopes); err != nil {
		return err
	}
	if err := validateAuthParams("login auth param", c.LoginAuthParams); err != nil {
		return err
	}
	if err := validateAuthParams("link auth param", c.LinkAuthParams); err != nil {
		return err
	}
	if c.Install != nil {
		if err := validateScopes("install scope", c.Install.Scopes); err != nil {
			return err
		}
		if len(MergeScopes(c.Install.Scopes)) == 0 {
			return errors.New("install requires at least one scope")
		}
		if err := validateAuthParams("install auth param", c.Install.AuthParams); err != nil {
			return err
		}
	}
	return nil
}

func validateScopes(label string, scopes []string) error {
	for _, scope := range scopes {
		if scope == "" || scope != strings.TrimSpace(scope) || strings.IndexFunc(scope, unicode.IsSpace) >= 0 {
			return fmt.Errorf("invalid %s %q", label, scope)
		}
	}
	return nil
}

func validateAuthParams(label string, params map[string]string) error {
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if strings.TrimSpace(key) == "" || strings.ContainsAny(key, " \t\r\n") {
			return fmt.Errorf("invalid %s name %q", label, key)
		}
		if strings.EqualFold(key, "client_secret") {
			return fmt.Errorf("%s must not set client_secret", label)
		}
	}
	return nil
}

func cloneProvider(p Provider) Provider {
	if p.OAuth2 != nil {
		oauth := *p.OAuth2
		oauth.Scopes = append([]string(nil), p.OAuth2.Scopes...)
		oauth.LinkScopes = append([]string(nil), p.OAuth2.LinkScopes...)
		oauth.LoginAuthParams = cloneStringMap(p.OAuth2.LoginAuthParams)
		oauth.LinkAuthParams = cloneStringMap(p.OAuth2.LinkAuthParams)
		if p.OAuth2.Install != nil {
			install := *p.OAuth2.Install
			install.Scopes = append([]string(nil), p.OAuth2.Install.Scopes...)
			install.AuthParams = cloneStringMap(p.OAuth2.Install.AuthParams)
			oauth.Install = &install
		}
		p.OAuth2 = &oauth
	}
	return p
}

func cloneStringMap(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	cloned := make(map[string]string, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}
