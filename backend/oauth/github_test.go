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

func TestGitHubFetcherReturnsProfile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("Accept = %q", got)
		}
		if got := r.Header.Get("User-Agent"); got != "area-backend" {
			t.Errorf("User-Agent = %q", got)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"id":42,"login":"octocat","name":"The Octocat","email":"octocat@example.com"}`)
	}))
	t.Cleanup(server.Close)

	fetcher := oauth.NewGitHubFetcher(server.URL)
	profile, err := fetcher.Fetch(context.Background(), &oauth2.Token{
		AccessToken: "test-token",
		TokenType:   "bearer",
	})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if profile.ID != "42" || profile.Username != "octocat" || profile.Email != "octocat@example.com" {
		t.Errorf("unexpected profile: %+v", profile)
	}
}

func TestGitHubFetcherRejectsInvalidProfile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"login":"octocat"}`)
	}))
	t.Cleanup(server.Close)

	fetcher := oauth.NewGitHubFetcher(server.URL)
	if _, err := fetcher.Fetch(context.Background(), &oauth2.Token{AccessToken: "test-token"}); err == nil {
		t.Fatal("expected an error for a profile without an id")
	}
}

func TestGitHubFetcherRejectsProviderError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusForbidden)
	}))
	t.Cleanup(server.Close)

	fetcher := oauth.NewGitHubFetcher(server.URL)
	if _, err := fetcher.Fetch(context.Background(), &oauth2.Token{AccessToken: "test-token"}); err == nil {
		t.Fatal("expected an error for a non-200 response")
	}
}
