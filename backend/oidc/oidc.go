// Package oidc implements the OpenID Connect authorization code flow used to
// authenticate users. It is independent from provider OAuth 2.0 linking: OIDC
// establishes identity and does not persist delegated access tokens.
package oidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/oauth2"
)

const (
	defaultProviderID  = "oidc"
	defaultDisplayName = "OpenID Connect"
	requestTimeout     = 10 * time.Second
	maxResponseBytes   = 1 << 20
	defaultCacheTTL    = 5 * time.Minute
	jwksCacheTTL       = 5 * time.Minute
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
	metadata        *Metadata
	metadataFetched time.Time
	keys            []verificationKey
	keysFetched     time.Time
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
	metadata, err := c.discover(ctx)
	if err != nil {
		return "", err
	}
	config := c.oauthConfig(metadata, redirectURL)
	options := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}
	if nonce != "" {
		options = append(options, oauth2.SetAuthURLParam("nonce", nonce))
	}
	return config.AuthCodeURL(state, options...), nil
}

// Exchange redeems an authorization code, validates the returned ID token and
// returns the authenticated user's profile. Access and ID tokens are discarded.
func (c *Client) Exchange(ctx context.Context, redirectURL, code, verifier, nonce string) (Profile, error) {
	if !c.Configured() {
		return Profile{}, ErrNotConfigured
	}
	metadata, err := c.discover(ctx)
	if err != nil {
		return Profile{}, err
	}

	config := c.oauthConfig(metadata, redirectURL)
	token, err := config.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return Profile{}, fmt.Errorf("oidc: token exchange failed: %w", err)
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return Profile{}, errors.New("oidc: token response has no id_token")
	}

	claims, err := c.verifyIDToken(ctx, metadata, rawIDToken)
	if err != nil {
		return Profile{}, err
	}
	if nonce != "" && subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(nonce)) != 1 {
		return Profile{}, errors.New("oidc: id_token nonce mismatch")
	}
	if claims.Subject == "" {
		return Profile{}, errors.New("oidc: id_token has no subject")
	}

	profile := Profile{
		ID:       claims.Subject,
		Username: firstNonEmpty(claims.PreferredUsername, claims.Name),
		Email:    claims.Email,
	}

	if metadata.UserinfoEndpoint != "" && token.AccessToken != "" {
		info, err := c.fetchUserinfo(ctx, metadata.UserinfoEndpoint, token.AccessToken, claims.Subject)
		if err != nil {
			return Profile{}, err
		}
		profile.Username = firstNonEmpty(info.PreferredUsername, info.Name, profile.Username)
		profile.Email = firstNonEmpty(info.Email, profile.Email)
	}

	return profile, nil
}

func (c *Client) oauthConfig(metadata *Metadata, redirectURL string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     c.Config.ClientID,
		ClientSecret: c.Config.ClientSecret,
		Endpoint: oauth2.Endpoint{
			AuthURL:  metadata.AuthorizationEndpoint,
			TokenURL: metadata.TokenEndpoint,
		},
		RedirectURL: redirectURL,
		Scopes:      append([]string(nil), c.Config.Scopes...),
	}
}

func (c *Client) discover(ctx context.Context) (*Metadata, error) {
	c.mu.Lock()
	if c.metadata != nil && time.Since(c.metadataFetched) < c.cacheTTL() {
		metadata := *c.metadata
		c.mu.Unlock()
		return &metadata, nil
	}
	c.mu.Unlock()

	discoveryURL := c.Config.IssuerURL + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discoveryURL, nil)
	if err != nil {
		return nil, fmt.Errorf("oidc: building discovery request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("oidc: fetching discovery document: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oidc: discovery endpoint returned %s", resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("oidc: reading discovery document: %w", err)
	}
	var metadata Metadata
	if err := json.Unmarshal(body, &metadata); err != nil {
		return nil, fmt.Errorf("oidc: decoding discovery document: %w", err)
	}
	if err := validateMetadata(c.Config.IssuerURL, &metadata); err != nil {
		return nil, err
	}

	c.mu.Lock()
	c.metadata = &metadata
	c.metadataFetched = time.Now()
	c.mu.Unlock()

	copy := metadata
	return &copy, nil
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

func (c *Client) fetchUserinfo(ctx context.Context, endpoint, accessToken, expectedSubject string) (userInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return userInfo{}, fmt.Errorf("oidc: building userinfo request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return userInfo{}, fmt.Errorf("oidc: fetching userinfo: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return userInfo{}, fmt.Errorf("oidc: userinfo endpoint returned %s", resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return userInfo{}, fmt.Errorf("oidc: reading userinfo: %w", err)
	}
	var info userInfo
	if err := json.Unmarshal(body, &info); err != nil {
		return userInfo{}, fmt.Errorf("oidc: decoding userinfo: %w", err)
	}
	if info.Subject == "" || info.Subject != expectedSubject {
		return userInfo{}, errors.New("oidc: userinfo subject does not match id_token subject")
	}
	return info, nil
}

type userInfo struct {
	Subject           string `json:"sub"`
	Email             string `json:"email"`
	Name              string `json:"name"`
	PreferredUsername string `json:"preferred_username"`
}

type idTokenClaims struct {
	Nonce             string `json:"nonce"`
	Email             string `json:"email"`
	Name              string `json:"name"`
	PreferredUsername string `json:"preferred_username"`
	jwt.RegisteredClaims
}

func (c *Client) verifyIDToken(ctx context.Context, metadata *Metadata, raw string) (idTokenClaims, error) {
	var claims idTokenClaims
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{
			"RS256", "RS384", "RS512",
			"PS256", "PS384", "PS512",
			"ES256", "ES384", "ES512",
		}),
		jwt.WithAudience(c.Config.ClientID),
		jwt.WithIssuer(metadata.Issuer),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(30*time.Second),
	)

	keyFunc := func(token *jwt.Token) (any, error) {
		kid, _ := token.Header["kid"].(string)
		alg, _ := token.Header["alg"].(string)

		keys, err := c.verificationKeys(ctx, false)
		if err != nil {
			return nil, err
		}
		if key, ok := selectVerificationKey(keys, kid, alg); ok {
			return key, nil
		}

		// The key may have rotated since the JWKS was cached.
		keys, err = c.verificationKeys(ctx, true)
		if err != nil {
			return nil, err
		}
		if key, ok := selectVerificationKey(keys, kid, alg); ok {
			return key, nil
		}
		return nil, errors.New("oidc: no matching signing key in JWKS")
	}

	if _, err := parser.ParseWithClaims(raw, &claims, keyFunc); err != nil {
		return idTokenClaims{}, fmt.Errorf("oidc: invalid id_token: %w", err)
	}
	return claims, nil
}

