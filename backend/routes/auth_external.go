package routes

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/identity"
	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/oauth"
	"github.com/hugoschool/area/backend/oidc"
	"github.com/hugoschool/area/backend/providers"
)

const (
	authStateTTL        = 10 * time.Minute
	authRequestTimeout  = 15 * time.Second
	authStateMACContext = "area-auth-state:"
	authIntentLogin     = "login"
	authIntentLink      = "link"
)

type authProvider struct {
	ID          string
	Name        string
	Description string
	Type        string
	Provider    providers.Provider
	HasProvider bool
	OIDC        *oidc.Client
}

func (p authProvider) issuer() string {
	if p.OIDC != nil {
		return p.OIDC.Config.IssuerURL
	}
	return p.ID
}

// AuthHandler exposes external identity-provider login and account-linking
// flows. Built-in OAuth 2.0 providers and a generic OIDC issuer share the same
// identity resolution, one-time exchange code and application JWT issuance.
type AuthHandler struct {
	Registry      *providers.Registry
	PublicBaseURL string
	FrontendURL   string
	CookieSecure  bool
	Fetchers      map[string]oauth.Fetcher
	OIDC          *oidc.Client
}

// NewAuthHandler builds the handler from the process environment.
func NewAuthHandler(registry *providers.Registry) *AuthHandler {
	return &AuthHandler{
		Registry:      registry,
		PublicBaseURL: strings.TrimRight(os.Getenv("PUBLIC_BASE_URL"), "/"),
		FrontendURL:   strings.TrimRight(os.Getenv("FRONTEND_URL"), "/"),
		CookieSecure:  oauthCookieSecure(),
		Fetchers:      defaultFetchers(),
		OIDC:          oidc.NewClientFromEnv(os.Getenv),
	}
}

type authProviderResponse struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Type        string `json:"type"`
}

type authProvidersResponse struct {
	Providers []authProviderResponse `json:"providers"`
}

