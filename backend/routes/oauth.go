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
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/admin"
	"github.com/hugoschool/area/backend/config"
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

type oauthInstallResponse struct {
	URL string `json:"url"`
}

// OAuthHandler starts and completes OAuth 2.0 account-linking flows for the
// providers declared in its registry.
type OAuthHandler struct {
	Registry      *providers.Registry
	DB            *gorm.DB
	JWTSecret     string
	PublicBaseURL string
	FrontendURL   string
	CookieSecure  bool
	Fetchers      map[string]oauth.Fetcher
}

// NewOAuthHandler builds the handler from explicit dependencies.
func NewOAuthHandler(registry *providers.Registry, db *gorm.DB, cfg config.Config) *OAuthHandler {
	return &OAuthHandler{
		Registry:      registry,
		DB:            db,
		JWTSecret:     cfg.Auth.JWTSecret,
		PublicBaseURL: cfg.Auth.PublicBaseURL,
		FrontendURL:   cfg.Auth.FrontendURL,
		CookieSecure:  cfg.Auth.CookieSecure,
		Fetchers:      defaultFetchers(cfg),
	}
}

func defaultFetchers(cfg config.Config) map[string]oauth.Fetcher {
	return map[string]oauth.Fetcher{
		"discord": oauth.NewDiscordFetcher(cfg.Connectors.DiscordAPIBaseURL),
		"github":  oauth.NewGitHubFetcher(cfg.Connectors.GitHubAPIBaseURL),
		"google":  oauth.NewGoogleFetcher(cfg.Connectors.GoogleAPIBaseURL),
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

	user, ok := requireUser(c)
	if !ok {
		return
	}

	if fetcher, ok := h.Fetchers[providerID]; !ok || fetcher == nil {
		writeError(c, http.StatusNotImplemented, "provider linking is not implemented")
		return
	}
	disabled, err := admin.IsServiceDisabled(c.Request.Context(), h.DB, providerID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	if disabled {
		c.JSON(http.StatusForbidden, errorResponse{Error: "provider is disabled"})
		return
	}
	if h.PublicBaseURL == "" || h.FrontendURL == "" {
		writeError(c, http.StatusInternalServerError, "oauth is not configured")
		return
	}

	cfg, err := provider.OAuth2Config(h.callbackURL(providerID))
	if err != nil {
		writeOAuthConfigError(c, err)
		return
	}
	if provider.OAuth2 != nil {
		cfg.Scopes = providers.MergeScopes(provider.OAuth2.Scopes, provider.OAuth2.LinkScopes)
	}

	state, err := newOAuthState()
	if err != nil {
		writeInternalError(c)
		return
	}

	signedState, err := signOAuthState(providerID, user.ID, state, time.Now().Add(oauthStateTTL), h.JWTSecret)
	if err != nil {
		writeInternalError(c)
		return
	}

	setOAuthStateCookie(c.Writer, providerID, signedState, h.stateCookiePath(providerID), h.CookieSecure)
	// Offline access and a fresh consent make Google return a refresh token; GitHub ignores both.
	options := []oauth2.AuthCodeOption{
		oauth2.AccessTypeOffline,
		oauth2.SetAuthURLParam("prompt", "consent"),
	}
	if provider.OAuth2 != nil {
		keys := make([]string, 0, len(provider.OAuth2.LinkAuthParams))
		for key := range provider.OAuth2.LinkAuthParams {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			options = append(options, oauth2.SetAuthURLParam(key, provider.OAuth2.LinkAuthParams[key]))
		}
	}
	c.JSON(http.StatusOK, oauthLinkResponse{URL: cfg.AuthCodeURL(state, options...)})
}

// OAuthInstallHandler godoc
// @Summary Start provider bot installation
// @Description Returns the bot-only authorization/install URL for a configured installable provider. The URL includes the provider client ID and install scopes/parameters, never the client secret.
// @Tags Providers
// @Produce json
// @Param provider path string true "Provider ID"
// @Success 200 {object} oauthInstallResponse
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 403 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Failure 503 {object} errorResponse
// @Router /providers/{provider}/install [post]
func (h *OAuthHandler) Install(c *gin.Context) {
	provider, providerID, ok := h.provider(c)
	if !ok {
		return
	}

	if _, ok := currentUser(c); !ok {
		c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
		return
	}

	disabled, err := admin.IsServiceDisabled(c.Request.Context(), h.DB, providerID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	if disabled {
		c.JSON(http.StatusForbidden, errorResponse{Error: "provider is disabled"})
		return
	}

	if !provider.Installable() {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "provider does not support bot installation"})
		return
	}

	installURL, err := provider.InstallURL()
	if err != nil {
		switch {
		case errors.Is(err, providers.ErrNotConfigured):
			writeOAuthConfigError(c, err)
		case errors.Is(err, providers.ErrNotInstallable), errors.Is(err, providers.ErrNotOAuth2):
			c.JSON(http.StatusBadRequest, errorResponse{Error: "provider does not support bot installation"})
		default:
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		}
		return
	}
	c.JSON(http.StatusOK, oauthInstallResponse{URL: installURL})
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
		writeError(c, http.StatusBadRequest, "oauth authorization denied")
		return
	}

	code := c.Query("code")
	state := c.Query("state")
	if code == "" || state == "" || cookieErr != nil {
		writeError(c, http.StatusBadRequest, "invalid oauth state")
		return
	}

	userID, cookieStateValue, err := parseOAuthState(providerID, cookieState, h.JWTSecret)
	if err != nil || subtle.ConstantTimeCompare([]byte(state), []byte(cookieStateValue)) != 1 {
		writeError(c, http.StatusBadRequest, "invalid oauth state")
		return
	}

	disabled, err := admin.IsServiceDisabled(c.Request.Context(), h.DB, providerID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	if disabled {
		c.JSON(http.StatusForbidden, errorResponse{Error: "provider is disabled"})
		return
	}
	userDisabled, err := admin.IsUserDisabled(c.Request.Context(), h.DB, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	if userDisabled {
		c.JSON(http.StatusForbidden, errorResponse{Error: "account is disabled"})
		return
	}

	if h.PublicBaseURL == "" || h.FrontendURL == "" {
		writeError(c, http.StatusInternalServerError, "oauth is not configured")
		return
	}

	fetcher, ok := h.Fetchers[providerID]
	if !ok || fetcher == nil {
		writeError(c, http.StatusNotImplemented, "provider linking is not implemented")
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
		writeError(c, http.StatusBadGateway, "oauth token exchange failed")
		return
	}

	profile, err := fetcher.Fetch(ctx, token)
	if err != nil {
		writeError(c, http.StatusBadGateway, "oauth profile request failed")
		return
	}

	if err := oauth.LinkAccount(ctx, h.DB, userID, providerID, profile, token); err != nil {
		writeOAuthLinkError(c, err)
		return
	}

	c.Redirect(http.StatusSeeOther, h.profileURL())
}

func (h *OAuthHandler) provider(c *gin.Context) (providers.Provider, string, bool) {
	providerID := c.Param("provider")
	provider, ok := h.Registry.Get(providerID)
	if !ok || provider.Auth != providers.AuthOAuth2 {
		writeError(c, http.StatusBadRequest, "unsupported provider")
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
func signOAuthState(providerID string, userID int64, state string, expires time.Time, secret string) (string, error) {
	if secret == "" {
		return "", errors.New("oauth: JWT_SECRET is not set")
	}

	payload := strconv.FormatInt(userID, 10) + "." + state + "." + strconv.FormatInt(expires.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(oauthStateMACContext + providerID + ":" + payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func parseOAuthState(providerID, value, secret string) (int64, string, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 4 {
		return 0, "", errors.New("oauth: invalid state cookie")
	}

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
