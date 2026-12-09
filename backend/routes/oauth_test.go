package routes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/oauth"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/routes"
)

type fakeFetcher struct {
	profile oauth.Profile
	err     error
	calls   int
}

func (f *fakeFetcher) Fetch(_ context.Context, token *oauth2.Token) (oauth.Profile, error) {
	f.calls++
	if f.err != nil {
		return oauth.Profile{}, f.err
	}
	if token == nil || token.AccessToken != "test-access-token" {
		return oauth.Profile{}, fmt.Errorf("unexpected token: %+v", token)
	}
	return f.profile, nil
}

func oauthTokenServer(t *testing.T) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		if r.Form.Get("code") != "test-code" {
			http.Error(w, "invalid code", http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"test-access-token","token_type":"bearer"}`)
	}))
	t.Cleanup(server.Close)
	return server
}

func newOAuthTestHandler(t *testing.T, tokenURL string, fetcher oauth.Fetcher) *routes.OAuthHandler {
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
			Scopes:       []string{"read:user", "user:email"},
		},
	}); err != nil {
		t.Fatalf("register provider: %v", err)
	}

	handler := routes.NewOAuthHandler(registry)
	handler.PublicBaseURL = "http://localhost:8080"
	handler.CookieSecure = false
	handler.Fetchers = map[string]oauth.Fetcher{"github": fetcher}
	return handler
}

func newOAuthTestRouter(handler *routes.OAuthHandler) *gin.Engine {
	router := gin.New()
	router.GET("/providers/:provider/login", handler.Login)
	router.GET("/providers/:provider/callback", handler.Callback)
	return router
}

func oauthCallbackRequest(router http.Handler, code, state, cookieState string) *httptest.ResponseRecorder {
	query := url.Values{"code": {code}, "state": {state}}
	req := httptest.NewRequest(http.MethodGet, "/providers/github/callback?"+query.Encode(), nil)
	if cookieState != "" {
		req.AddCookie(&http.Cookie{Name: "oauth_state_github", Value: cookieState})
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestOAuthLoginRedirectsWithState(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fetcher := &fakeFetcher{}
	handler := newOAuthTestHandler(t, "https://github.example/token", fetcher)
	router := newOAuthTestRouter(handler)

	w := doRequest(router, http.MethodGet, "/providers/github/login", "", nil)
	if w.Code != http.StatusFound {
		t.Fatalf("expected %d, got %d: %s", http.StatusFound, w.Code, w.Body.String())
	}

	location, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse location: %v", err)
	}
	if location.Host != "github.example" || location.Path != "/authorize" {
		t.Fatalf("unexpected authorization URL: %s", location)
	}

	query := location.Query()
	if query.Get("client_id") != "test-client" {
		t.Errorf("client_id = %q", query.Get("client_id"))
	}
	if query.Get("redirect_uri") != "http://localhost:8080/providers/github/callback" {
		t.Errorf("redirect_uri = %q", query.Get("redirect_uri"))
	}
	if state := query.Get("state"); state == "" {
		t.Error("state is empty")
	}

	var stateCookie *http.Cookie
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "oauth_state_github" {
			stateCookie = cookie
			break
		}
	}
	if stateCookie == nil {
		t.Fatal("state cookie is missing")
	}
	if stateCookie.Value != query.Get("state") {
		t.Errorf("state cookie = %q, want %q", stateCookie.Value, query.Get("state"))
	}
	if !stateCookie.HttpOnly {
		t.Error("state cookie should be HttpOnly")
	}
	if stateCookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("state cookie SameSite = %v", stateCookie.SameSite)
	}
	if stateCookie.Path != "/providers/github" {
		t.Errorf("state cookie Path = %q, want %q", stateCookie.Path, "/providers/github")
	}
}

// TestOAuthStateCookieReachesCallback ensures the browser sends the state
// cookie set by the login route back to the callback route. A cookie scoped to
// a path that does not cover the callback silently breaks every OAuth login.
func TestOAuthStateCookieReachesCallback(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := newOAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	router := newOAuthTestRouter(handler)
	server := httptest.NewServer(router)
	defer server.Close()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("build cookie jar: %v", err)
	}
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	resp, err := client.Get(server.URL + "/providers/github/login")
	if err != nil {
		t.Fatalf("login request: %v", err)
	}
	_ = resp.Body.Close()

	location, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse location: %v", err)
	}
	state := location.Query().Get("state")

	callbackURL, err := url.Parse(server.URL + "/providers/github/callback")
	if err != nil {
		t.Fatalf("parse callback URL: %v", err)
	}

	var got string
	for _, cookie := range jar.Cookies(callbackURL) {
		if cookie.Name == "oauth_state_github" {
			got = cookie.Value
			break
		}
	}
	if got != state {
		t.Fatalf("callback receives state cookie %q, want %q", got, state)
	}
}

func TestOAuthCallbackRejectsInvalidState(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fetcher := &fakeFetcher{}
	handler := newOAuthTestHandler(t, "https://github.example/token", fetcher)
	router := newOAuthTestRouter(handler)

	w := oauthCallbackRequest(router, "test-code", "unexpected", "expected")
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	if fetcher.calls != 0 {
		t.Errorf("profile fetcher called %d times", fetcher.calls)
	}
}

func TestOAuthCallbackCreatesAndReusesUser(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	tokenServer := oauthTokenServer(t)
	username := testUsername(t)
	providerUserID := testUsername(t)
	fetcher := &fakeFetcher{profile: oauth.Profile{
		ID:       providerUserID,
		Username: username,
	}}
	handler := newOAuthTestHandler(t, tokenServer.URL+"/token", fetcher)
	router := newOAuthTestRouter(handler)

	w := oauthCallbackRequest(router, "test-code", "state-1", "state-1")
	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var res struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Token == "" {
		t.Fatalf("invalid response body %q: %v", w.Body.String(), err)
	}

	var user models.User
	if err := database.DB().Where("username = ?", username).First(&user).Error; err != nil {
		t.Fatalf("loading created user: %v", err)
	}
	if user.PasswordHash != "" {
		t.Errorf("OAuth user should not have a password hash, got %q", user.PasswordHash)
	}

	var account models.OAuthAccount
	if err := database.DB().Where("provider = ? AND provider_user_id = ?", "github", providerUserID).
		First(&account).Error; err != nil {
		t.Fatalf("loading oauth account: %v", err)
	}
	if account.UserID != user.ID {
		t.Errorf("oauth account user id = %d, want %d", account.UserID, user.ID)
	}

	me := doRequest(newRouter(), http.MethodGet, "/users/me", res.Token, nil)
	if me.Code != http.StatusOK {
		t.Fatalf("me: expected %d, got %d: %s", http.StatusOK, me.Code, me.Body.String())
	}

	w = oauthCallbackRequest(router, "test-code", "state-2", "state-2")
	if w.Code != http.StatusOK {
		t.Fatalf("second callback: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var count int64
	if err := database.DB().Model(&models.User{}).Where("username = ?", username).Count(&count).Error; err != nil {
		t.Fatalf("counting users: %v", err)
	}
	if count != 1 {
		t.Errorf("expected 1 user named %q, got %d", username, count)
	}
}

func TestOAuthCallbackDoesNotHijackLocalUser(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	router := newRouter()
	username := testUsername(t)
	register(t, router, username)

	tokenServer := oauthTokenServer(t)
	providerUserID := testUsername(t)
	fetcher := &fakeFetcher{profile: oauth.Profile{
		ID:       providerUserID,
		Username: username,
	}}
	handler := newOAuthTestHandler(t, tokenServer.URL+"/token", fetcher)
	oauthRouter := newOAuthTestRouter(handler)

	w := oauthCallbackRequest(oauthRouter, "test-code", "state", "state")
	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var res struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Token == "" {
		t.Fatalf("invalid response body %q: %v", w.Body.String(), err)
	}

	me := doRequest(router, http.MethodGet, "/users/me", res.Token, nil)
	if me.Code != http.StatusOK {
		t.Fatalf("me: expected %d, got %d: %s", http.StatusOK, me.Code, me.Body.String())
	}
	var meBody struct {
		Username string `json:"username"`
	}
	if err := json.Unmarshal(me.Body.Bytes(), &meBody); err != nil {
		t.Fatalf("invalid me response %q: %v", me.Body.String(), err)
	}
	expectedUsername := fmt.Sprintf("%s-github-%s", username, providerUserID)
	if meBody.Username != expectedUsername {
		t.Errorf("OAuth user = %q, want %q", meBody.Username, expectedUsername)
	}

	if w := login(router, username, testPassword); w.Code != http.StatusOK {
		t.Errorf("local login: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if w := login(router, expectedUsername, testPassword); w.Code != http.StatusUnauthorized {
		t.Errorf("OAuth-only login: expected %d, got %d: %s", http.StatusUnauthorized, w.Code, w.Body.String())
	}
}

func TestOAuthLoginRejectsProviderWithoutFetcher(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := newOAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	delete(handler.Fetchers, "github")
	router := newOAuthTestRouter(handler)

	w := doRequest(router, http.MethodGet, "/providers/github/login", "", nil)
	if w.Code != http.StatusNotImplemented {
		t.Errorf("expected %d, got %d: %s", http.StatusNotImplemented, w.Code, w.Body.String())
	}
}

func TestOAuthLoginRejectsUnconfiguredProvider(t *testing.T) {
	gin.SetMode(gin.TestMode)

	registry := providers.NewRegistry()
	if err := registry.Register(providers.Provider{
		ID:   "github",
		Name: "GitHub",
		Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			AuthURL:  "https://github.example/authorize",
			TokenURL: "https://github.example/token",
			Scopes:   []string{"read:user"},
		},
	}); err != nil {
		t.Fatalf("register provider: %v", err)
	}

	handler := routes.NewOAuthHandler(registry)
	handler.PublicBaseURL = "http://localhost:8080"
	router := newOAuthTestRouter(handler)

	w := doRequest(router, http.MethodGet, "/providers/github/login", "", nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("expected %d, got %d: %s", http.StatusServiceUnavailable, w.Code, w.Body.String())
	}
}
