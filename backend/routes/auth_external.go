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
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/hugoschool/area/backend/admin"
	"github.com/hugoschool/area/backend/config"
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

var (
	errExternalAccountDisabled  = errors.New("auth: account is disabled")
	errExternalProviderDisabled = errors.New("auth: provider is disabled")
)

// AuthHandler exposes external identity-provider login and account-linking
// flows. Built-in OAuth 2.0 providers and generic OIDC issuers share the same
// identity resolution, one-time exchange code and application JWT issuance.
type AuthHandler struct {
	Registry      *providers.Registry
	DB            *gorm.DB
	JWTSecret     string
	PublicBaseURL string
	FrontendURL   string
	CookieSecure  bool
	Fetchers      map[string]oauth.Fetcher
	OIDCProviders []*oidc.Client
}

// NewAuthHandler builds the handler from explicit dependencies.
func NewAuthHandler(registry *providers.Registry, db *gorm.DB, cfg config.Config) *AuthHandler {
	return &AuthHandler{
		Registry:      registry,
		DB:            db,
		JWTSecret:     cfg.Auth.JWTSecret,
		PublicBaseURL: cfg.Auth.PublicBaseURL,
		FrontendURL:   cfg.Auth.FrontendURL,
		CookieSecure:  cfg.Auth.CookieSecure,
		Fetchers:      defaultFetchers(cfg),
		OIDCProviders: []*oidc.Client{oidc.NewClient(cfg.OIDC)},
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
	loginProviders := h.resolveLoginProviders().list()
	out := make([]authProviderResponse, 0, len(loginProviders))
	for _, provider := range loginProviders {
		metadata := provider.Metadata()
		out = append(out, authProviderResponse(metadata))
	}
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
	registry := h.resolveLoginProviders()
	provider, ok := lookupLoginProvider(c, authProviderID(c, registry), registry)
	if !ok {
		return
	}
	metadata := provider.Metadata()

	var userID int64
	if link {
		user, ok := currentUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
			return
		}
		disabled, err := admin.IsServiceDisabled(c.Request.Context(), h.DB, metadata.ID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
		if disabled {
			c.JSON(http.StatusForbidden, errorResponse{Error: "provider is disabled"})
			return
		}
		userID = user.ID
	}

	if h.PublicBaseURL == "" || h.FrontendURL == "" {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "oauth is not configured"})
		return
	}

	redirectURL := h.callbackURL(metadata.ID)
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
	if provider.NeedsNonce() {
		nonce, err = newAuthRandom()
		if err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), authRequestTimeout)
	authURL, err := provider.AuthURL(ctx, redirectURL, state, nonce, verifier)
	cancel()
	if err != nil {
		writeLoginProviderError(c, err)
		return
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
	signed, err := signAuthState(metadata.ID, payload, h.JWTSecret)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	setAuthStateCookie(c.Writer, metadata.ID, signed, h.stateCookiePath(metadata.ID), h.CookieSecure)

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
	registry := h.resolveLoginProviders()
	providerID := authProviderID(c, registry)
	cookieState, cookieErr := c.Cookie(authStateCookieName(providerID))
	clearAuthStateCookie(c.Writer, providerID, h.stateCookiePath(providerID), h.CookieSecure)

	provider, ok := lookupLoginProvider(c, providerID, registry)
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
	payload, err := parseAuthState(providerID, cookieState, h.JWTSecret)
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
	if payload.Intent == authIntentLink {
		if payload.UserID <= 0 {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid oauth state"})
			return
		}
		if !externalLinkAllowed(c, h.DB, providerID, payload.UserID) {
			return
		}
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), authRequestTimeout)
	defer cancel()

	redirectURL := h.callbackURL(providerID)
	result, err := provider.Exchange(ctx, redirectURL, code, payload.Verifier, payload.Nonce)
	if err != nil {
		writeLoginProviderError(c, err)
		return
	}
	identityProfile := result.Profile
	providerToken := result.ProviderToken

	if payload.Intent == authIntentLink {
		if !externalLinkAllowed(c, h.DB, providerID, payload.UserID) {
			return
		}
		if err := linkExternalIdentity(ctx, h.DB, provider, payload.UserID, identityProfile, providerToken); err != nil {
			switch {
			case errors.Is(err, errExternalProviderDisabled):
				c.JSON(http.StatusForbidden, errorResponse{Error: "provider is disabled"})
			case errors.Is(err, errExternalAccountDisabled):
				c.JSON(http.StatusForbidden, errorResponse{Error: "account is disabled"})
			case errors.Is(err, identity.ErrIdentityLinked):
				c.JSON(http.StatusConflict, errorResponse{Error: "external identity is already linked to another user"})
			case errors.Is(err, oauth.ErrAccountLinked):
				c.JSON(http.StatusConflict, errorResponse{Error: "provider account is already linked to another user"})
			case errors.Is(err, identity.ErrProviderAlreadyLinked), errors.Is(err, oauth.ErrProviderAlreadyLinked):
				c.JSON(http.StatusConflict, errorResponse{Error: "another identity is already linked for this provider"})
			case errors.Is(err, identity.ErrInvalidProfile), errors.Is(err, oauth.ErrInvalidProfile):
				c.JSON(http.StatusBadGateway, errorResponse{Error: "oauth profile request failed"})
			default:
				c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			}
			return
		}
		c.Redirect(http.StatusSeeOther, h.profileURL())
		return
	}

	user, err := resolveExternalLogin(ctx, h.DB, provider, identityProfile, providerToken)
	if err != nil {
		if errors.Is(err, errExternalAccountDisabled) {
			c.JSON(http.StatusForbidden, errorResponse{Error: "account is disabled"})
			return
		}
		if errors.Is(err, identity.ErrInvalidProfile) || errors.Is(err, oauth.ErrInvalidProfile) {
			c.JSON(http.StatusBadGateway, errorResponse{Error: "oauth profile request failed"})
			return
		}
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	loginCode, err := identity.IssueLoginCode(ctx, h.DB, user.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return
	}
	c.Redirect(http.StatusSeeOther, h.frontendLoginCallbackURL(loginCode))
}

