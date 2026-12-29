package routes_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/hugoschool/area/backend/models"
)

func TestMeRequiresBearerToken(t *testing.T) {
	setup(t)
	r := newRouter()

	cases := []struct {
		name   string
		header string
	}{
		{"missing header", ""},
		{"wrong scheme", "Basic dXNlcjpwYXNz"},
		{"garbage token", "Bearer not-a-jwt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/users/me", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusUnauthorized {
				t.Errorf("expected %d, got %d: %s", http.StatusUnauthorized, w.Code, w.Body.String())
			}
		})
	}
}

func TestMeExpiredToken(t *testing.T) {
	setup(t)
	r := newRouter()

	claims := jwt.RegisteredClaims{
		Subject:   "123456",
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Minute)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("test-secret"))
	if err != nil {
		t.Fatalf("signing token: %v", err)
	}

	w := doRequest(r, http.MethodGet, "/users/me", signed, nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected %d, got %d: %s", http.StatusUnauthorized, w.Code, w.Body.String())
	}
}

func TestMeWrongSignature(t *testing.T) {
	setup(t)
	r := newRouter()

	claims := jwt.RegisteredClaims{
		Subject:   "123456",
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("other-secret"))
	if err != nil {
		t.Fatalf("signing token: %v", err)
	}

	w := doRequest(r, http.MethodGet, "/users/me", signed, nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected %d, got %d: %s", http.StatusUnauthorized, w.Code, w.Body.String())
	}
}

func TestMeDeletedUser(t *testing.T) {
	setup(t)
	r := newRouter()
	name := testUsername(t)
	token := register(t, r, name)

	var user models.User
	if err := testDB(t).Where("username = ?", name).First(&user).Error; err != nil {
		t.Fatalf("loading user: %v", err)
	}
	if err := testDB(t).Delete(&user).Error; err != nil {
		t.Fatalf("deleting user: %v", err)
	}

	w := doRequest(r, http.MethodGet, "/users/me", token, nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected %d, got %d: %s", http.StatusUnauthorized, w.Code, w.Body.String())
	}
}

func TestUserProvidersRequiresBearerToken(t *testing.T) {
	setup(t)
	r := newRouter()

	w := doRequest(r, http.MethodGet, "/users/me/providers", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected %d, got %d: %s", http.StatusUnauthorized, w.Code, w.Body.String())
	}
}

