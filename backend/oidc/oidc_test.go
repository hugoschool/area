package oidc_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/hugoschool/area/backend/oidc"
)

type testIDP struct {
	server     *httptest.Server
	privateKey *rsa.PrivateKey
	kid        string
	issuer     string
	nonce      string
	audience   string
	userinfo   map[string]any
}

func newTestIDP(t *testing.T) *testIDP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	idp := &testIDP{
		privateKey: key,
		kid:        "test-key",
		audience:   "client-id",
		userinfo: map[string]any{
			"sub":                "user-123",
			"email":              "ada@example.com",
			"name":               "Ada Lovelace",
			"preferred_username": "ada",
		},
	}
	idp.server = httptest.NewServer(http.HandlerFunc(idp.serveHTTP))
	t.Cleanup(idp.server.Close)
	idp.issuer = idp.server.URL
	return idp
}

func (idp *testIDP) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		writeJSON(w, map[string]any{
			"issuer":                 idp.issuer,
			"authorization_endpoint": idp.issuer + "/authorize",
			"token_endpoint":         idp.issuer + "/token",
			"userinfo_endpoint":      idp.issuer + "/userinfo",
			"jwks_uri":               idp.issuer + "/jwks",
		})
	case "/jwks":
		n := base64.RawURLEncoding.EncodeToString(idp.privateKey.PublicKey.N.Bytes())
		e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(idp.privateKey.PublicKey.E)).Bytes())
		writeJSON(w, map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA", "kid": idp.kid, "use": "sig", "alg": "RS256", "n": n, "e": e,
			}},
		})
	case "/token":
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if r.Form.Get("code") != "test-code" {
			http.Error(w, "bad code", http.StatusBadRequest)
			return
		}
		if r.Form.Get("code_verifier") == "" {
			http.Error(w, "missing verifier", http.StatusBadRequest)
			return
		}
		now := time.Now()
		claims := jwt.MapClaims{
			"iss":                idp.issuer,
			"sub":                "user-123",
			"aud":                idp.audience,
			"iat":                now.Add(-time.Minute).Unix(),
			"exp":                now.Add(time.Hour).Unix(),
			"nonce":              idp.nonce,
			"email":              "id-token@example.com",
			"name":               "ID Token Name",
			"preferred_username": "id-token-user",
		}
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		token.Header["kid"] = idp.kid
		signed, err := token.SignedString(idp.privateKey)
		if err != nil {
			http.Error(w, "signing failed", http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{
			"access_token": "access-token",
			"token_type":   "Bearer",
			"expires_in":   3600,
			"id_token":     signed,
		})
	case "/userinfo":
		if got := r.Header.Get("Authorization"); got != "Bearer access-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		writeJSON(w, idp.userinfo)
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func newClient(idp *testIDP) *oidc.Client {
	return oidc.NewClient(oidc.Config{
		ProviderID:   "oidc",
		Name:         "Test OIDC",
		Description:  "Test provider",
		IssuerURL:    idp.issuer,
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		Scopes:       []string{"openid", "profile", "email"},
	})
}

func TestConfigFromEnv(t *testing.T) {
	values := map[string]string{
		"OIDC_ISSUER_URL":    "https://id.example.com/",
		"OIDC_CLIENT_ID":     "client",
		"OIDC_CLIENT_SECRET": "secret",
		"OIDC_SCOPES":        "profile email",
	}
	config := oidc.ConfigFromEnv(func(key string) string { return values[key] })
	if config.ProviderID != "oidc" || config.Name != "OpenID Connect" {
		t.Errorf("unexpected defaults: %+v", config)
	}
	if config.IssuerURL != "https://id.example.com" {
		t.Errorf("issuer = %q", config.IssuerURL)
	}
	if len(config.Scopes) != 3 || config.Scopes[0] != "openid" {
		t.Errorf("scopes = %v", config.Scopes)
	}
	client := oidc.NewClient(config)
	if !client.Configured() {
		t.Error("expected configured client")
	}
	empty := oidc.Client{}
	if empty.Configured() {
		t.Error("empty client should not be configured")
	}
}

func TestAuthURLAndExchange(t *testing.T) {
	idp := newTestIDP(t)
	idp.nonce = "test-nonce"
	client := newClient(idp)

	authURL, err := client.AuthURL(context.Background(), "http://localhost:8080/auth/providers/oidc/callback", "state-1", "test-nonce", "verifier-1")
	if err != nil {
		t.Fatalf("auth url: %v", err)
	}
	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parse auth url: %v", err)
	}
	query := parsed.Query()
	if parsed.String() == "" || parsed.Host != strings.TrimPrefix(idp.issuer, "http://") {
		t.Errorf("unexpected auth URL: %s", authURL)
	}
	if parsed.Path != "/authorize" {
		t.Errorf("path = %q", parsed.Path)
	}
	expected := map[string]string{
		"client_id":             "client-id",
		"redirect_uri":          "http://localhost:8080/auth/providers/oidc/callback",
		"response_type":         "code",
		"scope":                 "openid profile email",
		"state":                 "state-1",
		"nonce":                 "test-nonce",
		"code_challenge_method": "S256",
	}
	for key, want := range expected {
		if got := query.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if query.Get("code_challenge") == "" {
		t.Error("missing PKCE code_challenge")
	}

	profile, err := client.Exchange(context.Background(), "http://localhost:8080/auth/providers/oidc/callback", "test-code", "verifier-1", "test-nonce")
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if profile.ID != "user-123" || profile.Username != "ada" || profile.Email != "ada@example.com" {
		t.Errorf("unexpected profile: %+v", profile)
	}
}

func TestExchangeRejectsNonceMismatch(t *testing.T) {
	idp := newTestIDP(t)
	idp.nonce = "different-nonce"
	client := newClient(idp)

	if _, err := client.Exchange(context.Background(), "http://localhost/callback", "test-code", "verifier", "expected-nonce"); err == nil {
		t.Fatal("expected nonce validation error")
	}
}

func TestExchangeRejectsUserinfoSubjectMismatch(t *testing.T) {
	idp := newTestIDP(t)
	idp.nonce = "nonce"
	idp.userinfo["sub"] = "someone-else"
	client := newClient(idp)

	if _, err := client.Exchange(context.Background(), "http://localhost/callback", "test-code", "verifier", "nonce"); err == nil {
		t.Fatal("expected userinfo subject validation error")
	}
}

func TestDiscoveryRejectsIssuerMismatch(t *testing.T) {
	idp := newTestIDP(t)
	client := oidc.NewClient(oidc.Config{
		ProviderID:   "oidc",
		IssuerURL:    idp.issuer + "/other",
		ClientID:     "client-id",
		ClientSecret: "secret",
	})
	if _, err := client.AuthURL(context.Background(), "http://localhost/callback", "state", "nonce", "verifier"); err == nil {
		t.Fatal("expected discovery issuer mismatch")
	}
}

func TestUnconfiguredClient(t *testing.T) {
	client := oidc.NewClient(oidc.Config{})
	if client.Configured() {
		t.Fatal("client should not be configured")
	}
	if _, err := client.AuthURL(context.Background(), "http://localhost/callback", "state", "nonce", "verifier"); err == nil {
		t.Fatal("expected not configured error")
	}
}

func TestMetadataEndpointInvalid(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"issuer": "https://example.com"}`)
	}))
	defer server.Close()
	client := oidc.NewClient(oidc.Config{
		ProviderID:   "oidc",
		IssuerURL:    server.URL,
		ClientID:     "client-id",
		ClientSecret: "secret",
	})
	if _, err := client.AuthURL(context.Background(), "http://localhost/callback", "state", "nonce", "verifier"); err == nil {
		t.Fatal("expected invalid metadata error")
	}
}