func externalLinkAllowed(c *gin.Context, db *gorm.DB, providerID string, userID int64) bool {
	disabled, err := admin.IsServiceDisabled(c.Request.Context(), db, providerID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return false
	}
	if disabled {
		c.JSON(http.StatusForbidden, errorResponse{Error: "provider is disabled"})
		return false
	}
	userDisabled, err := admin.IsUserDisabled(c.Request.Context(), db, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return false
	}
	if userDisabled {
		c.JSON(http.StatusForbidden, errorResponse{Error: "account is disabled"})
		return false
	}
	return true
}

// linkExternalIdentity links an external login identity to an authenticated
// local user. For workflow OAuth 2.0 providers the matching provider
// connection is created or updated in the same transaction; generic OIDC only
// records the login identity.
func linkExternalIdentity(ctx context.Context, db *gorm.DB, provider loginProvider, userID int64, profile identity.Profile, token *oauth2.Token) error {
	metadata := provider.Metadata()
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := admin.LockService(tx, metadata.ID); err != nil {
			return err
		}
		var disabled int64
		if err := tx.Model(&models.DisabledService{}).
			Where("service = ?", metadata.ID).
			Count(&disabled).Error; err != nil {
			return err
		}
		if disabled > 0 {
			return errExternalProviderDisabled
		}
		var user models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errExternalAccountDisabled
			}
			return err
		}
		if user.IsDisabled() {
			return errExternalAccountDisabled
		}
		if err := identity.LinkAccountInTx(tx, userID, metadata.ID, provider.Issuer(), profile); err != nil {
			return err
		}
		if !provider.LinksProviderAccount() {
			return nil
		}
		return linkProviderAccountTx(tx, metadata.ID, userID, profile, token)
	})
}