// AuthProvidersHandler godoc
// @Summary List login providers
// @Description Returns the external identity providers that can be used to log in or register.
// @Tags Auth
// @Produce json
// @Success 200 {object} authProvidersResponse
// @Router /auth/providers [get]
func (h *AuthHandler) Providers(c *gin.Context) {
	out := make([]authProviderResponse, 0)
	seen := make(map[string]bool)

	if h.OIDC != nil && h.OIDC.Configured() {
		id := h.OIDC.ProviderID()
		if id != "" {
			seen[id] = true
			out = append(out, authProviderResponse{
				ID:          id,
				Name:        h.OIDC.Name(),
				Description: h.OIDC.Description(),
				Type:        "oidc",
			})
		}
	}

	if h.Registry != nil {
		for _, provider := range h.Registry.List() {
			if provider.Auth != providers.AuthOAuth2 || !provider.Configured() || seen[provider.ID] {
				continue
			}
			if fetcher, ok := h.Fetchers[provider.ID]; !ok || fetcher == nil {
				continue
			}
			seen[provider.ID] = true
			out = append(out, authProviderResponse{
				ID:          provider.ID,
				Name:        provider.Name,
				Description: provider.Description,
				Type:        "oauth2",
			})
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	c.JSON(http.StatusOK, authProvidersResponse{Providers: out})
}

// AuthLoginHandler godoc
// @Summary Start external login
// @Description Starts an OIDC or OAuth 2.0 login/registration flow. GET redirects to the provider; POST returns the authorization URL.
// @Tags Auth
// @Produce json
// @Param provider path string true "Identity provider ID"
// @Success 200 {object} oauthLinkResponse
// @Success 302 "Redirect to provider"
// @Failure 400 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Failure 501 {object} errorResponse
// @Failure 502 {object} errorResponse
// @Failure 503 {object} errorResponse
// @Router /auth/providers/{provider}/login [get]
func (h *AuthHandler) Login(c *gin.Context) {
	h.start(c, false)
}

// AuthLoginRequestHandler godoc
// @Summary Start external login
// @Description Returns the provider authorization URL and sets the state cookie.
// @Tags Auth
// @Produce json
// @Param provider path string true "Identity provider ID"
// @Success 200 {object} oauthLinkResponse
// @Failure 400 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Failure 501 {object} errorResponse
// @Failure 502 {object} errorResponse
// @Failure 503 {object} errorResponse
// @Router /auth/providers/{provider}/login [post]
func (h *AuthHandler) LoginRequest(c *gin.Context) {
	h.start(c, false)
}

// AuthLinkHandler godoc
// @Summary Start external identity link
// @Description Returns the provider authorization URL to link an external identity to the authenticated user.
// @Tags Auth
// @Produce json
// @Param provider path string true "Identity provider ID"
// @Success 200 {object} oauthLinkResponse
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Failure 501 {object} errorResponse
// @Failure 502 {object} errorResponse
// @Failure 503 {object} errorResponse
// @Router /auth/providers/{provider}/link [post]
func (h *AuthHandler) Link(c *gin.Context) {
	h.start(c, true)
}

func (h *AuthHandler) start(c *gin.Context, link bool) {
	provider, ok := h.provider(c)
	if !ok {
		return
	}

	var userID int64
	if link {
		user, ok := currentUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
			return
		}
		userID = user.ID
	}

	if provider.Type == "oauth2" {
		fetcher, ok := h.Fetchers[provider.ID]
		if !ok || fetcher == nil {
			c.JSON(http.StatusNotImplemented, errorResponse{Error: "provider login is not implemented"})
			return
		}
	}
	if h.PublicBaseURL == "" || h.FrontendURL == "" {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "oauth is not configured"})
		return
	}

	redirectURL := h.callbackURL(provider.ID)
	var cfg *oauth2.Config
	if provider.OIDC != nil {
		if !provider.OIDC.Configured() {
			c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "provider is not configured"})
			return
		}
	} else {
		var err error
		cfg, err = provider.oauthConfig(redirectURL)
		if err != nil {
			writeOAuthConfigError(c, err)
			return
		}
	}

	state, err := newAuthRandom()
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	verifier, err := newAuthRandom()
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	var nonce string
	if provider.OIDC != nil {
		nonce, err = newAuthRandom()
		if err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
	}

	var authURL string
	if provider.OIDC != nil {
		ctx, cancel := context.WithTimeout(c.Request.Context(), authRequestTimeout)
		authURL, err = provider.OIDC.AuthURL(ctx, redirectURL, state, nonce, verifier)
		cancel()
		if err != nil {
			if errors.Is(err, oidc.ErrNotConfigured) {
				c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "provider is not configured"})
				return
			}
			c.JSON(http.StatusBadGateway, errorResponse{Error: "oidc discovery failed"})
			return
		}
	} else {
		authURL = cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))
	}

	intent := authIntentLogin
	if link {
		intent = authIntentLink
	}
	payload := authStatePayload{
		Intent:    intent,
		UserID:    userID,
		State:     state,
		Nonce:     nonce,
		Verifier:  verifier,
		ExpiresAt: time.Now().Add(authStateTTL).Unix(),
	}
	signed, err := signAuthState(provider.ID, payload)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	setAuthStateCookie(c.Writer, provider.ID, signed, h.stateCookiePath(provider.ID), h.CookieSecure)

	if link || c.Request.Method == http.MethodPost {
		c.JSON(http.StatusOK, oauthLinkResponse{URL: authURL})
		return
	}
	c.Redirect(http.StatusFound, authURL)
}

