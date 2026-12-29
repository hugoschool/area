package routes_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/routes"
	"github.com/hugoschool/area/backend/workflow"
)

func TestAdminHandlerErrorBranches(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	adminToken, _ := registerAdmin(t, router, testUsername(t))
	userToken := register(t, router, testUsername(t))
	user := models.User{}
	if err := testDB(t).Where("id = ?", parseTokenUserID(t, router, userToken)).First(&user).Error; err != nil {
		t.Fatalf("load user: %v", err)
	}

	// AdminGetUser error branches.
	for _, id := range []string{"abc", "0", "-1"} {
		if w := doRequest(router, http.MethodGet, "/admin/users/"+id, adminToken, nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid user id") {
			t.Fatalf("get user invalid id %s: %d %s", id, w.Code, w.Body.String())
		}
	}
	if w := doRequest(router, http.MethodGet, "/admin/users/9999999", adminToken, nil); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "user not found") {
		t.Fatalf("get missing user: %d %s", w.Code, w.Body.String())
	}

	// AdminGetService and service listing states.
	if w := doRequest(router, http.MethodGet, "/admin/services/missing", adminToken, nil); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "service not found") {
		t.Fatalf("get missing service: %d %s", w.Code, w.Body.String())
	}
	testDB(t).Where("service = ?", "github").Delete(&models.DisabledService{})
	at := time.Now()
	if err := testDB(t).Create(&models.DisabledService{Service: "github", DisabledAt: at}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testDB(t).Where("service = ?", "github").Delete(&models.DisabledService{}) })
	w := doRequest(router, http.MethodGet, "/admin/services/github", adminToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"disabled":true`) || !strings.Contains(w.Body.String(), `"id":"github"`) {
		t.Fatalf("get disabled service: %d %s", w.Code, w.Body.String())
	}

	// Disable service request body validation and unknown service.
	if w := doJSON(router, http.MethodPatch, "/admin/services/github", adminToken, map[string]any{}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "disabled is required") {
		t.Fatalf("set service missing field: %d %s", w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodPatch, "/admin/services/github", adminToken, strings.NewReader("{")); w.Code != http.StatusBadRequest {
		t.Fatalf("set service invalid json: %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPatch, "/admin/services/unknown", adminToken, map[string]any{"disabled": true}); w.Code != http.StatusNotFound {
		t.Fatalf("set unknown service: %d %s", w.Code, w.Body.String())
	}

	// AdminSetUserDisabled validation and missing target.
	if w := doJSON(router, http.MethodPatch, "/admin/users/abc", adminToken, map[string]any{"disabled": true}); w.Code != http.StatusBadRequest {
		t.Fatalf("set user invalid id: %d %s", w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodPatch, "/admin/users/1", adminToken, strings.NewReader("{")); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "disabled is required") {
		t.Fatalf("set user invalid json: %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPatch, "/admin/users/1", adminToken, map[string]any{}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "disabled is required") {
		t.Fatalf("set user missing field: %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPatch, "/admin/users/9999999", adminToken, map[string]any{"disabled": true}); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "user not found") {
		t.Fatalf("set missing user: %d %s", w.Code, w.Body.String())
	}

	// Workflow inspection handlers validate path IDs.
	for _, path := range []string{
		"/admin/users/bad/workflows",
		"/admin/users/0/workflows",
		"/admin/users/bad/workflows/1",
		"/admin/users/1/workflows/bad",
		"/admin/users/bad/workflows/1/runs",
		"/admin/users/1/workflows/bad/runs",
		"/admin/users/bad/workflows/1/runs/1",
		"/admin/users/1/workflows/bad/runs/1",
		"/admin/users/1/workflows/1/runs/bad",
	} {
		if w := doRequest(router, http.MethodGet, path, adminToken, nil); w.Code != http.StatusBadRequest {
			t.Fatalf("GET %s: expected 400, got %d: %s", path, w.Code, w.Body.String())
		}
	}
	if w := doRequest(router, http.MethodGet, "/admin/users/9999999/workflows", adminToken, nil); w.Code != http.StatusNotFound {
		t.Fatalf("list missing user workflows: %d %s", w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodGet, "/admin/users/9999999/workflows/1", adminToken, nil); w.Code != http.StatusNotFound {
		t.Fatalf("get missing user workflow: %d %s", w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodGet, "/admin/users/9999999/workflows/1/runs", adminToken, nil); w.Code != http.StatusNotFound {
		t.Fatalf("list missing user runs: %d %s", w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodGet, "/admin/users/9999999/workflows/1/runs/1", adminToken, nil); w.Code != http.StatusNotFound {
		t.Fatalf("get missing user run: %d %s", w.Code, w.Body.String())
	}

	view := createWorkflow(t, router, userToken, workflow.WorkflowInput{
		Name:    "admin extra",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "timer", "wait", map[string]any{"seconds": 0.1}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})
	uid := idString(user.ID)
	wid := idString(view.ID)

	// List user workflows success.
	if w := doRequest(router, http.MethodGet, "/admin/users/"+uid+"/workflows", adminToken, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"workflows"`) {
		t.Fatalf("list user workflows: %d %s", w.Code, w.Body.String())
	}
	// Invalid limit values.
	for _, limit := range []string{"abc", "0", "-2"} {
		if w := doRequest(router, http.MethodGet, "/admin/users/"+uid+"/workflows/"+wid+"/runs?limit="+limit, adminToken, nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid limit") {
			t.Fatalf("admin list runs limit %s: %d %s", limit, w.Code, w.Body.String())
		}
	}
	// Missing workflow for runs and run detail.
	if w := doRequest(router, http.MethodGet, "/admin/users/"+uid+"/workflows/9999999/runs", adminToken, nil); w.Code != http.StatusNotFound {
		t.Fatalf("admin list runs missing workflow: %d %s", w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodGet, "/admin/users/"+uid+"/workflows/"+wid+"/runs/9999999", adminToken, nil); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "run not found") {
		t.Fatalf("admin get missing run: %d %s", w.Code, w.Body.String())
	}
	// Empty workflow runs returns empty list.
	if w := doRequest(router, http.MethodGet, "/admin/users/"+uid+"/workflows/"+wid+"/runs?limit=5", adminToken, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"runs":[]`) {
		t.Fatalf("admin list empty runs: %d %s", w.Code, w.Body.String())
	}

	// Audit log query branches.
	if w := doRequest(router, http.MethodGet, "/admin/audit-logs?limit=abc", adminToken, nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid limit") {
		t.Fatalf("audit invalid limit: %d %s", w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodGet, "/admin/audit-logs?limit=0", adminToken, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("audit zero limit: %d %s", w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodGet, "/admin/audit-logs?limit=1000&action=missing&target_type=user&target_id=1", adminToken, nil); w.Code != http.StatusOK {
		t.Fatalf("audit filtered capped limit: %d %s", w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodGet, "/admin/audit-logs?limit=5", adminToken, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"audit_logs"`) {
		t.Fatalf("audit list: %d %s", w.Code, w.Body.String())
	}

	// Unauthenticated helper branch for admin mutating handlers.
	// Use direct handler invocation without AuthMiddleware to cover defensive checks.
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPatch, "/admin/users/1", strings.NewReader(`{"disabled":true}`))
	c.Request.Header.Set("Content-Type", "application/json")
	routes.AdminSetUserDisabledHandler(testDB(t))(c)
	if c.Writer.Status() != http.StatusUnauthorized {
		t.Fatalf("direct set user disabled without user: %d", c.Writer.Status())
	}
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPatch, "/admin/services/github", strings.NewReader(`{"disabled":true}`))
	c2.Request.Header.Set("Content-Type", "application/json")
	c2.Params = gin.Params{{Key: "service", Value: "github"}}
	routes.AdminSetServiceDisabledHandler(testDB(t), testRegistry(testConfig()))(c2)
	if c2.Writer.Status() != http.StatusUnauthorized {
		t.Fatalf("direct set service disabled without user: %d", c2.Writer.Status())
	}
}

