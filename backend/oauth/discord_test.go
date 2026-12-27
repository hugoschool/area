package oauth_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/hugoschool/area/backend/oauth"
)

func TestDiscordFetcherReturnsProfile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users/@me" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("Accept = %q", got)
		}
		if got := r.Header.Get("User-Agent"); got != "area-backend" {
			t.Errorf("User-Agent = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"id":"123456789012345678","username":"discord-user","email":"user@example.com"}`)
	}))
	t.Cleanup(server.Close)

	fetcher := oauth.NewDiscordFetcher(server.URL + "/")
	profile, err := fetcher.Fetch(context.Background(), &oauth2.Token{
		AccessToken: "test-token",
		TokenType:   "Bearer",
	})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if profile.ID != "123456789012345678" || profile.Username != "discord-user" || profile.Email != "user@example.com" {
		t.Errorf("unexpected profile: %+v", profile)
	}
}

func TestDiscordFetcherDefaultBaseURLAndTrim(t *testing.T) {
	fetcher := oauth.NewDiscordFetcher("")
	if fetcher.BaseURL != "https://discord.com/api/v10" {
		t.Errorf("default base URL = %q", fetcher.BaseURL)
	}
	trimmed := oauth.NewDiscordFetcher("https://example.com/api/v10/")
	if trimmed.BaseURL != "https://example.com/api/v10" {
		t.Errorf("trimmed base URL = %q", trimmed.BaseURL)
	}
}

func TestDiscordFetcherRejectsInvalidToken(t *testing.T) {
	fetcher := oauth.NewDiscordFetcher("https://example.com/api/v10")
	for name, token := range map[string]*oauth2.Token{
		"nil":     nil,
		"empty":   {},
		"expired": {AccessToken: "token", Expiry: time.Now().Add(-time.Minute)},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := fetcher.Fetch(context.Background(), token); err == nil {
				t.Fatal("expected invalid token error")
			}
		})
	}
}

func TestDiscordFetcherRejectsInvalidProfiles(t *testing.T) {
	cases := map[string]string{
		"missing id":       `{"username":"discord-user"}`,
		"numeric id":       `{"id":123456789012345678,"username":"discord-user"}`,
		"non snowflake id": `{"id":"not-a-snowflake","username":"discord-user"}`,
		"zero id":          `{"id":"0","username":"discord-user"}`,
		"leading zero id":  `{"id":"012345678901234567","username":"discord-user"}`,
		"overflow id":      `{"id":"99999999999999999999","username":"discord-user"}`,
		"missing username": `{"id":"123456789012345678"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, body)
			}))
			t.Cleanup(server.Close)
			fetcher := oauth.NewDiscordFetcher(server.URL)
			if _, err := fetcher.Fetch(context.Background(), &oauth2.Token{AccessToken: "test-token"}); err == nil {
				t.Fatal("expected invalid profile error")
			}
		})
	}
}

func TestDiscordFetcherRejectsProviderError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "invalid token", http.StatusUnauthorized)
	}))
	t.Cleanup(server.Close)

	fetcher := oauth.NewDiscordFetcher(server.URL)
	_, err := fetcher.Fetch(context.Background(), &oauth2.Token{AccessToken: "test-token"})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected 401 error, got %v", err)
	}
	if strings.Contains(err.Error(), "test-token") {
		t.Fatalf("error leaks access token: %v", err)
	}
}

func TestDiscordFetcherRejectsOversizedProfile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"id":"123456789012345678","username":"`+strings.Repeat("a", 1<<20)+`"}`)
	}))
	t.Cleanup(server.Close)

	fetcher := oauth.NewDiscordFetcher(server.URL)
	if _, err := fetcher.Fetch(context.Background(), &oauth2.Token{AccessToken: "test-token"}); err == nil ||
		!strings.Contains(err.Error(), "size limit") {
		t.Fatalf("expected size limit error, got %v", err)
	}
}

func TestDiscordFetcherHonorsContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fetcher := oauth.NewDiscordFetcher(server.URL)
	if _, err := fetcher.Fetch(ctx, &oauth2.Token{AccessToken: "test-token"}); err == nil {
		t.Fatal("expected cancelled context error")
	}
}
