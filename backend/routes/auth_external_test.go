package routes_test

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/oauth"
	"github.com/hugoschool/area/backend/oidc"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/routes"
)

func newAuthTestHandler(t *testing.T, tokenURL string, fetcher oauth.Fetcher) *routes.AuthHandler {
	t.Helper()
	registry := providers.NewRegistry()
	if err := registry.Register(providers.Provider{
		ID:   "github",
		Name: "GitHub",
		Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID:     "test-client",
			ClientSecret: "test-secret",
			AuthURL:      "https://github.example/authorize",
			TokenURL:     tokenURL,
			Scopes:       []string{"read:user"},
		},
	}); err != nil {
		t.Fatalf("register github: %v", err)
	}
	if err := registry.Register(providers.Provider{
		ID:   "google",
		Name: "Google",
		Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID:     "google-client",
			ClientSecret: "google-secret",
			AuthURL:      "https://google.example/authorize",
			TokenURL:     tokenURL,
			Scopes:       []string{"openid", "email"},
		},
	}); err != nil {
		t.Fatalf("register google: %v", err)
	}
	handler := routes.NewAuthHandler(registry)
	handler.PublicBaseURL = "http://localhost:8080"
	handler.FrontendURL = "http://frontend.example"
	handler.CookieSecure = false
	handler.Fetchers = map[string]oauth.Fetcher{
		"github": fetcher,
		"google": fetcher,
	}
	handler.OIDC = nil
	return handler
}

func newAuthTestRouter(handler *routes.AuthHandler) *gin.Engine {
	router := gin.New()
	router.GET("/auth/providers", handler.Providers)
	router.GET("/auth/providers/:provider/login", handler.Login)
	router.POST("/auth/providers/:provider/login", handler.LoginRequest)
	router.POST("/auth/providers/:provider/link", routes.AuthMiddleware(), handler.Link)
	router.GET("/auth/providers/:provider/callback", handler.Callback)
	router.POST("/auth/exchange", routes.AuthExchangeHandler)
	router.GET("/users/me", routes.AuthMiddleware(), routes.MeHandler)
	return router
}

