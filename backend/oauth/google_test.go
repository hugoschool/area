package oauth_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"golang.org/x/oauth2"

	"github.com/hugoschool/area/backend/oauth"
)

func TestGoogleFetcherReturnsProfile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/userinfo" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization = %q", got)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"sub":"1234567890","email":"ada@example.com","name":"Ada Lovelace"}`)
	}))
	t.Cleanup(server.Close)

	fetcher := oauth.NewGoogleFetcher(server.URL)
	profile, err := fetcher.Fetch(context.Background(), &oauth2.Token{
		AccessToken: "test-token",
		TokenType:   "Bearer",
	})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if profile.ID != "1234567890" || profile.Username != "Ada Lovelace" || profile.Email != "ada@example.com" {
		t.Errorf("unexpected profile: %+v", profile)
	}
}

func TestGoogleFetcherRejectsProfileWithoutSub(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"email":"ada@example.com","name":"Ada Lovelace"}`)
	}))
	t.Cleanup(server.Close)

	fetcher := oauth.NewGoogleFetcher(server.URL)
	if _, err := fetcher.Fetch(context.Background(), &oauth2.Token{AccessToken: "test-token"}); err == nil {
		t.Fatal("expected an error for a profile without a sub")
	}
}

func TestGoogleFetcherRejectsUnauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "invalid token", http.StatusUnauthorized)
	}))
	t.Cleanup(server.Close)

	fetcher := oauth.NewGoogleFetcher(server.URL)
	if _, err := fetcher.Fetch(context.Background(), &oauth2.Token{AccessToken: "test-token"}); err == nil {
		t.Fatal("expected an error for a 401 response")
	}
}
