package connectors

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/config"
	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/internal/testdb"
	"github.com/hugoschool/area/backend/models"
)

var (
	discordTestDBOnce sync.Once
	discordTestDBErr  error
	discordTestDB     *gorm.DB
	discordTestSeq    atomic.Int64
)

func setupDiscordTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	discordTestDBOnce.Do(func() {
		cfg := config.Load(os.Getenv)
		discordTestDB, discordTestDBErr = database.Connect(url, cfg.Database.Options())
	})
	if discordTestDBErr != nil {
		t.Fatalf("connect test database: %v", discordTestDBErr)
	}
	testdb.Track(t, discordTestDB)
	return discordTestDB
}

func createDiscordTestUser(t *testing.T, db *gorm.DB) models.User {
	t.Helper()
	suffix := discordTestSeq.Add(1)
	user := models.User{
		Username:     fmt.Sprintf("discord_access_%d_%d", time.Now().UnixNano(), suffix),
		PasswordHash: "hash",
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create test user: %v", err)
	}
	t.Cleanup(func() {
		db.Where("id = ?", user.ID).Delete(&models.User{})
	})
	return user
}

func createDiscordTestAccount(t *testing.T, db *gorm.DB, userID int64, accessToken, refreshToken string, expiry *time.Time) models.OAuthAccount {
	t.Helper()
	account := models.OAuthAccount{
		UserID:         userID,
		Provider:       discordService,
		ProviderUserID: fmt.Sprintf("discord-user-%d", discordTestSeq.Add(1)),
		AccessToken:    accessToken,
		RefreshToken:   refreshToken,
		TokenType:      "Bearer",
		TokenExpiry:    expiry,
	}
	if err := db.Create(&account).Error; err != nil {
		t.Fatalf("create discord account: %v", err)
	}
	t.Cleanup(func() {
		db.Where("id = ?", account.ID).Delete(&models.OAuthAccount{})
	})
	return account
}

func discordChannelJSON(id string) string {
	return fmt.Sprintf(`{"id":%q,"type":0,"guild_id":"900","name":"general"}`, id)
}

