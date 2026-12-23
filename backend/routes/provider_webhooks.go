package routes

import (
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/workflow"
)

// ProviderWebhookHandler godoc
// @Summary Receive a provider webhook
// @Description Receives a webhook delivery for the provider identified in the path. Authentication, signature verification, payload parsing and supported events are provider-specific.
// @Tags Webhooks
// @Produce json
// @Param provider path string true "Webhook provider identifier"
// @Param token path string true "Provider webhook token"
// @Success 204
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 413 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /providers/{provider}/webhooks/{token} [post]
func ProviderWebhookHandler(service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		provider := c.Param("provider")
		limit, ok := service.ProviderWebhookBodyLimit(provider)
		if !ok {
			c.JSON(http.StatusNotFound, errorResponse{Error: "webhook not found"})
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
		if err != nil {
			c.JSON(http.StatusRequestEntityTooLarge, errorResponse{Error: "request body is too large"})
			return
		}

		response, err := service.HandleProviderWebhook(
			c.Request.Context(),
			provider,
			c.Param("token"),
			workflow.ProviderWebhookDelivery{
				Headers:    c.Request.Header.Clone(),
				Body:       body,
				Query:      c.Request.URL.Query(),
				ReceivedAt: time.Now().UTC(),
			},
		)
		if err == nil {
			writeProviderWebhookResponse(c, response)
			return
		}

		var validation *workflow.ValidationError
		switch {
		case errors.Is(err, workflow.ErrInvalidSignature):
			c.JSON(http.StatusUnauthorized, errorResponse{Error: "invalid webhook signature"})
		case errors.Is(err, workflow.ErrInvalidPayload):
			c.JSON(http.StatusBadRequest, errorResponse{Error: "invalid webhook payload"})
		case errors.Is(err, workflow.ErrNotFound):
			c.JSON(http.StatusNotFound, errorResponse{Error: "webhook not found"})
		case errors.As(err, &validation):
			c.JSON(http.StatusBadRequest, errorResponse{Error: validation.Problem()})
		default:
			c.JSON(http.StatusInternalServerError, errorResponse{Error: "internal error"})
		}
	}
}

func writeProviderWebhookResponse(c *gin.Context, response *workflow.ProviderWebhookResponse) {
	if response == nil {
		c.Status(http.StatusNoContent)
		return
	}
	status := response.StatusCode
	if status == 0 {
		status = http.StatusNoContent
		if response.Body != nil {
			status = http.StatusOK
		}
	}
	if response.Body == nil {
		c.Status(status)
		return
	}
	c.JSON(status, response.Body)
}