// AuthCallbackHandler godoc
// @Summary Complete external login
// @Description Completes an OIDC or OAuth 2.0 login/link callback and redirects to the frontend.
// @Tags Auth
// @Produce json
// @Param provider path string true "Identity provider ID"
// @Param code query string false "Authorization code"
// @Param state query string false "OAuth state"
// @Success 303 "See Other"
// @Header 303 {string} Location "Frontend callback or profile URL"
// @Failure 400 {object} errorResponse
// @Failure 409 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Failure 501 {object} errorResponse
// @Failure 502 {object} errorResponse
// @Failure 503 {object} errorResponse
// @Router /auth/providers/{provider}/callback [get]
func (h *AuthHandler) Callback(c *gin.Context) {
	providerID := authProviderID(c, h.OIDC)
	cookieState, cookieErr := c.Cookie(authStateCookieName(providerID))
	clearAuthStateCookie(c.Writer, providerID, h.stateCookiePath(providerID), h.CookieSecure)

	provider, ok := h.provider(c)
	if !ok {
		return
	}

	if c.Query("error") != "" {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "external authentication denied"})
		return
	}
	code := c.Query("code")
	state := c.Query("state")
	if code == "" || state == "" || cookieErr != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid oauth state"})
		return
	}
	payload, err := parseAuthState(providerID, cookieState)
	if err != nil || subtle.ConstantTimeCompare([]byte(state), []byte(payload.State)) != 1 {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid oauth state"})
		return
	}
	if payload.Intent != authIntentLogin && payload.Intent != authIntentLink {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid oauth state"})
		return
	}
	if h.PublicBaseURL == "" || h.FrontendURL == "" {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "oauth is not configured"})
		return
	}

	if provider.Type == "oauth2" {
		if fetcher, ok := h.Fetchers[provider.ID]; !ok || fetcher == nil {
			c.JSON(http.StatusNotImplemented, errorResponse{Error: "provider login is not implemented"})
			return
		}
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), authRequestTimeout)
	defer cancel()

	redirectURL := h.callbackURL(provider.ID)
	var identityProfile identity.Profile
	if provider.OIDC != nil {
		profile, err := provider.OIDC.Exchange(ctx, redirectURL, code, payload.Verifier, payload.Nonce)
		if err != nil {
			if errors.Is(err, oidc.ErrNotConfigured) {
				c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "provider is not configured"})
				return
			}
			c.JSON(http.StatusBadGateway, errorResponse{Error: "oidc authentication failed"})
			return
		}
		identityProfile = identity.Profile{ID: profile.ID, Username: profile.Username, Email: profile.Email}
	} else {
		cfg, err := provider.oauthConfig(redirectURL)
		if err != nil {
			writeOAuthConfigError(c, err)
			return
		}
		token, err := cfg.Exchange(ctx, code, oauth2.VerifierOption(payload.Verifier))
		if err != nil {
			c.JSON(http.StatusBadGateway, errorResponse{Error: "oauth token exchange failed"})
			return
		}
		profile, err := h.Fetchers[provider.ID].Fetch(ctx, token)
		if err != nil {
			c.JSON(http.StatusBadGateway, errorResponse{Error: "oauth profile request failed"})
			return
		}
		identityProfile = identity.Profile{ID: profile.ID, Username: profile.Username, Email: profile.Email}
	}

	if payload.Intent == authIntentLink {
		if payload.UserID <= 0 {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid oauth state"})
			return
		}
		if err := identity.LinkAccount(ctx, payload.UserID, provider.ID, provider.issuer(), identityProfile); err != nil {
			switch {
			case errors.Is(err, identity.ErrIdentityLinked):
				c.JSON(http.StatusConflict, errorResponse{Error: "external identity is already linked to another user"})
			case errors.Is(err, identity.ErrProviderAlreadyLinked):
				c.JSON(http.StatusConflict, errorResponse{Error: "another identity is already linked for this provider"})
			case errors.Is(err, identity.ErrInvalidProfile):
				c.JSON(http.StatusBadGateway, errorResponse{Error: "oauth profile request failed"})
			default:
				c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			}
			return
		}
		c.Redirect(http.StatusSeeOther, h.profileURL())
		return
	}

	user, err := identity.ResolveOrCreate(ctx, provider.ID, provider.issuer(), identityProfile)
	if err != nil {
		if errors.Is(err, identity.ErrInvalidProfile) {
			c.JSON(http.StatusBadGateway, errorResponse{Error: "oauth profile request failed"})
			return
		}
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	loginCode, err := identity.IssueLoginCode(ctx, user.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	c.Redirect(http.StatusSeeOther, h.frontendLoginCallbackURL(loginCode))
}

type loginCodeRequest struct {
	Code string `json:"code" binding:"required"`
}

// AuthExchangeHandler godoc
// @Summary Exchange login code
// @Description Exchanges a single-use OIDC/OAuth login code for an application bearer token.
// @Tags Auth
// @Accept json
// @Produce json
// @Param payload body loginCodeRequest true "Login code"
// @Success 200 {object} tokenResponse
// @Failure 400 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /auth/exchange [post]
func AuthExchangeHandler(c *gin.Context) {
	var request loginCodeRequest
	if err := c.ShouldBindJSON(&request); err != nil || strings.TrimSpace(request.Code) == "" {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "login code is required"})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), authRequestTimeout)
	defer cancel()

	userID, err := identity.ConsumeLoginCode(ctx, request.Code)
	if err != nil {
		if errors.Is(err, identity.ErrInvalidLoginCode) {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid or expired login code"})
			return
		}
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}

	var user models.User
	if err := database.DB().WithContext(ctx).First(&user, userID).Error; err != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid or expired login code"})
		return
	}

	token, err := makeToken(user.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	c.JSON(http.StatusOK, tokenResponse{Token: token})
}

func authProviderID(c *gin.Context, oidcClient *oidc.Client) string {
	if providerID := c.Param("provider"); providerID != "" {
		return providerID
	}
	if oidcClient != nil {
		return oidcClient.ProviderID()
	}
	return ""
}

