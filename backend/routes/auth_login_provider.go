package routes

import (
	"context"
	"errors"
	"net/http"
	"sort"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"

	"github.com/hugoschool/area/backend/identity"
	"github.com/hugoschool/area/backend/oauth"
	"github.com/hugoschool/area/backend/oidc"
	"github.com/hugoschool/area/backend/providers"
)

// loginProviderMetadata describes one external login provider.
type loginProviderMetadata struct {
	ID          string
	Name        string
	Description string
	Type        string
}

// loginProviderResult is the identity established by a successful login
// callback. ProviderToken is set only for workflow OAuth 2.0 providers whose
// delegated token is persisted in oauth_accounts.
type loginProviderResult struct {
	Profile       identity.Profile
	ProviderToken *oauth2.Token
}

// loginProvider is the common abstraction used by AuthHandler for built-in
// OAuth 2.0 providers and generic OIDC providers.
type loginProvider interface {
	Metadata() loginProviderMetadata
	Issuer() string
	LinksProviderAccount() bool
	NeedsNonce() bool
	AuthURL(ctx context.Context, redirectURL, state, nonce, verifier string) (string, error)
	Exchange(ctx context.Context, redirectURL, code, verifier, nonce string) (loginProviderResult, error)
}

type loginProviderError struct {
	status  int
	message string
}

func (e *loginProviderError) Error() string { return e.message }

func newLoginProviderError(status int, message string) error {
	return &loginProviderError{status: status, message: message}
}

func writeLoginProviderError(c *gin.Context, err error) {
	var providerErr *loginProviderError
	if errors.As(err, &providerErr) {
		c.JSON(providerErr.status, errorResponse{Error: providerErr.message})
		return
	}
	c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
}

type oidcLoginProvider struct {
	client *oidc.Client
}

func (p oidcLoginProvider) Metadata() loginProviderMetadata {
	return loginProviderMetadata{
		ID:          p.client.ProviderID(),
		Name:        p.client.Name(),
		Description: p.client.Description(),
		Type:        "oidc",
	}
}

func (p oidcLoginProvider) Issuer() string {
	return p.client.Config.IssuerURL
}

func (p oidcLoginProvider) LinksProviderAccount() bool { return false }

func (p oidcLoginProvider) NeedsNonce() bool { return true }

func (p oidcLoginProvider) AuthURL(ctx context.Context, redirectURL, state, nonce, verifier string) (string, error) {
	authURL, err := p.client.AuthURL(ctx, redirectURL, state, nonce, verifier)
	if err != nil {
		if errors.Is(err, oidc.ErrNotConfigured) {
			return "", newLoginProviderError(http.StatusServiceUnavailable, "provider is not configured")
		}
		return "", newLoginProviderError(http.StatusBadGateway, "oidc discovery failed")
	}
	return authURL, nil
}

func (p oidcLoginProvider) Exchange(ctx context.Context, redirectURL, code, verifier, nonce string) (loginProviderResult, error) {
	profile, err := p.client.Exchange(ctx, redirectURL, code, verifier, nonce)
	if err != nil {
		if errors.Is(err, oidc.ErrNotConfigured) {
			return loginProviderResult{}, newLoginProviderError(http.StatusServiceUnavailable, "provider is not configured")
		}
		return loginProviderResult{}, newLoginProviderError(http.StatusBadGateway, "oidc authentication failed")
	}
	return loginProviderResult{Profile: identity.Profile{
		ID:       profile.ID,
		Username: profile.Username,
		Email:    profile.Email,
	}}, nil
}

type oauth2LoginProvider struct {
	provider providers.Provider
	fetcher  oauth.Fetcher
}

func (p oauth2LoginProvider) Metadata() loginProviderMetadata {
	return loginProviderMetadata{
		ID:          p.provider.ID,
		Name:        p.provider.Name,
		Description: p.provider.Description,
		Type:        "oauth2",
	}
}

func (p oauth2LoginProvider) Issuer() string { return p.provider.ID }

func (p oauth2LoginProvider) LinksProviderAccount() bool { return true }

func (p oauth2LoginProvider) NeedsNonce() bool { return false }

