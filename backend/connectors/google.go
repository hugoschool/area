package connectors

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hugoschool/area/backend/workflow"
)

const (
	googleService = "google"

	googleActionEmailReceived = "email_received"
	googleActionEventCreated  = "event_created"
	googleReactionSendEmail   = "send_email"
	googleReactionCreateEvent = "create_event"

	googleEventEmailReceived   = "EMAIL_RECEIVED"
	googleEventCalendarCreated = "EVENT_CREATED"
)

func registerGoogle(catalog *workflow.Catalog, runtime *Runtime) error {
	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service:         googleService,
		Name:            googleActionEmailReceived,
		DisplayName:     "Email received",
		Description:     "Starts when a new email arrives in the inbox of the linked Google account.",
		Trigger:         workflow.TriggerEvent,
		RequiresAccount: true,
		Params: []workflow.Param{
			{Key: "from", Label: "From contains", Type: workflow.ParamString, Description: "Optional sender name or address filter."},
			{Key: "subject", Label: "Subject contains", Type: workflow.ParamString, Description: "Optional subject filter."},
		},
		Publishes: []workflow.Publish{
			{Key: "message_id", Type: workflow.PublishString, Description: "Gmail message ID."},
			{Key: "thread_id", Type: workflow.PublishString, Description: "Gmail thread ID."},
			{Key: "from", Type: workflow.PublishString, Description: "Sender header."},
			{Key: "to", Type: workflow.PublishString, Description: "To header."},
			{Key: "cc", Type: workflow.PublishString, Description: "Cc header."},
			{Key: "subject", Type: workflow.PublishString, Description: "Decoded subject."},
			{Key: "snippet", Type: workflow.PublishString, Description: "Gmail message snippet."},
			{Key: "body", Type: workflow.PublishString, Description: "Extracted text body, capped at 256 KiB."},
			{Key: "timestamp", Type: workflow.PublishString, Description: "Message timestamp in RFC 3339 format."},
			{Key: "labels", Type: workflow.PublishArray, Description: "Gmail label IDs."},
			{Key: "message", Type: workflow.PublishObject, Description: "Normalized email object."},
		},
	}); err != nil {
		return err
	}
	if err := catalog.RegisterAction(workflow.ActionDefinition{
		Service:         googleService,
		Name:            googleActionEventCreated,
		DisplayName:     "Calendar event created",
		Description:     "Starts when a new event is created in the primary Google Calendar of the linked account.",
		Trigger:         workflow.TriggerEvent,
		RequiresAccount: true,
		Params:          []workflow.Param{},
		Publishes: []workflow.Publish{
			{Key: "event_id", Type: workflow.PublishString, Description: "Google Calendar event ID."},
			{Key: "summary", Type: workflow.PublishString, Description: "Event title."},
			{Key: "description", Type: workflow.PublishString, Description: "Event description."},
			{Key: "start", Type: workflow.PublishString, Description: "RFC 3339 start date-time or date for all-day events."},
			{Key: "end", Type: workflow.PublishString, Description: "RFC 3339 end date-time or date for all-day events."},
			{Key: "html_link", Type: workflow.PublishString, Description: "Google Calendar event link."},
			{Key: "organizer", Type: workflow.PublishString, Description: "Organizer email address."},
			{Key: "attendees", Type: workflow.PublishArray, Description: "Event attendees."},
			{Key: "status", Type: workflow.PublishString, Description: "Event status."},
			{Key: "created", Type: workflow.PublishString, Description: "Creation timestamp in RFC 3339 format."},
			{Key: "event", Type: workflow.PublishObject, Description: "Normalized event object."},
		},
	}); err != nil {
		return err
	}
	if err := catalog.RegisterActionEventHandler(googleService, googleActionEmailReceived, workflow.ProviderEventHandlerFunc(handleGoogleEmailReceived)); err != nil {
		return err
	}
	if err := catalog.RegisterActionEventHandler(googleService, googleActionEventCreated, workflow.ProviderEventHandlerFunc(handleGoogleCalendarEventCreated)); err != nil {
		return err
	}

	if err := catalog.RegisterReaction(workflow.ReactionDefinition{
		Service:         googleService,
		Name:            googleReactionSendEmail,
		DisplayName:     "Send email",
		Description:     "Sends a plain-text email from the linked Gmail account.",
		RequiresAccount: true,
		Params: []workflow.Param{
			{Key: "to", Label: "To", Type: workflow.ParamString, Required: true, Description: "Comma-separated recipient email addresses."},
			{Key: "subject", Label: "Subject", Type: workflow.ParamString, Required: true, Description: "Email subject."},
			{Key: "body", Label: "Body", Type: workflow.ParamText, Required: true, Description: "Plain-text email body."},
		},
		Publishes: []workflow.Publish{
			{Key: "message_id", Type: workflow.PublishString, Description: "Sent Gmail message ID."},
			{Key: "thread_id", Type: workflow.PublishString, Description: "Sent Gmail thread ID."},
			{Key: "label_ids", Type: workflow.PublishArray, Description: "Labels applied to the sent message."},
		},
	}, workflow.ReactionFunc(runtime.sendGmailMessage)); err != nil {
		return err
	}
	if err := catalog.RegisterReaction(workflow.ReactionDefinition{
		Service:         googleService,
		Name:            googleReactionCreateEvent,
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
	}, workflow.ReactionFunc(runtime.createCalendarEvent)); err != nil {
		return err
	}
	if err := catalog.RegisterAccountTokenRefresher(googleService, googleAccountTokenRefresher{runtime: runtime}); err != nil {
		return err
	}
	return catalog.RegisterProviderEventSource(newGoogleEventSource(runtime))
}

