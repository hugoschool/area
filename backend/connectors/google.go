package connectors

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"golang.org/x/oauth2"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/oauth"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/workflow"
)

const calendarBaseURL = "https://www.googleapis.com/calendar/v3"

func registerGoogle(catalog *workflow.Catalog) error {
	return catalog.RegisterReaction(workflow.ReactionDefinition{
		Service:         "google",
		Name:            "create_event",
		DisplayName:     "Create calendar event",
		Description:     "Creates an event in the primary Google Calendar of the linked account.",
		RequiresAccount: true,
		Params: []workflow.Param{
			{Key: "summary", Label: "Title", Type: workflow.ParamString, Required: true},
			{Key: "description", Label: "Description", Type: workflow.ParamText},
			{Key: "start", Label: "Start (RFC 3339)", Type: workflow.ParamString, Required: true},
			{Key: "duration_minutes", Label: "Duration (minutes)", Type: workflow.ParamNumber, Default: 60.0},
		},
		Publishes: []workflow.Publish{
			{Key: "event_id", Type: workflow.PublishString},
			{Key: "html_link", Type: workflow.PublishString},
			{Key: "start", Type: workflow.PublishString},
			{Key: "end", Type: workflow.PublishString},
		},
	}, workflow.ReactionFunc(createCalendarEvent))
}

func createCalendarEvent(ctx context.Context, node workflow.NodeContext) (map[string]any, error) {
	if node.Node.AccountID == nil {
		return nil, fmt.Errorf("google: no linked account")
	}
	params := node.Node.Params
	start, err := time.Parse(time.RFC3339, stringParam(params, "start"))
	if err != nil {
		return nil, fmt.Errorf("google: start must be RFC 3339: %w", err)
	}
	minutes, ok := params["duration_minutes"].(float64)
	if !ok || minutes <= 0 {
		minutes = 60
	}
	end := start.Add(time.Duration(minutes * float64(time.Minute)))

	// Scoped to the run's user so a node can never use someone else's account.
	var account models.OAuthAccount
	if err := database.DB().WithContext(ctx).
		Where("id = ? AND user_id = ? AND provider = ?", *node.Node.AccountID, node.UserID, "google").
		First(&account).Error; err != nil {
		return nil, fmt.Errorf("google: loading linked account: %w", err)
	}

	provider, ok := providers.Default().Get("google")
	if !ok {
		return nil, fmt.Errorf("google: provider not registered")
	}
	cfg, err := provider.OAuth2Config("")
	if err != nil {
		return nil, fmt.Errorf("google: oauth config: %w", err)
	}
	stored := &oauth2.Token{AccessToken: account.AccessToken, RefreshToken: account.RefreshToken}
	if account.TokenExpiry != nil {
		stored.Expiry = *account.TokenExpiry
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, outboundClient)
	token, err := cfg.TokenSource(ctx, stored).Token()
	if err != nil {
		return nil, fmt.Errorf("google: refreshing token: %w", err)
	}
	if token.AccessToken != stored.AccessToken {
		if err := oauth.SaveToken(ctx, account.ID, token); err != nil {
			return nil, err
		}
	}

	return insertCalendarEvent(ctx, outboundClient, calendarBaseURL, token.AccessToken, map[string]any{
		"summary":     stringParam(params, "summary"),
		"description": stringParam(params, "description"),
		"start":       map[string]string{"dateTime": start.Format(time.RFC3339)},
		"end":         map[string]string{"dateTime": end.Format(time.RFC3339)},
	})
}

func insertCalendarEvent(ctx context.Context, client *http.Client, baseURL, accessToken string, event map[string]any) (map[string]any, error) {
	payload, err := json.Marshal(event)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/calendars/primary/events", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+accessToken)

	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("google: request failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBody))
	if err != nil {
		return nil, fmt.Errorf("google: reading response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("google: calendar returned status %d", response.StatusCode)
	}

	var created struct {
		ID       string `json:"id"`
		HTMLLink string `json:"htmlLink"`
		Start    struct {
			DateTime string `json:"dateTime"`
		} `json:"start"`
		End struct {
			DateTime string `json:"dateTime"`
		} `json:"end"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		return nil, fmt.Errorf("google: decoding response: %w", err)
	}
	return map[string]any{
		"event_id":  created.ID,
		"html_link": created.HTMLLink,
		"start":     created.Start.DateTime,
		"end":       created.End.DateTime,
	}, nil
}
