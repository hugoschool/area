package routes

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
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
	"golang.org/x/oauth2"

	"github.com/hugoschool/area/backend/admin"
	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/oauth"
	"github.com/hugoschool/area/backend/providers"
)

const (
	oauthStateTTL        = 10 * time.Minute
	oauthRequestTimeout  = 15 * time.Second
	oauthStateMACContext = "area-oauth-state:"
)

type oauthLinkResponse struct {
	URL string `json:"url"`
}

// OAuthHandler starts and completes OAuth 2.0 account-linking flows for the
// providers declared in its registry.
type OAuthHandler struct {
	Registry      *providers.Registry
	PublicBaseURL string
	FrontendURL   string
	CookieSecure  bool
	Fetchers      map[string]oauth.Fetcher
}

// NewOAuthHandler builds the handler from the process environment.
func NewOAuthHandler(registry *providers.Registry) *OAuthHandler {
	return &OAuthHandler{
		Registry:      registry,
		PublicBaseURL: strings.TrimRight(os.Getenv("PUBLIC_BASE_URL"), "/"),
		FrontendURL:   strings.TrimRight(os.Getenv("FRONTEND_URL"), "/"),
		CookieSecure:  oauthCookieSecure(),
		Fetchers:      defaultFetchers(),
	}
}

func defaultFetchers() map[string]oauth.Fetcher {
	return map[string]oauth.Fetcher{
		"github": oauth.NewGitHubFetcher(os.Getenv("GITHUB_API_BASE_URL")),
		"google": oauth.NewGoogleFetcher(os.Getenv("GOOGLE_API_BASE_URL")),
	}
}