func requireGoogleAccount(node workflow.NodeContext) error {
	if node.Account == nil || strings.TrimSpace(node.Account.AccessToken) == "" {
		return errors.New("google: a linked Google account is required")
	}
	if node.Account.Provider != "" && node.Account.Provider != googleService {
		return errors.New("google: linked account is not a Google account")
	}
	return nil
}

func (r *Runtime) createCalendarEvent(ctx context.Context, node workflow.NodeContext) (map[string]any, error) {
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
	if err := requireGoogleAccount(node); err != nil {
		return nil, err
	}
	payload := map[string]any{
		"summary":     stringParam(params, "summary"),
		"description": stringParam(params, "description"),
		"start":       map[string]string{"dateTime": start.Format(time.RFC3339)},
		"end":         map[string]string{"dateTime": end.Format(time.RFC3339)},
	}
	baseURL, err := r.googleCalendarBaseURL()
	if err != nil {
		return nil, err
	}
	return r.withGoogleToken(ctx, node, func(accessToken string) (map[string]any, error) {
		return insertCalendarEvent(ctx, r.googleHTTPClient(), baseURL, accessToken, payload)
	})
}

func handleGoogleEmailReceived(_ context.Context, request workflow.ProviderEventRequest) ([]workflow.ProviderEventMatch, error) {
	if request.Event != googleEventEmailReceived || request.UserID <= 0 || request.AccountID <= 0 {
		return nil, nil
	}
	fromFilter := strings.ToLower(strings.TrimSpace(stringParam(request.Node.Params, "from")))
	subjectFilter := strings.ToLower(strings.TrimSpace(stringParam(request.Node.Params, "subject")))
	from := payloadString(request.Payload, "from")
	subject := payloadString(request.Payload, "subject")
	if fromFilter != "" && !strings.Contains(strings.ToLower(from), fromFilter) {
		return nil, nil
	}
	if subjectFilter != "" && !strings.Contains(strings.ToLower(subject), subjectFilter) {
		return nil, nil
	}
	if strings.TrimSpace(request.Occurrence) == "" {
		return nil, nil
	}
	return []workflow.ProviderEventMatch{{
		EventKey: "google:gmail:" + request.Occurrence,
		Payload:  cloneGoogleMap(request.Payload),
	}}, nil
}

func handleGoogleCalendarEventCreated(_ context.Context, request workflow.ProviderEventRequest) ([]workflow.ProviderEventMatch, error) {
	if request.Event != googleEventCalendarCreated || request.UserID <= 0 || request.AccountID <= 0 {
		return nil, nil
	}
	if strings.TrimSpace(request.Occurrence) == "" {
		return nil, nil
	}
	return []workflow.ProviderEventMatch{{
		EventKey: "google:calendar:" + request.Occurrence,
		Payload:  cloneGoogleMap(request.Payload),
	}}, nil
}

func payloadString(payload map[string]any, key string) string {
	value, _ := payload[key].(string)
	return value
}

func cloneGoogleMap(input map[string]any) map[string]any {
	if input == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(input))
	for key, value := range input {
		switch typed := value.(type) {
		case map[string]any:
			out[key] = cloneGoogleMap(typed)
		case []any:
			copied := make([]any, len(typed))
			for i, item := range typed {
				if nested, ok := item.(map[string]any); ok {
					copied[i] = cloneGoogleMap(nested)
				} else {
					copied[i] = item
				}
			}
			out[key] = copied
		default:
			out[key] = value
		}
	}
	return out
}
