package connectors

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/providers"
)

func TestProviderTokenHelpers(t *testing.T) {
	for provider, want := range map[string]string{
		"google": "Google", "discord": "Discord", "github": "GitHub", "custom": "custom",
	} {
		if got := providerDisplayName(provider); got != want {
			t.Fatalf("providerDisplayName(%q) = %q, want %q", provider, got, want)
		}
	}
	if !providerTokenNeedsRefresh(nil) {
		t.Fatal("nil token needs refresh")
	}
	if !providerTokenNeedsRefresh(&oauth2.Token{}) {
		t.Fatal("empty token needs refresh")
	}
	if !providerTokenNeedsRefresh(&oauth2.Token{AccessToken: "x", Expiry: time.Now().Add(-time.Minute)}) {
		t.Fatal("expired token needs refresh")
	}
	if providerTokenNeedsRefresh(&oauth2.Token{AccessToken: "x", Expiry: time.Now().Add(time.Hour)}) {
		t.Fatal("valid token should not need refresh")
	}
	if markProviderTransient(nil) != nil {
		t.Fatal("nil transient error should remain nil")
	}
	var transient *providerTransientError
	if !errors.As(markProviderTransient(errors.New("boom")), &transient) {
		t.Fatal("expected providerTransientError")
	}
	if transient.Error() != "boom" || transient.Unwrap().Error() != "boom" {
		t.Fatalf("unexpected transient error: %v", transient)
	}
	if _, err := (&Runtime{}).accountTokenForProvider(context.Background(), 1, 2, "google", ""); err == nil {
		t.Fatal("expected missing db error")
	}
	var nilRuntime *Runtime
	if _, err := nilRuntime.accountTokenForProvider(context.Background(), 1, 2, "google", ""); err == nil {
		t.Fatal("expected nil runtime error")
	}
}

