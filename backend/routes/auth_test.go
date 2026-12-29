package routes_test

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/config"
	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/internal/testdb"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/routes"
	"github.com/hugoschool/area/backend/workflow"
)

const testPassword = "correct horse battery staple"

var (
	connectOnce  sync.Once
	connectErr   error
	testDatabase *gorm.DB
)

// setup sets the test environment and connects to the database pointed at by
// TEST_DATABASE_URL. The variable is read from the environment first and from
// the repository .env as a fallback. Tests fail when neither provides it.
func setup(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", "test-secret")

	// godotenv.Load keeps variables that are already exported in the environment.
	if err := godotenv.Load("../.env"); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("load .env: %v", err)
	}

	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL not set")
	}
	connectOnce.Do(func() {
		cfg := config.Load(os.Getenv)
		testDatabase, connectErr = database.Connect(url, cfg.Database.Options())
	})
	if connectErr != nil {
		t.Fatalf("test database: %v", connectErr)
	}
	testdb.Track(t, testDatabase)
}

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	if testDatabase == nil {
		t.Fatal("test database is not initialized; call setup first")
	}
	return testDatabase
}

func testConfig() config.Config {
	return config.Load(os.Getenv)
}

func testRegistry(cfg config.Config) *providers.Registry {
	registry, err := providers.Load(cfg.OAuthProviders)
	if err != nil {
		panic(err)
	}
	return registry
}

func newTestWorkflowService(t *testing.T, sync bool) *workflow.Service {
	t.Helper()
	cfg := testConfig()
	registry := testRegistry(cfg)
	return routes.NewWorkflowService(testDB(t), registry, cfg, sync)
}

func newRouter() *gin.Engine {
	cfg := testConfig()
	registry := testRegistry(cfg)
	service := routes.NewWorkflowService(testDatabase, registry, cfg, false)
	r := gin.New()
	routes.RegisterRoutes(r, routes.Dependencies{
		DB:        testDatabase,
		Config:    cfg,
		Registry:  registry,
		Workflows: service,
	})
	return r
}

// Returns a unique username in this format: TestName_randomsuffix
func testUsername(t *testing.T) string {
	t.Helper()
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("generating username suffix: %v", err)
	}
	return fmt.Sprintf("%s_%x", strings.ReplaceAll(t.Name(), "/", "_"), b)
}

func doRequest(r http.Handler, method, path, token string, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func doJSON(r http.Handler, method, path, token string, payload any) *httptest.ResponseRecorder {
	data, _ := json.Marshal(payload)
	return doRequest(r, method, path, token, bytes.NewReader(data))
}

// register creates a user and asserts it succeeded, returning the token.
func register(t *testing.T, r http.Handler, name string) string {
	t.Helper()
	w := doJSON(r, http.MethodPost, "/register", "", map[string]string{
		"username": name,
		"password": testPassword,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("register %q: expected %d, got %d: %s", name, http.StatusCreated, w.Code, w.Body.String())
	}
	var res struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Token == "" {
		t.Fatalf("register %q: invalid response body %q: %v", name, w.Body.String(), err)
	}
	return res.Token
}

func login(r http.Handler, name, password string) *httptest.ResponseRecorder {
	return doJSON(r, http.MethodPost, "/login", "", map[string]string{
		"username": name,
		"password": password,
	})
}

func TestRegisterReturnsToken(t *testing.T) {
	setup(t)
	r := newRouter()
	name := testUsername(t)

	token := register(t, r, name)

	w := doRequest(r, http.MethodGet, "/users/me", token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("me: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var me struct {
		ID        int64     `json:"id"`
		Username  string    `json:"username"`
		CreatedAt time.Time `json:"created_at"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil {
		t.Fatalf("me: invalid response body %q: %v", w.Body.String(), err)
	}
	if me.Username != name {
		t.Errorf("me: expected username %q, got %q", name, me.Username)
	}
	if me.ID == 0 {
		t.Errorf("me: expected a non-zero id, got %d", me.ID)
	}
	if me.CreatedAt.IsZero() {
		t.Error("me: expected a non-zero created_at")
	}
}

func TestRegisterDuplicateUsername(t *testing.T) {
	setup(t)
	r := newRouter()
	name := testUsername(t)
	register(t, r, name)

	w := doJSON(r, http.MethodPost, "/register", "", map[string]string{
		"username": name,
		"password": testPassword,
	})
	if w.Code != http.StatusConflict {
		t.Errorf("expected %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}
}

func TestRegisterValidation(t *testing.T) {
	setup(t)
	r := newRouter()

	cases := []struct {
		name string
		body string
	}{
		{"missing username", `{"password": "secret"}`},
		{"missing password", `{"username": "username"}`},
		{"empty body", `{}`},
		{"malformed json", `{"username": `},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doRequest(r, http.MethodPost, "/register", "", strings.NewReader(tc.body))
			if w.Code != http.StatusBadRequest {
				t.Errorf("expected %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
			}
		})
	}
}

func TestLogin(t *testing.T) {
	setup(t)
	r := newRouter()
	name := testUsername(t)
	register(t, r, name)

	w := login(r, name, testPassword)
	if w.Code != http.StatusOK {
		t.Fatalf("login: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var res struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Token == "" {
		t.Fatalf("login: invalid response body %q: %v", w.Body.String(), err)
	}

	w = doRequest(r, http.MethodGet, "/users/me", res.Token, nil)
	if w.Code != http.StatusOK {
		t.Errorf("me: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
}

func TestLoginWrongPassword(t *testing.T) {
	setup(t)
	r := newRouter()
	name := testUsername(t)
	register(t, r, name)

	w := login(r, name, "wrong password")
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected %d, got %d: %s", http.StatusUnauthorized, w.Code, w.Body.String())
	}
}

func TestLoginUnknownUser(t *testing.T) {
	setup(t)
	r := newRouter()

	w := login(r, testUsername(t), testPassword)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected %d, got %d: %s", http.StatusUnauthorized, w.Code, w.Body.String())
	}
}
