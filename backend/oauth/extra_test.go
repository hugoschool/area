package oauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/config"
	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/models"
)

func oauthTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	cfg := config.Load(os.Getenv)
	db, err := database.Connect(url, cfg.Database.Options())
	if err != nil {
		t.Fatalf("connect database: %v", err)
	}
	return db
}

func oauthTestUser(t *testing.T, db *gorm.DB) models.User {
	t.Helper()
	user := models.User{
		Username:     fmt.Sprintf("oauth_extra_%d", time.Now().UnixNano()),
		PasswordHash: "hash",
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("user_id = ?", user.ID).Delete(&models.OAuthAccount{})
		db.Where("id = ?", user.ID).Delete(&models.User{})
	})
	return user
}

func TestLinkAccountAndSaveTokenBranches(t *testing.T) {
	db := oauthTestDB(t)
	first := oauthTestUser(t, db)
	second := oauthTestUser(t, db)
	ctx := context.Background()

	if err := LinkAccount(ctx, db, first.ID, "github", Profile{}, nil); !errors.Is(err, ErrInvalidProfile) {
		t.Fatalf("empty profile error = %v", err)
	}
	expiry := time.Now().Add(time.Hour)
	token := &oauth2.Token{AccessToken: "access", RefreshToken: "refresh", TokenType: "Bearer", Expiry: expiry}
	profile := Profile{ID: fmt.Sprintf("gh-%d", time.Now().UnixNano()), Username: "octo", Email: "octo@example.com"}
	if err := LinkAccount(ctx, db, first.ID, "github", profile, token); err != nil {
		t.Fatalf("link new account: %v", err)
	}
	var account models.OAuthAccount
	if err := db.Where("user_id = ? AND provider = ?", first.ID, "github").First(&account).Error; err != nil {
		t.Fatal(err)
	}
	if account.AccessToken != "access" || account.RefreshToken != "refresh" || account.TokenType != "Bearer" || account.TokenExpiry == nil {
		t.Fatalf("account token = %+v", account)
	}
	if account.Username != "octo" || account.Email != "octo@example.com" {
		t.Fatalf("account profile = username %q email %q", account.Username, account.Email)
	}
	// Existing same identity for the same user updates the token and profile.
	updatedProfile := Profile{ID: profile.ID, Username: "octocat", Email: "new@example.com"}
	if err := LinkAccount(ctx, db, first.ID, "github", updatedProfile, &oauth2.Token{AccessToken: "new-access"}); err != nil {
		t.Fatalf("relink same account: %v", err)
	}
	if err := db.First(&account, account.ID).Error; err != nil {
		t.Fatal(err)
	}
	if account.AccessToken != "new-access" || account.RefreshToken != "refresh" {
		t.Fatalf("updated account access=%q refresh=%q type=%q expiry=%v", account.AccessToken, account.RefreshToken, account.TokenType, account.TokenExpiry)
	}
	if account.Username != "octocat" || account.Email != "new@example.com" {
		t.Fatalf("updated account profile = username %q email %q", account.Username, account.Email)
	}
	// Same identity linked to another user.
	if err := LinkAccount(ctx, db, second.ID, "github", profile, nil); !errors.Is(err, ErrAccountLinked) {
		t.Fatalf("cross-user profile error = %v", err)
	}
	// Another identity for the same provider and user.
	if err := LinkAccount(ctx, db, first.ID, "github", Profile{ID: "other-id"}, nil); !errors.Is(err, ErrProviderAlreadyLinked) {
		t.Fatalf("second provider identity error = %v", err)
	}
	// Linking the same profile through LinkAccountInTx with savepoint path still works.
	if err := LinkAccountInTx(db, first.ID, "github", profile, &oauth2.Token{AccessToken: "tx-access"}); err != nil {
		t.Fatalf("link in tx existing: %v", err)
	}
	// New provider link for another service.
	if err := LinkAccount(ctx, db, first.ID, "google", Profile{ID: "google-id"}, token); err != nil {
		t.Fatalf("link google: %v", err)
	}

	// SaveToken no-op and field preservation branches.
	if err := SaveToken(ctx, db, account.ID, nil); err != nil {
		t.Fatalf("save nil token: %v", err)
	}
	if err := SaveToken(ctx, db, account.ID, &oauth2.Token{AccessToken: "only-access", TokenType: "", RefreshToken: ""}); err != nil {
		t.Fatalf("save partial token: %v", err)
	}
	if err := db.First(&account, account.ID).Error; err != nil {
		t.Fatal(err)
	}
	if account.AccessToken != "only-access" || account.RefreshToken != "refresh" || account.TokenType != "Bearer" {
		t.Fatalf("partial save changed preserved fields: %+v", account)
	}
	if tokenExpiry(nil) != nil || tokenExpiry(&oauth2.Token{}) != nil {
		t.Fatal("zero expiry should be nil")
	}
	ptr := tokenExpiry(&oauth2.Token{Expiry: expiry})
	if ptr == nil || !ptr.Equal(expiry) {
		t.Fatal("unexpected non-zero expiry")
	}
	// SaveToken error path with canceled context.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := SaveToken(canceled, db, account.ID, token); err == nil {
		t.Fatal("expected save token error with canceled context")
	}
	// Nested transaction savepoint path still succeeds with a valid context.
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return LinkAccountInTx(tx, first.ID, "github", profile, nil)
	}); err != nil {
		t.Fatalf("successful tx link: %v", err)
	}
}