func TestWithProviderRefreshSlotAndDiscardConnection(t *testing.T) {
	for i := 0; i < cap(providerTokenRefreshGate); i++ {
		providerTokenRefreshGate <- struct{}{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := withProviderRefreshSlot(ctx, func() error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context canceled, got %v", err)
	}
	for i := 0; i < cap(providerTokenRefreshGate); i++ {
		<-providerTokenRefreshGate
	}
	called := false
	if err := withProviderRefreshSlot(context.Background(), func() error { called = true; return nil }); err != nil || !called {
		t.Fatalf("slot callback err=%v called=%v", err, called)
	}
	discardProviderConn(nil)
	db := setupDiscordTestDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := sqlDB.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	discardProviderConn(conn)
}

func TestProviderTokenRefreshErrorClassification(t *testing.T) {
	response := &http.Response{Status: "400 Bad Request", StatusCode: 400}
	err := providerTokenRefreshError("google", &oauth2.RetrieveError{Response: response, ErrorCode: "invalid_grant"})
	if err == nil || !strings.Contains(err.Error(), "invalid_grant") || strings.Contains(err.Error(), "transient") {
		t.Fatalf("expected permanent retrieve error, got %v", err)
	}
	var transient *providerTransientError
	if errors.As(err, &transient) {
		t.Fatal("400 retrieve error should not be transient")
	}

	rateResponse := &http.Response{Status: "429 Too Many Requests", StatusCode: 429}
	err = providerTokenRefreshError("google", &oauth2.RetrieveError{Response: rateResponse})
	if !errors.As(err, &transient) || !strings.Contains(err.Error(), "429") {
		t.Fatalf("expected transient 429 error, got %v", err)
	}
	serverResponse := &http.Response{Status: "500 Internal Server Error", StatusCode: 500}
	err = providerTokenRefreshError("discord", &oauth2.RetrieveError{Response: serverResponse, ErrorCode: "server_error"})
	if !errors.As(err, &transient) || !strings.Contains(err.Error(), "server_error") {
		t.Fatalf("expected transient 500 error, got %v", err)
	}
	err = providerTokenRefreshError("github", &oauth2.RetrieveError{ErrorCode: "invalid_grant"})
	if !errors.As(err, &transient) || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("expected error code only, got %v", err)
	}
	err = providerTokenRefreshError("google", errors.New("dns failure"))
	if !errors.As(err, &transient) || !strings.Contains(err.Error(), "refreshing linked account token failed") {
		t.Fatalf("expected generic transient error, got %v", err)
	}
	err = providerTokenRefreshError("google", &oauth2.RetrieveError{Response: &http.Response{StatusCode: 400}})
	if !errors.As(err, &transient) {
		t.Fatalf("retrieve error without status/code should be transient, got %v", err)
	}
}

func TestAccountTokenForProviderBranches(t *testing.T) {
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	account := models.OAuthAccount{
		UserID:         user.ID,
		Provider:       googleService,
		ProviderUserID: fmt.Sprintf("token-branch-%d", time.Now().UnixNano()),
		AccessToken:    "valid-access",
		RefreshToken:   "refresh-old",
		TokenType:      "Bearer",
	}
	expiry := time.Now().Add(time.Hour)
	account.TokenExpiry = &expiry
	if err := db.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Where("id = ?", account.ID).Delete(&models.OAuthAccount{}) })

	runtime := NewRuntime(Dependencies{DB: db, AllowPrivateTargets: true})
	if _, err := runtime.accountTokenForProvider(context.Background(), 0, account.ID, "google", ""); err == nil {
		t.Fatal("expected user id required error")
	}
	if _, err := runtime.accountTokenForProvider(context.Background(), user.ID, 0, "google", ""); err == nil {
		t.Fatal("expected account id required error")
	}
	if _, err := runtime.accountTokenForProvider(context.Background(), user.ID, account.ID+999999, "google", ""); err == nil || !strings.Contains(err.Error(), "linked Google account") {
		t.Fatalf("expected missing account error, got %v", err)
	}
	token, err := runtime.accountTokenForProvider(context.Background(), user.ID, account.ID, "google", "")
	if err != nil || token != "valid-access" {
		t.Fatalf("valid token = %q err=%v", token, err)
	}
	token, err = runtime.accountTokenForProvider(context.Background(), user.ID, account.ID, "google", "other-token")
	if err != nil || token != "valid-access" {
		t.Fatalf("force mismatch token = %q err=%v", token, err)
	}
	if _, err := runtime.accountTokenForProvider(context.Background(), user.ID, account.ID, "google", "valid-access"); err == nil {
		t.Fatal("expected refresh error with no provider registered")
	}

	// Expired token with a missing refresh token asks for relinking.
	expired := time.Now().Add(-time.Hour)
	if err := db.Model(&models.OAuthAccount{}).Where("id = ?", account.ID).Updates(map[string]any{
		"token_expiry":  expired,
		"refresh_token": "",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.accountTokenForProvider(context.Background(), user.ID, account.ID, "google", ""); err == nil || !strings.Contains(err.Error(), "no refresh token") {
		t.Fatalf("expected relink error, got %v", err)
	}

	// Configured provider with a refresh endpoint that returns errors and then succeeds.
	registry := providers.NewRegistry()
	var mode atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch mode.Load() {
		case 0:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"revoked"}`))
		case 1:
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"slow_down"}`))
		case 2:
			_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600}`))
		default:
			_, _ = w.Write([]byte(`{"access_token":"fresh-access","token_type":"Bearer","refresh_token":"fresh-refresh","expires_in":3600}`))
		}
	}))
	t.Cleanup(server.Close)
	if err := registry.Register(providers.Provider{
		ID: "google", Name: "Google", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID: "client", ClientSecret: "secret",
			AuthURL: server.URL + "/auth", TokenURL: server.URL + "/token",
			Scopes: []string{"email"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(providers.Provider{
		ID: "unconfigured", Name: "Unconfigured", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{AuthURL: server.URL + "/auth", TokenURL: server.URL + "/token"},
	}); err != nil {
		t.Fatal(err)
	}
	runtime = NewRuntime(Dependencies{DB: db, Providers: registry, AllowPrivateTargets: true})

	if err := db.Model(&models.OAuthAccount{}).Where("id = ?", account.ID).Updates(map[string]any{
		"refresh_token": "refresh-old",
		"token_expiry":  expired,
	}).Error; err != nil {
		t.Fatal(err)
	}
	mode.Store(0)
	_, err = runtime.accountTokenForProvider(context.Background(), user.ID, account.ID, "google", "")
	if err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("expected invalid_grant error, got %v", err)
	}
	var transient *providerTransientError
	if errors.As(err, &transient) {
		t.Fatal("invalid_grant should not be transient")
	}
	mode.Store(1)
	if _, err := runtime.accountTokenForProvider(context.Background(), user.ID, account.ID, "google", ""); err == nil {
		t.Fatal("expected rate-limit refresh error")
	}
	mode.Store(2)
	if _, err := runtime.accountTokenForProvider(context.Background(), user.ID, account.ID, "google", ""); err == nil || !strings.Contains(err.Error(), "refreshing linked account token failed") {
		t.Fatalf("expected malformed token response error, got %v", err)
	}
	mode.Store(3)
	token, err = runtime.accountTokenForProvider(context.Background(), user.ID, account.ID, "google", "")
	if err != nil || token != "fresh-access" {
		t.Fatalf("refreshed token = %q err=%v", token, err)
	}
	var updated models.OAuthAccount
	if err := db.First(&updated, account.ID).Error; err != nil {
		t.Fatal(err)
	}
	if updated.AccessToken != "fresh-access" || updated.RefreshToken != "fresh-refresh" {
		t.Fatalf("updated account = %+v", updated)
	}

	if _, err := runtime.accountTokenForProvider(context.Background(), user.ID, account.ID, "unconfigured", ""); err == nil || !strings.Contains(err.Error(), "linked unconfigured account") {
		t.Fatalf("expected linked account error, got %v", err)
	}
	other := models.OAuthAccount{
		UserID: user.ID, Provider: "unconfigured", ProviderUserID: fmt.Sprintf("unconfigured-%d", time.Now().UnixNano()),
		AccessToken: "expired", RefreshToken: "refresh", TokenType: "Bearer", TokenExpiry: &expired,
	}
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Where("id = ?", other.ID).Delete(&models.OAuthAccount{}) })
	if _, err := runtime.accountTokenForProvider(context.Background(), user.ID, other.ID, "unconfigured", ""); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected provider not configured error, got %v", err)
	}
}

func TestRefreshProviderOAuthTokenValidation(t *testing.T) {
	runtime := NewRuntime(Dependencies{AllowPrivateTargets: true})
	if _, err := runtime.refreshProviderOAuthToken(context.Background(), "google", nil, "", ""); err == nil {
		t.Fatal("expected nil token error")
	}
	if _, err := runtime.refreshProviderOAuthToken(context.Background(), "google", &oauth2.Token{}, "", ""); err == nil || !strings.Contains(err.Error(), "no refresh token") {
		t.Fatal("expected no refresh token error")
	}
	if _, err := runtime.refreshProviderOAuthToken(context.Background(), "google", &oauth2.Token{RefreshToken: "r"}, "", ""); err == nil || !strings.Contains(err.Error(), "not registered") {
		t.Fatal("expected unregistered provider error")
	}
	registry := providers.NewRegistry()
	if err := registry.Register(providers.Provider{ID: "api", Name: "API", Auth: providers.AuthAPIKey}); err != nil {
		t.Fatal(err)
	}
	runtime.providers = registry
	if _, err := runtime.refreshProviderOAuthToken(context.Background(), "api", &oauth2.Token{RefreshToken: "r"}, "", ""); err == nil || !strings.Contains(err.Error(), "not configured for token refresh") {
		t.Fatalf("expected non-OAuth provider error, got %v", err)
	}
	if _, err := runtime.refreshProviderOAuthToken(context.Background(), "missing", &oauth2.Token{RefreshToken: "r"}, "", ""); err == nil || !strings.Contains(err.Error(), "not registered") {
		t.Fatalf("expected unregistered provider error, got %v", err)
	}
	if err := registry.Register(providers.Provider{
		ID: "google", Name: "Google", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{AuthURL: "https://example.com/auth", TokenURL: "https://example.com/token"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.refreshProviderOAuthToken(context.Background(), "google", &oauth2.Token{RefreshToken: "r"}, "", ""); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatal("expected unconfigured OAuth provider error")
	}
}

func TestRefreshProviderOAuthTokenContextCanceled(t *testing.T) {
	registry := providers.NewRegistry()
	if err := registry.Register(providers.Provider{
		ID: "google", Name: "Google", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID: "client", ClientSecret: "secret",
			AuthURL: "https://example.com/auth", TokenURL: "https://example.com/token",
			Scopes: []string{"email"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(Dependencies{Providers: registry, AllowPrivateTargets: true})
	runtime.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	_, err := runtime.refreshProviderOAuthToken(ctx, "google", &oauth2.Token{RefreshToken: "refresh"}, "", "")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context canceled, got %v", err)
	}
}

func TestGoogleAccountTokenRefresher(t *testing.T) {
	refresher := googleAccountTokenRefresher{}
	if _, err := refresher.RefreshAccountToken(context.Background(), 1, 2, "github"); err == nil {
		t.Fatal("expected unexpected provider error")
	}
	if _, err := refresher.RefreshAccountToken(context.Background(), 1, 2, "google"); err == nil {
		t.Fatal("expected unconfigured runtime error")
	}
	refresher.runtime = NewRuntime(Dependencies{})
	if _, err := refresher.RefreshAccountToken(context.Background(), 1, 2, "google"); err == nil {
		t.Fatal("expected missing db error")
	}
}