func (h *AuthHandler) provider(c *gin.Context) (authProvider, bool) {
	providerID := authProviderID(c, h.OIDC)
	if h.OIDC != nil && providerID == h.OIDC.ProviderID() {
		return authProvider{
			ID:          providerID,
			Name:        h.OIDC.Name(),
			Description: h.OIDC.Description(),
			Type:        "oidc",
			OIDC:        h.OIDC,
		}, true
	}
	if h.Registry != nil {
		provider, ok := h.Registry.Get(providerID)
		if ok && provider.Auth == providers.AuthOAuth2 {
			return authProvider{
				ID:          providerID,
				Name:        provider.Name,
				Description: provider.Description,
				Type:        "oauth2",
				Provider:    provider,
				HasProvider: true,
			}, true
		}
	}
	c.JSON(http.StatusBadRequest, errorResponse{Error: "unsupported provider"})
	return authProvider{}, false
}

func (p authProvider) oauthConfig(redirectURL string) (*oauth2.Config, error) {
	if p.OIDC != nil {
		if !p.OIDC.Configured() {
			return nil, oidc.ErrNotConfigured
		}
		return nil, nil
	}
	if !p.HasProvider {
		return nil, providers.ErrNotOAuth2
	}
	return p.Provider.OAuth2Config(redirectURL)
}

func (h *AuthHandler) callbackURL(providerID string) string {
	return h.PublicBaseURL + "/auth/providers/" + url.PathEscape(providerID) + "/callback"
}

func (h *AuthHandler) profileURL() string {
	return strings.TrimRight(h.FrontendURL, "/") + "/profile"
}

func (h *AuthHandler) frontendLoginCallbackURL(code string) string {
	return strings.TrimRight(h.FrontendURL, "/") + "/auth/callback?code=" + url.QueryEscape(code)
}

func (h *AuthHandler) stateCookiePath(providerID string) string {
	basePath := ""
	if parsed, err := url.Parse(h.PublicBaseURL); err == nil {
		basePath = strings.TrimRight(parsed.EscapedPath(), "/")
	}
	return basePath + "/auth/providers/" + url.PathEscape(providerID)
}

func authStateCookieName(providerID string) string {
	return "auth_state_" + strings.NewReplacer("-", "_", ".", "_").Replace(providerID)
}

func setAuthStateCookie(w http.ResponseWriter, providerID, value, path string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     authStateCookieName(providerID),
		Value:    value,
		Path:     path,
		Expires:  time.Now().Add(authStateTTL),
		MaxAge:   int(authStateTTL.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearAuthStateCookie(w http.ResponseWriter, providerID, path string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     authStateCookieName(providerID),
		Value:    "",
		Path:     path,
		Expires:  time.Unix(1, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

type authStatePayload struct {
	Intent    string `json:"intent"`
	UserID    int64  `json:"user_id,omitempty"`
	State     string `json:"state"`
	Nonce     string `json:"nonce,omitempty"`
	Verifier  string `json:"verifier"`
	ExpiresAt int64  `json:"expires_at"`
}

func newAuthRandom() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("auth: generating random value: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func signAuthState(providerID string, payload authStatePayload) (string, error) {
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		return "", errors.New("auth: JWT_SECRET is not set")
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("auth: encoding state: %w", err)
	}
	value := base64.RawURLEncoding.EncodeToString(encoded)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(authStateMACContext + providerID + ":" + value))
	return value + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func parseAuthState(providerID, value string) (authStatePayload, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		return authStatePayload{}, errors.New("auth: invalid state cookie")
	}
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		return authStatePayload{}, errors.New("auth: JWT_SECRET is not set")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(authStateMACContext + providerID + ":" + parts[0]))
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(signature, mac.Sum(nil)) {
		return authStatePayload{}, errors.New("auth: invalid state signature")
	}
	encoded, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return authStatePayload{}, errors.New("auth: invalid state encoding")
	}
	var payload authStatePayload
	if err := json.Unmarshal(encoded, &payload); err != nil {
		return authStatePayload{}, errors.New("auth: invalid state payload")
	}
	if payload.State == "" || payload.Verifier == "" || payload.ExpiresAt == 0 {
		return authStatePayload{}, errors.New("auth: incomplete state")
	}
	if time.Now().After(time.Unix(payload.ExpiresAt, 0)) {
		return authStatePayload{}, errors.New("auth: state expired")
	}
	return payload, nil
}