func TestDiscordChannelAccessRefreshesExpiredToken(t *testing.T) {
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	expired := time.Now().Add(-time.Hour)
	account := createDiscordTestAccount(t, db, user.ID, "expired-access", "refresh-old", &expired)

	var tokenRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/channels/123":
			if got := r.Header.Get("Authorization"); got != "Bot bot-secret" {
				t.Errorf("channel Authorization = %q", got)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, discordChannelJSON("123"))
		case r.Method == http.MethodPost && r.URL.Path == "/oauth2/token":
			tokenRequests.Add(1)
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse token form: %v", err)
			}
			if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "refresh-old" ||
				r.Form.Get("client_id") != "discord-id" || r.Form.Get("client_secret") != "discord-secret" {
				t.Errorf("unexpected refresh form: %v", r.Form)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"access_token":"fresh-access","token_type":"Bearer","refresh_token":"fresh-refresh","expires_in":3600}`)
		case r.Method == http.MethodGet && r.URL.Path == "/users/@me/guilds":
			if got := r.Header.Get("Authorization"); got != "Bearer fresh-access" {
				t.Errorf("guilds Authorization = %q", got)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `[{"id":"900","name":"Guild"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	t.Setenv("DISCORD_API_BASE_URL", server.URL)
	t.Setenv("DISCORD_BOT_TOKEN", "bot-secret")
	t.Setenv("OAUTH_DISCORD_CLIENT_ID", "discord-id")
	t.Setenv("OAUTH_DISCORD_CLIENT_SECRET", "discord-secret")

	if err := validateDiscordChannelAccess(context.Background(), user.ID, "123"); err != nil {
		t.Fatalf("validate channel access: %v", err)
	}
	if tokenRequests.Load() != 1 {
		t.Fatalf("expected one token refresh, got %d", tokenRequests.Load())
	}
	var updated models.OAuthAccount
	if err := db.First(&updated, account.ID).Error; err != nil {
		t.Fatalf("reload account: %v", err)
	}
	if updated.AccessToken != "fresh-access" || updated.RefreshToken != "fresh-refresh" {
		t.Errorf("refreshed tokens not persisted: %+v", updated)
	}
	if updated.TokenExpiry == nil || !updated.TokenExpiry.After(time.Now()) {
		t.Errorf("refreshed expiry not persisted: %v", updated.TokenExpiry)
	}
}

func TestDiscordAccountTokenRefresherFastPathWithValidToken(t *testing.T) {
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	account := createDiscordTestAccount(t, db, user.ID, "valid-access", "", nil)
	t.Setenv("OAUTH_DISCORD_CLIENT_ID", "")
	t.Setenv("OAUTH_DISCORD_CLIENT_SECRET", "")
	token, err := discordAccountTokenRefresher{runtime: newTestDiscordRuntime()}.RefreshAccountToken(context.Background(), user.ID, account.ID, discordService)
	if err != nil {
		t.Fatalf("fast path refresh: %v", err)
	}
	if token != "valid-access" {
		t.Fatalf("token = %q, want valid-access", token)
	}
}

func TestDiscordAccessConcurrentRefreshIsSerialized(t *testing.T) {
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	expired := time.Now().Add(-time.Hour)
	account := createDiscordTestAccount(t, db, user.ID, "expired-access", "refresh-old", &expired)

	var tokenRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/channels/123":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, discordChannelJSON("123"))
		case "/oauth2/token":
			tokenRequests.Add(1)
			time.Sleep(100 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"access_token":"fresh-access","token_type":"Bearer","refresh_token":"fresh-refresh","expires_in":3600}`)
		case "/users/@me/guilds":
			if got := r.Header.Get("Authorization"); got != "Bearer fresh-access" {
				t.Errorf("guilds Authorization = %q", got)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `[{"id":"900","name":"Guild"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	t.Setenv("DISCORD_API_BASE_URL", server.URL)
	t.Setenv("DISCORD_BOT_TOKEN", "bot-secret")
	t.Setenv("OAUTH_DISCORD_CLIENT_ID", "discord-id")
	t.Setenv("OAUTH_DISCORD_CLIENT_SECRET", "discord-secret")

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- validateDiscordChannelAccess(context.Background(), user.ID, "123")
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent access validation: %v", err)
		}
	}
	if tokenRequests.Load() != 1 {
		t.Fatalf("expected a single serialized token refresh, got %d", tokenRequests.Load())
	}
	var updated models.OAuthAccount
	if err := db.First(&updated, account.ID).Error; err != nil {
		t.Fatalf("reload account: %v", err)
	}
	if updated.AccessToken != "fresh-access" || updated.RefreshToken != "fresh-refresh" {
		t.Errorf("refreshed tokens not persisted: %+v", updated)
	}
}

func TestDiscordChannelAccessRejectsGuildOutsideAccount(t *testing.T) {
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	createDiscordTestAccount(t, db, user.ID, "valid-access", "refresh", nil)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/channels/123":
			_, _ = fmt.Fprint(w, discordChannelJSON("123"))
		case "/users/@me/guilds":
			if got := r.Header.Get("Authorization"); got != "Bearer valid-access" {
				t.Errorf("guilds Authorization = %q", got)
			}
			_, _ = fmt.Fprint(w, `[{"id":"901","name":"Other Guild"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	t.Setenv("DISCORD_API_BASE_URL", server.URL)
	t.Setenv("DISCORD_BOT_TOKEN", "bot-secret")

	err := validateDiscordChannelAccess(context.Background(), user.ID, "123")
	if err == nil || !strings.Contains(err.Error(), "cannot access guild 900") {
		t.Fatalf("expected inaccessible guild error, got %v", err)
	}
	if strings.Contains(err.Error(), "valid-access") || strings.Contains(err.Error(), "bot-secret") {
		t.Fatalf("error leaks a token: %v", err)
	}
}

func TestDiscordChannelAccessRejectsMissingChannelAndDM(t *testing.T) {
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	createDiscordTestAccount(t, db, user.ID, "valid-access", "", nil)

	t.Run("unknown channel", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"code":10003,"message":"Unknown Channel"}`)
		}))
		t.Cleanup(server.Close)
		t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
		t.Setenv("DISCORD_API_BASE_URL", server.URL)
		t.Setenv("DISCORD_BOT_TOKEN", "bot-secret")
		err := validateDiscordChannelAccess(context.Background(), user.ID, "123")
		if err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("expected channel not found error, got %v", err)
		}
	})

	t.Run("direct message channel", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"id":"123","type":1,"recipients":[]}`)
		}))
		t.Cleanup(server.Close)
		t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
		t.Setenv("DISCORD_API_BASE_URL", server.URL)
		t.Setenv("DISCORD_BOT_TOKEN", "bot-secret")
		err := validateDiscordChannelAccess(context.Background(), user.ID, "123")
		if err == nil || !strings.Contains(err.Error(), "not a guild channel") {
			t.Fatalf("expected non guild channel error, got %v", err)
		}
	})

	t.Run("bot token rejected", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"code":0,"message":"401: Unauthorized"}`)
		}))
		t.Cleanup(server.Close)
		t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
		t.Setenv("DISCORD_API_BASE_URL", server.URL)
		t.Setenv("DISCORD_BOT_TOKEN", "bot-secret")
		err := validateDiscordChannelAccess(context.Background(), user.ID, "123")
		if err == nil || !strings.Contains(err.Error(), "bot token was rejected") {
			t.Fatalf("expected bot token rejection, got %v", err)
		}
		if strings.Contains(err.Error(), "bot-secret") {
			t.Fatalf("error leaks bot token: %v", err)
		}
	})
}

