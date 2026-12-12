package routes

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/workflow"
)

const (
	maxWebhookBody    = 1 << 20
	maxEventKeyLength = 512
)

// sensitiveHeaders are not copied into the trigger payload. Webhooks commonly
// carry credentials or session cookies, and the payload is persisted with the
// run and returned through the run-history API.
var sensitiveHeaders = map[string]bool{
	"authorization":       true,
	"proxy-authorization": true,
	"cookie":              true,
	"set-cookie":          true,
	"x-api-key":           true,
	"x-auth-token":        true,
}

// sensitiveQueryKeys are query parameters that commonly carry credentials.
// Like sensitive headers, they are not persisted in the trigger payload.
var sensitiveQueryKeys = map[string]bool{
	"token":        true,
	"access_token": true,
	"api_key":      true,
	"apikey":       true,
	"key":          true,
	"secret":       true,
	"password":     true,
	"signature":    true,
	"sig":          true,
}

type webhookResponse struct {
	RunID     int64 `json:"run_id,omitempty"`
	Duplicate bool  `json:"duplicate"`
}

// WebhookHandler godoc
// @Summary Trigger a webhook workflow
// @Description Starts every workflow bound to this webhook token. The JSON body becomes the trigger payload.
// @Tags Webhooks
// @Accept json
// @Produce json
// @Param token path string true "Webhook token"
// @Param X-AREA-Event-ID header string false "Idempotency key"
// @Success 202 {object} webhookResponse
// @Failure 400 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 409 {object} errorResponse
// @Router /webhooks/{token} [post]
func WebhookHandler(service *workflow.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxWebhookBody))
		if err != nil {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "request body is too large"})
			return
		}

		payload := map[string]any{}
		if len(body) > 0 {
			var decoded any
			if err := json.Unmarshal(body, &decoded); err != nil {
				c.JSON(http.StatusBadRequest, errorResponse{Error: "request body must be valid JSON"})
				return
			}
			object, ok := decoded.(map[string]any)
			if !ok {
				c.JSON(http.StatusBadRequest, errorResponse{Error: "request body must be a JSON object"})
				return
			}
			payload = object
		}

		eventKey := strings.TrimSpace(c.GetHeader("X-AREA-Event-ID"))
		if len(eventKey) > maxEventKeyLength {
			c.JSON(http.StatusBadRequest, errorResponse{Error: "X-AREA-Event-ID is too long"})
			return
		}
		if eventKey == "" {
			eventKey = workflow.FingerprintPayload(payload)
		}
		event := map[string]any{
			"body":        payload,
			"headers":     headerMap(c.Request.Header),
			"query":       queryMap(c.Request.URL.Query()),
			"received_at": time.Now().UTC().Format(time.RFC3339),
		}

		run, duplicate, err := service.TriggerWebhook(c.Request.Context(), c.Param("token"), eventKey, event)
		if err != nil {
			writeWorkflowError(c, err)
			return
		}
		if duplicate {
			c.JSON(http.StatusAccepted, webhookResponse{Duplicate: true})
			return
		}
		c.JSON(http.StatusAccepted, webhookResponse{RunID: run.ID})
	}
}

func headerMap(headers http.Header) map[string]any {
	out := make(map[string]any, len(headers))
	for key, values := range headers {
		if sensitiveHeaders[strings.ToLower(key)] {
			continue
		}
		out[key] = strings.Join(values, ", ")
	}
	return out
}

func queryMap(values map[string][]string) map[string]any {
	out := make(map[string]any, len(values))
	for key, items := range values {
		if sensitiveQueryKeys[strings.ToLower(key)] {
			continue
		}
		out[key] = strings.Join(items, ", ")
	}
	return out
}