func TestUserProvidersListsOnlyCurrentUserLinks(t *testing.T) {
	setup(t)
	r := newRouter()

	token, userID := registerLocalUser(t)
	_, otherUserID := registerLocalUser(t)

	userProviderID := testUsername(t)
	otherProviderID := testUsername(t)
	accounts := []models.OAuthAccount{
		{
			UserID: userID, Provider: "github", ProviderUserID: userProviderID,
			Username: "octocat", Email: "octo@example.com",
			AccessToken: "secret-access-token", RefreshToken: "secret-refresh-token", TokenType: "bearer",
		},
		{UserID: otherUserID, Provider: "github", ProviderUserID: otherProviderID},
	}
	if err := testDB(t).Create(&accounts).Error; err != nil {
		t.Fatalf("creating oauth accounts: %v", err)
	}

	w := doRequest(r, http.MethodGet, "/users/me/providers", token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if body := w.Body.String(); strings.Contains(body, "secret-access-token") || strings.Contains(body, "secret-refresh-token") {
		t.Errorf("linked providers response leaks tokens: %s", body)
	}

	var res struct {
		Providers []struct {
			ID             string `json:"id"`
			Name           string `json:"name"`
			ProviderUserID string `json:"provider_user_id"`
			Username       string `json:"username"`
			Email          string `json:"email"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("invalid response body %q: %v", w.Body.String(), err)
	}
	if len(res.Providers) != 1 {
		t.Fatalf("expected 1 linked provider, got %d: %s", len(res.Providers), w.Body.String())
	}
	provider := res.Providers[0]
	if provider.ID != "github" || provider.Name != "GitHub" || provider.ProviderUserID != userProviderID {
		t.Errorf("unexpected linked provider: %+v", provider)
	}
	if provider.Username != "octocat" || provider.Email != "octo@example.com" {
		t.Errorf("unexpected linked provider profile: %+v", provider)
	}
}

func TestUserProvidersFallsBackToLoginIdentityMetadata(t *testing.T) {
	setup(t)
	r := newRouter()

	token, userID := registerLocalUser(t)
	providerUserID := testUsername(t)
	account := models.OAuthAccount{
		UserID: userID, Provider: "google", ProviderUserID: providerUserID,
	}
	if err := testDB(t).Create(&account).Error; err != nil {
		t.Fatalf("creating oauth account: %v", err)
	}
	identity := models.UserIdentity{
		UserID: userID, Provider: "google", Subject: providerUserID,
		Issuer: "google", Username: "Ada Lovelace", Email: "ada@example.com",
	}
	if err := testDB(t).Create(&identity).Error; err != nil {
		t.Fatalf("creating identity: %v", err)
	}

	w := doRequest(r, http.MethodGet, "/users/me/providers", token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var res struct {
		Providers []struct {
			ID       string `json:"id"`
			Username string `json:"username"`
			Email    string `json:"email"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("invalid response body %q: %v", w.Body.String(), err)
	}
	if len(res.Providers) != 1 {
		t.Fatalf("expected 1 linked provider, got %d: %s", len(res.Providers), w.Body.String())
	}
	if res.Providers[0].Username != "Ada Lovelace" || res.Providers[0].Email != "ada@example.com" {
		t.Errorf("unexpected identity fallback: %+v", res.Providers[0])
	}
}

func TestUserProvidersReturnsEmptyArray(t *testing.T) {
	setup(t)
	r := newRouter()
	token := register(t, r, testUsername(t))

	w := doRequest(r, http.MethodGet, "/users/me/providers", token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var res struct {
		Providers []json.RawMessage `json:"providers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("invalid response body %q: %v", w.Body.String(), err)
	}
	if res.Providers == nil {
		t.Errorf("providers should be an empty array, not null: %s", w.Body.String())
	}
	if len(res.Providers) != 0 {
		t.Errorf("expected no linked providers, got %s", w.Body.String())
	}
}

func TestUserProviderUnlinkRequiresBearerToken(t *testing.T) {
	setup(t)
	r := newRouter()

	w := doRequest(r, http.MethodDelete, "/users/me/providers/github", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected %d, got %d: %s", http.StatusUnauthorized, w.Code, w.Body.String())
	}
}

func TestUserProviderUnlinkRemovesOnlyCurrentUserLink(t *testing.T) {
	setup(t)
	r := newRouter()

	token, userID := registerLocalUser(t)
	_, otherUserID := registerLocalUser(t)

	accounts := []models.OAuthAccount{
		{UserID: userID, Provider: "github", ProviderUserID: testUsername(t)},
		{UserID: userID, Provider: "discord", ProviderUserID: testUsername(t)},
		{UserID: otherUserID, Provider: "github", ProviderUserID: testUsername(t)},
	}
	if err := testDB(t).Create(&accounts).Error; err != nil {
		t.Fatalf("creating oauth accounts: %v", err)
	}

	w := doRequest(r, http.MethodDelete, "/users/me/providers/github", token, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("expected %d, got %d: %s", http.StatusNoContent, w.Code, w.Body.String())
	}

	var remaining []models.OAuthAccount
	if err := testDB(t).Where("user_id = ?", userID).Order("provider").Find(&remaining).Error; err != nil {
		t.Fatalf("loading oauth accounts: %v", err)
	}
	if len(remaining) != 1 || remaining[0].Provider != "discord" {
		t.Errorf("unexpected remaining accounts: %+v", remaining)
	}

	var otherUserLinks int64
	if err := testDB(t).Model(&models.OAuthAccount{}).
		Where("user_id = ? AND provider = ?", otherUserID, "github").
		Count(&otherUserLinks).Error; err != nil {
		t.Fatalf("counting other user's accounts: %v", err)
	}
	if otherUserLinks != 1 {
		t.Errorf("expected other user's github link to remain, got %d", otherUserLinks)
	}
}

func TestUserProviderUnlinkNotLinked(t *testing.T) {
	setup(t)
	r := newRouter()
	token := register(t, r, testUsername(t))

	w := doRequest(r, http.MethodDelete, "/users/me/providers/github", token, nil)
	if w.Code != http.StatusNotFound {
		t.Errorf("expected %d, got %d: %s", http.StatusNotFound, w.Code, w.Body.String())
	}
}