// OAuthLinkHandler godoc
// @Summary Start OAuth account link
// @Description Returns the provider authorization URL for the authenticated user and sets the state cookie. The client must send credentials to receive the cookie, then navigate to the returned URL.
// @Tags Providers
// @Produce json
// @Param provider path string true "Provider ID"
// @Success 200 {object} oauthLinkResponse
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Failure 501 {object} errorResponse
// @Failure 503 {object} errorResponse
// @Router /providers/{provider}/link [post]
func (h *OAuthHandler) Link(c *gin.Context) {
	provider, providerID, ok := h.provider(c)
	if !ok {
		return
	}

	user, ok := currentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
		return
	}

	if fetcher, ok := h.Fetchers[providerID]; !ok || fetcher == nil {
		c.JSON(http.StatusNotImplemented, errorResponse{Error: "provider linking is not implemented"})
		return
	}
	disabled, err := admin.IsServiceDisabled(c.Request.Context(), providerID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	if disabled {
		c.JSON(http.StatusForbidden, errorResponse{Error: "provider is disabled"})
		return
	}
	if h.PublicBaseURL == "" || h.FrontendURL == "" {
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

	signedState, err := signOAuthState(providerID, user.ID, state, time.Now().Add(oauthStateTTL))
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}

	setOAuthStateCookie(c.Writer, providerID, signedState, h.stateCookiePath(providerID), h.CookieSecure)
	// Offline access and a fresh consent make Google return a refresh token; GitHub ignores both.
	c.JSON(http.StatusOK, oauthLinkResponse{URL: cfg.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent"))})
}

// OAuthCallbackHandler godoc
// @Summary Complete OAuth account link
// @Description Links the provider identity to the user referenced by the signed state cookie.
// @Tags Providers
// @Produce json
// @Param provider path string true "Provider ID"
// @Param code query string true "Authorization code"
// @Param state query string true "OAuth state"
// @Success 303 "See Other"
// @Header 303 {string} Location "Frontend profile URL"
// @Failure 400 {object} errorResponse
// @Failure 409 {object} errorResponse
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
	clearOAuthStateCookie(c.Writer, providerID, h.stateCookiePath(providerID), h.CookieSecure)

	if c.Query("error") != "" {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "oauth authorization denied"})
		return
	}

	code := c.Query("code")
	state := c.Query("state")
	if code == "" || state == "" || cookieErr != nil {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid oauth state"})
		return
	}

	userID, cookieStateValue, err := parseOAuthState(providerID, cookieState)
	if err != nil || subtle.ConstantTimeCompare([]byte(state), []byte(cookieStateValue)) != 1 {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid oauth state"})
		return
	}

	disabled, err := admin.IsServiceDisabled(c.Request.Context(), providerID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	if disabled {
		c.JSON(http.StatusForbidden, errorResponse{Error: "provider is disabled"})
		return
	}
	userDisabled, err := admin.IsUserDisabled(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	if userDisabled {
		c.JSON(http.StatusForbidden, errorResponse{Error: "account is disabled"})
		return
	}

	if h.PublicBaseURL == "" || h.FrontendURL == "" {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "oauth is not configured"})
		return
	}

	fetcher, ok := h.Fetchers[providerID]
	if !ok || fetcher == nil {
		c.JSON(http.StatusNotImplemented, errorResponse{Error: "provider linking is not implemented"})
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

	if err := oauth.LinkAccount(ctx, userID, providerID, profile, token); err != nil {
		switch {
		case errors.Is(err, oauth.ErrAccountLinked):
			c.JSON(http.StatusConflict, errorResponse{Error: "provider account is already linked to another user"})
		case errors.Is(err, oauth.ErrProviderAlreadyLinked):
			c.JSON(http.StatusConflict, errorResponse{Error: "another account is already linked for this provider"})
		case errors.Is(err, oauth.ErrInvalidProfile):
			c.JSON(http.StatusBadGateway, errorResponse{Error: "oauth profile request failed"})
		default:
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		}
		return
	}

	c.Redirect(http.StatusSeeOther, h.profileURL())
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

func (h *OAuthHandler) profileURL() string {
	return strings.TrimRight(h.FrontendURL, "/") + "/profile"
}

func currentUser(c *gin.Context) (models.User, bool) {
	value, ok := c.Get("user")
	if !ok {
		return models.User{}, false
	}
	user, ok := value.(models.User)
	return user, ok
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

// stateCookiePath returns the state cookie path for the provider, including the
// path prefix of the public base URL so subpath deployments receive the cookie
// on the callback.
func (h *OAuthHandler) stateCookiePath(providerID string) string {
	basePath := ""
	if u, err := url.Parse(h.PublicBaseURL); err == nil {
		basePath = strings.TrimRight(u.EscapedPath(), "/")
	}
	return basePath + "/providers/" + url.PathEscape(providerID)
}

func setOAuthStateCookie(w http.ResponseWriter, providerID, value, path string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookieName(providerID),
		Value:    value,
		Path:     path,
		Expires:  time.Now().Add(oauthStateTTL),
		MaxAge:   int(oauthStateTTL.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearOAuthStateCookie(w http.ResponseWriter, providerID, path string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookieName(providerID),
		Value:    "",
		Path:     path,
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

// signOAuthState binds the state to the local user, the provider, and an
// expiry. The value is stored in the HttpOnly state cookie and verified by the
// callback.
func signOAuthState(providerID string, userID int64, state string, expires time.Time) (string, error) {
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		return "", errors.New("oauth: JWT_SECRET is not set")
	}

	payload := strconv.FormatInt(userID, 10) + "." + state + "." + strconv.FormatInt(expires.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(oauthStateMACContext + providerID + ":" + payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func parseOAuthState(providerID, value string) (int64, string, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 4 {
		return 0, "", errors.New("oauth: invalid state cookie")
	}

	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		return 0, "", errors.New("oauth: JWT_SECRET is not set")
	}

	payload := strings.Join(parts[:3], ".")
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(oauthStateMACContext + providerID + ":" + payload))
	signature, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return 0, "", fmt.Errorf("oauth: decoding state signature: %w", err)
	}
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return 0, "", errors.New("oauth: invalid state signature")
	}

	userID, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || userID <= 0 {
		return 0, "", errors.New("oauth: invalid state user")
	}

	expires, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return 0, "", errors.New("oauth: invalid state expiry")
	}
	if time.Now().After(time.Unix(expires, 0)) {
		return 0, "", errors.New("oauth: state expired")
	}

	return userID, parts[1], nil
}