func authStart(t *testing.T, router http.Handler, providerID string) (*url.URL, string, *http.Cookie, int) {
	t.Helper()
	w := doRequest(router, http.MethodPost, "/auth/providers/"+providerID+"/login", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("login start: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var res struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.URL == "" {
		t.Fatalf("invalid login response %q: %v", w.Body.String(), err)
	}
	authURL, err := url.Parse(res.URL)
	if err != nil {
		t.Fatalf("parse auth URL: %v", err)
	}
	var cookie *http.Cookie
	for _, item := range w.Result().Cookies() {
		if item.Name == "auth_state_"+providerID {
			cookie = item
			break
		}
	}
	if cookie == nil {
		t.Fatalf("missing state cookie; cookies=%v", w.Result().Cookies())
	}
	return authURL, authURL.Query().Get("state"), cookie, w.Code
}

func authCallbackRequest(router http.Handler, providerID, code, state, cookieValue string) *httptest.ResponseRecorder {
	query := url.Values{"code": {code}, "state": {state}}
	req := httptest.NewRequest(http.MethodGet, "/auth/providers/"+providerID+"/callback?"+query.Encode(), nil)
	if cookieValue != "" {
		req.AddCookie(&http.Cookie{Name: "auth_state_" + providerID, Value: cookieValue})
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func finishAuthCallback(t *testing.T, router http.Handler, providerID, state, cookieValue string) string {
	t.Helper()
	w := authCallbackRequest(router, providerID, "test-code", state, cookieValue)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("callback: expected %d, got %d: %s", http.StatusSeeOther, w.Code, w.Body.String())
	}
	location, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse callback location: %v", err)
	}
	if location.Path != "/auth/callback" {
		t.Fatalf("callback redirected to %q", location.String())
	}
	code := location.Query().Get("code")
	if code == "" {
		t.Fatal("callback redirect has no login code")
	}
	return code
}

func exchangeLoginCode(t *testing.T, router http.Handler, code string) *httptest.ResponseRecorder {
	t.Helper()
	data, _ := json.Marshal(map[string]string{"code": code})
	req := httptest.NewRequest(http.MethodPost, "/auth/exchange", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestAuthProvidersListsConfiguredProviders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := newAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	handler.Registry.Register(providers.Provider{ID: "unconfigured", Name: "Unconfigured", Auth: providers.AuthOAuth2, OAuth2: &providers.OAuth2Config{AuthURL: "https://x.example/a", TokenURL: "https://x.example/t"}})
	handler.OIDC = oidc.NewClient(oidc.Config{ProviderID: "oidc", Name: "Company OIDC", IssuerURL: "https://id.example", ClientID: "id", ClientSecret: "secret"})
	router := newAuthTestRouter(handler)

	w := doRequest(router, http.MethodGet, "/auth/providers", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var res struct {
		Providers []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode providers: %v", err)
	}
	if len(res.Providers) != 3 {
		t.Fatalf("expected 3 providers, got %+v", res.Providers)
	}
	if res.Providers[0].ID != "github" || res.Providers[1].ID != "google" || res.Providers[2].ID != "oidc" {
		t.Errorf("unexpected providers: %+v", res.Providers)
	}
	if res.Providers[2].Type != "oidc" || res.Providers[2].Name != "Company OIDC" {
		t.Errorf("unexpected oidc provider: %+v", res.Providers[2])
	}
}

func TestAuthLoginRegisterAndExchange(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)
	tokenServer := oauthTokenServer(t)
	providerUserID := testUsername(t)
	fetcher := &fakeFetcher{profile: oauth.Profile{
		ID:       providerUserID,
		Username: "alice-profile",
		Email:    "alice@example.com",
	}}
	handler := newAuthTestHandler(t, tokenServer.URL+"/token", fetcher)
	router := newAuthTestRouter(handler)

	authURL, state, cookie, _ := authStart(t, router, "github")
	if authURL.Host != "github.example" || authURL.Query().Get("code_challenge_method") != "S256" {
		t.Errorf("unexpected authorization URL: %s", authURL)
	}
	if authURL.Query().Get("redirect_uri") != "http://localhost:8080/auth/providers/github/callback" {
		t.Errorf("redirect_uri = %q", authURL.Query().Get("redirect_uri"))
	}
	if !cookie.HttpOnly || cookie.Secure || cookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("unexpected state cookie flags: %+v", cookie)
	}
	if cookie.Path != "/auth/providers/github" {
		t.Errorf("cookie path = %q", cookie.Path)
	}

	var before int64
	if err := database.DB().Model(&models.User{}).Count(&before).Error; err != nil {
		t.Fatalf("count users: %v", err)
	}
	code := finishAuthCallback(t, router, "github", state, cookie.Value)

	exchange := exchangeLoginCode(t, router, code)
	if exchange.Code != http.StatusOK {
		t.Fatalf("exchange: expected %d, got %d: %s", http.StatusOK, exchange.Code, exchange.Body.String())
	}
	var tokenRes struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(exchange.Body.Bytes(), &tokenRes); err != nil || tokenRes.Token == "" {
		t.Fatalf("invalid exchange response: %s", exchange.Body.String())
	}

	me := doRequest(router, http.MethodGet, "/users/me", tokenRes.Token, nil)
	if me.Code != http.StatusOK {
		t.Fatalf("me: expected %d, got %d: %s", http.StatusOK, me.Code, me.Body.String())
	}
	var userRes struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	if err := json.Unmarshal(me.Body.Bytes(), &userRes); err != nil {
		t.Fatalf("decode me: %v", err)
	}
	if userRes.Username != "alice-profile" {
		t.Errorf("username = %q", userRes.Username)
	}

	var after int64
	if err := database.DB().Model(&models.User{}).Count(&after).Error; err != nil {
		t.Fatalf("count users: %v", err)
	}
	if after != before+1 {
		t.Errorf("expected one new user, got %d -> %d", before, after)
	}

	var identity models.UserIdentity
	if err := database.DB().Where("provider = ? AND subject = ?", "github", providerUserID).First(&identity).Error; err != nil {
		t.Fatalf("load identity: %v", err)
	}
	if identity.UserID != userRes.ID || identity.Email != "alice@example.com" || identity.Username != "alice-profile" {
		t.Errorf("unexpected identity: %+v", identity)
	}
	var user models.User
	if err := database.DB().First(&user, userRes.ID).Error; err != nil {
		t.Fatalf("load user: %v", err)
	}
	if user.PasswordHash != "" {
		t.Errorf("OIDC-created user has password hash %q", user.PasswordHash)
	}

	// The code is single use.
	if second := exchangeLoginCode(t, router, code); second.Code != http.StatusBadRequest {
		t.Errorf("replayed code: expected %d, got %d: %s", http.StatusBadRequest, second.Code, second.Body.String())
	}

	// Subsequent login with the same identity reuses the same local user.
	_, nextState, nextCookie, _ := authStart(t, router, "github")
	nextCode := finishAuthCallback(t, router, "github", nextState, nextCookie.Value)
	nextExchange := exchangeLoginCode(t, router, nextCode)
	if nextExchange.Code != http.StatusOK {
		t.Fatalf("second exchange: %d: %s", nextExchange.Code, nextExchange.Body.String())
	}
	var tokenRes2 struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(nextExchange.Body.Bytes(), &tokenRes2)
	me2 := doRequest(router, http.MethodGet, "/users/me", tokenRes2.Token, nil)
	var userRes2 struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(me2.Body.Bytes(), &userRes2); err != nil {
		t.Fatalf("decode me2: %v", err)
	}
	if userRes2.ID != userRes.ID {
		t.Errorf("repeat login created user %d, want %d", userRes2.ID, userRes.ID)
	}
	var identityCount int64
	if err := database.DB().Model(&models.UserIdentity{}).Where("provider = ? AND subject = ?", "github", providerUserID).Count(&identityCount).Error; err != nil {
		t.Fatalf("count identities: %v", err)
	}
	if identityCount != 1 {
		t.Errorf("expected one identity, got %d", identityCount)
	}
}

func TestAuthLoginGoogle(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)
	tokenServer := oauthTokenServer(t)
	providerUserID := testUsername(t)
	handler := newAuthTestHandler(t, tokenServer.URL+"/token", &fakeFetcher{
		profile: oauth.Profile{ID: providerUserID, Username: "google-user", Email: "g@example.com"},
	})
	router := newAuthTestRouter(handler)

	authURL, state, cookie, _ := authStart(t, router, "google")
	if authURL.Host != "google.example" {
		t.Errorf("unexpected google auth URL: %s", authURL)
	}
	code := finishAuthCallback(t, router, "google", state, cookie.Value)
	if w := exchangeLoginCode(t, router, code); w.Code != http.StatusOK {
		t.Fatalf("google exchange: %d: %s", w.Code, w.Body.String())
	}
	var identity models.UserIdentity
	if err := database.DB().Where("provider = ? AND subject = ?", "google", providerUserID).First(&identity).Error; err != nil {
		t.Fatalf("google identity: %v", err)
	}
}

