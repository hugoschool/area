package routes

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"

	"github.com/hugoschool/area/backend/identity"
	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/oauth"
	"github.com/hugoschool/area/backend/oidc"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/workflow"
)

func signedAuthStateRaw(providerID, raw, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(authStateMACContext + providerID + ":" + raw))
	return raw + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func TestAuthStateSigningAndParsingBranches(t *testing.T) {
	if _, err := signAuthState("github", authStatePayload{}, ""); err == nil {
		t.Fatal("expected empty secret signing error")
	}
	if random, err := newAuthRandom(); err != nil || random == "" {
		t.Fatalf("newAuthRandom = %q err=%v", random, err)
	}
	payload := authStatePayload{
		Intent: authIntentLogin, UserID: 7, State: "state", Nonce: "nonce", Verifier: "verifier",
		ExpiresAt: time.Now().Add(time.Minute).Unix(),
	}
	encoded, err := signAuthState("github", payload, "secret")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parseAuthState("github", encoded, "secret")
	if err != nil || parsed.UserID != 7 || parsed.State != "state" || parsed.Verifier != "verifier" {
		t.Fatalf("parsed state = %+v err=%v", parsed, err)
	}
	for _, value := range []string{"", "one", "a.b.c"} {
		if _, err := parseAuthState("github", value, "secret"); err == nil {
			t.Fatalf("expected invalid state error for %q", value)
		}
	}
	if _, err := parseAuthState("github", "a.b", ""); err == nil {
		t.Fatal("expected missing secret parse error")
	}
	if _, err := parseAuthState("github", "a.%%%", "secret"); err == nil {
		t.Fatal("expected invalid signature encoding error")
	}
	if _, err := parseAuthState("github", strings.Replace(encoded, ".", ".x", 1), "secret"); err == nil {
		t.Fatal("expected invalid signature error")
	}
	invalidEncoding := signedAuthStateRaw("github", "%%%", "secret")
	if _, err := parseAuthState("github", invalidEncoding, "secret"); err == nil {
		t.Fatal("expected invalid encoding error")
	}
	invalidJSON := base64.RawURLEncoding.EncodeToString([]byte("not-json"))
	if _, err := parseAuthState("github", signedAuthStateRaw("github", invalidJSON, "secret"), "secret"); err == nil {
		t.Fatal("expected invalid payload JSON error")
	}
	missingFields, _ := json.Marshal(authStatePayload{State: "only-state"})
	if _, err := parseAuthState("github", signedAuthStateRaw("github", base64.RawURLEncoding.EncodeToString(missingFields), "secret"), "secret"); err == nil {
		t.Fatal("expected incomplete state error")
	}
	expired := payload
	expired.ExpiresAt = time.Now().Add(-time.Minute).Unix()
	expiredToken, err := signAuthState("github", expired, "secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseAuthState("github", expiredToken, "secret"); err == nil {
		t.Fatal("expected expired state error")
	}
	if got := authStateCookieName("my-provider.v1"); got == "" || strings.ContainsAny(got, "-.") {
		t.Fatalf("authStateCookieName = %q", got)
	}
}

type extraLoginFetcher struct {
	profile oauth.Profile
	err     error
}

func (f extraLoginFetcher) Fetch(context.Context, *oauth2.Token) (oauth.Profile, error) {
	return f.profile, f.err
}

