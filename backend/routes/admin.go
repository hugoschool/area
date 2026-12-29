package routes

import (
	"errors"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/admin"
	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/workflow"
)

type adminUserResponse struct {
	ID         int64      `json:"id"`
	Username   string     `json:"username"`
	Role       string     `json:"role"`
	Disabled   bool       `json:"disabled"`
	DisabledAt *time.Time `json:"disabled_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

type adminUsersResponse struct {
	Users []adminUserResponse `json:"users"`
}

type adminLinkedProviderResponse struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	ProviderUserID string    `json:"provider_user_id"`
	Username       string    `json:"username,omitempty"`
	Email          string    `json:"email,omitempty"`
	LinkedAt       time.Time `json:"linked_at"`
}

type adminUserDetailResponse struct {
	adminUserResponse
	LinkedProviders []adminLinkedProviderResponse `json:"linked_providers"`
}

type adminServiceResponse struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Auth        string     `json:"auth"`
	Configured  bool       `json:"configured"`
	Disabled    bool       `json:"disabled"`
	DisabledAt  *time.Time `json:"disabled_at,omitempty"`
}

type adminServicesResponse struct {
	Services []adminServiceResponse `json:"services"`
}

type adminAuditLogsResponse struct {
	AuditLogs []models.AdminAuditLog `json:"audit_logs"`
}

type adminSetDisabledRequest struct {
	Disabled *bool `json:"disabled"`
}

func adminUserView(user models.User) adminUserResponse {
	out := adminUserResponse{
		ID:        user.ID,
		Username:  user.Username,
		Role:      user.Role,
		Disabled:  user.IsDisabled(),
		CreatedAt: user.CreatedAt,
	}
	if out.Disabled && user.DisabledAt != nil {
		at := *user.DisabledAt
		out.DisabledAt = &at
	}
	return out
}

func parsePositiveID(c *gin.Context, param, label string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(param), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid " + label})
		return 0, false
	}
	return id, true
}

func loadAdminUser(c *gin.Context, db *gorm.DB, id int64) (models.User, bool) {
	var user models.User
	if err := db.WithContext(c.Request.Context()).
		Select("id", "username", "role", "disabled", "disabled_at", "created_at").
		First(&user, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, errorResponse{Error: "user not found"})
			return models.User{}, false
		}
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		return models.User{}, false
	}
	return user, true
}

// AdminListUsersHandler godoc
// @Summary List users
// @Description Returns every registered user with role and disabled state.
// @Tags Admin
// @Produce json
// @Success 200 {object} adminUsersResponse
// @Failure 401 {object} errorResponse
// @Failure 403 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /admin/users [get]
func AdminListUsersHandler(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var users []models.User
		if err := db.WithContext(c.Request.Context()).
			Select("id", "username", "role", "disabled", "disabled_at", "created_at").
			Order("id").
			Find(&users).Error; err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
		out := make([]adminUserResponse, 0, len(users))
		for _, user := range users {
			out = append(out, adminUserView(user))
		}
		c.JSON(http.StatusOK, adminUsersResponse{Users: out})
	}
}

// AdminGetUserHandler godoc
// @Summary Inspect user
// @Description Returns one user and their linked provider identities without tokens.
// @Tags Admin
// @Produce json
// @Param id path int true "User ID"
// @Success 200 {object} adminUserDetailResponse
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 403 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /admin/users/{id} [get]
func AdminGetUserHandler(db *gorm.DB, registry *providers.Registry) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parsePositiveID(c, "id", "user id")
		if !ok {
			return
		}
		user, ok := loadAdminUser(c, db, id)
		if !ok {
			return
		}

		var accounts []models.OAuthAccount
		if err := db.WithContext(c.Request.Context()).
			Select("provider", "provider_user_id", "username", "email", "created_at").
			Where("user_id = ?", id).
			Order("provider, id").
			Find(&accounts).Error; err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
		var identities []models.UserIdentity
		if err := db.WithContext(c.Request.Context()).
			Select("provider", "subject", "username", "email", "created_at").
			Where("user_id = ?", id).
			Order("provider, id").
			Find(&identities).Error; err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
		linked := make([]adminLinkedProviderResponse, 0, len(accounts)+len(identities))
		type providerKey struct {
			providerID     string
			providerUserID string
		}
		indexByKey := make(map[providerKey]int, len(accounts)+len(identities))
		add := func(providerID, providerUserID, username, email string, linkedAt time.Time) {
			key := providerKey{providerID: providerID, providerUserID: providerUserID}
			if index, exists := indexByKey[key]; exists {
				if linked[index].Username == "" {
					linked[index].Username = username
				}
				if linked[index].Email == "" {
					linked[index].Email = email
				}
				return
			}
			item := adminLinkedProviderResponse{
				ID:             providerID,
				Name:           providerID,
				ProviderUserID: providerUserID,
				Username:       username,
				Email:          email,
				LinkedAt:       linkedAt,
			}
			if provider, found := registry.Get(providerID); found {
				item.Name = provider.Name
			}
			indexByKey[key] = len(linked)
			linked = append(linked, item)
		}
		for _, account := range accounts {
			add(account.Provider, account.ProviderUserID, account.Username, account.Email, account.CreatedAt)
		}
		for _, identity := range identities {
			add(identity.Provider, identity.Subject, identity.Username, identity.Email, identity.CreatedAt)
		}
		sort.Slice(linked, func(i, j int) bool {
			if linked[i].ID != linked[j].ID {
				return linked[i].ID < linked[j].ID
			}
			return linked[i].ProviderUserID < linked[j].ProviderUserID
		})

		c.JSON(http.StatusOK, adminUserDetailResponse{
			adminUserResponse: adminUserView(user),
			LinkedProviders:   linked,
		})
	}
}

// AdminSetUserDisabledHandler godoc
// @Summary Disable or enable a user
// @Description Disables or re-enables a user account. Disabled users can no longer authenticate and their workflows stop triggering. The change is audited.
// @Tags Admin
// @Accept json
// @Produce json
// @Param id path int true "User ID"
// @Param body body adminSetDisabledRequest true "Disabled state"
// @Success 200 {object} adminUserResponse
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 403 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 409 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /admin/users/{id} [patch]
func AdminSetUserDisabledHandler(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := currentUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
			return
		}
		id, ok := parsePositiveID(c, "id", "user id")
		if !ok {
			return
		}
		var input adminSetDisabledRequest
		if err := c.ShouldBindJSON(&input); err != nil || input.Disabled == nil {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "disabled is required"})
			return
		}
		user, _, err := admin.SetUserDisabled(c.Request.Context(), db, actor, id, *input.Disabled)
		if err != nil {
			switch {
			case errors.Is(err, admin.ErrUserNotFound):
				c.JSON(http.StatusNotFound, errorResponse{Error: "user not found"})
			case errors.Is(err, admin.ErrCannotDisableSelf):
				c.JSON(http.StatusConflict, errorResponse{Error: "cannot disable your own account"})
			case errors.Is(err, admin.ErrLastActiveAdmin):
				c.JSON(http.StatusConflict, errorResponse{Error: "cannot disable the last active administrator"})
			default:
				c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			}
			return
		}
		c.JSON(http.StatusOK, adminUserView(user))
	}
}

// AdminListUserWorkflowsHandler godoc
// @Summary Inspect a user's workflows
// @Description Lists the workflows owned by the target user for an administrator.
// @Tags Admin
// @Produce json
// @Param id path int true "User ID"
// @Success 200 {object} workflowsResponse
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 403 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Router /admin/users/{id}/workflows [get]
func AdminListUserWorkflowsHandler(db *gorm.DB, service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := parsePositiveID(c, "id", "user id")
		if !ok {
			return
		}
		if _, ok := loadAdminUser(c, db, userID); !ok {
			return
		}
		list, err := service.ListWorkflows(c.Request.Context(), userID)
		if err != nil {
			writeWorkflowError(c, err)
			return
		}
		c.JSON(http.StatusOK, workflowsResponse{Workflows: list})
	}
}

// AdminGetUserWorkflowHandler godoc
// @Summary Inspect a user's workflow
// @Description Returns a user's workflow graph without webhook tokens or secret parameters.
// @Tags Admin
// @Produce json
// @Param id path int true "User ID"
// @Param workflowId path int true "Workflow ID"
// @Success 200 {object} workflowResponse
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 403 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Router /admin/users/{id}/workflows/{workflowId} [get]
func AdminGetUserWorkflowHandler(db *gorm.DB, service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := parsePositiveID(c, "id", "user id")
		if !ok {
			return
		}
		workflowID, ok := parsePositiveID(c, "workflowId", "workflow id")
		if !ok {
			return
		}
		if _, ok := loadAdminUser(c, db, userID); !ok {
			return
		}
		view, err := service.AdminGetWorkflow(c.Request.Context(), userID, workflowID)
		if err != nil {
			writeWorkflowError(c, err)
			return
		}
		c.JSON(http.StatusOK, workflowResponse{Workflow: view})
	}
}

// AdminListUserRunsHandler godoc
// @Summary Inspect a user's execution records
// @Description Lists the run history of one workflow owned by the target user.
// @Tags Admin
// @Produce json
// @Param id path int true "User ID"
// @Param workflowId path int true "Workflow ID"
// @Param limit query int false "Maximum number of runs"
// @Success 200 {object} runsResponse
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 403 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Router /admin/users/{id}/workflows/{workflowId}/runs [get]
func AdminListUserRunsHandler(db *gorm.DB, service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := parsePositiveID(c, "id", "user id")
		if !ok {
			return
		}
		workflowID, ok := parsePositiveID(c, "workflowId", "workflow id")
		if !ok {
			return
		}
		if _, ok := loadAdminUser(c, db, userID); !ok {
			return
		}
		limit := 50
		if raw := c.Query("limit"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed <= 0 {
				c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid limit"})
				return
			}
			limit = parsed
		}
		runs, err := service.ListRuns(c.Request.Context(), userID, workflowID, limit)
		if err != nil {
			writeWorkflowError(c, err)
			return
		}
		if runs == nil {
			runs = []models.WorkflowRun{}
		}
		c.JSON(http.StatusOK, runsResponse{Runs: runs})
	}
}

// AdminGetUserRunHandler godoc
// @Summary Inspect a user's execution record
// @Description Returns one run and its steps for a workflow owned by the target user.
// @Tags Admin
// @Produce json
// @Param id path int true "User ID"
// @Param workflowId path int true "Workflow ID"
// @Param runId path int true "Run ID"
// @Success 200 {object} workflow.RunView
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 403 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Router /admin/users/{id}/workflows/{workflowId}/runs/{runId} [get]
func AdminGetUserRunHandler(db *gorm.DB, service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := parsePositiveID(c, "id", "user id")
		if !ok {
			return
		}
		workflowID, ok := parsePositiveID(c, "workflowId", "workflow id")
		if !ok {
			return
		}
		runID, ok := parsePositiveID(c, "runId", "run id")
		if !ok {
			return
		}
		if _, ok := loadAdminUser(c, db, userID); !ok {
			return
		}
		view, err := service.GetRun(c.Request.Context(), userID, workflowID, runID)
		if err != nil {
			if errors.Is(err, workflow.ErrNotFound) {
				c.JSON(http.StatusNotFound, errorResponse{Error: "run not found"})
				return
			}
			writeWorkflowError(c, err)
			return
		}
		c.JSON(http.StatusOK, view)
	}
}

func adminServiceView(provider providers.Provider, disabled *models.DisabledService) adminServiceResponse {
	out := adminServiceResponse{
		ID:          provider.ID,
		Name:        provider.Name,
		Description: provider.Description,
		Auth:        string(provider.Auth),
		Configured:  provider.Configured(),
	}
	if disabled != nil {
		out.Disabled = true
		at := disabled.DisabledAt
		out.DisabledAt = &at
	}
	return out
}

// AdminListServicesHandler godoc
// @Summary List services
// @Description Returns every provider service with its configuration and disabled state.
// @Tags Admin
// @Produce json
// @Success 200 {object} adminServicesResponse
// @Failure 401 {object} errorResponse
// @Failure 403 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /admin/services [get]
func AdminListServicesHandler(db *gorm.DB, registry *providers.Registry) gin.HandlerFunc {
	return func(c *gin.Context) {
		disabled, err := admin.DisabledServices(c.Request.Context(), db)
		if err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
		providersList := registry.List()
		out := make([]adminServiceResponse, 0, len(providersList))
		for _, provider := range providersList {
			var record *models.DisabledService
			if item, ok := disabled[provider.ID]; ok {
				itemCopy := item
				record = &itemCopy
			}
			out = append(out, adminServiceView(provider, record))
		}
		c.JSON(http.StatusOK, adminServicesResponse{Services: out})
	}
}

// AdminGetServiceHandler godoc
// @Summary Inspect a service
// @Description Returns one provider service and its disabled state.
// @Tags Admin
// @Produce json
// @Param service path string true "Service ID"
// @Success 200 {object} adminServiceResponse
// @Failure 401 {object} errorResponse
// @Failure 403 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /admin/services/{service} [get]
func AdminGetServiceHandler(db *gorm.DB, registry *providers.Registry) gin.HandlerFunc {
	return func(c *gin.Context) {
		serviceID := c.Param("service")
		provider, ok := registry.Get(serviceID)
		if !ok {
			c.JSON(http.StatusNotFound, errorResponse{Error: "service not found"})
			return
		}
		disabled, err := admin.DisabledServices(c.Request.Context(), db)
		if err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
		var record *models.DisabledService
		if item, ok := disabled[serviceID]; ok {
			itemCopy := item
			record = &itemCopy
		}
		c.JSON(http.StatusOK, adminServiceView(provider, record))
	}
}

// AdminSetServiceDisabledHandler godoc
// @Summary Disable or enable a service
// @Description Disables or re-enables a provider service. Workflows depending on a disabled service stop triggering. The change is audited.
// @Tags Admin
// @Accept json
// @Produce json
// @Param service path string true "Service ID"
// @Param body body adminSetDisabledRequest true "Disabled state"
// @Success 200 {object} adminServiceResponse
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 403 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /admin/services/{service} [patch]
func AdminSetServiceDisabledHandler(db *gorm.DB, registry *providers.Registry) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := currentUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
			return
		}
		serviceID := c.Param("service")
		provider, ok := registry.Get(serviceID)
		if !ok {
			c.JSON(http.StatusNotFound, errorResponse{Error: "service not found"})
			return
		}
		var input adminSetDisabledRequest
		if err := c.ShouldBindJSON(&input); err != nil || input.Disabled == nil {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "disabled is required"})
			return
		}
		status, err := admin.SetServiceDisabled(c.Request.Context(), db, actor, serviceID, *input.Disabled)
		if err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
		var record *models.DisabledService
		if status.Disabled {
			record = &models.DisabledService{Service: serviceID, DisabledAt: time.Time{}}
			if status.DisabledAt != nil {
				record.DisabledAt = *status.DisabledAt
			}
		}
		c.JSON(http.StatusOK, adminServiceView(provider, record))
	}
}

// AdminListAuditLogsHandler godoc
// @Summary List administrative audit records
// @Description Returns state-changing administrative actions with their actor and time, newest first.
// @Tags Admin
// @Produce json
// @Param limit query int false "Maximum number of records"
// @Param action query string false "Filter by action"
// @Param target_type query string false "Filter by target type"
// @Param target_id query string false "Filter by target ID"
// @Success 200 {object} adminAuditLogsResponse
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 403 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /admin/audit-logs [get]
func AdminListAuditLogsHandler(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := 100
		if raw := c.Query("limit"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed <= 0 {
				c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid limit"})
				return
			}
			limit = parsed
			if limit > 500 {
				limit = 500
			}
		}

		query := db.WithContext(c.Request.Context()).
			Model(&models.AdminAuditLog{})
		if action := c.Query("action"); action != "" {
			query = query.Where("action = ?", action)
		}
		if targetType := c.Query("target_type"); targetType != "" {
			query = query.Where("target_type = ?", targetType)
		}
		if targetID := c.Query("target_id"); targetID != "" {
			query = query.Where("target_id = ?", targetID)
		}
		var logs []models.AdminAuditLog
		if err := query.Order("created_at DESC, id DESC").Limit(limit).Find(&logs).Error; err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
		if logs == nil {
			logs = []models.AdminAuditLog{}
		}
		c.JSON(http.StatusOK, adminAuditLogsResponse{AuditLogs: logs})
	}
}
