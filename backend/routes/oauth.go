package routes

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/oauth"
	"github.com/hugoschool/area/backend/providers"
)

const (
	oauthStateTTL       = 10 * time.Minute
	oauthRequestTimeout = 15 * time.Second
)

// OAuthHandler starts and completes OAuth 2.0 login flows for the providers
// declared in its registry.
type OAuthHandler struct {
	Registry      *providers.Registry
	PublicBaseURL string
	CookieSecure  bool
	Fetchers      map[string]oauth.Fetcher
}

// NewOAuthHandler builds the handler from the process environment.
func NewOAuthHandler(registry *providers.Registry) *OAuthHandler {
	return &OAuthHandler{
		Registry:      registry,
		PublicBaseURL: strings.TrimRight(os.Getenv("PUBLIC_BASE_URL"), "/"),
		CookieSecure:  oauthCookieSecure(),
		Fetchers: map[string]oauth.Fetcher{
			"github": oauth.NewGitHubFetcher(""),
		},
	}
}

// OAuthLoginHandler godoc
// @Summary Start OAuth login
// @Description Redirects the user to the provider authorization page.
// @Produce json
// @Param provider path string true "Provider ID"
// @Success 302
// @Failure 400 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Failure 501 {object} errorResponse
// @Failure 503 {object} errorResponse
// @Router /providers/{provider}/login [get]
func (h *OAuthHandler) Login(c *gin.Context) {
	provider, providerID, ok := h.provider(c)
	if !ok {
		return
	}
	if _, ok := h.Fetchers[providerID]; !ok {
		c.JSON(http.StatusNotImplemented, errorResponse{Error: "provider login is not implemented"})
		return
	}
	if h.PublicBaseURL == "" {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "oauth is not configured"})
		return
	}

	cfg, err := provider.OAuth2Config(h.callbackURL(providerID))
	if err != nil {
		writeOAuthConfigError(c, err)
		return
	}

	state, err := newOAuthState()
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}

	setOAuthStateCookie(c.Writer, providerID, state, h.CookieSecure)
	c.Redirect(http.StatusFound, cfg.AuthCodeURL(state))
}

// OAuthCallbackHandler godoc
// @Summary Complete OAuth login
// @Description Exchanges the authorization code and returns a bearer token.
// @Produce json
// @Param provider path string true "Provider ID"
// @Param code query string true "Authorization code"
// @Param state query string true "OAuth state"
// @Success 200 {object} tokenResponse
// @Failure 400 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Failure 501 {object} errorResponse
// @Failure 502 {object} errorResponse
// @Failure 503 {object} errorResponse
// @Router /providers/{provider}/callback [get]
func (h *OAuthHandler) Callback(c *gin.Context) {
	provider, providerID, ok := h.provider(c)
	if !ok {
		return
	}

	cookieState, cookieErr := c.Cookie(oauthStateCookieName(providerID))
	clearOAuthStateCookie(c.Writer, providerID, h.CookieSecure)

	if c.Query("error") != "" {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "oauth authorization denied"})
		return
	}

	code := c.Query("code")
	state := c.Query("state")
	if code == "" || state == "" || cookieErr != nil ||
		subtle.ConstantTimeCompare([]byte(state), []byte(cookieState)) != 1 {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid oauth state"})
		return
	}

	if h.PublicBaseURL == "" {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "oauth is not configured"})
		return
	}

	fetcher, ok := h.Fetchers[providerID]
	if !ok || fetcher == nil {
		c.JSON(http.StatusNotImplemented, errorResponse{Error: "provider login is not implemented"})
		return
	}

	cfg, err := provider.OAuth2Config(h.callbackURL(providerID))
	if err != nil {
		writeOAuthConfigError(c, err)
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), oauthRequestTimeout)
	defer cancel()

	token, err := cfg.Exchange(ctx, code)
	if err != nil {
		c.JSON(http.StatusBadGateway, errorResponse{Error: "oauth token exchange failed"})
		return
	}

	profile, err := fetcher.Fetch(ctx, token)
	if err != nil {
		c.JSON(http.StatusBadGateway, errorResponse{Error: "oauth profile request failed"})
		return
	}

	user, err := oauth.FindOrCreateUser(ctx, providerID, profile)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}

	jwt, err := makeToken(user.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}

	c.JSON(http.StatusOK, tokenResponse{Token: jwt})
}

func (h *OAuthHandler) provider(c *gin.Context) (providers.Provider, string, bool) {
	providerID := c.Param("provider")
	provider, ok := h.Registry.Get(providerID)
	if !ok || provider.Auth != providers.AuthOAuth2 {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "unsupported provider"})
		return providers.Provider{}, "", false
	}
	return provider, providerID, true
}

func (h *OAuthHandler) callbackURL(providerID string) string {
	return h.PublicBaseURL + "/providers/" + url.PathEscape(providerID) + "/callback"
}

func writeOAuthConfigError(c *gin.Context, err error) {
	if errors.Is(err, providers.ErrNotConfigured) {
		c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "provider is not configured"})
		return
	}
	c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
}

func oauthCookieSecure() bool {
	value := os.Getenv("OAUTH_COOKIE_SECURE")
	if value == "" {
		return true
	}
	secure, err := strconv.ParseBool(value)
	if err != nil {
		return true
	}
	return secure
}

func oauthStateCookieName(providerID string) string {
	return "oauth_state_" + strings.NewReplacer("-", "_", ".", "_").Replace(providerID)
}

// oauthStateCookiePath is shared by the login and callback routes so the
// browser sends the state cookie back when the provider redirects the user.
func oauthStateCookiePath(providerID string) string {
	return "/providers/" + providerID
}

func setOAuthStateCookie(w http.ResponseWriter, providerID, state string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookieName(providerID),
		Value:    state,
		Path:     oauthStateCookiePath(providerID),
		Expires:  time.Now().Add(oauthStateTTL),
		MaxAge:   int(oauthStateTTL.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearOAuthStateCookie(w http.ResponseWriter, providerID string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookieName(providerID),
		Value:    "",
		Path:     oauthStateCookiePath(providerID),
		Expires:  time.Unix(1, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func newOAuthState() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("oauth: generating state: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}
