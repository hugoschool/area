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
			LoginAuthParams: map[string]string{
				"access_type": "offline",
				"prompt":      "consent",
			},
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
	handler.OIDCProviders = nil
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
	router.GET("/users/me/providers", routes.AuthMiddleware(), routes.UserProvidersHandler(handler.Registry))
	router.DELETE("/users/me/providers/:provider", routes.AuthMiddleware(), routes.UserProviderUnlinkHandler(nil))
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

func authLinkStart(t *testing.T, router http.Handler, token, providerID string) (string, *http.Cookie) {
	t.Helper()
	w := doRequest(router, http.MethodPost, "/auth/providers/"+providerID+"/link", token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("link start: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var res struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.URL == "" {
		t.Fatalf("invalid link response %q: %v", w.Body.String(), err)
	}
	authURL, err := url.Parse(res.URL)
	if err != nil {
		t.Fatalf("parse link URL: %v", err)
	}
	state := authURL.Query().Get("state")
	if state == "" {
		t.Fatal("link URL has no state")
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
	return state, cookie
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
	if err := handler.Registry.Register(providers.Provider{
		ID:     "unconfigured",
		Name:   "Unconfigured",
		Auth:   providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{AuthURL: "https://x.example/a", TokenURL: "https://x.example/t"},
	}); err != nil {
		t.Fatalf("register unconfigured provider: %v", err)
	}
	handler.OIDCProviders = []*oidc.Client{oidc.NewClient(oidc.Config{ProviderID: "oidc", Name: "Company OIDC", IssuerURL: "https://id.example", ClientID: "id", ClientSecret: "secret"})}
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
	profileUsername := "alice-" + uniqueSuffix(t)
	profileEmail := profileUsername + "@example.com"
	fetcher := &fakeFetcher{profile: oauth.Profile{
		ID:       providerUserID,
		Username: profileUsername,
		Email:    profileEmail,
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
	if userRes.Username != profileUsername {
		t.Errorf("username = %q, want %q", userRes.Username, profileUsername)
	}

	var after int64
	if err := database.DB().Model(&models.User{}).Count(&after).Error; err != nil {
		t.Fatalf("count users: %v", err)
	}
	if after != before+1 {
		t.Errorf("expected one new user, got %d -> %d", before, after)
	}

	var identity models.UserIdentity
	if err := database.DB().Where("issuer = ? AND subject = ?", "github", providerUserID).First(&identity).Error; err != nil {
		t.Fatalf("load identity: %v", err)
	}
	if identity.UserID != userRes.ID || identity.Provider != "github" || identity.Email != profileEmail || identity.Username != profileUsername {
		t.Errorf("unexpected identity: %+v", identity)
	}
	var user models.User
	if err := database.DB().First(&user, userRes.ID).Error; err != nil {
		t.Fatalf("load user: %v", err)
	}
	if user.PasswordHash != "" {
		t.Errorf("OIDC-created user has password hash %q", user.PasswordHash)
	}
	var providerLink models.OAuthAccount
	if err := database.DB().Where("user_id = ? AND provider = ?", userRes.ID, "github").First(&providerLink).Error; err != nil {
		t.Fatalf("load automatically linked provider: %v", err)
	}
	if providerLink.ProviderUserID != providerUserID || providerLink.AccessToken != "test-access-token" || providerLink.RefreshToken != "test-refresh-token" {
		t.Errorf("unexpected automatic provider link: %+v", providerLink)
	}
	linked := doRequest(router, http.MethodGet, "/users/me/providers", tokenRes.Token, nil)
	if linked.Code != http.StatusOK || !strings.Contains(linked.Body.String(), `"id":"github"`) {
		t.Errorf("linked providers: %d %s", linked.Code, linked.Body.String())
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
	if err := database.DB().Model(&models.UserIdentity{}).Where("issuer = ? AND subject = ?", "github", providerUserID).Count(&identityCount).Error; err != nil {
		t.Fatalf("count identities: %v", err)
	}
	if identityCount != 1 {
		t.Errorf("expected one identity, got %d", identityCount)
	}
}

func TestAuthProvidersListsMultipleOIDCClients(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := newAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	handler.OIDCProviders = []*oidc.Client{
		oidc.NewClient(oidc.Config{ProviderID: "oidc-b", Name: "OIDC B", IssuerURL: "https://b.example", ClientID: "id", ClientSecret: "secret"}),
		oidc.NewClient(oidc.Config{ProviderID: "oidc-a", Name: "OIDC A", IssuerURL: "https://a.example", ClientID: "id", ClientSecret: "secret"}),
	}
	router := newAuthTestRouter(handler)

	w := doRequest(router, http.MethodGet, "/auth/providers", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("providers: %d %s", w.Code, w.Body.String())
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
	if len(res.Providers) != 4 {
		t.Fatalf("expected 4 providers, got %+v", res.Providers)
	}
	want := []string{"github", "google", "oidc-a", "oidc-b"}
	for i, id := range want {
		if res.Providers[i].ID != id {
			t.Errorf("provider %d = %q, want %q", i, res.Providers[i].ID, id)
		}
	}
	if res.Providers[2].Name != "OIDC A" || res.Providers[2].Type != "oidc" ||
		res.Providers[3].Name != "OIDC B" || res.Providers[3].Type != "oidc" {
		t.Errorf("unexpected OIDC providers: %+v", res.Providers[2:])
	}
}

func TestAuthLoginUsesProviderAuthorizationParams(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)
	handler := newAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	if err := handler.Registry.Register(providers.Provider{
		ID:   "gitlab",
		Name: "GitLab",
		Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID:     "gitlab-client",
			ClientSecret: "gitlab-secret",
			AuthURL:      "https://gitlab.example/authorize",
			TokenURL:     "https://gitlab.example/token",
			Scopes:       []string{"read_user"},
			LoginAuthParams: map[string]string{
				"access_type": "offline",
				"prompt":      "consent",
			},
		},
	}); err != nil {
		t.Fatalf("register gitlab: %v", err)
	}
	handler.Fetchers["gitlab"] = &fakeFetcher{}
	router := newAuthTestRouter(handler)

	authURL, _, _, _ := authStart(t, router, "gitlab")
	query := authURL.Query()
	if query.Get("access_type") != "offline" || query.Get("prompt") != "consent" {
		t.Errorf("provider login did not use configured auth params: %s", authURL)
	}
	if query.Get("code_challenge_method") != "S256" || query.Get("code_challenge") == "" {
		t.Errorf("provider login must use PKCE: %s", authURL)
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
	query := authURL.Query()
	if query.Get("access_type") != "offline" || query.Get("prompt") != "consent" {
		t.Errorf("google login must request offline access with consent: %s", authURL)
	}
	if query.Get("code_challenge_method") != "S256" || query.Get("code_challenge") == "" {
		t.Errorf("google login must use PKCE: %s", authURL)
	}
	code := finishAuthCallback(t, router, "google", state, cookie.Value)
	if w := exchangeLoginCode(t, router, code); w.Code != http.StatusOK {
		t.Fatalf("google exchange: %d: %s", w.Code, w.Body.String())
	}
	var identity models.UserIdentity
	if err := database.DB().Where("issuer = ? AND subject = ?", "google", providerUserID).First(&identity).Error; err != nil {
		t.Fatalf("google identity: %v", err)
	}
	var providerLink models.OAuthAccount
	if err := database.DB().Where("user_id = ? AND provider = ?", identity.UserID, "google").First(&providerLink).Error; err != nil {
		t.Fatalf("google automatic provider link: %v", err)
	}
	if providerLink.ProviderUserID != providerUserID ||
		providerLink.AccessToken != "test-access-token" ||
		providerLink.RefreshToken != "test-refresh-token" {
		t.Errorf("google provider link = %+v", providerLink)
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
	if err := database.DB().Where("issuer = ? AND subject = ?", "github", providerUserID).First(&identity).Error; err != nil {
		t.Fatalf("load linked identity: %v", err)
	}
	if identity.UserID != localUserID {
		t.Errorf("linked user = %d, want %d", identity.UserID, localUserID)
	}
	var providerLink models.OAuthAccount
	if err := database.DB().Where("user_id = ? AND provider = ?", localUserID, "github").First(&providerLink).Error; err != nil {
		t.Fatalf("load automatically linked provider: %v", err)
	}
	if providerLink.ProviderUserID != providerUserID || providerLink.AccessToken != "test-access-token" || providerLink.RefreshToken != "test-refresh-token" {
		t.Errorf("unexpected automatic provider link: %+v", providerLink)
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
	subject  string
	username string
	userinfo map[string]any
}

func newMockOIDCServer(t *testing.T) *mockOIDCServer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	subject := testUsername(t)
	username := "oidc-" + uniqueSuffix(t)
	server := &mockOIDCServer{
		key:      key,
		kid:      "kid-1",
		nonce:    "nonce-1",
		subject:  subject,
		username: username,
		userinfo: map[string]any{
			"sub": subject, "preferred_username": username, "email": username + "@example.com",
		},
	}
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
			"n": base64.RawURLEncoding.EncodeToString(s.key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(s.key.E)).Bytes()),
		}}})
	case "/token":
		if err := r.ParseForm(); err != nil || r.Form.Get("code") != "test-code" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		claims := jwt.MapClaims{
			"iss": s.issuer, "sub": s.subject, "aud": "oidc-client",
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
	handler.OIDCProviders = []*oidc.Client{oidc.NewClient(oidc.Config{
		ProviderID:   "oidc",
		Name:         "Test OIDC",
		IssuerURL:    idp.issuer,
		ClientID:     "oidc-client",
		ClientSecret: "oidc-secret",
		Scopes:       []string{"openid", "profile", "email"},
	})}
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
	if me.Code != http.StatusOK || !strings.Contains(me.Body.String(), `"username":"`+idp.username+`"`) {
		t.Fatalf("me: %d %s", me.Code, me.Body.String())
	}
	var identity models.UserIdentity
	if err := database.DB().Where("issuer = ? AND subject = ?", idp.issuer, idp.subject).First(&identity).Error; err != nil {
		t.Fatalf("load oidc identity: %v", err)
	}
	if identity.Issuer != idp.issuer || identity.Provider != "oidc" {
		t.Errorf("unexpected oidc identity: %+v", identity)
	}
	var providerLinks int64
	if err := database.DB().Model(&models.OAuthAccount{}).
		Where("user_id = ? AND provider = ?", identity.UserID, "oidc").
		Count(&providerLinks).Error; err != nil {
		t.Fatalf("count oidc provider links: %v", err)
	}
	if providerLinks != 0 {
		t.Errorf("generic OIDC login must not create oauth_accounts rows, got %d", providerLinks)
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

func TestAuthLoginOIDCDistinguishesIssuers(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)
	idpA := newMockOIDCServer(t)
	idpB := newMockOIDCServer(t)
	sharedSubject := testUsername(t)
	idpA.subject = sharedSubject
	idpA.userinfo["sub"] = sharedSubject
	idpB.subject = sharedSubject
	idpB.userinfo["sub"] = sharedSubject

	newHandler := func(idp *mockOIDCServer) *routes.AuthHandler {
		handler := newAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
		handler.OIDCProviders = []*oidc.Client{oidc.NewClient(oidc.Config{
			ProviderID:   "oidc",
			Name:         "Test OIDC",
			IssuerURL:    idp.issuer,
			ClientID:     "oidc-client",
			ClientSecret: "oidc-secret",
			Scopes:       []string{"openid", "profile", "email"},
		})}
		return handler
	}

	userA := loginWithOIDC(t, newHandler(idpA), idpA)
	userB := loginWithOIDC(t, newHandler(idpB), idpB)
	if userA == userB {
		t.Fatalf("different issuers resolved to the same user %d", userA)
	}

	var identities []models.UserIdentity
	if err := database.DB().Where("provider = ? AND subject = ?", "oidc", sharedSubject).
		Order("issuer").Find(&identities).Error; err != nil {
		t.Fatalf("load oidc identities: %v", err)
	}
	if len(identities) != 2 {
		t.Fatalf("expected two issuer-scoped identities, got %+v", identities)
	}
	byIssuer := make(map[string]int64, len(identities))
	for _, identity := range identities {
		byIssuer[identity.Issuer] = identity.UserID
	}
	if byIssuer[idpA.issuer] != userA || byIssuer[idpB.issuer] != userB {
		t.Errorf("unexpected issuer mapping: %v, users %d/%d", byIssuer, userA, userB)
	}
}

func loginWithOIDC(t *testing.T, handler *routes.AuthHandler, idp *mockOIDCServer) int64 {
	t.Helper()
	router := newAuthTestRouter(handler)
	_, state, cookie, _ := authStart(t, router, "oidc")
	idp.nonce = authCookieNonce(t, cookie.Value)
	code := finishAuthCallback(t, router, "oidc", state, cookie.Value)
	exchange := exchangeLoginCode(t, router, code)
	if exchange.Code != http.StatusOK {
		t.Fatalf("oidc exchange: expected %d, got %d: %s", http.StatusOK, exchange.Code, exchange.Body.String())
	}
	var tokenRes struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(exchange.Body.Bytes(), &tokenRes); err != nil || tokenRes.Token == "" {
		t.Fatalf("invalid oidc exchange response: %s", exchange.Body.String())
	}
	me := doRequest(router, http.MethodGet, "/users/me", tokenRes.Token, nil)
	if me.Code != http.StatusOK {
		t.Fatalf("oidc me: expected %d, got %d: %s", http.StatusOK, me.Code, me.Body.String())
	}
	var userRes struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(me.Body.Bytes(), &userRes); err != nil || userRes.ID == 0 {
		t.Fatalf("invalid oidc me response: %s", me.Body.String())
	}
	return userRes.ID
}

func TestAuthLoginReusesLegacyProviderLink(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	_, localUserID := registerLocalUser(t)
	providerUserID := testUsername(t)
	legacy := models.OAuthAccount{
		UserID:         localUserID,
		Provider:       "github",
		ProviderUserID: providerUserID,
		AccessToken:    "legacy-access",
		RefreshToken:   "legacy-refresh",
		TokenType:      "bearer",
	}
	if err := database.DB().Create(&legacy).Error; err != nil {
		t.Fatalf("create legacy provider link: %v", err)
	}

	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"test-access-token","token_type":"bearer","expires_in":3600}`))
	}))
	t.Cleanup(tokenServer.Close)

	handler := newAuthTestHandler(t, tokenServer.URL+"/token", &fakeFetcher{
		profile: oauth.Profile{ID: providerUserID, Username: "legacy"},
	})
	router := newAuthTestRouter(handler)
	_, state, cookie, _ := authStart(t, router, "github")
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
	var userRes struct {
		ID int64 `json:"id"`
	}
	if me.Code != http.StatusOK || json.Unmarshal(me.Body.Bytes(), &userRes) != nil || userRes.ID != localUserID {
		t.Fatalf("legacy login resolved user %d (%d %s), want %d", userRes.ID, me.Code, me.Body.String(), localUserID)
	}

	var identity models.UserIdentity
	if err := database.DB().Where("issuer = ? AND subject = ?", "github", providerUserID).First(&identity).Error; err != nil {
		t.Fatalf("load adopted identity: %v", err)
	}
	if identity.UserID != localUserID {
		t.Errorf("adopted identity user = %d, want %d", identity.UserID, localUserID)
	}
	var account models.OAuthAccount
	if err := database.DB().Where("provider = ? AND provider_user_id = ?", "github", providerUserID).First(&account).Error; err != nil {
		t.Fatalf("load legacy provider link: %v", err)
	}
	if account.ID != legacy.ID || account.UserID != localUserID || account.AccessToken != "test-access-token" {
		t.Errorf("unexpected updated legacy provider link: %+v", account)
	}
	if account.RefreshToken != "legacy-refresh" {
		t.Errorf("refresh token = %q, want preserved %q", account.RefreshToken, "legacy-refresh")
	}
	var count int64
	if err := database.DB().Model(&models.OAuthAccount{}).
		Where("provider = ? AND provider_user_id = ?", "github", providerUserID).
		Count(&count).Error; err != nil {
		t.Fatalf("count provider links: %v", err)
	}
	if count != 1 {
		t.Errorf("expected one provider link, got %d", count)
	}
}

func TestAuthLinkIdentityRollsBackOnProviderConflict(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	tokenA, _ := registerLocalUser(t)
	_, userBID := registerLocalUser(t)
	providerUserID := testUsername(t)
	existing := models.OAuthAccount{
		UserID:         userBID,
		Provider:       "github",
		ProviderUserID: providerUserID,
		AccessToken:    "existing-token",
	}
	if err := database.DB().Create(&existing).Error; err != nil {
		t.Fatalf("create existing provider link: %v", err)
	}

	tokenServer := oauthTokenServer(t)
	handler := newAuthTestHandler(t, tokenServer.URL+"/token", &fakeFetcher{
		profile: oauth.Profile{ID: providerUserID, Username: "conflict"},
	})
	router := newAuthTestRouter(handler)

	w := doRequest(router, http.MethodPost, "/auth/providers/github/link", tokenA, nil)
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
	var cookie *http.Cookie
	for _, item := range w.Result().Cookies() {
		if item.Name == "auth_state_github" {
			cookie = item
			break
		}
	}
	if cookie == nil {
		t.Fatal("missing state cookie")
	}

	w = authCallbackRequest(router, "github", "test-code", authURL.Query().Get("state"), cookie.Value)
	if w.Code != http.StatusConflict {
		t.Fatalf("conflicting link: expected %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}
	var identityCount int64
	if err := database.DB().Model(&models.UserIdentity{}).
		Where("issuer = ? AND subject = ?", "github", providerUserID).
		Count(&identityCount).Error; err != nil {
		t.Fatalf("count identities: %v", err)
	}
	if identityCount != 0 {
		t.Errorf("failed link left %d identity rows, want 0", identityCount)
	}
	var account models.OAuthAccount
	if err := database.DB().First(&account, existing.ID).Error; err != nil {
		t.Fatalf("reload existing provider link: %v", err)
	}
	if account.UserID != userBID || account.AccessToken != "existing-token" {
		t.Errorf("existing provider link changed: %+v", account)
	}
}

func TestAuthLinkOIDCIdentityDoesNotCreateProviderLink(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	token, userID := registerLocalUser(t)
	idp := newMockOIDCServer(t)
	handler := newAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	handler.OIDCProviders = []*oidc.Client{oidc.NewClient(oidc.Config{
		ProviderID:   "oidc",
		Name:         "Test OIDC",
		IssuerURL:    idp.issuer,
		ClientID:     "oidc-client",
		ClientSecret: "oidc-secret",
		Scopes:       []string{"openid", "profile", "email"},
	})}
	router := newAuthTestRouter(handler)

	w := doRequest(router, http.MethodPost, "/auth/providers/oidc/link", token, nil)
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
	var cookie *http.Cookie
	for _, item := range w.Result().Cookies() {
		if item.Name == "auth_state_oidc" {
			cookie = item
			break
		}
	}
	if cookie == nil {
		t.Fatal("missing state cookie")
	}
	idp.nonce = authCookieNonce(t, cookie.Value)

	w = authCallbackRequest(router, "oidc", "test-code", authURL.Query().Get("state"), cookie.Value)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "http://frontend.example/profile" {
		t.Fatalf("link callback: %d location=%q body=%s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	var identity models.UserIdentity
	if err := database.DB().Where("issuer = ? AND subject = ?", idp.issuer, idp.subject).First(&identity).Error; err != nil {
		t.Fatalf("load linked oidc identity: %v", err)
	}
	if identity.UserID != userID {
		t.Errorf("linked oidc user = %d, want %d", identity.UserID, userID)
	}
	var links int64
	if err := database.DB().Model(&models.OAuthAccount{}).
		Where("user_id = ? AND provider = ?", userID, "oidc").
		Count(&links).Error; err != nil {
		t.Fatalf("count oidc provider links: %v", err)
	}
	if links != 0 {
		t.Errorf("generic OIDC identity link created %d oauth_accounts rows", links)
	}
}

func TestAuthGoogleReloginPreservesRefreshToken(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	providerUserID := testUsername(t)
	var calls int
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			_, _ = w.Write([]byte(`{"access_token":"test-access-token","token_type":"bearer","refresh_token":"google-refresh","expires_in":3600}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"test-access-token","token_type":"bearer","expires_in":3600}`))
	}))
	t.Cleanup(tokenServer.Close)

	handler := newAuthTestHandler(t, tokenServer.URL+"/token", &fakeFetcher{
		profile: oauth.Profile{ID: providerUserID, Username: "google-relogin"},
	})
	router := newAuthTestRouter(handler)
	login := func() int64 {
		_, state, cookie, _ := authStart(t, router, "google")
		code := finishAuthCallback(t, router, "google", state, cookie.Value)
		exchange := exchangeLoginCode(t, router, code)
		if exchange.Code != http.StatusOK {
			t.Fatalf("google exchange: %d: %s", exchange.Code, exchange.Body.String())
		}
		var tokenRes struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(exchange.Body.Bytes(), &tokenRes); err != nil || tokenRes.Token == "" {
			t.Fatalf("invalid google exchange response: %s", exchange.Body.String())
		}
		me := doRequest(router, http.MethodGet, "/users/me", tokenRes.Token, nil)
		var userRes struct {
			ID int64 `json:"id"`
		}
		if me.Code != http.StatusOK || json.Unmarshal(me.Body.Bytes(), &userRes) != nil {
			t.Fatalf("google me: %d %s", me.Code, me.Body.String())
		}
		return userRes.ID
	}

	userID := login()
	var account models.OAuthAccount
	if err := database.DB().Where("user_id = ? AND provider = ?", userID, "google").First(&account).Error; err != nil {
		t.Fatalf("load google link: %v", err)
	}
	if account.AccessToken != "test-access-token" || account.RefreshToken != "google-refresh" {
		t.Fatalf("unexpected first google link: %+v", account)
	}

	if secondID := login(); secondID != userID {
		t.Fatalf("google relogin user = %d, want %d", secondID, userID)
	}
	if err := database.DB().First(&account, account.ID).Error; err != nil {
		t.Fatalf("reload google link: %v", err)
	}
	if account.RefreshToken != "google-refresh" {
		t.Errorf("google refresh token = %q, want preserved google-refresh", account.RefreshToken)
	}
	var count int64
	if err := database.DB().Model(&models.OAuthAccount{}).
		Where("user_id = ? AND provider = ?", userID, "google").
		Count(&count).Error; err != nil {
		t.Fatalf("count google links: %v", err)
	}
	if count != 1 {
		t.Errorf("expected one google link, got %d", count)
	}
}

func TestAuthUnlinkKeepsIdentityAndRelinksOnNextLogin(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	tokenServer := oauthTokenServer(t)
	providerUserID := testUsername(t)
	handler := newAuthTestHandler(t, tokenServer.URL+"/token", &fakeFetcher{
		profile: oauth.Profile{ID: providerUserID, Username: "relink"},
	})
	router := newAuthTestRouter(handler)
	login := func() (int64, string) {
		_, state, cookie, _ := authStart(t, router, "github")
		code := finishAuthCallback(t, router, "github", state, cookie.Value)
		exchange := exchangeLoginCode(t, router, code)
		if exchange.Code != http.StatusOK {
			t.Fatalf("exchange: %d: %s", exchange.Code, exchange.Body.String())
		}
		var tokenRes struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(exchange.Body.Bytes(), &tokenRes); err != nil || tokenRes.Token == "" {
			t.Fatalf("invalid exchange response: %s", exchange.Body.String())
		}
		me := doRequest(router, http.MethodGet, "/users/me", tokenRes.Token, nil)
		var userRes struct {
			ID int64 `json:"id"`
		}
		if me.Code != http.StatusOK || json.Unmarshal(me.Body.Bytes(), &userRes) != nil {
			t.Fatalf("me: %d %s", me.Code, me.Body.String())
		}
		return userRes.ID, tokenRes.Token
	}

	userID, token := login()
	w := doRequest(router, http.MethodDelete, "/users/me/providers/github", token, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("unlink: expected %d, got %d: %s", http.StatusNoContent, w.Code, w.Body.String())
	}
	var links int64
	if err := database.DB().Model(&models.OAuthAccount{}).
		Where("user_id = ? AND provider = ?", userID, "github").
		Count(&links).Error; err != nil {
		t.Fatalf("count provider links after unlink: %v", err)
	}
	if links != 0 {
		t.Fatalf("unlink left %d oauth_accounts rows", links)
	}
	var identities int64
	if err := database.DB().Model(&models.UserIdentity{}).
		Where("user_id = ? AND provider = ?", userID, "github").
		Count(&identities).Error; err != nil {
		t.Fatalf("count identities after unlink: %v", err)
	}
	if identities != 1 {
		t.Fatalf("unlink removed login identity, count = %d", identities)
	}

	secondID, _ := login()
	if secondID != userID {
		t.Fatalf("login after unlink resolved user %d, want %d", secondID, userID)
	}
	if err := database.DB().Model(&models.OAuthAccount{}).
		Where("user_id = ? AND provider = ? AND provider_user_id = ?", userID, "github", providerUserID).
		Count(&links).Error; err != nil {
		t.Fatalf("count relinked provider: %v", err)
	}
	if links != 1 {
		t.Errorf("expected provider auto-relink after login, got %d rows", links)
	}
}

func TestAuthLoginRejectsDisabledUser(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)
	tokenServer := oauthTokenServer(t)
	providerUserID := testUsername(t)
	handler := newAuthTestHandler(t, tokenServer.URL+"/token", &fakeFetcher{
		profile: oauth.Profile{
			ID:       providerUserID,
			Username: "disabled-" + uniqueSuffix(t),
			Email:    "disabled@example.com",
		},
	})
	router := newAuthTestRouter(handler)

	_, state, cookie, _ := authStart(t, router, "github")
	code := finishAuthCallback(t, router, "github", state, cookie.Value)

	var identity models.UserIdentity
	if err := database.DB().Where("issuer = ? AND subject = ?", "github", providerUserID).First(&identity).Error; err != nil {
		t.Fatalf("load identity: %v", err)
	}
	if err := database.DB().Model(&models.User{}).
		Where("id = ?", identity.UserID).
		Updates(map[string]any{"disabled": true, "disabled_at": time.Now().UTC()}).Error; err != nil {
		t.Fatalf("disable user: %v", err)
	}

	if w := exchangeLoginCode(t, router, code); w.Code != http.StatusForbidden {
		t.Fatalf("disabled exchange: expected %d, got %d: %s", http.StatusForbidden, w.Code, w.Body.String())
	}
	if err := database.DB().Model(&models.OAuthAccount{}).
		Where("user_id = ? AND provider = ?", identity.UserID, "github").
		Update("access_token", "stale-token").Error; err != nil {
		t.Fatalf("reset provider token: %v", err)
	}

	_, nextState, nextCookie, _ := authStart(t, router, "github")
	if w := authCallbackRequest(router, "github", "test-code", nextState, nextCookie.Value); w.Code != http.StatusForbidden {
		t.Fatalf("disabled login callback: expected %d, got %d: %s", http.StatusForbidden, w.Code, w.Body.String())
	}
	var account models.OAuthAccount
	if err := database.DB().Where("user_id = ? AND provider = ?", identity.UserID, "github").First(&account).Error; err != nil {
		t.Fatalf("load provider link: %v", err)
	}
	if account.AccessToken != "stale-token" {
		t.Errorf("disabled login refreshed provider token to %q", account.AccessToken)
	}
}

func TestAuthLinkRejectsDisabledServiceAndUser(t *testing.T) {
	now := time.Now().UTC()
	clearDisabledService := func(t *testing.T) {
		t.Helper()
		if err := database.DB().Where("service = ?", "github").Delete(&models.DisabledService{}).Error; err != nil {
			t.Fatalf("clear disabled service: %v", err)
		}
	}

	t.Run("disabled service at link start", func(t *testing.T) {
		setup(t)
		clearDisabledService(t)
		t.Cleanup(func() { clearDisabledService(t) })
		localToken, _ := registerLocalUser(t)
		handler := newAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
		router := newAuthTestRouter(handler)
		if err := database.DB().Create(&models.DisabledService{Service: "github", DisabledAt: now}).Error; err != nil {
			t.Fatalf("disable github: %v", err)
		}
		w := doRequest(router, http.MethodPost, "/auth/providers/github/link", localToken, nil)
		if w.Code != http.StatusForbidden {
			t.Fatalf("link disabled provider: expected %d, got %d: %s", http.StatusForbidden, w.Code, w.Body.String())
		}
	})

	t.Run("disabled service at link callback", func(t *testing.T) {
		setup(t)
		clearDisabledService(t)
		t.Cleanup(func() { clearDisabledService(t) })
		localToken, localUserID := registerLocalUser(t)
		providerUserID := testUsername(t)
		fetcher := &fakeFetcher{profile: oauth.Profile{ID: providerUserID, Username: "linked"}}
		handler := newAuthTestHandler(t, "https://github.example/token", fetcher)
		router := newAuthTestRouter(handler)
		state, cookie := authLinkStart(t, router, localToken, "github")
		if err := database.DB().Create(&models.DisabledService{Service: "github", DisabledAt: now}).Error; err != nil {
			t.Fatalf("disable github: %v", err)
		}
		w := authCallbackRequest(router, "github", "test-code", state, cookie.Value)
		if w.Code != http.StatusForbidden {
			t.Fatalf("link callback disabled provider: expected %d, got %d: %s", http.StatusForbidden, w.Code, w.Body.String())
		}
		if fetcher.calls != 0 {
			t.Errorf("disabled service callback fetched profile %d times", fetcher.calls)
		}
		var identities int64
		if err := database.DB().Model(&models.UserIdentity{}).
			Where("user_id = ? AND provider = ?", localUserID, "github").Count(&identities).Error; err != nil {
			t.Fatalf("count identities: %v", err)
		}
		if identities != 0 {
			t.Errorf("disabled service callback linked %d identities", identities)
		}
	})

	t.Run("disabled user at link start", func(t *testing.T) {
		setup(t)
		clearDisabledService(t)
		localToken, localUserID := registerLocalUser(t)
		handler := newAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
		router := newAuthTestRouter(handler)
		if err := database.DB().Model(&models.User{}).
			Where("id = ?", localUserID).
			Updates(map[string]any{"disabled": true, "disabled_at": now}).Error; err != nil {
			t.Fatalf("disable user: %v", err)
		}
		w := doRequest(router, http.MethodPost, "/auth/providers/github/link", localToken, nil)
		if w.Code != http.StatusForbidden {
			t.Fatalf("link as disabled user: expected %d, got %d: %s", http.StatusForbidden, w.Code, w.Body.String())
		}
	})

	t.Run("disabled user at link callback", func(t *testing.T) {
		setup(t)
		clearDisabledService(t)
		localToken, localUserID := registerLocalUser(t)
		providerUserID := testUsername(t)
		fetcher := &fakeFetcher{profile: oauth.Profile{ID: providerUserID, Username: "linked"}}
		handler := newAuthTestHandler(t, "https://github.example/token", fetcher)
		router := newAuthTestRouter(handler)
		state, cookie := authLinkStart(t, router, localToken, "github")
		if err := database.DB().Model(&models.User{}).
			Where("id = ?", localUserID).
			Updates(map[string]any{"disabled": true, "disabled_at": now}).Error; err != nil {
			t.Fatalf("disable user: %v", err)
		}
		w := authCallbackRequest(router, "github", "test-code", state, cookie.Value)
		if w.Code != http.StatusForbidden {
			t.Fatalf("link callback disabled user: expected %d, got %d: %s", http.StatusForbidden, w.Code, w.Body.String())
		}
		if fetcher.calls != 0 {
			t.Errorf("disabled user callback fetched profile %d times", fetcher.calls)
		}
		var identities int64
		if err := database.DB().Model(&models.UserIdentity{}).
			Where("user_id = ? AND provider = ?", localUserID, "github").Count(&identities).Error; err != nil {
			t.Fatalf("count identities: %v", err)
		}
		if identities != 0 {
			t.Errorf("disabled user callback linked %d identities", identities)
		}
	})
}

func TestAuthOIDCProviderIDCannotShadowProviders(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("built-in provider", func(t *testing.T) {
		setup(t)
		handler := newAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
		handler.OIDCProviders = []*oidc.Client{oidc.NewClient(oidc.Config{
			ProviderID:   "github",
			Name:         "Shadow OIDC",
			IssuerURL:    "https://id.example",
			ClientID:     "id",
			ClientSecret: "secret",
		})}
		router := newAuthTestRouter(handler)

		w := doRequest(router, http.MethodGet, "/auth/providers", "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("providers: %d %s", w.Code, w.Body.String())
		}
		var providers struct {
			Providers []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				Type string `json:"type"`
			} `json:"providers"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &providers); err != nil {
			t.Fatalf("decode providers: %v", err)
		}
		if len(providers.Providers) != 2 {
			t.Fatalf("expected built-in providers only, got %+v", providers.Providers)
		}
		for _, provider := range providers.Providers {
			if provider.Name == "Shadow OIDC" || provider.Type == "oidc" {
				t.Errorf("reserved OIDC provider ID shadowed %+v", provider)
			}
		}

		w = doRequest(router, http.MethodPost, "/auth/providers/github/login", "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("github login: %d %s", w.Code, w.Body.String())
		}
		var link struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &link); err != nil || link.URL == "" {
			t.Fatalf("invalid github login response: %s", w.Body.String())
		}
		authURL, err := url.Parse(link.URL)
		if err != nil || authURL.Host != "github.example" {
			t.Errorf("github login used %q, want github.example URL", link.URL)
		}
	})

	t.Run("custom registry provider", func(t *testing.T) {
		setup(t)
		handler := newAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
		if err := handler.Registry.Register(providers.Provider{
			ID:   "gitlab",
			Name: "GitLab",
			Auth: providers.AuthOAuth2,
			OAuth2: &providers.OAuth2Config{
				ClientID:     "gitlab-client",
				ClientSecret: "gitlab-secret",
				AuthURL:      "https://gitlab.example/authorize",
				TokenURL:     "https://gitlab.example/token",
				Scopes:       []string{"read_user"},
			},
		}); err != nil {
			t.Fatalf("register gitlab: %v", err)
		}
		handler.Fetchers["gitlab"] = &fakeFetcher{}
		handler.OIDCProviders = []*oidc.Client{oidc.NewClient(oidc.Config{
			ProviderID:   "gitlab",
			Name:         "Shadow OIDC",
			IssuerURL:    "https://id.example",
			ClientID:     "id",
			ClientSecret: "secret",
		})}
		router := newAuthTestRouter(handler)

		w := doRequest(router, http.MethodGet, "/auth/providers", "", nil)
		var providersRes struct {
			Providers []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				Type string `json:"type"`
			} `json:"providers"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &providersRes) != nil {
			t.Fatalf("providers: %d %s", w.Code, w.Body.String())
		}
		foundGitLab := false
		for _, provider := range providersRes.Providers {
			if provider.Name == "Shadow OIDC" || provider.Type == "oidc" {
				t.Errorf("OIDC provider shadowed registered provider: %+v", provider)
			}
			if provider.ID == "gitlab" && provider.Type == "oauth2" {
				foundGitLab = true
			}
		}
		if !foundGitLab {
			t.Errorf("registered gitlab provider missing from %+v", providersRes.Providers)
		}

		w = doRequest(router, http.MethodPost, "/auth/providers/gitlab/login", "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("gitlab login: %d %s", w.Code, w.Body.String())
		}
		var link struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &link); err != nil || link.URL == "" {
			t.Fatalf("invalid gitlab login response: %s", w.Body.String())
		}
		authURL, err := url.Parse(link.URL)
		if err != nil || authURL.Host != "gitlab.example" {
			t.Errorf("gitlab login used %q, want gitlab.example URL", link.URL)
		}
	})

	t.Run("unsafe ID", func(t *testing.T) {
		setup(t)
		handler := newAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
		handler.OIDCProviders = []*oidc.Client{oidc.NewClient(oidc.Config{
			ProviderID:   "bad/id",
			Name:         "Shadow OIDC",
			IssuerURL:    "https://id.example",
			ClientID:     "id",
			ClientSecret: "secret",
		})}
		router := newAuthTestRouter(handler)

		w := doRequest(router, http.MethodGet, "/auth/providers", "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("providers: %d %s", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "Shadow OIDC") || strings.Contains(w.Body.String(), `"type":"oidc"`) {
			t.Errorf("unsafe OIDC provider ID was listed: %s", w.Body.String())
		}
	})
}

func uniqueSuffix(t *testing.T) string {
	t.Helper()
	name := testUsername(t)
	if idx := strings.LastIndex(name, "_"); idx >= 0 && idx+1 < len(name) {
		return name[idx+1:]
	}
	return name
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
