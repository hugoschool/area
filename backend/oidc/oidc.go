// Package oidc implements the OpenID Connect authorization code flow used to
// authenticate users. It is independent from provider OAuth 2.0 linking: OIDC
// establishes identity and does not persist delegated access tokens.
package oidc

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	coreoidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	defaultProviderID  = "oidc"
	defaultDisplayName = "OpenID Connect"
	requestTimeout     = 10 * time.Second
	defaultCacheTTL    = 5 * time.Minute
	clockSkewLeeway    = 30 * time.Second
)

// ErrNotConfigured is returned when mandatory OIDC settings are missing.
var ErrNotConfigured = errors.New("oidc: not configured")

// Config holds the static configuration of a single OpenID Connect provider.
type Config struct {
	ProviderID   string
	Name         string
	Description  string
	IssuerURL    string
	ClientID     string
	ClientSecret string
	Scopes       []string
}

// ConfigFromEnv reads the OIDC provider configuration from environment-like
// variables. A missing issuer, client ID or client secret disables the flow.
func ConfigFromEnv(lookup func(string) string) Config {
	rawProviderID := lookup("OIDC_PROVIDER_ID")
	providerID := strings.TrimSpace(rawProviderID)
	if rawProviderID == "" {
		providerID = defaultProviderID
	}
	name := strings.TrimSpace(lookup("OIDC_DISPLAY_NAME"))
	if name == "" {
		name = defaultDisplayName
	}
	description := strings.TrimSpace(lookup("OIDC_PROVIDER_DESCRIPTION"))
	if description == "" {
		description = "Sign in with an OpenID Connect provider."
	}

	scopes := strings.Fields(lookup("OIDC_SCOPES"))
	if len(scopes) == 0 {
		scopes = []string{"openid", "profile", "email"}
	}
	hasOpenID := false
	for _, scope := range scopes {
		if scope == "openid" {
			hasOpenID = true
			break
		}
	}
	if !hasOpenID {
		scopes = append([]string{"openid"}, scopes...)
	}

	return Config{
		ProviderID:   providerID,
		Name:         name,
		Description:  description,
		IssuerURL:    strings.TrimRight(strings.TrimSpace(lookup("OIDC_ISSUER_URL")), "/"),
		ClientID:     strings.TrimSpace(lookup("OIDC_CLIENT_ID")),
		ClientSecret: strings.TrimSpace(lookup("OIDC_CLIENT_SECRET")),
		Scopes:       append([]string(nil), scopes...),
	}
}

// Metadata is the subset of an OIDC discovery document needed by the flow.
type Metadata struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

// Profile is the identity returned by an OIDC login.
type Profile struct {
	ID       string
	Username string
	Email    string
}

// Client performs discovery, authorization-code exchange and ID token
// verification for a single configured OIDC provider.
type Client struct {
	Config     Config
	HTTPClient *http.Client
	// CacheTTL controls how long discovery metadata is cached before it is
	// refreshed. Non-positive values use a default of five minutes.
	CacheTTL time.Duration

	mu              sync.Mutex
	provider        *coreoidc.Provider
	metadata        *Metadata
	metadataFetched time.Time
}

// NewClientFromEnv builds a client from environment variables.
func NewClientFromEnv(lookup func(string) string) *Client {
	return NewClient(ConfigFromEnv(lookup))
}

// NewClient builds a client from a static configuration. Valid provider IDs
// are enforced by Configured; empty or reserved IDs refuse the OIDC flow.
func NewClient(config Config) *Client {
	config.IssuerURL = strings.TrimRight(strings.TrimSpace(config.IssuerURL), "/")
	if config.Name == "" {
		config.Name = defaultDisplayName
	}
	config.Scopes = append([]string(nil), config.Scopes...)
	if len(config.Scopes) == 0 {
		config.Scopes = []string{"openid", "profile", "email"}
	}
	return &Client{
		Config:     config,
		HTTPClient: &http.Client{Timeout: requestTimeout},
		CacheTTL:   defaultCacheTTL,
	}
}

// ProviderID returns the URL-safe provider identifier.
func (c *Client) ProviderID() string {
	if c == nil {
		return ""
	}
	return c.Config.ProviderID
}

// Name returns the user-facing provider name.
func (c *Client) Name() string {
	if c == nil {
		return ""
	}
	return c.Config.Name
}

// Description returns the provider description shown by clients.
func (c *Client) Description() string {
	if c == nil {
		return ""
	}
	return c.Config.Description
}

// Configured reports whether enough settings are present to start a flow.
func (c *Client) Configured() bool {
	return c != nil &&
		ValidateProviderID(c.Config.ProviderID) == nil &&
		c.Config.IssuerURL != "" &&
		c.Config.ClientID != "" &&
		c.Config.ClientSecret != ""
}

// AuthURL builds the authorization URL for the configured provider. The
// caller must persist state, nonce and verifier in a signed state cookie and
// verify them in the callback.
func (c *Client) AuthURL(ctx context.Context, redirectURL, state, nonce, verifier string) (string, error) {
	if !c.Configured() {
		return "", ErrNotConfigured
	}
	provider, _, err := c.discover(ctx)
	if err != nil {
		return "", err
	}
	config := c.oauthConfig(provider, redirectURL)
	options := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}
	if nonce != "" {
		options = append(options, coreoidc.Nonce(nonce))
	}
	return config.AuthCodeURL(state, options...), nil
}

