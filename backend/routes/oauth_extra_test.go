package routes_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/oauth"
	"github.com/hugoschool/area/backend/providers"
)

func newDirectOAuthContext(method, path string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, path, nil)
	return c, w
}

func TestOAuthHandlerErrorBranchesExtra(t *testing.T) {
	setup(t)
	gin.SetMode(gin.TestMode)
	token, userID := registerLocalUser(t)
	tokenServer := oauthTokenServer(t)
	handler := newOAuthTestHandler(t, tokenServer.URL+"/token", &fakeFetcher{profile: oauth.Profile{ID: testUsername(t), Username: testUsername(t)}})
	router := newOAuthTestRouter(handler)

	// Unsupported providers.
	if w := doRequest(router, http.MethodPost, "/providers/unknown/link", token, nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "unsupported provider") {
		t.Fatalf("link unsupported provider: %d %s", w.Code, w.Body.String())
	}
	callbackReq := httptest.NewRequest(http.MethodGet, "/providers/unknown/callback", nil)
	callbackW := httptest.NewRecorder()
	router.ServeHTTP(callbackW, callbackReq)
	if callbackW.Code != http.StatusBadRequest {
		t.Fatalf("callback unsupported provider: %d %s", callbackW.Code, callbackW.Body.String())
	}

	// Link invoked without auth middleware.
	c, w := newDirectOAuthContext(http.MethodPost, "/providers/github/link")
	c.Params = gin.Params{{Key: "provider", Value: "github"}}
	handler.Link(c)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("link direct no user: %d %s", w.Code, w.Body.String())
	}
	// Link database error with canceled request context.
	c, w = newDirectOAuthContext(http.MethodPost, "/providers/github/link")
	c.Params = gin.Params{{Key: "provider", Value: "github"}}
	c.Set("user", models.User{ID: userID})
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	c.Request = c.Request.WithContext(canceled)
	handler.Link(c)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("link canceled db: %d %s", w.Code, w.Body.String())
	}
	// Link missing public base URL.
	noBase := newOAuthTestHandler(t, tokenServer.URL+"/token", &fakeFetcher{})
	noBase.PublicBaseURL = ""
	noBaseRouter := newOAuthTestRouter(noBase)
	if w := oauthLinkRequest(noBaseRouter, token); w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "oauth is not configured") {
		t.Fatalf("link missing base URL: %d %s", w.Code, w.Body.String())
	}
	// Link unconfigured provider returns 503.
	unconfigured := providers.Provider{
		ID: "unconfigured-extra", Name: "Unconfigured", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{AuthURL: "https://example.com/auth", TokenURL: "https://example.com/token"},
	}
	if err := handler.Registry.Register(unconfigured); err != nil {
		t.Fatal(err)
	}
	handler.Fetchers["unconfigured-extra"] = &fakeFetcher{}
	unconfiguredRouter := newOAuthTestRouter(handler)
	if w := doRequest(unconfiguredRouter, http.MethodPost, "/providers/unconfigured-extra/link", token, nil); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("link unconfigured provider: %d %s", w.Code, w.Body.String())
	}
	// Link disabled service.
	testDB(t).Where("service = ?", "github").Delete(&models.DisabledService{})
	t.Cleanup(func() { testDB(t).Where("service = ?", "github").Delete(&models.DisabledService{}) })
	if err := testDB(t).Create(&models.DisabledService{Service: "github", DisabledAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	if w := oauthLinkRequest(router, token); w.Code != http.StatusForbidden {
		t.Fatalf("link disabled service: %d %s", w.Code, w.Body.String())
	}
	testDB(t).Where("service = ?", "github").Delete(&models.DisabledService{})

	// Install direct handler branches.
	c, w = newDirectOAuthContext(http.MethodPost, "/providers/github/install")
	c.Params = gin.Params{{Key: "provider", Value: "github"}}
	handler.Install(c)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("install without user: %d %s", w.Code, w.Body.String())
	}
	c, w = newDirectOAuthContext(http.MethodPost, "/providers/github/install")
	c.Params = gin.Params{{Key: "provider", Value: "github"}}
	c.Set("user", models.User{ID: userID})
	c.Request = c.Request.WithContext(canceled)
	handler.Install(c)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("install canceled db: %d %s", w.Code, w.Body.String())
	}
	if err := testDB(t).Create(&models.DisabledService{Service: "github", DisabledAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	c, w = newDirectOAuthContext(http.MethodPost, "/providers/github/install")
	c.Params = gin.Params{{Key: "provider", Value: "github"}}
	c.Set("user", models.User{ID: userID})
	handler.Install(c)
	if w.Code != http.StatusForbidden {
		t.Fatalf("install disabled service: %d %s", w.Code, w.Body.String())
	}
	testDB(t).Where("service = ?", "github").Delete(&models.DisabledService{})
	// Install unconfigured credentials gives 503.
	unconfiguredInstall := providers.Provider{
		ID: "unconfigured-install", Name: "Unconfigured Install", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			AuthURL: "https://example.com/auth", TokenURL: "https://example.com/token",
			Install: &providers.InstallConfig{Scopes: []string{"bot"}},
		},
	}
	if err := handler.Registry.Register(unconfiguredInstall); err != nil {
		t.Fatal(err)
	}
	c, w = newDirectOAuthContext(http.MethodPost, "/providers/unconfigured-install/install")
	c.Params = gin.Params{{Key: "provider", Value: "unconfigured-install"}}
	c.Set("user", models.User{ID: userID})
	handler.Install(c)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("install unconfigured: %d %s", w.Code, w.Body.String())
	}

	// Obtain valid state/cookie for callback error branches.
	_, state, cookie := oauthLink(t, router, token)
	// Canceled DB context during callback.
	canceledReq := httptest.NewRequest(http.MethodGet, "/providers/github/callback?code=code&state="+state, nil).WithContext(canceled)
	canceledReq.AddCookie(&http.Cookie{Name: "oauth_state_github", Value: cookie.Value})
	canceledW := httptest.NewRecorder()
	router.ServeHTTP(canceledW, canceledReq)
	if canceledW.Code != http.StatusInternalServerError {
		t.Fatalf("callback canceled db: %d %s", canceledW.Code, canceledW.Body.String())
	}
	// Disabled service callback.
	if err := testDB(t).Create(&models.DisabledService{Service: "github", DisabledAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	if w := oauthCallbackRequest(router, "code", state, cookie.Value); w.Code != http.StatusForbidden {
		t.Fatalf("callback disabled service: %d %s", w.Code, w.Body.String())
	}
	testDB(t).Where("service = ?", "github").Delete(&models.DisabledService{})
	// Disabled user callback.
	if err := testDB(t).Model(&models.User{}).Where("id = ?", userID).Update("disabled", true).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testDB(t).Model(&models.User{}).Where("id = ?", userID).Update("disabled", false) })
	if w := oauthCallbackRequest(router, "code", state, cookie.Value); w.Code != http.StatusForbidden {
		t.Fatalf("callback disabled user: %d %s", w.Code, w.Body.String())
	}
	if err := testDB(t).Model(&models.User{}).Where("id = ?", userID).Update("disabled", false).Error; err != nil {
		t.Fatal(err)
	}
	// Missing public base URL on callback.
	savedBase := handler.PublicBaseURL
	handler.PublicBaseURL = ""
	if w := oauthCallbackRequest(router, "code", state, cookie.Value); w.Code != http.StatusInternalServerError {
		t.Fatalf("callback missing base URL: %d %s", w.Code, w.Body.String())
	}
	handler.PublicBaseURL = savedBase
	// Missing fetcher on callback.
	savedFetcher := handler.Fetchers["github"]
	handler.Fetchers["github"] = nil
	if w := oauthCallbackRequest(router, "code", state, cookie.Value); w.Code != http.StatusNotImplemented {
		t.Fatalf("callback missing fetcher: %d %s", w.Code, w.Body.String())
	}
	handler.Fetchers["github"] = savedFetcher
	// OAuth config error on callback.
	savedRegistry := handler.Registry
	handler.Registry = providers.NewRegistry()
	if err := handler.Registry.Register(providers.Provider{
		ID: "github", Name: "GitHub", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{AuthURL: "https://example.com/auth", TokenURL: "https://example.com/token"},
	}); err != nil {
		t.Fatal(err)
	}
	if w := oauthCallbackRequest(router, "code", state, cookie.Value); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("callback unconfigured provider: %d %s", w.Code, w.Body.String())
	}
	handler.Registry = savedRegistry

	// Token exchange error.
	badToken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad token", http.StatusBadRequest)
	}))
	defer badToken.Close()
	exchangeHandler := newOAuthTestHandler(t, badToken.URL, &fakeFetcher{})
	exchangeRouter := newOAuthTestRouter(exchangeHandler)
	_, exchangeState, exchangeCookie := oauthLink(t, exchangeRouter, token)
	if w := oauthCallbackRequest(exchangeRouter, "code", exchangeState, exchangeCookie.Value); w.Code != http.StatusBadGateway {
		t.Fatalf("callback exchange error: %d %s", w.Code, w.Body.String())
	}
	// Profile fetch error.
	profileHandler := newOAuthTestHandler(t, tokenServer.URL+"/token", &fakeFetcher{err: errors.New("profile failed")})
	profileRouter := newOAuthTestRouter(profileHandler)
	_, profileState, profileCookie := oauthLink(t, profileRouter, token)
	if w := oauthCallbackRequest(profileRouter, "code", profileState, profileCookie.Value); w.Code != http.StatusBadGateway {
		t.Fatalf("callback profile error: %d %s", w.Code, w.Body.String())
	}
}