// resolveExternalLogin resolves the local user for an external login and, for
// workflow OAuth 2.0 providers, creates or updates the matching provider
// connection in the same transaction. Legacy oauth_accounts links created
// before login identities existed are adopted by linking their identity row to
// the same local user.
func resolveExternalLogin(ctx context.Context, db *gorm.DB, provider loginProvider, profile identity.Profile, token *oauth2.Token) (models.User, error) {
	metadata := provider.Metadata()
	issuer := provider.Issuer()
	linksProviderAccount := provider.LinksProviderAccount()
	var user models.User
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if linksProviderAccount {
			accountUserID, ok, err := findLinkedProviderUser(tx, metadata.ID, profile.ID)
			if err != nil {
				return err
			}
			if ok {
				var accountUser models.User
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
					First(&accountUser, accountUserID).Error; err != nil {
					return err
				}
				if accountUser.IsDisabled() {
					return errExternalAccountDisabled
				}
				if err := identity.LinkAccountInTx(tx, accountUserID, metadata.ID, issuer, profile); err != nil &&
					!errors.Is(err, identity.ErrIdentityLinked) && !errors.Is(err, identity.ErrProviderAlreadyLinked) {
					return err
				}
			}
		}

		var existingIdentity models.UserIdentity
		existingErr := tx.Where("issuer = ? AND subject = ?", issuer, profile.ID).
			First(&existingIdentity).Error
		switch {
		case existingErr == nil:
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				First(&user, existingIdentity.UserID).Error; err != nil {
				return err
			}
		case !errors.Is(existingErr, gorm.ErrRecordNotFound):
			return existingErr
		}

		resolved, err := identity.ResolveOrCreateInTx(tx, metadata.ID, issuer, profile)
		if err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, resolved.ID).Error; err != nil {
			return err
		}
		if user.IsDisabled() {
			return errExternalAccountDisabled
		}

		if !linksProviderAccount {
			return nil
		}
		err = linkProviderAccountTx(tx, metadata.ID, user.ID, profile, token)
		if errors.Is(err, oauth.ErrAccountLinked) || errors.Is(err, oauth.ErrProviderAlreadyLinked) {
			// Preserve an existing connection and still let the identity log in.
			return nil
		}
		return err
	})
	if err != nil {
		return models.User{}, err
	}
	return user, nil
}

func findLinkedProviderUser(tx *gorm.DB, providerID, subject string) (int64, bool, error) {
	var account models.OAuthAccount
	err := tx.Where("provider = ? AND provider_user_id = ?", providerID, subject).
		First(&account).Error
	switch {
	case err == nil:
		return account.UserID, true, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return 0, false, nil
	default:
		return 0, false, err
	}
}

// linkProviderAccountTx reflects an external login identity in the delegated
// provider connections so accounts created through GitHub/Google start with
// their provider linked. Existing links and tokens are never overwritten.
func linkProviderAccountTx(tx *gorm.DB, providerID string, userID int64, profile identity.Profile, token *oauth2.Token) error {
	return oauth.LinkAccountInTx(tx, userID, providerID, oauth.Profile{
		ID:       profile.ID,
		Username: profile.Username,
		Email:    profile.Email,
	}, token)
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
func AuthExchangeHandler(db *gorm.DB, jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var request loginCodeRequest
		if err := c.ShouldBindJSON(&request); err != nil || strings.TrimSpace(request.Code) == "" {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "login code is required"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), authRequestTimeout)
		defer cancel()

		userID, err := identity.ConsumeLoginCode(ctx, db, request.Code)
		if err != nil {
			if errors.Is(err, identity.ErrInvalidLoginCode) {
				c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid or expired login code"})
				return
			}
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}

		var user models.User
		if err := db.WithContext(ctx).First(&user, userID).Error; err != nil {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid or expired login code"})
			return
		}
		if user.IsDisabled() {
			c.JSON(http.StatusForbidden, errorResponse{Error: "account is disabled"})
			return
		}

		token, err := makeToken(user.ID, jwtSecret)
		if err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
		c.JSON(http.StatusOK, tokenResponse{Token: token})
	}
}

func authProviderID(c *gin.Context, registry loginProviderRegistry) string {
	if providerID := c.Param("provider"); providerID != "" {
		return providerID
	}
	return registry.defaultOIDCID()
}

func lookupLoginProvider(c *gin.Context, providerID string, registry loginProviderRegistry) (loginProvider, bool) {
	provider, ok := registry.lookup(providerID)
	if !ok {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "unsupported provider"})
		return nil, false
	}
	return provider, true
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

func signAuthState(providerID string, payload authStatePayload, secret string) (string, error) {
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

func parseAuthState(providerID, value, secret string) (authStatePayload, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		return authStatePayload{}, errors.New("auth: invalid state cookie")
	}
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
