package routes_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/routes"
)

func TestProvidersHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)

	registry := providers.NewRegistry()
	if err := registry.Register(providers.Provider{
		ID:          "acme",
		Name:        "Acme",
		Description: "An OAuth 2.0 provider",
		Auth:        providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID:     "client-id",
			ClientSecret: "client-secret",
			AuthURL:      "https://acme.example/authorize",
			TokenURL:     "https://acme.example/token",
			Scopes:       []string{"read", "write"},
			Install: &providers.InstallConfig{
				Scopes:     []string{"bot"},
				AuthParams: map[string]string{"permissions": "8"},
			},
		},
	}); err != nil {
		t.Fatalf("register provider: %v", err)
	}
	if err := registry.Register(providers.Provider{
		ID:   "hook",
		Name: "Hook",
		Auth: providers.AuthNone,
	}); err != nil {
		t.Fatalf("register provider: %v", err)
	}

	router := gin.New()
	router.GET("/providers", routes.ProvidersHandler(registry))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/providers", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var res struct {
		Providers []struct {
			ID          string   `json:"id"`
			Auth        string   `json:"auth"`
			Configured  bool     `json:"configured"`
			Installable bool     `json:"installable"`
			Scopes      []string `json:"scopes"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("invalid response body %q: %v", w.Body.String(), err)
	}
	if len(res.Providers) != 2 {
		t.Fatalf("expected 2 providers, got %d: %s", len(res.Providers), w.Body.String())
	}
	if res.Providers[0].ID != "acme" || res.Providers[0].Auth != "oauth2" || !res.Providers[0].Configured || !res.Providers[0].Installable {
		t.Errorf("unexpected first provider: %+v", res.Providers[0])
	}
	if len(res.Providers[0].Scopes) != 2 {
		t.Errorf("expected 2 scopes, got %v", res.Providers[0].Scopes)
	}
	if res.Providers[1].ID != "hook" || res.Providers[1].Auth != "none" || !res.Providers[1].Configured || res.Providers[1].Installable {
		t.Errorf("unexpected second provider: %+v", res.Providers[1])
	}

	body := w.Body.String()
	if strings.Contains(body, "client-id") || strings.Contains(body, "client-secret") {
		t.Errorf("provider response leaks OAuth credentials: %s", body)
	}
}
