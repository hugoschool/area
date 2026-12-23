package routes

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

type workflowResponse struct {
	Workflow workflow.WorkflowView `json:"workflow"`
}

type workflowsResponse struct {
	Workflows []workflow.WorkflowSummary `json:"workflows"`
}

type runsResponse struct {
	Runs []models.WorkflowRun `json:"runs"`
}

type validationErrorResponse struct {
	Error   string   `json:"error"`
	Details []string `json:"details"`
}

func workflowID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid workflow id"})
		return 0, false
	}
	return id, true
}

func writeWorkflowError(c *gin.Context, err error) {
	var validation *workflow.ValidationError
	switch {
	case errors.As(err, &validation):
		c.JSON(http.StatusBadRequest, validationErrorResponse{
			Error:   "invalid workflow",
			Details: validation.Problems,
		})
	case errors.Is(err, workflow.ErrNotFound):
		c.JSON(http.StatusNotFound, errorResponse{Error: "workflow not found"})
	case errors.Is(err, workflow.ErrDisabled):
		c.JSON(http.StatusConflict, errorResponse{Error: "workflow is disabled"})
	case errors.Is(err, workflow.ErrServiceDisabled):
		c.JSON(http.StatusConflict, errorResponse{Error: "a service used by this workflow is disabled"})
	case errors.Is(err, workflow.ErrUserDisabled):
		c.JSON(http.StatusConflict, errorResponse{Error: "workflow owner is disabled"})
	default:
		c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
	}
}

// ListWorkflowsHandler godoc
// @Summary List workflows
// @Description Returns the workflows owned by the authenticated user.
// @Tags Workflows
// @Produce json
// @Success 200 {object} workflowsResponse
// @Failure 401 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /workflows [get]
func ListWorkflowsHandler(service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := currentUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
			return
		}
		list, err := service.ListWorkflows(c.Request.Context(), user.ID)
		if err != nil {
			writeWorkflowError(c, err)
			return
		}
		c.JSON(http.StatusOK, workflowsResponse{Workflows: list})
	}
}

// CreateWorkflowHandler godoc
// @Summary Create workflow
// @Description Creates a workflow and its graph.
// @Tags Workflows
// @Accept json
// @Produce json
// @Param workflow body workflow.WorkflowInput true "Workflow"
// @Success 201 {object} workflowResponse
// @Failure 400 {object} validationErrorResponse
// @Failure 401 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /workflows [post]
func CreateWorkflowHandler(service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := currentUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
			return
		}
		var input workflow.WorkflowInput
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid request body"})
			return
		}
		view, err := service.CreateWorkflow(c.Request.Context(), user.ID, input)
		if err != nil {
			writeWorkflowError(c, err)
			return
		}
		c.JSON(http.StatusCreated, workflowResponse{Workflow: view})
	}
}

// GetWorkflowHandler godoc
// @Summary Get workflow
// @Description Returns one workflow and its graph.
// @Tags Workflows
// @Produce json
// @Param id path int true "Workflow ID"
// @Success 200 {object} workflowResponse
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Router /workflows/{id} [get]
func GetWorkflowHandler(service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := currentUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
			return
		}
		id, ok := workflowID(c)
		if !ok {
			return
		}
		view, err := service.GetWorkflow(c.Request.Context(), user.ID, id)
		if err != nil {
			writeWorkflowError(c, err)
			return
		}
		c.JSON(http.StatusOK, workflowResponse{Workflow: view})
	}
}

// ReplaceWorkflowHandler godoc
// @Summary Replace workflow
// @Description Replaces a workflow's name, enabled state and graph.
// @Tags Workflows
// @Accept json
// @Produce json
// @Param id path int true "Workflow ID"
// @Param workflow body workflow.WorkflowInput true "Workflow"
// @Success 200 {object} workflowResponse
// @Failure 400 {object} validationErrorResponse
// @Failure 401 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Router /workflows/{id} [put]
func ReplaceWorkflowHandler(service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := currentUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
			return
		}
		id, ok := workflowID(c)
		if !ok {
			return
		}
		var input workflow.WorkflowInput
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid request body"})
			return
		}
		view, err := service.ReplaceWorkflow(c.Request.Context(), user.ID, id, input)
		if err != nil {
			writeWorkflowError(c, err)
			return
		}
		c.JSON(http.StatusOK, workflowResponse{Workflow: view})
	}
}

