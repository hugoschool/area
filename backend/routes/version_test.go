package routes_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/buildinfo"
	"github.com/hugoschool/area/backend/routes"
)

func TestVersionHandlerReportsDeployedReleaseAndCommit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousCommit := buildinfo.Commit
	t.Cleanup(func() {
		buildinfo.Commit = previousCommit
	})
	buildinfo.Commit = "3ef841fd4a3ec540f4644c2eba42098fe71f290a"
	t.Setenv("APP_VERSION", "v1.2.3")

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/version", nil)

	routes.VersionHandler(c)

	if w.Code != http.StatusOK {
		t.Fatalf("version: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var res struct {
		Version string `json:"version"`
		Commit  string `json:"commit"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("version: invalid response body %q: %v", w.Body.String(), err)
	}
	if res.Version != "v1.2.3" || res.Commit != buildinfo.Commit {
		t.Errorf("version: expected v1.2.3 and %q, got %+v", buildinfo.Commit, res)
	}
}

func TestVersionHandlerFallsBackToDefaults(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousCommit := buildinfo.Commit
	t.Cleanup(func() {
		buildinfo.Commit = previousCommit
	})
	buildinfo.Commit = ""
	t.Setenv("APP_VERSION", "")

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/version", nil)

	routes.VersionHandler(c)

	if w.Code != http.StatusOK {
		t.Fatalf("version: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var res struct {
		Version string `json:"version"`
		Commit  string `json:"commit"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("version: invalid response body %q: %v", w.Body.String(), err)
	}
	if res.Version != "dev" || res.Commit != "unknown" {
		t.Errorf("version: expected dev and unknown, got %+v", res)
	}
}