func TestAuthLoginRejectsInvalidState(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", "test-secret")
	fetcher := &fakeFetcher{}
	handler := newAuthTestHandler(t, "https://github.example/token", fetcher)
	router := newAuthTestRouter(handler)

	_, state, cookie, _ := authStart(t, router, "github")
	w := authCallbackRequest(router, "github", "test-code", "wrong-state", cookie.Value)
	if w.Code != http.StatusBadRequest {
		t.Errorf("wrong state: expected %d, got %d", http.StatusBadRequest, w.Code)
	}
	if fetcher.calls != 0 {
		t.Error("fetcher called for invalid state")
	}
	w = authCallbackRequest(router, "github", "test-code", state, cookie.Value+"tampered")
	if w.Code != http.StatusBadRequest {
		t.Errorf("tampered cookie: expected %d, got %d", http.StatusBadRequest, w.Code)
	}
	w = authCallbackRequest(router, "github", "test-code", state, "")
	if w.Code != http.StatusBadRequest {
		t.Errorf("missing cookie: expected %d, got %d", http.StatusBadRequest, w.Code)
	}
}

func TestAuthLoginGETRedirectsAndSetsCookie(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", "test-secret")
	handler := newAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	handler.PublicBaseURL = "https://example.com/api"
	router := newAuthTestRouter(handler)

	w := doRequest(router, http.MethodGet, "/auth/providers/github/login", "", nil)
	if w.Code != http.StatusFound {
		t.Fatalf("expected %d, got %d: %s", http.StatusFound, w.Code, w.Body.String())
	}
	location, err := url.Parse(w.Header().Get("Location"))
	if err != nil || location.Query().Get("state") == "" {
		t.Fatalf("invalid redirect location %q: %v", w.Header().Get("Location"), err)
	}
	var stateCookie *http.Cookie
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "auth_state_github" {
			stateCookie = cookie
		}
	}
	if stateCookie == nil {
		t.Fatal("missing state cookie")
	}
	if stateCookie.Path != "/api/auth/providers/github" {
		t.Errorf("cookie path = %q", stateCookie.Path)
	}
	if got := location.Query().Get("redirect_uri"); got != "https://example.com/api/auth/providers/github/callback" {
		t.Errorf("redirect_uri = %q", got)
	}
}