func parseTokenUserID(t *testing.T, router http.Handler, token string) int64 {
	t.Helper()
	w := doRequest(router, http.MethodGet, "/users/me", token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get me: %d %s", w.Code, w.Body.String())
	}
	var response struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.ID == 0 {
		t.Fatalf("parse me: %s err=%v", w.Body.String(), err)
	}
	return response.ID
}

func TestAdminHandlersDatabaseErrors(t *testing.T) {
	setup(t)
	db := testDB(t)
	registry := testRegistry(testConfig())
	engine := gin.New()
	engine.GET("/users", routes.AdminListUsersHandler(db))
	engine.GET("/users/:id", routes.AdminGetUserHandler(db, registry))
	engine.GET("/services", routes.AdminListServicesHandler(db, registry))
	engine.GET("/services/:service", routes.AdminGetServiceHandler(db, registry))
	engine.GET("/audit", routes.AdminListAuditLogsHandler(db))
	engine.GET("/audit-ok", func(c *gin.Context) {})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, path := range []string{"/users", "/users/1", "/services", "/services/github", "/audit"} {
		req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("GET %s with canceled context: expected 500, got %d: %s", path, w.Code, w.Body.String())
		}
	}
}

func TestAdminListServicesDisabledAndAuditBranches(t *testing.T) {
	setup(t)
	router := newRouter()
	adminToken, _ := registerAdmin(t, router, testUsername(t))
	testDB(t).Where("service = ?", "discord").Delete(&models.DisabledService{})
	if err := testDB(t).Create(&models.DisabledService{Service: "discord", DisabledAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testDB(t).Where("service = ?", "discord").Delete(&models.DisabledService{}) })
	w := doRequest(router, http.MethodGet, "/admin/services", adminToken, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"id":"discord"`) || !strings.Contains(w.Body.String(), `"disabled":true`) {
		t.Fatalf("list services with disabled item: %d %s", w.Code, w.Body.String())
	}
}