func TestDiscordChannelAccessRejectsMissingAccountAndRefreshFailure(t *testing.T) {
	db := setupDiscordTestDB(t)

	t.Run("missing linked account", func(t *testing.T) {
		user := createDiscordTestUser(t, db)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, discordChannelJSON("123"))
		}))
		t.Cleanup(server.Close)
		t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
		t.Setenv("DISCORD_API_BASE_URL", server.URL)
		t.Setenv("DISCORD_BOT_TOKEN", "bot-secret")
		err := validateDiscordChannelAccess(context.Background(), user.ID, "123")
		if err == nil || !strings.Contains(err.Error(), "linked Discord account is required") {
			t.Fatalf("expected missing account error, got %v", err)
		}
	})

	t.Run("refresh rejected", func(t *testing.T) {
		user := createDiscordTestUser(t, db)
		expired := time.Now().Add(-time.Hour)
		createDiscordTestAccount(t, db, user.ID, "expired-access", "refresh-bad", &expired)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/channels/123":
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, discordChannelJSON("123"))
			case "/oauth2/token":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprint(w, `{"error":"invalid_grant","error_description":"refresh-bad rejected"}`)
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(server.Close)
		t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
		t.Setenv("DISCORD_API_BASE_URL", server.URL)
		t.Setenv("DISCORD_BOT_TOKEN", "bot-secret")
		t.Setenv("OAUTH_DISCORD_CLIENT_ID", "discord-id")
		t.Setenv("OAUTH_DISCORD_CLIENT_SECRET", "discord-secret")

		err := validateDiscordChannelAccess(context.Background(), user.ID, "123")
		if err == nil || !strings.Contains(err.Error(), "refreshing linked account token failed") ||
			!strings.Contains(err.Error(), "relink Discord") {
			t.Fatalf("expected refresh failure, got %v", err)
		}
		if strings.Contains(err.Error(), "refresh-bad") || strings.Contains(err.Error(), "expired-access") {
			t.Fatalf("refresh error leaks token: %v", err)
		}
	})

	t.Run("guilds unauthorized", func(t *testing.T) {
		user := createDiscordTestUser(t, db)
		createDiscordTestAccount(t, db, user.ID, "valid-access", "", nil)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/channels/123":
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, discordChannelJSON("123"))
			case "/users/@me/guilds":
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = fmt.Fprint(w, `{"message":"401: Unauthorized"}`)
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(server.Close)
		t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
		t.Setenv("DISCORD_API_BASE_URL", server.URL)
		t.Setenv("DISCORD_BOT_TOKEN", "bot-secret")

		err := validateDiscordChannelAccess(context.Background(), user.ID, "123")
		if err == nil || !strings.Contains(err.Error(), "relink Discord") {
			t.Fatalf("expected guild authorization error, got %v", err)
		}
		if strings.Contains(err.Error(), "valid-access") {
			t.Fatalf("error leaks user token: %v", err)
		}
	})
}

