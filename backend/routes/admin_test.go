package routes_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hugoschool/area/backend/admin"
	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

func idString(id int64) string {
	return itoa(id)
}

func registerAdmin(t *testing.T, router http.Handler, name string) (string, int64) {
	t.Helper()
	token := register(t, router, name)
	var user models.User
	if err := database.DB().Where("username = ?", name).First(&user).Error; err != nil {
		t.Fatalf("loading admin user: %v", err)
	}
	if err := database.DB().Model(&user).Update("role", models.RoleAdmin).Error; err != nil {
		t.Fatalf("promoting admin user: %v", err)
	}
	return token, user.ID
}

func localUser(t *testing.T, name string) (string, int64) {
	t.Helper()
	token := register(t, newRouter(), name)
	var user models.User
	if err := database.DB().Where("username = ?", name).First(&user).Error; err != nil {
		t.Fatalf("loading local user: %v", err)
	}
	return token, user.ID
}

func TestAdminAreaRequiresAdministratorRole(t *testing.T) {
	setup(t)
	router := newRouter()
	normalToken := register(t, router, testUsername(t))
	adminToken, _ := registerAdmin(t, router, testUsername(t))

	for _, path := range []string{"/admin/users", "/admin/services", "/admin/audit-logs"} {
		if w := doRequest(router, http.MethodGet, path, "", nil); w.Code != http.StatusUnauthorized {
			t.Errorf("%s without token: expected %d, got %d: %s", path, http.StatusUnauthorized, w.Code, w.Body.String())
		}
		if w := doRequest(router, http.MethodGet, path, normalToken, nil); w.Code != http.StatusForbidden {
			t.Errorf("%s as normal user: expected %d, got %d: %s", path, http.StatusForbidden, w.Code, w.Body.String())
		}
		if w := doRequest(router, http.MethodGet, path, adminToken, nil); w.Code != http.StatusOK {
			t.Errorf("%s as admin: expected %d, got %d: %s", path, http.StatusOK, w.Code, w.Body.String())
		}
	}

	w := doRequest(router, http.MethodGet, "/users/me", adminToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("admin me: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var me struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &me); err != nil || me.Role != models.RoleAdmin {
		t.Fatalf("expected admin role in /users/me, got %q: %v", w.Body.String(), err)
	}
}

func TestAdminCanInspectUserAreaWithoutTokens(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	adminToken, _ := registerAdmin(t, router, testUsername(t))
	userName := testUsername(t)
	userToken, userID := localUser(t, userName)
	_, otherUserID := localUser(t, testUsername(t))

	const accessSecret = "third-party-access-token-secret"
	const refreshSecret = "third-party-refresh-token-secret"
	providerUserID := testUsername(t)
	account := models.OAuthAccount{
		UserID:         userID,
		Provider:       "github",
		ProviderUserID: providerUserID,
		AccessToken:    accessSecret,
		RefreshToken:   refreshSecret,
		TokenType:      "bearer",
	}
	if err := database.DB().Create(&account).Error; err != nil {
		t.Fatalf("creating oauth account: %v", err)
	}
	oidcSubject := "oidc-" + providerUserID
	legacyIdentitySubject := "legacy-" + providerUserID
	for _, identity := range []models.UserIdentity{
		{UserID: userID, Provider: "github", Subject: legacyIdentitySubject, Issuer: "github"},
		{UserID: userID, Provider: "oidc", Subject: oidcSubject, Issuer: "https://id.example"},
	} {
		identity := identity
		if err := database.DB().Create(&identity).Error; err != nil {
			t.Fatalf("creating user identity: %v", err)
		}
	}

	view := createWorkflow(t, router, userToken, workflow.WorkflowInput{
		Name:    "Inspectable workflow",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "timer", "wait", map[string]any{"seconds": 0.1}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})

	webhookPath := view.WebhookURL[strings.LastIndex(view.WebhookURL, "/")+1:]
	if w := doJSON(router, http.MethodPost, "/webhooks/"+webhookPath, "", map[string]any{"hello": "world"}); w.Code != http.StatusAccepted {
		t.Fatalf("trigger workflow: expected %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
	}
	runs := workflowRuns(t, view.ID)
	if len(runs) != 1 {
		t.Fatalf("expected one run, got %+v", runs)
	}

	checks := []struct {
		name string
		path string
	}{
		{"user detail", "/admin/users/" + idString(userID)},
		{"user workflows", "/admin/users/" + idString(userID) + "/workflows"},
		{"user workflow", "/admin/users/" + idString(userID) + "/workflows/" + idString(view.ID)},
		{"user runs", "/admin/users/" + idString(userID) + "/workflows/" + idString(view.ID) + "/runs"},
		{"user run", "/admin/users/" + idString(userID) + "/workflows/" + idString(view.ID) + "/runs/" + idString(runs[0].ID)},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			w := doRequest(router, http.MethodGet, check.path, adminToken, nil)
			if w.Code != http.StatusOK {
				t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
			}
			body := w.Body.String()
			if strings.Contains(body, accessSecret) || strings.Contains(body, refreshSecret) {
				t.Fatalf("response leaked a third-party token: %s", body)
			}
		})
	}

	w := doRequest(router, http.MethodGet, "/admin/users/"+idString(userID), adminToken, nil)
	var detail adminUserDetailResponse
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
		t.Fatalf("user detail: %v", err)
	}
	if detail.Username != userName || len(detail.LinkedProviders) != 3 {
		t.Fatalf("unexpected user detail: %+v", detail)
	}
	providers := make(map[string]bool, len(detail.LinkedProviders))
	for _, provider := range detail.LinkedProviders {
		providers[provider.ID+":"+provider.ProviderUserID] = true
	}
	if !providers["github:"+providerUserID] ||
		!providers["github:"+legacyIdentitySubject] ||
		!providers["oidc:"+oidcSubject] {
		t.Fatalf("unexpected linked providers: %+v", detail.LinkedProviders)
	}

	w = doRequest(router, http.MethodGet, "/admin/users/"+idString(userID)+"/workflows/"+idString(view.ID), adminToken, nil)
	var workflowResult struct {
		Workflow workflow.WorkflowView `json:"workflow"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &workflowResult); err != nil {
		t.Fatalf("workflow detail: %v", err)
	}
	if workflowResult.Workflow.ID != view.ID || workflowResult.Workflow.WebhookURL != "" {
		t.Fatalf("admin workflow view should be sanitized: %+v", workflowResult.Workflow)
	}
	if strings.Contains(w.Body.String(), webhookPath) {
		t.Fatalf("admin workflow view leaked the webhook token: %s", w.Body.String())
	}

	w = doRequest(router, http.MethodGet, "/admin/users/"+idString(otherUserID)+"/workflows/"+idString(view.ID), adminToken, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("workflow through wrong owner: expected %d, got %d: %s", http.StatusNotFound, w.Code, w.Body.String())
	}
}

type adminUserDetailResponse struct {
	ID              int64  `json:"id"`
	Username        string `json:"username"`
	Role            string `json:"role"`
	Disabled        bool   `json:"disabled"`
	CreatedAt       string `json:"created_at"`
	LinkedProviders []struct {
		ID             string `json:"id"`
		ProviderUserID string `json:"provider_user_id"`
	} `json:"linked_providers"`
}

func TestAdminDisablesUserAndAudits(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	adminName := testUsername(t)
	adminToken, adminID := registerAdmin(t, router, adminName)
	userName := testUsername(t)
	userToken, userID := localUser(t, userName)

	view := createWorkflow(t, router, userToken, workflow.WorkflowInput{
		Name:    "User workflow",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "timer", "wait", map[string]any{"seconds": 0.1}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})
	webhookPath := view.WebhookURL[strings.LastIndex(view.WebhookURL, "/")+1:]

	w := doJSON(router, http.MethodPatch, "/admin/users/"+idString(userID), adminToken, map[string]any{"disabled": true})
	if w.Code != http.StatusOK {
		t.Fatalf("disable user: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var disabled adminUserDetailResponse
	if err := json.Unmarshal(w.Body.Bytes(), &disabled); err != nil || !disabled.Disabled {
		t.Fatalf("expected disabled user, got %s: %v", w.Body.String(), err)
	}
	if !strings.Contains(w.Body.String(), "disabled_at") {
		t.Fatalf("expected disabled_at in response: %s", w.Body.String())
	}
	if disabled.CreatedAt == "" || strings.HasPrefix(disabled.CreatedAt, "0001-") {
		t.Fatalf("expected a real created_at in response: %s", w.Body.String())
	}

	if w := login(router, userName, testPassword); w.Code != http.StatusForbidden {
		t.Fatalf("disabled login: expected %d, got %d: %s", http.StatusForbidden, w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodGet, "/users/me", userToken, nil); w.Code != http.StatusForbidden {
		t.Fatalf("disabled existing token: expected %d, got %d: %s", http.StatusForbidden, w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPost, "/webhooks/"+webhookPath, "", map[string]any{"x": 1}); w.Code != http.StatusConflict {
		t.Fatalf("disabled user workflow trigger: expected %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}
	if runs := workflowRuns(t, view.ID); len(runs) != 0 {
		t.Fatalf("disabled user workflow should not create runs: %+v", runs)
	}

	w = doRequest(router, http.MethodGet, "/admin/audit-logs?action="+models.AuditActionUserDisable, adminToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("audit logs: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var audit struct {
		AuditLogs []models.AdminAuditLog `json:"audit_logs"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &audit); err != nil {
		t.Fatalf("audit logs: %v", err)
	}
	found := false
	for _, entry := range audit.AuditLogs {
		if entry.TargetType == "user" && entry.TargetID == idString(userID) {
			found = true
			if entry.ActorUserID != adminID || entry.ActorUsername != adminName {
				t.Errorf("unexpected audit actor: %+v", entry)
			}
			if entry.CreatedAt.IsZero() {
				t.Errorf("audit entry has no time: %+v", entry)
			}
		}
	}
	if !found {
		t.Fatalf("user disable not audited: %+v", audit.AuditLogs)
	}

	w = doJSON(router, http.MethodPatch, "/admin/users/"+idString(userID), adminToken, map[string]any{"disabled": false})
	if w.Code != http.StatusOK {
		t.Fatalf("enable user: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if w := login(router, userName, testPassword); w.Code != http.StatusOK {
		t.Fatalf("re-enabled login: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPost, "/webhooks/"+webhookPath, "", map[string]any{"x": 1}); w.Code != http.StatusAccepted {
		t.Fatalf("re-enabled user workflow trigger: expected %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
	}
}

func TestAdminDisablesServiceStopsTriggersAndAudits(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	for _, service := range []string{"timer", "webhook"} {
		service := service
		database.DB().Where("service = ?", service).Delete(&models.DisabledService{})
		t.Cleanup(func() {
			database.DB().Where("service = ?", service).Delete(&models.DisabledService{})
		})
	}
	adminName := testUsername(t)
	adminToken, adminID := registerAdmin(t, router, adminName)
	userToken := register(t, router, testUsername(t))

	view := createWorkflow(t, router, userToken, workflow.WorkflowInput{
		Name:    "Depends on timer",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "timer", "wait", map[string]any{"seconds": 0.1}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})
	webhookPath := view.WebhookURL[strings.LastIndex(view.WebhookURL, "/")+1:]

	w := doJSON(router, http.MethodPatch, "/admin/services/timer", adminToken, map[string]any{"disabled": true})
	if w.Code != http.StatusOK {
		t.Fatalf("disable timer: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var service struct {
		ID         string     `json:"id"`
		Disabled   bool       `json:"disabled"`
		DisabledAt *time.Time `json:"disabled_at"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &service); err != nil || service.ID != "timer" || !service.Disabled || service.DisabledAt == nil {
		t.Fatalf("unexpected disabled service response: %s: %v", w.Body.String(), err)
	}

	if w := doJSON(router, http.MethodPost, "/webhooks/"+webhookPath, "", map[string]any{"x": 1}); w.Code != http.StatusConflict {
		t.Fatalf("workflow with disabled reaction service: expected %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}
	if runs := workflowRuns(t, view.ID); len(runs) != 0 {
		t.Fatalf("workflow depending on disabled service should not create runs: %+v", runs)
	}

	w = doRequest(router, http.MethodGet, "/admin/audit-logs?action="+models.AuditActionServiceDisable+"&target_type=service&target_id=timer", adminToken, nil)
	var audit struct {
		AuditLogs []models.AdminAuditLog `json:"audit_logs"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &audit) != nil {
		t.Fatalf("service audit logs: got %d: %s", w.Code, w.Body.String())
	}
	foundAudit := false
	for _, entry := range audit.AuditLogs {
		if entry.ActorUserID != adminID || entry.ActorUsername != adminName {
			continue
		}
		foundAudit = true
		if entry.CreatedAt.IsZero() {
			t.Errorf("service audit entry has no time: %+v", entry)
		}
	}
	if !foundAudit {
		t.Fatalf("service disable was not audited: %+v", audit.AuditLogs)
	}

	w = doJSON(router, http.MethodPatch, "/admin/services/timer", adminToken, map[string]any{"disabled": false})
	if w.Code != http.StatusOK {
		t.Fatalf("enable timer: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPost, "/webhooks/"+webhookPath, "", map[string]any{"x": 1}); w.Code != http.StatusAccepted {
		t.Fatalf("workflow after re-enabling service: expected %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
	}

	w = doJSON(router, http.MethodPatch, "/admin/services/webhook", adminToken, map[string]any{"disabled": true})
	if w.Code != http.StatusOK {
		t.Fatalf("disable webhook: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPost, "/webhooks/"+webhookPath, "", map[string]any{"x": 2}); w.Code != http.StatusConflict {
		t.Fatalf("workflow with disabled trigger service: expected %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}
	if runs := workflowRuns(t, view.ID); len(runs) != 1 {
		t.Fatalf("expected only the earlier run, got %+v", runs)
	}

	if w := doJSON(router, http.MethodPatch, "/admin/services/unknown", adminToken, map[string]any{"disabled": true}); w.Code != http.StatusNotFound {
		t.Fatalf("unknown service: expected %d, got %d: %s", http.StatusNotFound, w.Code, w.Body.String())
	}
	w = doRequest(router, http.MethodGet, "/admin/services", adminToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list services: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
}

func TestDisabledServiceStopsTimerTriggers(t *testing.T) {
	router, service := newWorkflowRouter(t)
	database.DB().Where("service = ?", "timer").Delete(&models.DisabledService{})
	t.Cleanup(func() {
		database.DB().Where("service = ?", "timer").Delete(&models.DisabledService{})
	})
	adminName := testUsername(t)
	adminToken, _ := registerAdmin(t, router, adminName)
	userToken := register(t, router, testUsername(t))

	input := workflow.WorkflowInput{
		Name:    "Timer trigger",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "timer", "every", map[string]any{"interval_seconds": 10}),
			reactionNode("node_2", "timer", "wait", map[string]any{"seconds": 0.1}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
	view := createWorkflow(t, router, userToken, input)

	if w := doJSON(router, http.MethodPatch, "/admin/services/timer", adminToken, map[string]any{"disabled": true}); w.Code != http.StatusOK {
		t.Fatalf("disable timer: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	if err := service.TickTimers(context.Background(), time.Now().Add(20*time.Second)); err != nil {
		t.Fatalf("tick timers while disabled: %v", err)
	}
	if runs := workflowRuns(t, view.ID); len(runs) != 0 {
		t.Fatalf("disabled timer service should not create runs: %+v", runs)
	}
	if w := doJSON(router, http.MethodPost, "/workflows", userToken, input); w.Code != http.StatusConflict {
		t.Fatalf("creating workflow with disabled service: expected %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPut, "/workflows/"+idString(view.ID), userToken, input); w.Code != http.StatusConflict {
		t.Fatalf("replacing workflow with disabled service: expected %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPatch, "/workflows/"+idString(view.ID), userToken, map[string]any{"enabled": false}); w.Code != http.StatusOK {
		t.Fatalf("disabling workflow with disabled service: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPatch, "/workflows/"+idString(view.ID), userToken, map[string]any{"enabled": true}); w.Code != http.StatusConflict {
		t.Fatalf("enabling workflow with disabled service: expected %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}

	if w := doJSON(router, http.MethodPatch, "/admin/services/timer", adminToken, map[string]any{"disabled": false}); w.Code != http.StatusOK {
		t.Fatalf("enable timer: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if w := doJSON(router, http.MethodPatch, "/workflows/"+idString(view.ID), userToken, map[string]any{"enabled": true}); w.Code != http.StatusOK {
		t.Fatalf("enabling workflow after service re-enabled: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if err := service.TickTimers(context.Background(), time.Now().Add(20*time.Second)); err != nil {
		t.Fatalf("tick timers after enabling: %v", err)
	}
	if runs := workflowRuns(t, view.ID); len(runs) != 1 {
		t.Fatalf("enabled timer service should create one run, got %+v", runs)
	}
}

func TestDisabledServiceRefusesAccountLinking(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	database.DB().Where("service = ?", "github").Delete(&models.DisabledService{})
	t.Cleanup(func() {
		database.DB().Where("service = ?", "github").Delete(&models.DisabledService{})
	})
	adminToken, _ := registerAdmin(t, router, testUsername(t))
	userToken := register(t, router, testUsername(t))

	if w := doJSON(router, http.MethodPatch, "/admin/services/github", adminToken, map[string]any{"disabled": true}); w.Code != http.StatusOK {
		t.Fatalf("disable github: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodPost, "/providers/github/link", userToken, nil); w.Code != http.StatusForbidden {
		t.Fatalf("link disabled provider: expected %d, got %d: %s", http.StatusForbidden, w.Code, w.Body.String())
	}
}

func TestAdminCannotDisableSelfOrLastAdmin(t *testing.T) {
	setup(t)
	router := newRouter()
	adminName := testUsername(t)
	adminToken, adminID := registerAdmin(t, router, adminName)

	w := doJSON(router, http.MethodPatch, "/admin/users/"+idString(adminID), adminToken, map[string]any{"disabled": true})
	if w.Code != http.StatusConflict {
		t.Fatalf("self disable: expected %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}
	if w := doRequest(router, http.MethodGet, "/admin/users", adminToken, nil); w.Code != http.StatusOK {
		t.Fatalf("admin should remain active after refused self disable: %d: %s", w.Code, w.Body.String())
	}
	if w := login(router, adminName, testPassword); w.Code != http.StatusOK {
		t.Fatalf("admin login after refused self disable: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	_, normalID := localUser(t, testUsername(t))
	var otherAdmins []models.User
	if err := database.DB().Where("id <> ? AND role = ?", adminID, models.RoleAdmin).Find(&otherAdmins).Error; err != nil {
		t.Fatalf("load other admins: %v", err)
	}
	for _, other := range otherAdmins {
		if err := database.DB().Model(&models.User{}).Where("id = ?", other.ID).Update("role", models.RoleUser).Error; err != nil {
			t.Fatalf("temporarily demote admin %d: %v", other.ID, err)
		}
	}
	t.Cleanup(func() {
		for _, other := range otherAdmins {
			database.DB().Model(&models.User{}).Where("id = ?", other.ID).Update("role", models.RoleAdmin)
		}
	})
	_, _, err := admin.SetUserDisabled(context.Background(), models.User{ID: normalID, Username: "other"}, adminID, true)
	if !errors.Is(err, admin.ErrLastActiveAdmin) {
		t.Fatalf("disabling last active admin: expected %v, got %v", admin.ErrLastActiveAdmin, err)
	}
	var stored models.User
	if err := database.DB().First(&stored, adminID).Error; err != nil {
		t.Fatalf("reload admin: %v", err)
	}
	if stored.IsDisabled() {
		t.Fatal("last active admin was left disabled")
	}
}

func TestRegistrationNeverCreatesAdministrator(t *testing.T) {
	setup(t)
	router := newRouter()
	name := testUsername(t)
	t.Setenv("ADMIN_USERNAMES", name)

	token := register(t, router, name)
	var registered models.User
	if err := database.DB().Where("username = ?", name).First(&registered).Error; err != nil {
		t.Fatalf("load registered user: %v", err)
	}
	if registered.Role != models.RoleUser {
		t.Fatalf("registered role = %q, want %q", registered.Role, models.RoleUser)
	}
	if w := doRequest(router, http.MethodGet, "/admin/users", token, nil); w.Code != http.StatusForbidden {
		t.Fatalf("new user admin access: expected %d, got %d: %s", http.StatusForbidden, w.Code, w.Body.String())
	}
}

func TestPromoteUserGrantsAdminRoleAndAudits(t *testing.T) {
	setup(t)
	router := newRouter()
	name := testUsername(t)
	token := register(t, router, name)
	var existing models.User
	if err := database.DB().Where("username = ?", name).First(&existing).Error; err != nil {
		t.Fatalf("load existing user: %v", err)
	}
	if existing.Role != models.RoleUser {
		t.Fatalf("initial role = %q, want %q", existing.Role, models.RoleUser)
	}

	promoted, changed, err := admin.PromoteUser(context.Background(), name, "script:promote-admin")
	if err != nil || !changed {
		t.Fatalf("promote user: changed=%v err=%v", changed, err)
	}
	if promoted.Role != models.RoleAdmin {
		t.Fatalf("promoted role = %q, want %q", promoted.Role, models.RoleAdmin)
	}
	if err := database.DB().First(&existing, existing.ID).Error; err != nil {
		t.Fatalf("reload promoted user: %v", err)
	}
	if existing.Role != models.RoleAdmin {
		t.Fatalf("stored role = %q, want %q", existing.Role, models.RoleAdmin)
	}
	if w := doRequest(router, http.MethodGet, "/admin/users", token, nil); w.Code != http.StatusOK {
		t.Fatalf("promoted user admin access: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	assertRoleGrantAudit(t, router, token, existing.ID, "script:promote-admin")

	again, changed, err := admin.PromoteUser(context.Background(), name, "script:promote-admin")
	if err != nil || changed {
		t.Fatalf("repeat promote: changed=%v err=%v", changed, err)
	}
	if again.Role != models.RoleAdmin {
		t.Fatalf("repeat promoted role = %q, want %q", again.Role, models.RoleAdmin)
	}
	logs := roleGrantAudits(t, router, token, existing.ID)
	if len(logs) != 1 {
		t.Fatalf("repeated promotion appended audit entries: %+v", logs)
	}

	if _, _, err := admin.PromoteUser(context.Background(), "missing-"+name, "script:promote-admin"); !errors.Is(err, admin.ErrUserNotFound) {
		t.Fatalf("promote unknown user: expected %v, got %v", admin.ErrUserNotFound, err)
	}
}

func roleGrantAudits(t *testing.T, router http.Handler, token string, userID int64) []models.AdminAuditLog {
	t.Helper()
	w := doRequest(router, http.MethodGet,
		"/admin/audit-logs?action="+models.AuditActionUserRoleGrant+"&target_id="+idString(userID),
		token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("role grant audit logs: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var response struct {
		AuditLogs []models.AdminAuditLog `json:"audit_logs"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("role grant audit logs: %v", err)
	}
	return response.AuditLogs
}

func assertRoleGrantAudit(t *testing.T, router http.Handler, token string, userID int64, source string) {
	t.Helper()
	logs := roleGrantAudits(t, router, token, userID)
	if len(logs) == 0 {
		t.Fatalf("role grant from %q was not audited", source)
	}
	entry := logs[0]
	if entry.ActorUserID != 0 || entry.ActorUsername != "system" || entry.CreatedAt.IsZero() {
		t.Errorf("unexpected role grant audit actor: %+v", entry)
	}
	if got, _ := entry.Details["source"].(string); got != source {
		t.Errorf("role grant audit source = %q, want %q", got, source)
	}
}
