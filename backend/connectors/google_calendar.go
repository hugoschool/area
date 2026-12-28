package connectors

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hugoschool/area/backend/workflow"
)

const (
	googleCalendarPollPageLimit   = 200
	googleCalendarPollPageResults = 500
	googleCalendarOverlap         = 5 * time.Minute
)

type googleCalendarEvent struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	Summary     string `json:"summary"`
	Description string `json:"description"`
	HTMLLink    string `json:"htmlLink"`
	Created     string `json:"created"`
	Updated     string `json:"updated"`
	Organizer   struct {
		Email       string `json:"email"`
		DisplayName string `json:"displayName"`
	} `json:"organizer"`
	Attendees []struct {
		Email          string `json:"email"`
		DisplayName    string `json:"displayName"`
		ResponseStatus string `json:"responseStatus"`
	} `json:"attendees"`
	Start struct {
		DateTime string `json:"dateTime"`
		Date     string `json:"date"`
		TimeZone string `json:"timeZone"`
	} `json:"start"`
	End struct {
		DateTime string `json:"dateTime"`
		Date     string `json:"date"`
		TimeZone string `json:"timeZone"`
	} `json:"end"`
}

type googleCalendarListResult struct {
	Items         []googleCalendarEvent
	NextSyncToken string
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

	body, err := io.ReadAll(io.LimitReader(response.Body, googleMaxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("google: reading response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, googleErrorFromResponse(response, body)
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

func (r *Runtime) googleCalendarListEvents(ctx context.Context, accessToken, syncToken string) (googleCalendarListResult, error) {
	base, err := r.googleCalendarBaseURL()
	if err != nil {
		return googleCalendarListResult{}, err
	}
	var result googleCalendarListResult
	pageToken := ""
	for page := 0; page < googleCalendarPollPageLimit; page++ {
		query := url.Values{}
		query.Set("singleEvents", "true")
		query.Set("showDeleted", "true")
		query.Set("maxResults", strconv.Itoa(googleCalendarPollPageResults))
		if syncToken != "" {
			query.Set("syncToken", syncToken)
		}
		if pageToken != "" {
			query.Set("pageToken", pageToken)
		}
		body, err := googleJSONRequest(ctx, r.googleHTTPClient(), "GET", base+"/calendars/primary/events?"+query.Encode(), accessToken, nil)
		if err != nil {
			return googleCalendarListResult{}, err
		}
		var pageResponse struct {
			Items         []googleCalendarEvent `json:"items"`
			NextPageToken string                `json:"nextPageToken"`
			NextSyncToken string                `json:"nextSyncToken"`
		}
		if err := json.Unmarshal(body, &pageResponse); err != nil {
			return googleCalendarListResult{}, fmt.Errorf("google: decoding calendar events: %w", err)
		}
		result.Items = append(result.Items, pageResponse.Items...)
		if pageResponse.NextPageToken == "" {
			result.NextSyncToken = pageResponse.NextSyncToken
			break
		}
		pageToken = pageResponse.NextPageToken
	}
	if pageToken != "" && result.NextSyncToken == "" {
		if strings.TrimSpace(pageToken) != "" {
			return googleCalendarListResult{}, errors.New("google: calendar sync has too many pages; retry later")
		}
	}
	if strings.TrimSpace(result.NextSyncToken) == "" {
		return googleCalendarListResult{}, errors.New("google: calendar sync response is missing a sync token")
	}
	return result, nil
}

var googleCalendarStatusCancelled = "cancelled"

func googleCalendarEventPayload(event googleCalendarEvent) map[string]any {
	attendees := make([]any, 0, len(event.Attendees))
	for _, attendee := range event.Attendees {
		attendees = append(attendees, map[string]any{
			"email":           attendee.Email,
			"display_name":    attendee.DisplayName,
			"response_status": attendee.ResponseStatus,
		})
	}
	start := event.Start.DateTime
	if start == "" {
		start = event.Start.Date
	}
	end := event.End.DateTime
	if end == "" {
		end = event.End.Date
	}
	eventObject := map[string]any{
		"id":          event.ID,
		"summary":     event.Summary,
		"description": event.Description,
		"start":       start,
		"end":         end,
		"html_link":   event.HTMLLink,
		"organizer":   event.Organizer.Email,
		"attendees":   attendees,
		"status":      event.Status,
		"created":     event.Created,
		"updated":     event.Updated,
	}
	return map[string]any{
		"event_id":    event.ID,
		"summary":     event.Summary,
		"description": event.Description,
		"start":       start,
		"end":         end,
		"html_link":   event.HTMLLink,
		"organizer":   event.Organizer.Email,
		"attendees":   attendees,
		"status":      event.Status,
		"created":     event.Created,
		"event":       eventObject,
	}
}

func googleCalendarCreated(event googleCalendarEvent) (time.Time, bool) {
	raw := strings.TrimSpace(event.Created)
	if raw == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, false
	}
	return parsed.UTC(), true
}

func googleCalendarBaselineCursor(listed googleCalendarListResult, now time.Time) googleCalendarCursor {
	threshold := now.Add(-googleCalendarOverlap)
	seen := make(map[string]string)
	for _, event := range listed.Items {
		if strings.TrimSpace(event.ID) == "" || event.Status == googleCalendarStatusCancelled {
			continue
		}
		if created, ok := googleCalendarCreated(event); ok && !created.Before(threshold) {
			seen[event.ID] = created.Format(time.RFC3339Nano)
		}
	}
	return googleCalendarCursor{
		SyncToken: listed.NextSyncToken,
		Watermark: now.UTC(),
		Seen:      seen,
	}
}

func sortGoogleCalendarEvents(events []googleCalendarEvent) {
	sort.SliceStable(events, func(i, j int) bool {
		left, _ := googleCalendarCreated(events[i])
		right, _ := googleCalendarCreated(events[j])
		return left.Before(right)
	})
}

func (r *Runtime) pollGoogleCalendar(ctx context.Context, subscription googlePollSubscription, accessToken string, dispatch workflow.ProviderEventDispatcher) error {
	cursor := googleCalendarCursor{}
	if raw, ok, err := r.loadGoogleCursor(ctx, subscription.AccountID, googleCursorResourceCalendar); err != nil {
		return err
	} else if ok {
		if err := decodeGoogleCursor(raw, &cursor); err != nil {
			return err
		}
	}
	if strings.TrimSpace(cursor.SyncToken) == "" {
		baseline, err := r.googleCalendarListEvents(ctx, accessToken, "")
		if err != nil {
			return err
		}
		next := googleCalendarBaselineCursor(baseline, time.Now().UTC())
		return r.saveGoogleCursor(ctx, subscription.AccountID, googleCursorResourceCalendar, next)
	}
	listed, err := r.googleCalendarListEvents(ctx, accessToken, cursor.SyncToken)
	var apiErr *googleAPIError
	if err != nil && errors.As(err, &apiErr) && apiErr.gone() {
		baseline, baselineErr := r.googleCalendarListEvents(ctx, accessToken, "")
		if baselineErr != nil {
			return baselineErr
		}
		next := googleCalendarBaselineCursor(baseline, time.Now().UTC())
		return r.saveGoogleCursor(ctx, subscription.AccountID, googleCursorResourceCalendar, next)
	}
	if err != nil {
		return err
	}
	sortGoogleCalendarEvents(listed.Items)
	watermark := cursor.Watermark
	if watermark.IsZero() {
		watermark = time.Now().UTC()
	}
	threshold := watermark.Add(-googleCalendarOverlap)
	seen := cursor.Seen
	if seen == nil {
		seen = map[string]string{}
	}
	emitted := make(map[string]string, len(seen)+len(listed.Items))
	for id, created := range seen {
		if parsed, err := time.Parse(time.RFC3339Nano, created); err == nil && !parsed.Before(threshold) {
			emitted[id] = created
		}
	}
	nextWatermark := watermark
	pollNow := time.Now().UTC()
	if pollNow.After(nextWatermark) {
		nextWatermark = pollNow
	}
	for _, event := range listed.Items {
		if strings.TrimSpace(event.ID) == "" || event.Status == googleCalendarStatusCancelled {
			continue
		}
		created, ok := googleCalendarCreated(event)
		if !ok || created.Before(threshold) {
			continue
		}
		if _, exists := emitted[event.ID]; exists {
			continue
		}
		occurrence := subscription.AccountKey + ":" + event.ID + ":" + created.Format(time.RFC3339Nano)
		providerEvent := workflow.ProviderEvent{
			Service:    googleService,
			Event:      googleEventCalendarCreated,
			Occurrence: occurrence,
			Payload:    googleCalendarEventPayload(event),
			ReceivedAt: time.Now().UTC(),
			UserID:     subscription.UserID,
			AccountID:  subscription.AccountID,
		}
		if err := dispatch(ctx, providerEvent); err != nil {
			return err
		}
		emitted[event.ID] = created.Format(time.RFC3339Nano)
		if created.After(nextWatermark) {
			nextWatermark = created
		}
	}
	pruned := make(map[string]string)
	newThreshold := nextWatermark.Add(-googleCalendarOverlap)
	for id, created := range emitted {
		if parsed, err := time.Parse(time.RFC3339Nano, created); err == nil && !parsed.Before(newThreshold) {
			pruned[id] = created
		}
	}
	next := googleCalendarCursor{
		SyncToken: listed.NextSyncToken,
		Watermark: nextWatermark,
		Seen:      pruned,
	}
	return r.saveGoogleCursor(ctx, subscription.AccountID, googleCursorResourceCalendar, next)
}

type googleCalendarCursor struct {
	SyncToken string            `json:"sync_token"`
	Watermark time.Time         `json:"watermark"`
	Seen      map[string]string `json:"seen,omitempty"`
}
