package connectors

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/hugoschool/area/backend/workflow"
)

const maxResponseBody = 64 * 1024

func registerWebhook(catalog *workflow.Catalog, runtime *Runtime) error {
	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service:     "webhook",
		Name:        "received",
		DisplayName: "Incoming webhook",
		Description: "Receives an HTTP POST on a generated URL and starts the workflow.",
		Trigger:     workflow.TriggerWebhook,
		Params:      []workflow.Param{},
		Publishes: []workflow.Publish{
			{Key: "body", Type: workflow.PublishObject, Description: "JSON body of the request."},
			{Key: "headers", Type: workflow.PublishObject, Description: "Request headers."},
			{Key: "query", Type: workflow.PublishObject, Description: "Query string values."},
			{Key: "received_at", Type: workflow.PublishString, Description: "Reception timestamp."},
		},
	}); err != nil {
		return err
	}

	return catalog.RegisterReaction(workflow.ReactionDefinition{
		Service:     "webhook",
		Name:        "request",
		DisplayName: "Send HTTP request",
		Description: "Sends an HTTP request to a URL.",
		Params: []workflow.Param{
			{
				Key:      "method",
				Label:    "Method",
				Type:     workflow.ParamSelect,
				Required: true,
				Default:  "POST",
				Options: []workflow.Option{
					{Value: "GET", Label: "GET"},
					{Value: "POST", Label: "POST"},
					{Value: "PUT", Label: "PUT"},
					{Value: "PATCH", Label: "PATCH"},
					{Value: "DELETE", Label: "DELETE"},
				},
			},
			{
				Key:      "url",
				Label:    "URL",
				Type:     workflow.ParamURL,
				Required: true,
			},
			{
				Key:      "headers",
				Label:    "Headers",
				Type:     workflow.ParamJSON,
				Required: false,
				Default:  map[string]any{},
			},
			{
				Key:      "body",
				Label:    "Body",
				Type:     workflow.ParamText,
				Required: false,
			},
		},
		Publishes: []workflow.Publish{
			{Key: "status_code", Type: workflow.PublishNumber, Description: "HTTP status code."},
			{Key: "response_body", Type: workflow.PublishString, Description: "Response body, truncated to 64 KiB."},
			{Key: "response_headers", Type: workflow.PublishObject, Description: "Response headers."},
			{Key: "request_url", Type: workflow.PublishString, Description: "URL that was called."},
		},
	}, workflow.ReactionFunc(runtime.sendRequest))
}

func (r *Runtime) sendRequest(ctx context.Context, node workflow.NodeContext) (map[string]any, error) {
	params := node.Node.Params
	method := stringParam(params, "method")
	if method == "" {
		method = http.MethodPost
	}
	rawURL := stringParam(params, "url")
	if rawURL == "" {
		return nil, fmt.Errorf("webhook: url is required")
	}
	if err := validateOutboundURL(rawURL); err != nil {
		return nil, err
	}

	bodyText := stringParam(params, "body")
	var body io.Reader
	if bodyText != "" {
		body = strings.NewReader(bodyText)
	}
	request, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, fmt.Errorf("webhook: building request: %w", err)
	}
	for key, value := range headerParams(params["headers"]) {
		request.Header.Set(key, value)
	}
	if body != nil && request.Header.Get("Content-Type") == "" {
		contentType := "text/plain; charset=utf-8"
		if json.Valid([]byte(bodyText)) {
			contentType = "application/json"
		}
		request.Header.Set("Content-Type", contentType)
	}

	response, err := r.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("webhook: request failed: %w", err)
	}
	defer func() {
		_ = response.Body.Close()
	}()

	responseBody, readErr := io.ReadAll(io.LimitReader(response.Body, maxResponseBody))
	if readErr != nil {
		return nil, fmt.Errorf("webhook: reading response: %w", readErr)
	}
	output := map[string]any{
		"status_code":      response.StatusCode,
		"response_body":    string(responseBody),
		"response_headers": responseHeaders(response.Header),
		"request_url":      rawURL,
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return output, fmt.Errorf("webhook: request returned status %d", response.StatusCode)
	}
	return output, nil
}

func stringParam(params map[string]any, key string) string {
	value, _ := params[key].(string)
	return value
}

func headerParams(value any) map[string]string {
	out := map[string]string{}
	headers, ok := value.(map[string]any)
	if !ok {
		return out
	}
	for key, raw := range headers {
		if text, ok := raw.(string); ok {
			out[key] = text
		}
	}
	return out
}

func responseHeaders(headers http.Header) map[string]any {
	out := make(map[string]any, len(headers))
	for key, values := range headers {
		out[key] = strings.Join(values, ", ")
	}
	return out
}