func TestAuthLinkIdentity(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)
	appRouter := newRouter()
	localToken, localUserID := registerLocalUser(t)
	tokenServer := oauthTokenServer(t)
	providerUserID := testUsername(t)
	handler := newAuthTestHandler(t, tokenServer.URL+"/token", &fakeFetcher{
		profile: oauth.Profile{ID: providerUserID, Username: "linked", Email: "linked@example.com"},
	})
	router := newAuthTestRouter(handler)

	w := doRequest(router, http.MethodPost, "/auth/providers/github/link", localToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("link start: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var res struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.URL == "" {
		t.Fatalf("invalid link start response: %s", w.Body.String())
	}
	authURL, err := url.Parse(res.URL)
	if err != nil {
		t.Fatalf("parse auth URL: %v", err)
	}
	state := authURL.Query().Get("state")
	var stateCookie *http.Cookie
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "auth_state_github" {
			stateCookie = cookie
		}
	}
	if stateCookie == nil {
		t.Fatal("missing state cookie")
	}
	if w := authCallbackRequest(router, "github", "test-code", state, stateCookie.Value); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "http://frontend.example/profile" {
		t.Fatalf("link callback: %d location=%q body=%s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	var identity models.UserIdentity
	if err := database.DB().Where("provider = ? AND subject = ?", "github", providerUserID).First(&identity).Error; err != nil {
		t.Fatalf("load linked identity: %v", err)
	}
	if identity.UserID != localUserID {
		t.Errorf("linked user = %d, want %d", identity.UserID, localUserID)
	}

	// A second local user cannot link the same external identity.
	other, _ := registerLocalUser(t)
	w = doRequest(router, http.MethodPost, "/auth/providers/github/link", other, nil)
	var otherRes struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &otherRes)
	otherAuthURL, _ := url.Parse(otherRes.URL)
	var otherCookie *http.Cookie
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "auth_state_github" {
			otherCookie = cookie
		}
	}
	if w := authCallbackRequest(router, "github", "test-code", otherAuthURL.Query().Get("state"), otherCookie.Value); w.Code != http.StatusConflict {
		t.Errorf("conflicting link: expected %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}

	// Local auth still works for the user who linked their identity.
	if w := login(appRouter, testUsername(t), testPassword); w.Code != http.StatusUnauthorized {
		t.Errorf("unknown local login status: %d", w.Code)
	}
}

func TestAuthLinkRequiresBearer(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := newAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	router := newAuthTestRouter(handler)
	w := doRequest(router, http.MethodPost, "/auth/providers/github/link", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected %d, got %d: %s", http.StatusUnauthorized, w.Code, w.Body.String())
	}
}

func TestAuthProvidersConfigErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := newAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	handler.Registry = providers.NewRegistry()
	if err := handler.Registry.Register(providers.Provider{
		ID:   "unconfigured",
		Name: "Unconfigured",
		Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			AuthURL:  "https://unconfigured.example/authorize",
			TokenURL: "https://unconfigured.example/token",
		},
	}); err != nil {
		t.Fatalf("register provider: %v", err)
	}
	handler.Fetchers["unconfigured"] = &fakeFetcher{}
	router := newAuthTestRouter(handler)

	if w := doRequest(router, http.MethodPost, "/auth/providers/unknown/login", "", nil); w.Code != http.StatusBadRequest {
		t.Errorf("unknown provider: expected %d, got %d", http.StatusBadRequest, w.Code)
	}
	if w := doRequest(router, http.MethodPost, "/auth/providers/unconfigured/login", "", nil); w.Code != http.StatusServiceUnavailable {
		t.Errorf("unconfigured provider: expected %d, got %d: %s", http.StatusServiceUnavailable, w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodPost, "/auth/exchange", "", strings.NewReader(`{}`)); w.Code != http.StatusBadRequest {
		t.Errorf("missing exchange code: expected %d, got %d", http.StatusBadRequest, w.Code)
	}
}

func TestAuthLoginExpiredCode(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)
	tokenServer := oauthTokenServer(t)
	handler := newAuthTestHandler(t, tokenServer.URL+"/token", &fakeFetcher{profile: oauth.Profile{ID: testUsername(t), Username: "expired"}})
	router := newAuthTestRouter(handler)

	_, state, cookie, _ := authStart(t, router, "github")
	code := finishAuthCallback(t, router, "github", state, cookie.Value)
	if err := database.DB().Model(&models.LoginCode{}).Where("1 = 1").Update("expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatalf("expire code: %v", err)
	}
	if w := exchangeLoginCode(t, router, code); w.Code != http.StatusBadRequest {
		t.Errorf("expired code: expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
}

type mockOIDCServer struct {
	server   *httptest.Server
	key      *rsa.PrivateKey
	kid      string
	issuer   string
	nonce    string
	userinfo map[string]any
}

func newMockOIDCServer(t *testing.T) *mockOIDCServer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	server := &mockOIDCServer{key: key, kid: "kid-1", nonce: "nonce-1", userinfo: map[string]any{
		"sub": "oidc-subject", "preferred_username": "bob", "email": "bob@example.com",
	}}
	server.server = httptest.NewServer(http.HandlerFunc(server.serveHTTP))
	t.Cleanup(server.server.Close)
	server.issuer = server.server.URL
	return server
}