type verificationKey struct {
	Alg   string
	Key   any
	KeyID string
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

type jwksDocument struct {
	Keys []jwk `json:"keys"`
}

func (c *Client) verificationKeys(ctx context.Context, forceRefresh bool) ([]verificationKey, error) {
	c.mu.Lock()
	if !forceRefresh && len(c.keys) > 0 && time.Since(c.keysFetched) < jwksCacheTTL {
		keys := append([]verificationKey(nil), c.keys...)
		c.mu.Unlock()
		return keys, nil
	}
	c.mu.Unlock()

	metadata, err := c.discover(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, metadata.JWKSURI, nil)
	if err != nil {
		return nil, fmt.Errorf("oidc: building JWKS request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("oidc: fetching JWKS: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oidc: JWKS endpoint returned %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("oidc: reading JWKS: %w", err)
	}
	var document jwksDocument
	if err := json.Unmarshal(body, &document); err != nil {
		return nil, fmt.Errorf("oidc: decoding JWKS: %w", err)
	}
	keys := make([]verificationKey, 0, len(document.Keys))
	for _, key := range document.Keys {
		parsed, ok := parseJWK(key)
		if !ok {
			continue
		}
		keys = append(keys, parsed)
	}
	if len(keys) == 0 {
		return nil, errors.New("oidc: JWKS contains no usable signing key")
	}

	c.mu.Lock()
	c.keys = keys
	c.keysFetched = time.Now()
	c.mu.Unlock()

	return append([]verificationKey(nil), keys...), nil
}

func parseJWK(key jwk) (verificationKey, bool) {
	if key.Use != "" && key.Use != "sig" {
		return verificationKey{}, false
	}
	result := verificationKey{KeyID: key.Kid, Alg: key.Alg}
	switch key.Kty {
	case "RSA":
		nBytes, err := decodeBase64URL(key.N)
		if err != nil {
			return verificationKey{}, false
		}
		eBytes, err := decodeBase64URL(key.E)
		if err != nil {
			return verificationKey{}, false
		}
		e := new(big.Int).SetBytes(eBytes)
		if !e.IsInt64() || e.Int64() <= 0 || e.Int64() > int64(^uint(0)>>1) {
			return verificationKey{}, false
		}
		result.Key = &rsa.PublicKey{
			N: new(big.Int).SetBytes(nBytes),
			E: int(e.Int64()),
		}
		return result, true
	case "EC":
		var curve elliptic.Curve
		switch key.Crv {
		case "P-256":
			curve = elliptic.P256()
		case "P-384":
			curve = elliptic.P384()
		case "P-521":
			curve = elliptic.P521()
		default:
			return verificationKey{}, false
		}
		xBytes, err := decodeBase64URL(key.X)
		if err != nil {
			return verificationKey{}, false
		}
		yBytes, err := decodeBase64URL(key.Y)
		if err != nil {
			return verificationKey{}, false
		}
		x := new(big.Int).SetBytes(xBytes)
		y := new(big.Int).SetBytes(yBytes)
		coordinateSize := (curve.Params().BitSize + 7) / 8
		if x.BitLen() > coordinateSize*8 || y.BitLen() > coordinateSize*8 {
			return verificationKey{}, false
		}
		point := make([]byte, 1+2*coordinateSize)
		point[0] = 4
		x.FillBytes(point[1 : 1+coordinateSize])
		y.FillBytes(point[1+coordinateSize:])
		publicKey, err := ecdsa.ParseUncompressedPublicKey(curve, point)
		if err != nil {
			return verificationKey{}, false
		}
		result.Key = publicKey
		return result, true
	default:
		return verificationKey{}, false
	}
}

func decodeBase64URL(value string) ([]byte, error) {
	value = strings.TrimRight(value, "=")
	if value == "" {
		return nil, errors.New("empty base64url value")
	}
	return base64.RawURLEncoding.DecodeString(value)
}

func selectVerificationKey(keys []verificationKey, kid, alg string) (any, bool) {
	for _, key := range keys {
		if kid != "" && key.KeyID != kid {
			continue
		}
		if key.Alg != "" && key.Alg != alg {
			continue
		}
		if !algorithmMatchesKey(key.Key, alg) {
			continue
		}
		return key.Key, true
	}
	return nil, false
}

func algorithmMatchesKey(key any, alg string) bool {
	switch key.(type) {
	case *rsa.PublicKey:
		switch alg {
		case "RS256", "RS384", "RS512", "PS256", "PS384", "PS512":
			return true
		}
	case *ecdsa.PublicKey:
		switch alg {
		case "ES256", "ES384", "ES512":
			return true
		}
	}
	return false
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