func TestDiscordAccessErrorFormattingDoesNotLeakTokens(t *testing.T) {
	setupDiscordServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "bot-secret echoed"})
	}))
	err := validateDiscordChannelAccess(context.Background(), 1, "123")
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "bot-secret") {
		t.Fatalf("channel lookup error leaks bot token: %v", err)
	}
}

func TestDiscordChannelAccessGuidanceIncludesInstallURL(t *testing.T) {
	t.Setenv("OAUTH_DISCORD_CLIENT_ID", "discord-install-client")
	t.Setenv("OAUTH_DISCORD_CLIENT_SECRET", "discord-install-secret")

	cases := []struct {
		name       string
		status     int
		body       string
		wantPhrase string
	}{
		{
			name:       "missing permission",
			status:     http.StatusForbidden,
			body:       `{"code":50013,"message":"Missing Permissions bot-secret"}`,
			wantPhrase: "bot lacks permission",
		},
		{
			name:       "unknown channel",
			status:     http.StatusNotFound,
			body:       `{"code":10003,"message":"Unknown Channel bot-secret"}`,
			wantPhrase: "not found",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupDiscordServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, tc.body)
			}))

			err := validateDiscordChannelAccess(context.Background(), 1, "123")
			if err == nil {
				t.Fatal("expected error")
			}
			message := err.Error()
			for _, want := range []string{
				tc.wantPhrase,
				"invite the bot",
				"View Channel",
				"Send Messages",
				"Read Message History",
				"Add Reactions",
				"https://discord.com/oauth2/authorize?",
				"client_id=discord-install-client",
				"permissions=68672",
				"scope=bot",
			} {
				if !strings.Contains(message, want) {
					t.Errorf("error %q missing %q", message, want)
				}
			}
			if strings.Contains(message, "discord-install-secret") ||
				strings.Contains(message, "bot-secret") ||
				strings.Contains(message, "client_secret") {
				t.Fatalf("error leaks a secret: %s", message)
			}
			if runes := []rune(message); len(runes) > discordChannelLookupErrorLimit+1 {
				t.Fatalf("error is not bounded: %d runes: %s", len(runes), message)
			}
		})
	}

	t.Run("install URL omitted when provider is not configured", func(t *testing.T) {
		t.Setenv("OAUTH_DISCORD_CLIENT_ID", "")
		t.Setenv("OAUTH_DISCORD_CLIENT_SECRET", "")
		setupDiscordServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `{"code":50013,"message":"Missing Permissions"}`)
		}))

		err := validateDiscordChannelAccess(context.Background(), 1, "123")
		if err == nil {
			t.Fatal("expected error")
		}
		message := err.Error()
		if !strings.Contains(message, "invite the bot") {
			t.Errorf("error %q missing invite guidance", message)
		}
		if strings.Contains(message, "oauth2/authorize") || strings.Contains(message, "client_id=") {
			t.Errorf("error with unconfigured provider includes install URL: %s", message)
		}
		if strings.Contains(message, "bot-secret") {
			t.Fatalf("error leaks bot token: %s", message)
		}
	})
}