func (s *mockOIDCServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		writeTestJSON(w, map[string]any{
			"issuer":                 s.issuer,
			"authorization_endpoint": s.issuer + "/authorize",
			"token_endpoint":         s.issuer + "/token",
			"userinfo_endpoint":      s.issuer + "/userinfo",
			"jwks_uri":               s.issuer + "/jwks",
		})
	case "/jwks":
		writeTestJSON(w, map[string]any{"keys": []map[string]any{{
			"kty": "RSA", "kid": s.kid, "use": "sig", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(s.key.PublicKey.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(s.key.PublicKey.E)).Bytes()),
		}}})
	case "/token":
		if err := r.ParseForm(); err != nil || r.Form.Get("code") != "test-code" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		claims := jwt.MapClaims{
			"iss": s.issuer, "sub": "oidc-subject", "aud": "oidc-client",
			"iat": time.Now().Add(-time.Minute).Unix(), "exp": time.Now().Add(time.Hour).Unix(),
			"nonce": s.nonce,
		}
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		token.Header["kid"] = s.kid
		raw, err := token.SignedString(s.key)
		if err != nil {
			http.Error(w, "sign", http.StatusInternalServerError)
			return
		}
		writeTestJSON(w, map[string]any{"access_token": "oidc-access", "token_type": "Bearer", "id_token": raw})
	case "/userinfo":
		writeTestJSON(w, s.userinfo)
	default:
		http.NotFound(w, r)
	}
}

func writeTestJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func TestAuthLoginOIDCProvider(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)
	idp := newMockOIDCServer(t)
	handler := newAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	handler.OIDC = oidc.NewClient(oidc.Config{
		ProviderID:   "oidc",
		Name:         "Test OIDC",
		IssuerURL:    idp.issuer,
		ClientID:     "oidc-client",
		ClientSecret: "oidc-secret",
		Scopes:       []string{"openid", "profile", "email"},
	})
	router := newAuthTestRouter(handler)

	w := doRequest(router, http.MethodGet, "/auth/providers", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"id":"oidc"`) {
		t.Fatalf("providers: %d %s", w.Code, w.Body.String())
	}

	authURL, state, cookie, _ := authStart(t, router, "oidc")
	if authURL.Host != strings.TrimPrefix(idp.issuer, "http://") || authURL.Query().Get("nonce") == "" {
		t.Errorf("unexpected oidc auth url: %s", authURL)
	}
	idp.nonce = authCookieNonce(t, cookie.Value)
	code := finishAuthCallback(t, router, "oidc", state, cookie.Value)
	exchange := exchangeLoginCode(t, router, code)
	if exchange.Code != http.StatusOK {
		t.Fatalf("exchange: expected %d, got %d: %s", http.StatusOK, exchange.Code, exchange.Body.String())
	}
	var tokenRes struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(exchange.Body.Bytes(), &tokenRes)
	me := doRequest(router, http.MethodGet, "/users/me", tokenRes.Token, nil)
	if me.Code != http.StatusOK || !strings.Contains(me.Body.String(), `"username":"bob"`) {
		t.Fatalf("me: %d %s", me.Code, me.Body.String())
	}
	var identity models.UserIdentity
	if err := database.DB().Where("provider = ? AND subject = ?", "oidc", "oidc-subject").First(&identity).Error; err != nil {
		t.Fatalf("load oidc identity: %v", err)
	}
	if identity.Issuer != idp.issuer {
		t.Errorf("issuer = %q, want %q", identity.Issuer, idp.issuer)
	}
}

func TestAuthExchangeRejectsMissingCode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/auth/exchange", routes.AuthExchangeHandler)
	w := exchangeLoginCode(t, router, "")
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
}

func authCookieNonce(t *testing.T, value string) string {
	t.Helper()
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		t.Fatalf("invalid state cookie format: %q", value)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("decode state cookie: %v", err)
	}
	var payload struct {
		Nonce string `json:"nonce"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode state payload: %v", err)
	}
	return payload.Nonce
}