// Exchange redeems an authorization code, validates the returned ID token and
// returns the authenticated user's profile. Access and ID tokens are discarded.
func (c *Client) Exchange(ctx context.Context, redirectURL, code, verifier, nonce string) (Profile, error) {
	if !c.Configured() {
		return Profile{}, ErrNotConfigured
	}
	provider, metadata, err := c.discover(ctx)
	if err != nil {
		return Profile{}, err
	}
	ctx = coreoidc.ClientContext(ctx, c.httpClient())

	config := c.oauthConfig(provider, redirectURL)
	token, err := config.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return Profile{}, fmt.Errorf("oidc: token exchange failed: %w", err)
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return Profile{}, errors.New("oidc: token response has no id_token")
	}

	verifierConfig := &coreoidc.Config{
		ClientID: c.Config.ClientID,
		Now:      func() time.Time { return time.Now().Add(-clockSkewLeeway) },
	}
	idToken, err := provider.Verifier(verifierConfig).Verify(ctx, rawIDToken)
	if err != nil {
		return Profile{}, fmt.Errorf("oidc: invalid id_token: %w", err)
	}
	if nonce != "" && subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
		return Profile{}, errors.New("oidc: id_token nonce mismatch")
	}
	if idToken.Subject == "" {
		return Profile{}, errors.New("oidc: id_token has no subject")
	}

	var claims struct {
		Email             string `json:"email"`
		Name              string `json:"name"`
		PreferredUsername string `json:"preferred_username"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return Profile{}, fmt.Errorf("oidc: decoding id_token claims: %w", err)
	}

	profile := Profile{
		ID:       idToken.Subject,
		Username: firstNonEmpty(claims.PreferredUsername, claims.Name),
		Email:    claims.Email,
	}

	if metadata.UserinfoEndpoint != "" && token.AccessToken != "" {
		info, err := provider.UserInfo(ctx, oauth2.StaticTokenSource(token))
		if err != nil {
			return Profile{}, fmt.Errorf("oidc: fetching userinfo: %w", err)
		}
		if info.Subject == "" || info.Subject != idToken.Subject {
			return Profile{}, errors.New("oidc: userinfo subject does not match id_token subject")
		}
		var infoClaims struct {
			Name              string `json:"name"`
			PreferredUsername string `json:"preferred_username"`
		}
		if err := info.Claims(&infoClaims); err != nil {
			return Profile{}, fmt.Errorf("oidc: decoding userinfo: %w", err)
		}
		profile.Username = firstNonEmpty(infoClaims.PreferredUsername, infoClaims.Name, profile.Username)
		profile.Email = firstNonEmpty(info.Email, profile.Email)
	}

	return profile, nil
}

func (c *Client) oauthConfig(provider *coreoidc.Provider, redirectURL string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     c.Config.ClientID,
		ClientSecret: c.Config.ClientSecret,
		Endpoint:     provider.Endpoint(),
		RedirectURL:  redirectURL,
		Scopes:       append([]string(nil), c.Config.Scopes...),
	}
}

func (c *Client) discover(ctx context.Context) (*coreoidc.Provider, *Metadata, error) {
	c.mu.Lock()
	if c.provider != nil && c.metadata != nil && time.Since(c.metadataFetched) < c.cacheTTL() {
		provider := c.provider
		metadata := *c.metadata
		c.mu.Unlock()
		return provider, &metadata, nil
	}
	c.mu.Unlock()

	ctx = coreoidc.ClientContext(ctx, c.httpClient())
	provider, err := coreoidc.NewProvider(ctx, c.Config.IssuerURL)
	if err != nil {
		var mismatch *coreoidc.IssuerMismatchError
		if errors.As(err, &mismatch) {
			return nil, nil, fmt.Errorf("oidc: discovery issuer %q does not match configured issuer %q", mismatch.Discovered, mismatch.Provided)
		}
		return nil, nil, fmt.Errorf("oidc: fetching discovery document: %w", err)
	}
	var metadata Metadata
	if err := provider.Claims(&metadata); err != nil {
		return nil, nil, fmt.Errorf("oidc: decoding discovery document: %w", err)
	}
	if err := validateMetadata(c.Config.IssuerURL, &metadata); err != nil {
		return nil, nil, err
	}

	c.mu.Lock()
	c.provider = provider
	c.metadata = &metadata
	c.metadataFetched = time.Now()
	c.mu.Unlock()

	copy := metadata
	return provider, &copy, nil
}

func (c *Client) cacheTTL() time.Duration {
	if c.CacheTTL > 0 {
		return c.CacheTTL
	}
	return defaultCacheTTL
}

func validateMetadata(expectedIssuer string, metadata *Metadata) error {
	if strings.TrimRight(metadata.Issuer, "/") != expectedIssuer {
		return fmt.Errorf("oidc: discovery issuer %q does not match configured issuer %q", metadata.Issuer, expectedIssuer)
	}
	endpoints := []struct {
		name  string
		value string
	}{
		{"authorization endpoint", metadata.AuthorizationEndpoint},
		{"token endpoint", metadata.TokenEndpoint},
		{"JWKS URI", metadata.JWKSURI},
	}
	for _, endpoint := range endpoints {
		if err := validateEndpoint(endpoint.value); err != nil {
			return fmt.Errorf("oidc: invalid %s: %w", endpoint.name, err)
		}
	}
	if metadata.UserinfoEndpoint != "" {
		if err := validateEndpoint(metadata.UserinfoEndpoint); err != nil {
			return fmt.Errorf("oidc: invalid userinfo endpoint: %w", err)
		}
	}
	return nil
}

func validateEndpoint(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("%q is not an absolute http(s) URL", raw)
	}
	return nil
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return http.DefaultClient
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
