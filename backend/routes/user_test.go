package routes_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/hugoschool/area/backend/database"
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
	if err := database.DB().Where("username = ?", name).First(&user).Error; err != nil {
		t.Fatalf("loading user: %v", err)
	}
	if err := database.DB().Delete(&user).Error; err != nil {
		t.Fatalf("deleting user: %v", err)
	}

	w := doRequest(r, http.MethodGet, "/users/me", token, nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected %d, got %d: %s", http.StatusUnauthorized, w.Code, w.Body.String())
	}
}
