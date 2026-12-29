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
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"

	"github.com/hugoschool/area/backend/config"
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
		_, _ = io.WriteString(w, `{"access_token":"test-access-token","token_type":"bearer","refresh_token":"test-refresh-token","expires_in":3600}`)
	}))
	t.Cleanup(server.Close)
	return server
}

func oauthTokenSequenceServer(t *testing.T, tokens ...string) *httptest.Server {
	t.Helper()

	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		token := tokens[len(tokens)-1]
		if calls < len(tokens) {
			token = tokens[calls]
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"bearer"}`, token)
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
			Scopes:       []string{"read:user"},
		},
	}); err != nil {
		t.Fatalf("register provider: %v", err)
	}

	handler := routes.NewOAuthHandler(registry, testDatabase, testConfig())
	handler.PublicBaseURL = "http://localhost:8080"
	handler.FrontendURL = "http://frontend.example"
	handler.CookieSecure = false
	handler.Fetchers = map[string]oauth.Fetcher{"github": fetcher}
	return handler
}

func newOAuthTestRouter(handler *routes.OAuthHandler) *gin.Engine {
	router := gin.New()
	router.POST("/providers/:provider/link", routes.AuthMiddleware(handler.DB, handler.JWTSecret), handler.Link)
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

func oauthLinkRequest(router http.Handler, token string) *httptest.ResponseRecorder {
	return doRequest(router, http.MethodPost, "/providers/github/link", token, nil)
}

func assertProfileRedirect(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()

	if w.Code != http.StatusSeeOther {
		t.Fatalf("expected %d, got %d: %s", http.StatusSeeOther, w.Code, w.Body.String())
	}
	if got := w.Header().Get("Location"); got != "http://frontend.example/profile" {
		t.Errorf("Location = %q, want %q", got, "http://frontend.example/profile")
	}
}

func registerLocalUser(t *testing.T) (string, int64) {
	t.Helper()

	username := testUsername(t)
	token := register(t, newRouter(), username)

	var user models.User
	if err := testDB(t).Where("username = ?", username).First(&user).Error; err != nil {
		t.Fatalf("loading local user: %v", err)
	}
	return token, user.ID
}

func oauthLink(t *testing.T, router http.Handler, token string) (*url.URL, string, *http.Cookie) {
	t.Helper()

	w := oauthLinkRequest(router, token)
	if w.Code != http.StatusOK {
		t.Fatalf("link: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var res struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.URL == "" {
		t.Fatalf("invalid link response %q: %v", w.Body.String(), err)
	}

	authURL, err := url.Parse(res.URL)
	if err != nil {
		t.Fatalf("parse authorization URL: %v", err)
	}
	state := authURL.Query().Get("state")
	if state == "" {
		t.Fatal("authorization URL has no state")
	}

	var cookie *http.Cookie
	for _, item := range w.Result().Cookies() {
		if item.Name == "oauth_state_github" {
			cookie = item
			break
		}
	}
	if cookie == nil {
		t.Fatal("state cookie is missing")
	}
	return authURL, state, cookie
}

func TestOAuthLinkRequiresAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := newOAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	router := newOAuthTestRouter(handler)

	w := oauthLinkRequest(router, "")
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected %d, got %d: %s", http.StatusUnauthorized, w.Code, w.Body.String())
	}
}

func TestOAuthLinkReturnsAuthorizationURL(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	token, _ := registerLocalUser(t)
	handler := newOAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	router := newOAuthTestRouter(handler)

	authURL, state, cookie := oauthLink(t, router, token)
	if authURL.Host != "github.example" || authURL.Path != "/authorize" {
		t.Fatalf("unexpected authorization URL: %s", authURL)
	}

	query := authURL.Query()
	if query.Get("client_id") != "test-client" {
		t.Errorf("client_id = %q", query.Get("client_id"))
	}
	if query.Get("redirect_uri") != "http://localhost:8080/providers/github/callback" {
		t.Errorf("redirect_uri = %q", query.Get("redirect_uri"))
	}
	if query.Get("state") != state {
		t.Errorf("state = %q, want %q", query.Get("state"), state)
	}
	if !cookie.HttpOnly {
		t.Error("state cookie should be HttpOnly")
	}
	if cookie.Secure {
		t.Error("state cookie should not be Secure in tests")
	}
	if cookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("state cookie SameSite = %v", cookie.SameSite)
	}
	if cookie.Path != "/providers/github" {
		t.Errorf("state cookie Path = %q, want %q", cookie.Path, "/providers/github")
	}
	if cookie.MaxAge <= 0 {
		t.Errorf("state cookie MaxAge = %d", cookie.MaxAge)
	}
	if cookie.Value == state {
		t.Error("state cookie value should be signed")
	}
	if parts := strings.Split(cookie.Value, "."); len(parts) != 4 {
		t.Errorf("state cookie should have 4 parts, got %d: %q", len(parts), cookie.Value)
	}
}

func TestOAuthLinkStateCookieIncludesPublicBasePath(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	token, _ := registerLocalUser(t)
	handler := newOAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	handler.PublicBaseURL = "https://example.com/api"
	router := newOAuthTestRouter(handler)

	authURL, _, cookie := oauthLink(t, router, token)
	if got := authURL.Query().Get("redirect_uri"); got != "https://example.com/api/providers/github/callback" {
		t.Errorf("redirect_uri = %q", got)
	}
	if got := cookie.Path; got != "/api/providers/github" {
		t.Errorf("state cookie Path = %q, want %q", got, "/api/providers/github")
	}
}

// TestOAuthStateCookieReachesCallback ensures the browser sends the state
// cookie set by the link route back to the callback route. A cookie scoped to
// a path that does not cover the callback silently breaks every OAuth link.
func TestOAuthStateCookieReachesCallback(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	token, _ := registerLocalUser(t)
	handler := newOAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	router := newOAuthTestRouter(handler)
	server := httptest.NewServer(router)
	defer server.Close()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("build cookie jar: %v", err)
	}
	client := &http.Client{Jar: jar}

	req, err := http.NewRequest(http.MethodPost, server.URL+"/providers/github/link", nil)
	if err != nil {
		t.Fatalf("build link request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("link request: %v", err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatalf("read link response: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("link: expected %d, got %d: %s", http.StatusOK, resp.StatusCode, body)
	}

	var link struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(body, &link); err != nil || link.URL == "" {
		t.Fatalf("invalid link response %q: %v", body, err)
	}
	authURL, err := url.Parse(link.URL)
	if err != nil {
		t.Fatalf("parse authorization URL: %v", err)
	}
	state := authURL.Query().Get("state")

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
	if got == "" {
		t.Fatal("callback receives no state cookie")
	}
	if got == state {
		t.Error("state cookie should be signed, not the raw state")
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

func TestOAuthCallbackRejectsMissingStateCookie(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fetcher := &fakeFetcher{}
	handler := newOAuthTestHandler(t, "https://github.example/token", fetcher)
	router := newOAuthTestRouter(handler)

	w := oauthCallbackRequest(router, "test-code", "state", "")
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	if fetcher.calls != 0 {
		t.Errorf("profile fetcher called %d times", fetcher.calls)
	}
}

func TestOAuthCallbackRejectsErrorQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := newOAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	router := newOAuthTestRouter(handler)

	req := httptest.NewRequest(http.MethodGet, "/providers/github/callback?error=access_denied", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
}

func TestOAuthCallbackRejectsTamperedStateCookie(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	token, _ := registerLocalUser(t)
	fetcher := &fakeFetcher{profile: oauth.Profile{ID: testUsername(t)}}
	handler := newOAuthTestHandler(t, "https://github.example/token", fetcher)
	router := newOAuthTestRouter(handler)

	_, state, cookie := oauthLink(t, router, token)
	w := oauthCallbackRequest(router, "test-code", state, cookie.Value+"0")
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	if fetcher.calls != 0 {
		t.Errorf("profile fetcher called %d times", fetcher.calls)
	}
}

func TestOAuthCallbackLinksExistingUser(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	appRouter := newRouter()
	username := testUsername(t)
	token := register(t, appRouter, username)

	var user models.User
	if err := testDB(t).Where("username = ?", username).First(&user).Error; err != nil {
		t.Fatalf("loading local user: %v", err)
	}

	tokenServer := oauthTokenServer(t)
	profileUsername := testUsername(t)
	providerUserID := testUsername(t)
	fetcher := &fakeFetcher{profile: oauth.Profile{
		ID:       providerUserID,
		Username: profileUsername,
		Email:    "octo@example.com",
	}}
	handler := newOAuthTestHandler(t, tokenServer.URL+"/token", fetcher)
	oauthRouter := newOAuthTestRouter(handler)

	_, state, cookie := oauthLink(t, oauthRouter, token)

	var before int64
	if err := testDB(t).Model(&models.User{}).Count(&before).Error; err != nil {
		t.Fatalf("counting users: %v", err)
	}

	assertProfileRedirect(t, oauthCallbackRequest(oauthRouter, "test-code", state, cookie.Value))

	var account models.OAuthAccount
	if err := testDB(t).Where("provider = ? AND provider_user_id = ?", "github", providerUserID).
		First(&account).Error; err != nil {
		t.Fatalf("loading oauth account: %v", err)
	}
	if account.UserID != user.ID {
		t.Errorf("oauth account user id = %d, want %d", account.UserID, user.ID)
	}
	if account.AccessToken != "test-access-token" || account.TokenType != "bearer" {
		t.Errorf("oauth token was not persisted: access=%q type=%q", account.AccessToken, account.TokenType)
	}
	if account.RefreshToken != "test-refresh-token" {
		t.Errorf("refresh token = %q, want %q", account.RefreshToken, "test-refresh-token")
	}
	if account.Username != profileUsername || account.Email != "octo@example.com" {
		t.Errorf("account profile = username %q email %q", account.Username, account.Email)
	}
	if account.TokenExpiry == nil || !account.TokenExpiry.After(time.Now()) {
		t.Errorf("token expiry was not persisted: %v", account.TokenExpiry)
	}

	var after int64
	if err := testDB(t).Model(&models.User{}).Count(&after).Error; err != nil {
		t.Fatalf("counting users: %v", err)
	}
	if after != before {
		t.Errorf("OAuth callback created a user: %d -> %d", before, after)
	}

	var created int64
	if err := testDB(t).Model(&models.User{}).Where("username = ?", profileUsername).Count(&created).Error; err != nil {
		t.Fatalf("counting provider-named users: %v", err)
	}
	if created != 0 {
		t.Errorf("created a user with the provider username %q", profileUsername)
	}

	if w := login(appRouter, username, testPassword); w.Code != http.StatusOK {
		t.Errorf("local login: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if me := doRequest(appRouter, http.MethodGet, "/users/me", token, nil); me.Code != http.StatusOK {
		t.Errorf("me: expected %d, got %d: %s", http.StatusOK, me.Code, me.Body.String())
	}
}

func TestOAuthCallbackIsIdempotentForSameUser(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	token, _ := registerLocalUser(t)
	tokenServer := oauthTokenServer(t)
	providerUserID := testUsername(t)
	handler := newOAuthTestHandler(t, tokenServer.URL+"/token", &fakeFetcher{
		profile: oauth.Profile{ID: providerUserID},
	})
	router := newOAuthTestRouter(handler)

	_, state, cookie := oauthLink(t, router, token)
	assertProfileRedirect(t, oauthCallbackRequest(router, "test-code", state, cookie.Value))

	_, state, cookie = oauthLink(t, router, token)
	assertProfileRedirect(t, oauthCallbackRequest(router, "test-code", state, cookie.Value))

	var count int64
	if err := testDB(t).Model(&models.OAuthAccount{}).
		Where("provider = ? AND provider_user_id = ?", "github", providerUserID).
		Count(&count).Error; err != nil {
		t.Fatalf("counting oauth accounts: %v", err)
	}
	if count != 1 {
		t.Errorf("expected 1 oauth account, got %d", count)
	}
}

func TestOAuthCallbackUpdatesTokenOnRelink(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	token, _ := registerLocalUser(t)
	tokenServer := oauthTokenSequenceServer(t, "first-token", "second-token")
	providerUserID := testUsername(t)
	handler := newOAuthTestHandler(t, tokenServer.URL+"/token", &sequenceFetcher{
		profile: oauth.Profile{ID: providerUserID},
		tokens:  []string{"first-token", "second-token"},
	})
	router := newOAuthTestRouter(handler)

	_, state, cookie := oauthLink(t, router, token)
	assertProfileRedirect(t, oauthCallbackRequest(router, "test-code", state, cookie.Value))

	var account models.OAuthAccount
	if err := testDB(t).Where("provider = ? AND provider_user_id = ?", "github", providerUserID).
		First(&account).Error; err != nil {
		t.Fatalf("loading oauth account: %v", err)
	}
	if account.AccessToken != "first-token" {
		t.Fatalf("first access token = %q, want %q", account.AccessToken, "first-token")
	}

	_, state, cookie = oauthLink(t, router, token)
	assertProfileRedirect(t, oauthCallbackRequest(router, "test-code", state, cookie.Value))

	if err := testDB(t).Where("provider = ? AND provider_user_id = ?", "github", providerUserID).
		First(&account).Error; err != nil {
		t.Fatalf("reloading oauth account: %v", err)
	}
	if account.AccessToken != "second-token" {
		t.Errorf("relinked access token = %q, want %q", account.AccessToken, "second-token")
	}

	var count int64
	if err := testDB(t).Model(&models.OAuthAccount{}).
		Where("provider = ? AND provider_user_id = ?", "github", providerUserID).
		Count(&count).Error; err != nil {
		t.Fatalf("counting oauth accounts: %v", err)
	}
	if count != 1 {
		t.Errorf("expected 1 oauth account after relink, got %d", count)
	}
}

type sequenceFetcher struct {
	profile oauth.Profile
	tokens  []string
	calls   int
}

func (f *sequenceFetcher) Fetch(_ context.Context, token *oauth2.Token) (oauth.Profile, error) {
	tokenValue := f.tokens[len(f.tokens)-1]
	if f.calls < len(f.tokens) {
		tokenValue = f.tokens[f.calls]
	}
	f.calls++
	if token == nil || token.AccessToken != tokenValue {
		return oauth.Profile{}, fmt.Errorf("unexpected token")
	}
	return f.profile, nil
}

func TestOAuthCallbackRejectsIdentityLinkedToAnotherUser(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	tokenA, userAID := registerLocalUser(t)
	tokenB, _ := registerLocalUser(t)

	tokenServer := oauthTokenServer(t)
	providerUserID := testUsername(t)
	handler := newOAuthTestHandler(t, tokenServer.URL+"/token", &fakeFetcher{
		profile: oauth.Profile{ID: providerUserID},
	})
	router := newOAuthTestRouter(handler)

	_, state, cookie := oauthLink(t, router, tokenA)
	assertProfileRedirect(t, oauthCallbackRequest(router, "test-code", state, cookie.Value))

	_, state, cookie = oauthLink(t, router, tokenB)
	w := oauthCallbackRequest(router, "test-code", state, cookie.Value)
	if w.Code != http.StatusConflict {
		t.Errorf("expected %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}

	var account models.OAuthAccount
	if err := testDB(t).Where("provider = ? AND provider_user_id = ?", "github", providerUserID).
		First(&account).Error; err != nil {
		t.Fatalf("loading oauth account: %v", err)
	}
	if account.UserID != userAID {
		t.Errorf("oauth account user id = %d, want %d", account.UserID, userAID)
	}
}

func TestOAuthCallbackRejectsSecondIdentityForSameProvider(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	token, userID := registerLocalUser(t)
	tokenServer := oauthTokenServer(t)
	fetcher := &fakeFetcher{profile: oauth.Profile{ID: testUsername(t)}}
	handler := newOAuthTestHandler(t, tokenServer.URL+"/token", fetcher)
	router := newOAuthTestRouter(handler)

	_, state, cookie := oauthLink(t, router, token)
	assertProfileRedirect(t, oauthCallbackRequest(router, "test-code", state, cookie.Value))

	fetcher.profile = oauth.Profile{ID: testUsername(t)}
	_, state, cookie = oauthLink(t, router, token)
	w := oauthCallbackRequest(router, "test-code", state, cookie.Value)
	if w.Code != http.StatusConflict {
		t.Errorf("expected %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}

	var count int64
	if err := testDB(t).Model(&models.OAuthAccount{}).
		Where("user_id = ? AND provider = ?", userID, "github").
		Count(&count).Error; err != nil {
		t.Fatalf("counting oauth accounts: %v", err)
	}
	if count != 1 {
		t.Errorf("expected 1 account for provider, got %d", count)
	}
}

func TestOAuthLinkRejectsProviderWithoutFetcher(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	token, _ := registerLocalUser(t)
	handler := newOAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	delete(handler.Fetchers, "github")
	router := newOAuthTestRouter(handler)

	w := oauthLinkRequest(router, token)
	if w.Code != http.StatusNotImplemented {
		t.Errorf("expected %d, got %d: %s", http.StatusNotImplemented, w.Code, w.Body.String())
	}
}

func TestOAuthLinkRejectsNilFetcher(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	token, _ := registerLocalUser(t)
	handler := newOAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	handler.Fetchers["github"] = nil
	router := newOAuthTestRouter(handler)

	w := oauthLinkRequest(router, token)
	if w.Code != http.StatusNotImplemented {
		t.Errorf("expected %d, got %d: %s", http.StatusNotImplemented, w.Code, w.Body.String())
	}
}

func TestOAuthLinkRequiresFrontendURL(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	token, _ := registerLocalUser(t)
	handler := newOAuthTestHandler(t, "https://github.example/token", &fakeFetcher{})
	handler.FrontendURL = ""
	router := newOAuthTestRouter(handler)

	w := oauthLinkRequest(router, token)
	if w.Code != http.StatusInternalServerError {
		t.Errorf("expected %d, got %d: %s", http.StatusInternalServerError, w.Code, w.Body.String())
	}
}

func TestOAuthCallbackRequiresFrontendURL(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	token, _ := registerLocalUser(t)
	tokenServer := oauthTokenServer(t)
	handler := newOAuthTestHandler(t, tokenServer.URL+"/token", &fakeFetcher{
		profile: oauth.Profile{ID: testUsername(t)},
	})
	router := newOAuthTestRouter(handler)

	_, state, cookie := oauthLink(t, router, token)
	handler.FrontendURL = ""

	w := oauthCallbackRequest(router, "test-code", state, cookie.Value)
	if w.Code != http.StatusInternalServerError {
		t.Errorf("expected %d, got %d: %s", http.StatusInternalServerError, w.Code, w.Body.String())
	}
}

func TestOAuthLinkRejectsUnconfiguredProvider(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)

	token, _ := registerLocalUser(t)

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

	handler := routes.NewOAuthHandler(registry, testDB(t), testConfig())
	handler.PublicBaseURL = "http://localhost:8080"
	handler.FrontendURL = "http://frontend.example"
	router := newOAuthTestRouter(handler)

	w := oauthLinkRequest(router, token)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("expected %d, got %d: %s", http.StatusServiceUnavailable, w.Code, w.Body.String())
	}
}

func oauthFakeUserContext(userID int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set("user", models.User{ID: userID})
		c.Next()
	}
}

func oauthDiscordRegistry(t *testing.T) *providers.Registry {
	t.Helper()
	registry, err := providers.Load(map[string]providers.OAuth2Credentials{
		"discord": {ClientID: "discord-id", ClientSecret: "discord-secret"},
	})
	if err != nil {
		t.Fatalf("load providers: %v", err)
	}
	return registry
}

func oauthLinkResponseURL(t *testing.T, w *httptest.ResponseRecorder) *url.URL {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var res struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.URL == "" {
		t.Fatalf("invalid response %q: %v", w.Body.String(), err)
	}
	parsed, err := url.Parse(res.URL)
	if err != nil {
		t.Fatalf("parse URL %q: %v", res.URL, err)
	}
	return parsed
}

func TestOAuthLinkDiscordIncludesBotScopeAndPermissions(t *testing.T) {
	setup(t)
	t.Setenv("JWT_SECRET", "test-secret")
	gin.SetMode(gin.TestMode)

	handler := routes.NewOAuthHandler(oauthDiscordRegistry(t), testDB(t), testConfig())
	handler.PublicBaseURL = "http://localhost:8080"
	handler.FrontendURL = "http://frontend.example"
	handler.CookieSecure = false
	handler.Fetchers = map[string]oauth.Fetcher{"discord": &fakeFetcher{}}

	router := gin.New()
	router.POST("/providers/:provider/link", oauthFakeUserContext(42), handler.Link)

	w := doRequest(router, http.MethodPost, "/providers/discord/link", "", nil)
	authURL := oauthLinkResponseURL(t, w)
	query := authURL.Query()
	if query.Get("client_id") != "discord-id" {
		t.Errorf("client_id = %q", query.Get("client_id"))
	}
	if query.Get("permissions") != "68672" {
		t.Errorf("permissions = %q, want 68672", query.Get("permissions"))
	}
	scopes := strings.Fields(query.Get("scope"))
	counts := map[string]int{}
	for _, scope := range scopes {
		counts[scope]++
	}
	for _, scope := range []string{"identify", "email", "guilds", "bot"} {
		if counts[scope] != 1 {
			t.Errorf("scope %q count = %d in %v", scope, counts[scope], scopes)
		}
	}
	if strings.Contains(w.Body.String(), "discord-secret") || query.Get("client_secret") != "" {
		t.Fatalf("link response leaks client secret: %s", w.Body.String())
	}
}

func TestOAuthLinkMergesLinkScopesAndAppliesSortedParams(t *testing.T) {
	setup(t)
	t.Setenv("JWT_SECRET", "test-secret")
	gin.SetMode(gin.TestMode)

	registry := providers.NewRegistry()
	if err := registry.Register(providers.Provider{
		ID:   "discord",
		Name: "Discord",
		Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID:       "client",
			ClientSecret:   "secret",
			AuthURL:        "https://discord.example/authorize",
			TokenURL:       "https://discord.example/token",
			Scopes:         []string{"identify", "email"},
			LinkScopes:     []string{"bot", "email", "bot"},
			LinkAuthParams: map[string]string{"z": "last", "a": "first", "permissions": "68672"},
		},
	}); err != nil {
		t.Fatalf("register provider: %v", err)
	}

	handler := routes.NewOAuthHandler(registry, testDB(t), testConfig())
	handler.PublicBaseURL = "http://localhost:8080"
	handler.FrontendURL = "http://frontend.example"
	handler.CookieSecure = false
	handler.Fetchers = map[string]oauth.Fetcher{"discord": &fakeFetcher{}}

	router := gin.New()
	router.POST("/providers/:provider/link", oauthFakeUserContext(42), handler.Link)

	w := doRequest(router, http.MethodPost, "/providers/discord/link", "", nil)
	authURL := oauthLinkResponseURL(t, w)
	query := authURL.Query()
	if got := query.Get("scope"); got != "identify email bot" {
		t.Errorf("scope = %q, want %q", got, "identify email bot")
	}
	if query.Get("a") != "first" || query.Get("z") != "last" || query.Get("permissions") != "68672" {
		t.Errorf("unexpected link auth params: %s", authURL.String())
	}
	if query.Get("client_secret") != "" || strings.Contains(authURL.String(), "secret") {
		t.Errorf("link URL leaks client secret: %s", authURL.String())
	}
	if a, z := strings.Index(authURL.RawQuery, "a=first"), strings.Index(authURL.RawQuery, "z=last"); a == -1 || z == -1 || a > z {
		t.Errorf("link auth params are not sorted: %s", authURL.RawQuery)
	}
}

func TestOAuthExternalLoginDoesNotIncludeBotScope(t *testing.T) {
	setup(t)
	t.Setenv("JWT_SECRET", "test-secret")
	gin.SetMode(gin.TestMode)

	handler := routes.NewAuthHandler(oauthDiscordRegistry(t), testDB(t), testConfig())
	handler.PublicBaseURL = "http://localhost:8080"
	handler.FrontendURL = "http://frontend.example"
	handler.CookieSecure = false
	handler.Fetchers = map[string]oauth.Fetcher{"discord": &fakeFetcher{}}
	handler.OIDCProviders = nil

	router := gin.New()
	router.POST("/auth/providers/:provider/login", handler.LoginRequest)

	w := doRequest(router, http.MethodPost, "/auth/providers/discord/login", "", nil)
	authURL := oauthLinkResponseURL(t, w)
	query := authURL.Query()
	scopes := strings.Fields(query.Get("scope"))
	for _, scope := range scopes {
		if scope == "bot" {
			t.Fatalf("external login must not request bot scope: %s", authURL.String())
		}
	}
	for _, scope := range []string{"identify", "email", "guilds"} {
		found := false
		for _, candidate := range scopes {
			if candidate == scope {
				found = true
			}
		}
		if !found {
			t.Errorf("external login missing scope %q: %v", scope, scopes)
		}
	}
	if query.Get("permissions") != "" {
		t.Errorf("external login must not include link install permissions: %s", authURL.String())
	}
	if strings.Contains(w.Body.String(), "discord-secret") || query.Get("client_secret") != "" {
		t.Fatalf("login response leaks client secret: %s", w.Body.String())
	}
}

func newInstallTestHandler(t *testing.T, configured bool) *routes.OAuthHandler {
	t.Helper()
	setup(t)

	discord := &providers.OAuth2Config{
		AuthURL:  "https://discord.example/authorize",
		TokenURL: "https://discord.example/token",
		Scopes:   []string{"identify", "email", "guilds"},
		Install: &providers.InstallConfig{
			Scopes:     []string{"bot"},
			AuthParams: map[string]string{"permissions": "68672"},
		},
	}
	if configured {
		discord.ClientID = "discord-install-client"
		discord.ClientSecret = "discord-install-secret"
	}

	registry := providers.NewRegistry()
	for _, p := range []providers.Provider{
		{ID: "discord", Name: "Discord", Auth: providers.AuthOAuth2, OAuth2: discord},
		{
			ID:   "github",
			Name: "GitHub",
			Auth: providers.AuthOAuth2,
			OAuth2: &providers.OAuth2Config{
				ClientID:     "github-id",
				ClientSecret: "github-secret",
				AuthURL:      "https://github.example/authorize",
				TokenURL:     "https://github.example/token",
				Scopes:       []string{"read:user"},
			},
		},
		{ID: "webhook", Name: "Webhook", Auth: providers.AuthNone},
	} {
		if err := registry.Register(p); err != nil {
			t.Fatalf("register %s: %v", p.ID, err)
		}
	}

	handler := routes.NewOAuthHandler(registry, testDB(t), config.Config{})
	handler.PublicBaseURL = "http://localhost:8080"
	handler.FrontendURL = "http://frontend.example"
	handler.CookieSecure = false
	return handler
}

func TestOAuthInstallRequiresAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := newInstallTestHandler(t, true)
	router := gin.New()
	router.POST("/providers/:provider/install", routes.AuthMiddleware(handler.DB, "test-secret"), handler.Install)

	w := doRequest(router, http.MethodPost, "/providers/discord/install", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected %d, got %d: %s", http.StatusUnauthorized, w.Code, w.Body.String())
	}
}

func TestOAuthInstallReturnsURLWithoutSecrets(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := newInstallTestHandler(t, true)
	router := gin.New()
	router.POST("/providers/:provider/install", oauthFakeUserContext(42), handler.Install)

	w := doRequest(router, http.MethodPost, "/providers/discord/install", "", nil)
	installURL := oauthLinkResponseURL(t, w)
	if installURL.Scheme != "https" || installURL.Host != "discord.example" || installURL.Path != "/authorize" {
		t.Fatalf("unexpected install URL: %s", installURL)
	}
	query := installURL.Query()
	if query.Get("client_id") != "discord-install-client" {
		t.Errorf("client_id = %q", query.Get("client_id"))
	}
	if query.Get("scope") != "bot" {
		t.Errorf("scope = %q, want bot", query.Get("scope"))
	}
	if query.Get("permissions") != "68672" {
		t.Errorf("permissions = %q, want 68672", query.Get("permissions"))
	}
	if query.Get("client_secret") != "" ||
		strings.Contains(installURL.String(), "discord-install-secret") ||
		strings.Contains(w.Body.String(), "discord-install-secret") {
		t.Fatalf("install response leaks client secret: %s", w.Body.String())
	}
}

func TestOAuthInstallRejectsUnsupportedProviders(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := newInstallTestHandler(t, true)
	router := gin.New()
	router.POST("/providers/:provider/install", oauthFakeUserContext(42), handler.Install)

	for _, providerID := range []string{"github", "webhook", "missing"} {
		w := doRequest(router, http.MethodPost, "/providers/"+providerID+"/install", "", nil)
		if w.Code != http.StatusBadRequest && w.Code != http.StatusNotFound {
			t.Errorf("%s: expected 400 or 404, got %d: %s", providerID, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "github-secret") || strings.Contains(w.Body.String(), "discord-install-secret") {
			t.Errorf("%s: response leaks a secret: %s", providerID, w.Body.String())
		}
	}
}

func TestOAuthInstallReturnsServiceUnavailableWhenUnconfigured(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := newInstallTestHandler(t, false)
	router := gin.New()
	router.POST("/providers/:provider/install", oauthFakeUserContext(42), handler.Install)

	w := doRequest(router, http.MethodPost, "/providers/discord/install", "", nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected %d, got %d: %s", http.StatusServiceUnavailable, w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "discord-install-secret") {
		t.Fatalf("unconfigured response leaks secret: %s", w.Body.String())
	}
}

func TestOAuthInstallRejectsDisabledService(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := newInstallTestHandler(t, true)
	clearDisabled := func() {
		t.Helper()
		if err := testDB(t).Where("service = ?", "discord").Delete(&models.DisabledService{}).Error; err != nil {
			t.Fatalf("clear disabled service: %v", err)
		}
	}
	clearDisabled()
	t.Cleanup(clearDisabled)
	if err := testDB(t).Create(&models.DisabledService{Service: "discord", DisabledAt: time.Now().UTC()}).Error; err != nil {
		t.Fatalf("disable discord: %v", err)
	}

	router := gin.New()
	router.POST("/providers/:provider/install", oauthFakeUserContext(42), handler.Install)

	w := doRequest(router, http.MethodPost, "/providers/discord/install", "", nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected %d, got %d: %s", http.StatusForbidden, w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "discord-install-secret") {
		t.Fatalf("disabled response leaks secret: %s", w.Body.String())
	}
}