func (p oauth2LoginProvider) AuthURL(_ context.Context, redirectURL, state, _, verifier string) (string, error) {
	if p.fetcher == nil {
		return "", newLoginProviderError(http.StatusNotImplemented, "provider login is not implemented")
	}
	cfg, err := p.provider.OAuth2Config(redirectURL)
	if err != nil {
		return "", oauth2LoginConfigError(err)
	}
	options := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}
	if p.provider.OAuth2 != nil {
		keys := make([]string, 0, len(p.provider.OAuth2.LoginAuthParams))
		for key := range p.provider.OAuth2.LoginAuthParams {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			options = append(options, oauth2.SetAuthURLParam(key, p.provider.OAuth2.LoginAuthParams[key]))
		}
	}
	return cfg.AuthCodeURL(state, options...), nil
}

func (p oauth2LoginProvider) Exchange(ctx context.Context, redirectURL, code, verifier, _ string) (loginProviderResult, error) {
	if p.fetcher == nil {
		return loginProviderResult{}, newLoginProviderError(http.StatusNotImplemented, "provider login is not implemented")
	}
	cfg, err := p.provider.OAuth2Config(redirectURL)
	if err != nil {
		return loginProviderResult{}, oauth2LoginConfigError(err)
	}
	token, err := cfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return loginProviderResult{}, newLoginProviderError(http.StatusBadGateway, "oauth token exchange failed")
	}
	profile, err := p.fetcher.Fetch(ctx, token)
	if err != nil {
		return loginProviderResult{}, newLoginProviderError(http.StatusBadGateway, "oauth profile request failed")
	}
	return loginProviderResult{
		Profile: identity.Profile{
			ID:       profile.ID,
			Username: profile.Username,
			Email:    profile.Email,
		},
		ProviderToken: token,
	}, nil
}

func oauth2LoginConfigError(err error) error {
	if errors.Is(err, providers.ErrNotConfigured) {
		return newLoginProviderError(http.StatusServiceUnavailable, "provider is not configured")
	}
	return newLoginProviderError(http.StatusInternalServerError, "internal error")
}

type loginProviderRegistry struct {
	byID   map[string]loginProvider
	listed []loginProvider
}

func (r loginProviderRegistry) lookup(id string) (loginProvider, bool) {
	provider, ok := r.byID[id]
	return provider, ok
}

func (r loginProviderRegistry) list() []loginProvider {
	return r.listed
}

func (r loginProviderRegistry) defaultOIDCID() string {
	for _, provider := range r.listed {
		metadata := provider.Metadata()
		if metadata.Type == "oidc" {
			return metadata.ID
		}
	}
	return ""
}

// resolveLoginProviders combines active generic OIDC clients and registered
// OAuth 2.0 providers into one provider registry. OIDC clients that are
// unconfigured, have an invalid ID, or shadow a registered provider are
// skipped.
func (h *AuthHandler) resolveLoginProviders() loginProviderRegistry {
	registry := loginProviderRegistry{byID: make(map[string]loginProvider)}
	for _, client := range h.OIDCProviders {
		if client == nil || !client.Configured() {
			continue
		}
		id := client.ProviderID()
		if h.Registry != nil {
			if _, shadowed := h.Registry.Get(id); shadowed {
				continue
			}
		}
		if _, exists := registry.byID[id]; exists {
			continue
		}
		provider := oidcLoginProvider{client: client}
		registry.byID[id] = provider
		registry.listed = append(registry.listed, provider)
	}

	if h.Registry != nil {
		for _, provider := range h.Registry.List() {
			if provider.Auth != providers.AuthOAuth2 {
				continue
			}
			if _, exists := registry.byID[provider.ID]; exists {
				continue
			}
			fetcher := h.Fetchers[provider.ID]
			login := oauth2LoginProvider{provider: provider, fetcher: fetcher}
			registry.byID[provider.ID] = login
			if provider.Configured() && fetcher != nil {
				registry.listed = append(registry.listed, login)
			}
		}
	}

	sort.Slice(registry.listed, func(i, j int) bool {
		return registry.listed[i].Metadata().ID < registry.listed[j].Metadata().ID
	})
	return registry
}