func TestLoginProviderHelpers(t *testing.T) {
	ctx := context.Background()
	if (&loginProviderError{status: 400, message: "bad"}).Error() != "bad" {
		t.Fatal("loginProviderError message mismatch")
	}
	unconfiguredOIDC := oidc.NewClient(oidc.Config{})
	oidcProvider := oidcLoginProvider{client: unconfiguredOIDC}
	if _, err := oidcProvider.AuthURL(ctx, "https://cb", "state", "nonce", "verifier"); err == nil {
		t.Fatal("expected unconfigured OIDC AuthURL error")
	}
	if _, err := oidcProvider.Exchange(ctx, "https://cb", "code", "verifier", "nonce"); err == nil {
		t.Fatal("expected unconfigured OIDC Exchange error")
	}
	// Configured client against an unreachable issuer hits discovery failure.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	brokenOIDC := oidc.NewClient(oidc.Config{
		ProviderID: "broken", IssuerURL: "http://127.0.0.1:1", ClientID: "id", ClientSecret: "secret",
	})
	brokenProvider := oidcLoginProvider{client: brokenOIDC}
	if _, err := brokenProvider.AuthURL(canceled, "https://cb", "state", "nonce", "verifier"); err == nil {
		t.Fatal("expected OIDC discovery error")
	}
	if _, err := brokenProvider.Exchange(canceled, "https://cb", "code", "verifier", "nonce"); err == nil {
		t.Fatal("expected OIDC exchange error")
	}

	validProvider := providers.Provider{
		ID: "p", Name: "P", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID: "id", ClientSecret: "secret",
			AuthURL: "https://example.com/auth", TokenURL: "https://example.com/token",
			Scopes:          []string{"openid"},
			LoginAuthParams: map[string]string{"access_type": "offline"},
		},
	}
	noFetcher := oauth2LoginProvider{provider: validProvider}
	if _, err := noFetcher.AuthURL(ctx, "https://cb", "state", "", "verifier"); err == nil {
		t.Fatal("expected missing fetcher AuthURL error")
	}
	if _, err := noFetcher.Exchange(ctx, "https://cb", "code", "verifier", ""); err == nil {
		t.Fatal("expected missing fetcher Exchange error")
	}
	unconfigured := oauth2LoginProvider{
		provider: providers.Provider{ID: "p", Name: "P", Auth: providers.AuthOAuth2, OAuth2: &providers.OAuth2Config{}},
		fetcher:  extraLoginFetcher{},
	}
	if _, err := unconfigured.AuthURL(ctx, "https://cb", "state", "", "verifier"); err == nil {
		t.Fatal("expected unconfigured provider AuthURL error")
	}
	if _, err := unconfigured.Exchange(ctx, "https://cb", "code", "verifier", ""); err == nil {
		t.Fatal("expected unconfigured provider Exchange error")
	}
	badURL := oauth2LoginProvider{
		provider: providers.Provider{ID: "p", Name: "P", Auth: providers.AuthOAuth2, OAuth2: &providers.OAuth2Config{
			ClientID: "id", ClientSecret: "secret", AuthURL: "https://example.com/auth", TokenURL: "http://127.0.0.1:1/token",
		}},
		fetcher: extraLoginFetcher{},
	}
	if _, err := badURL.Exchange(ctx, "https://cb", "code", "verifier", ""); err == nil {
		t.Fatal("expected token exchange error")
	}
	authURL, err := oauth2LoginProvider{provider: validProvider, fetcher: extraLoginFetcher{}}.AuthURL(ctx, "https://cb", "state", "", "verifier")
	if err != nil || !strings.Contains(authURL, "access_type=offline") || !strings.Contains(authURL, "code_challenge") {
		t.Fatalf("auth URL = %q err=%v", authURL, err)
	}
	// Successful exchange and profile failure.
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"tok","token_type":"Bearer"}`))
	}))
	defer tokenServer.Close()
	okProvider := providers.Provider{
		ID: "p", Name: "P", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID: "id", ClientSecret: "secret",
			AuthURL: "https://example.com/auth", TokenURL: tokenServer.URL,
		},
	}
	result, err := (oauth2LoginProvider{provider: okProvider, fetcher: extraLoginFetcher{profile: oauth.Profile{ID: "u1", Username: "user"}}}).Exchange(ctx, "https://cb", "code", "verifier", "")
	if err != nil || result.Profile.ID != "u1" || result.ProviderToken == nil {
		t.Fatalf("exchange result = %+v err=%v", result, err)
	}
	if _, err := (oauth2LoginProvider{provider: okProvider, fetcher: extraLoginFetcher{err: errors.New("profile failed")}}).Exchange(ctx, "https://cb", "code", "verifier", ""); err == nil {
		t.Fatal("expected profile fetch error")
	}

	registry := loginProviderRegistry{listed: []loginProvider{
		oauth2LoginProvider{provider: validProvider},
		oidcLoginProvider{client: oidc.NewClient(oidc.Config{ProviderID: "oidc-id"})},
	}}
	if got := registry.defaultOIDCID(); got != "oidc-id" {
		t.Fatalf("defaultOIDCID = %q", got)
	}
	if got := (loginProviderRegistry{}).defaultOIDCID(); got != "" {
		t.Fatalf("empty defaultOIDCID = %q", got)
	}
}

func TestRouteErrorMappingHelpers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	run := func(fn func(*gin.Context)) int {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		fn(c)
		return w.Code
	}
	if code := run(func(c *gin.Context) { writeWorkflowError(c, workflow.ValidationErrorf("bad")) }); code != http.StatusBadRequest {
		t.Fatalf("validation workflow error = %d", code)
	}
	if code := run(func(c *gin.Context) { writeWorkflowError(c, workflow.ErrDisabled) }); code != http.StatusConflict {
		t.Fatalf("disabled workflow error = %d", code)
	}
	if code := run(func(c *gin.Context) { writeWorkflowError(c, workflow.ErrServiceDisabled) }); code != http.StatusConflict {
		t.Fatalf("service disabled error = %d", code)
	}
	if code := run(func(c *gin.Context) { writeWorkflowError(c, workflow.ErrUserDisabled) }); code != http.StatusConflict {
		t.Fatalf("user disabled error = %d", code)
	}
	if code := run(func(c *gin.Context) { writeRunError(c, workflow.ErrNotFound) }); code != http.StatusNotFound {
		t.Fatalf("run not found = %d", code)
	}
	if code := run(func(c *gin.Context) { writeProviderWebhookError(c, workflow.ErrInvalidSignature) }); code != http.StatusUnauthorized {
		t.Fatalf("invalid signature = %d", code)
	}
	if code := run(func(c *gin.Context) { writeProviderWebhookError(c, workflow.ErrInvalidPayload) }); code != http.StatusBadRequest {
		t.Fatalf("invalid payload = %d", code)
	}
	if code := run(func(c *gin.Context) { writeProviderWebhookError(c, workflow.ErrNotFound) }); code != http.StatusNotFound {
		t.Fatalf("provider webhook not found = %d", code)
	}
	if code := run(func(c *gin.Context) { writeProviderWebhookError(c, workflow.ValidationErrorf("bad")) }); code != http.StatusBadRequest {
		t.Fatalf("provider webhook validation = %d", code)
	}
	if code := run(func(c *gin.Context) {
		writeLoginProviderError(c, newLoginProviderError(http.StatusConflict, "conflict"))
	}); code != http.StatusConflict {
		t.Fatalf("login provider error = %d", code)
	}
	if code := run(func(c *gin.Context) { writeLoginProviderError(c, errors.New("other")) }); code != http.StatusInternalServerError {
		t.Fatalf("login provider generic = %d", code)
	}
	if code := run(func(c *gin.Context) { writeOAuthConfigError(c, providers.ErrNotConfigured) }); code != http.StatusServiceUnavailable {
		t.Fatalf("oauth config error = %d", code)
	}
	if code := run(func(c *gin.Context) { writeOAuthConfigError(c, errors.New("other")) }); code != http.StatusInternalServerError {
		t.Fatalf("oauth config generic = %d", code)
	}
	for _, err := range []error{
		errExternalProviderDisabled, errExternalAccountDisabled, identity.ErrIdentityLinked,
		oauth.ErrAccountLinked, identity.ErrProviderAlreadyLinked, oauth.ErrProviderAlreadyLinked,
		identity.ErrInvalidProfile, oauth.ErrInvalidProfile, errors.New("other"),
	} {
		if code := run(func(c *gin.Context) { writeExternalLinkError(c, err) }); code == 0 {
			t.Fatalf("external link error status zero for %v", err)
		}
	}
	for _, err := range []error{
		errExternalAccountDisabled, identity.ErrInvalidProfile, oauth.ErrInvalidProfile, errors.New("other"),
	} {
		if code := run(func(c *gin.Context) { writeExternalLoginError(c, err) }); code == 0 {
			t.Fatalf("external login error status zero for %v", err)
		}
	}
	for _, err := range []error{
		oauth.ErrAccountLinked, oauth.ErrProviderAlreadyLinked, oauth.ErrInvalidProfile, errors.New("other"),
	} {
		if code := run(func(c *gin.Context) { writeOAuthLinkError(c, err) }); code == 0 {
			t.Fatalf("oauth link error status zero for %v", err)
		}
	}
	if code := run(writeInternalError); code != http.StatusInternalServerError {
		t.Fatalf("internal error = %d", code)
	}
	if user, ok := currentUser(func() *gin.Context {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("user", models.User{ID: 3})
		return c
	}()); !ok || user.ID != 3 {
		t.Fatal("currentUser failed for valid user")
	}
	// Wrong type stored under user key.
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("user", "wrong")
	if _, ok := currentUser(c); ok {
		t.Fatal("expected wrong user type to fail")
	}
}