type patchWorkflowRequest struct {
	Name    *string `json:"name"`
	Enabled *bool   `json:"enabled"`
}

// PatchWorkflowHandler godoc
// @Summary Update workflow metadata
// @Description Renames a workflow or enables/disables it.
// @Tags Workflows
// @Accept json
// @Produce json
// @Param id path int true "Workflow ID"
// @Param workflow body patchWorkflowRequest true "Workflow metadata"
// @Success 200 {object} workflowResponse
// @Failure 400 {object} validationErrorResponse
// @Failure 401 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Router /workflows/{id} [patch]
func PatchWorkflowHandler(service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := currentUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
			return
		}
		id, ok := workflowID(c)
		if !ok {
			return
		}
		var input patchWorkflowRequest
		if err := c.ShouldBindJSON(&input); err != nil || (input.Name == nil && input.Enabled == nil) {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "name or enabled is required"})
			return
		}
		if input.Name != nil {
			if _, err := service.RenameWorkflow(c.Request.Context(), user.ID, id, *input.Name); err != nil {
				writeWorkflowError(c, err)
				return
			}
		}
		if input.Enabled != nil {
			if _, err := service.SetEnabled(c.Request.Context(), user.ID, id, *input.Enabled); err != nil {
				writeWorkflowError(c, err)
				return
			}
		}
		view, err := service.GetWorkflow(c.Request.Context(), user.ID, id)
		if err != nil {
			writeWorkflowError(c, err)
			return
		}
		c.JSON(http.StatusOK, workflowResponse{Workflow: view})
	}
}

// DeleteWorkflowHandler godoc
// @Summary Delete workflow
// @Description Deletes a workflow and its graph.
// @Tags Workflows
// @Param id path int true "Workflow ID"
// @Success 204
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Router /workflows/{id} [delete]
func DeleteWorkflowHandler(service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := currentUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
			return
		}
		id, ok := workflowID(c)
		if !ok {
			return
		}
		if err := service.DeleteWorkflow(c.Request.Context(), user.ID, id); err != nil {
			writeWorkflowError(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}

// ManualRunHandler godoc
// @Summary Run workflow manually
// @Description Triggers a workflow once with an optional JSON payload.
// @Tags Runs
// @Accept json
// @Produce json
// @Param id path int true "Workflow ID"
// @Param payload body object false "Trigger payload"
// @Success 202 {object} workflowRunResponse
// @Failure 400 {object} validationErrorResponse
// @Failure 401 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 409 {object} errorResponse
// @Router /workflows/{id}/runs [post]
func ManualRunHandler(service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := currentUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
			return
		}
		id, ok := workflowID(c)
		if !ok {
			return
		}
		payload := map[string]any{}
		if err := c.ShouldBindJSON(&payload); err != nil && !errors.Is(err, io.EOF) {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid request body"})
			return
		}
		run, err := service.ManualRun(c.Request.Context(), user.ID, id, payload)
		if err != nil {
			writeWorkflowError(c, err)
			return
		}
		c.JSON(http.StatusAccepted, workflowRunResponse{Run: *run})
	}
}

type workflowRunResponse struct {
	Run models.WorkflowRun `json:"run"`
}

// ListRunsHandler godoc
// @Summary List workflow runs
// @Description Returns the execution history of a workflow.
// @Tags Runs
// @Produce json
// @Param id path int true "Workflow ID"
// @Param limit query int false "Maximum number of runs"
// @Success 200 {object} runsResponse
// @Failure 401 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Router /workflows/{id}/runs [get]
func ListRunsHandler(service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := currentUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
			return
		}
		id, ok := workflowID(c)
		if !ok {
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
		runs, err := service.ListRuns(c.Request.Context(), user.ID, id, limit)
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

// GetRunHandler godoc
// @Summary Get workflow run
// @Description Returns one run and its steps.
// @Tags Runs
// @Produce json
// @Param id path int true "Workflow ID"
// @Param runId path int true "Run ID"
// @Success 200 {object} workflow.RunView
// @Failure 401 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Router /workflows/{id}/runs/{runId} [get]
func GetRunHandler(service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := currentUser(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
			return
		}
		id, ok := workflowID(c)
		if !ok {
			return
		}
		runID, err := strconv.ParseInt(c.Param("runId"), 10, 64)
		if err != nil || runID <= 0 {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid run id"})
			return
		}
		view, err := service.GetRun(c.Request.Context(), user.ID, id, runID)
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
