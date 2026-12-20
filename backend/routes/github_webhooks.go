package routes

import (
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/workflow"
)

const maxGitHubWebhookBody = 5 << 20

// GitHubWebhookHandler godoc
// @Summary Receive a GitHub repository webhook
// @Description Verifies the GitHub HMAC signature and starts matching workflows.
// @Tags Webhooks
// @Accept json
// @Produce json
// @Param token path string true "GitHub webhook token"
// @Param X-GitHub-Event header string true "GitHub event type"
// @Param X-Hub-Signature-256 header string true "GitHub HMAC signature"
// @Success 204
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 413 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /github/webhooks/{token} [post]
func GitHubWebhookHandler(service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxGitHubWebhookBody))
		if err != nil {
			c.JSON(http.StatusRequestEntityTooLarge, errorResponse{Error: "request body is too large"})
			return
		}

		err = service.HandleGitHubWebhook(
			c.Request.Context(),
			c.Param("token"),
			c.GetHeader("X-GitHub-Event"),
			c.GetHeader("X-Hub-Signature-256"),
			body,
		)
		if err == nil {
			c.Status(http.StatusNoContent)
			return
		}

		var validation *workflow.ValidationError
		switch {
		case errors.Is(err, workflow.ErrInvalidSignature):
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "invalid webhook signature"})
		case errors.Is(err, workflow.ErrNotFound):
			c.JSON(http.StatusNotFound, errorResponse{Error: "webhook not found"})
		case errors.As(err, &validation):
			c.JSON(http.StatusBadRequest, errorResponse{Error: validation.Problem()})
		default:
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		}
	}
}