func TestProfileFetcherErrorBranches(t *testing.T) {
	ctx := context.Background()
	validToken := &oauth2.Token{AccessToken: "token", TokenType: "Bearer", Expiry: time.Now().Add(time.Hour)}

	// GitHub fetcher.
	gh := NewGitHubFetcher("")
	if gh.BaseURL != defaultGitHubAPIBaseURL {
		t.Fatalf("github default base = %q", gh.BaseURL)
	}
	if _, err := gh.Fetch(ctx, nil); err == nil {
		t.Fatal("expected nil token error")
	}
	if _, err := gh.Fetch(ctx, &oauth2.Token{AccessToken: "x", Expiry: time.Now().Add(-time.Hour)}); err == nil {
		t.Fatal("expected invalid token error")
	}
	if _, err := NewGitHubFetcher("http://bad host").Fetch(ctx, validToken); err == nil {
		t.Fatal("expected request build error")
	}
	if _, err := NewGitHubFetcher("http://127.0.0.1:1").Fetch(ctx, validToken); err == nil {
		t.Fatal("expected request failure")
	}
	statusServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer statusServer.Close()
	if _, err := NewGitHubFetcher(statusServer.URL).Fetch(ctx, validToken); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected status error, got %v", err)
	}
	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("{invalid"))
	}))
	defer badJSON.Close()
	if _, err := NewGitHubFetcher(badJSON.URL).Fetch(ctx, validToken); err == nil {
		t.Fatal("expected decode error")
	}
	missingID := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"login":"octo"}`))
	}))
	defer missingID.Close()
	if _, err := NewGitHubFetcher(missingID.URL).Fetch(ctx, validToken); err == nil {
		t.Fatal("expected missing id error")
	}
	validServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "area-backend" || !strings.Contains(r.Header.Get("Accept"), "github") {
			t.Errorf("unexpected github headers: %v", r.Header)
		}
		_, _ = w.Write([]byte(`{"id":42,"login":"octo","name":"Octo","email":"o@example.com"}`))
	}))
	defer validServer.Close()
	profile, err := NewGitHubFetcher(validServer.URL).Fetch(ctx, validToken)
	if err != nil || profile.ID != "42" || profile.Username != "octo" || profile.Email != "o@example.com" {
		t.Fatalf("github profile=%+v err=%v", profile, err)
	}
	// Read error on profile body.
	readErrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("short"))
	}))
	defer readErrServer.Close()
	if _, err := NewGitHubFetcher(readErrServer.URL).Fetch(ctx, validToken); err == nil {
		t.Fatal("expected truncated body error")
	}

	// Google fetcher.
	goog := NewGoogleFetcher("")
	if goog.BaseURL != defaultGoogleAPIBaseURL {
		t.Fatalf("google default base = %q", goog.BaseURL)
	}
	if _, err := goog.Fetch(ctx, nil); err == nil {
		t.Fatal("expected nil token error")
	}
	if _, err := NewGoogleFetcher("http://bad host").Fetch(ctx, validToken); err == nil {
		t.Fatal("expected request build error")
	}
	if _, err := NewGoogleFetcher("http://127.0.0.1:1").Fetch(ctx, validToken); err == nil {
		t.Fatal("expected request failure")
	}
	if _, err := NewGoogleFetcher(statusServer.URL).Fetch(ctx, validToken); err == nil {
		t.Fatal("expected status error")
	}
	if _, err := NewGoogleFetcher(badJSON.URL).Fetch(ctx, validToken); err == nil {
		t.Fatal("expected decode error")
	}
	missingSub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"name":"No Sub"}`))
	}))
	defer missingSub.Close()
	if _, err := NewGoogleFetcher(missingSub.URL).Fetch(ctx, validToken); err == nil {
		t.Fatal("expected missing sub error")
	}
	googleValid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"sub":"sub-1","name":"Google User","email":"g@example.com"}`))
	}))
	defer googleValid.Close()
	profile, err = NewGoogleFetcher(googleValid.URL).Fetch(ctx, validToken)
	if err != nil || profile.ID != "sub-1" || profile.Username != "Google User" {
		t.Fatalf("google profile=%+v err=%v", profile, err)
	}
	if _, err := NewGoogleFetcher(readErrServer.URL).Fetch(ctx, validToken); err == nil {
		t.Fatal("expected google read error")
	}

	// Discord fetcher.
	disc := NewDiscordFetcher("  ")
	if disc.BaseURL != defaultDiscordAPIBaseURL {
		t.Fatalf("discord default base = %q", disc.BaseURL)
	}
	if _, err := disc.Fetch(ctx, nil); err == nil {
		t.Fatal("expected nil token error")
	}
	if _, err := NewDiscordFetcher("http://bad host").Fetch(ctx, validToken); err == nil {
		t.Fatal("expected request build error")
	}
	if _, err := NewDiscordFetcher("http://127.0.0.1:1").Fetch(ctx, validToken); err == nil {
		t.Fatal("expected request failure")
	}
	if _, err := NewDiscordFetcher(statusServer.URL).Fetch(ctx, validToken); err == nil {
		t.Fatal("expected status error")
	}
	if _, err := NewDiscordFetcher(badJSON.URL).Fetch(ctx, validToken); err == nil {
		t.Fatal("expected decode error")
	}
	for _, body := range []string{
		`{"id":"0","username":"u"}`,
		`{"id":"bad","username":"u"}`,
		`{"id":"123","username":" "}`,
	} {
		body := body
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		if _, err := NewDiscordFetcher(server.URL).Fetch(ctx, validToken); err == nil {
			server.Close()
			t.Fatalf("expected invalid discord profile error for %s", body)
		}
		server.Close()
	}
	largeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"123","username":"` + strings.Repeat("a", discordMaxResponseBytes) + `"}`))
	}))
	defer largeServer.Close()
	if _, err := NewDiscordFetcher(largeServer.URL).Fetch(ctx, validToken); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("expected discord size limit error, got %v", err)
	}
	discordValid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "area-backend" {
			t.Errorf("unexpected discord user agent %q", r.Header.Get("User-Agent"))
		}
		_, _ = w.Write([]byte(`{"id":"123","username":"Discord User","email":" d@example.com "}`))
	}))
	defer discordValid.Close()
	profile, err = NewDiscordFetcher(discordValid.URL).Fetch(ctx, validToken)
	if err != nil || profile.ID != "123" || profile.Username != "Discord User" || profile.Email != "d@example.com" {
		t.Fatalf("discord profile=%+v err=%v", profile, err)
	}
	if _, err := NewDiscordFetcher(readErrServer.URL).Fetch(ctx, validToken); err == nil {
		t.Fatal("expected discord read error")
	}
}
