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
	"strconv"
	"strings"
	"time"

	"github.com/hugoschool/area/backend/workflow"
)

const (
	defaultGoogleGmailAPIBase    = "https://gmail.googleapis.com/gmail/v1"
	defaultGoogleCalendarAPIBase = "https://www.googleapis.com/calendar/v3"
	googleAPITimeout             = 15 * time.Second
	// Calendar pages and full Gmail messages can legitimately exceed 2 MiB.
	googleMaxResponseBytes  = 8 << 20
	googleMaxEmailBodyBytes = 256 << 10
)

type googleAPIError struct {
	Status     int
	Reason     string
	Message    string
	RetryAfter time.Duration
}

func (e *googleAPIError) Error() string {
	if e == nil {
		return ""
	}
	detail := strings.TrimSpace(e.Message)
	if detail == "" {
		detail = e.Reason
	}
	if detail == "" {
		return fmt.Sprintf("google: API returned HTTP %d", e.Status)
	}
	return fmt.Sprintf("google: API returned HTTP %d: %s", e.Status, detail)
}

func (e *googleAPIError) scopeMissing() bool {
	if e == nil || e.Status != http.StatusForbidden {
		return false
	}
	switch e.Reason {
	case "insufficientPermissions", "ACCESS_TOKEN_SCOPE_INSUFFICIENT", "insufficientAuthenticationScopes":
		return true
	}
	lower := strings.ToLower(e.Message)
	return strings.Contains(lower, "insufficient authentication scopes") || strings.Contains(lower, "insufficient permission")
}

func (e *googleAPIError) unauthorized() bool {
	return e != nil && e.Status == http.StatusUnauthorized
}

func (e *googleAPIError) notFound() bool {
	return e != nil && e.Status == http.StatusNotFound
}

func (e *googleAPIError) gone() bool {
	return e != nil && e.Status == http.StatusGone
}

func (e *googleAPIError) rateLimited() bool {
	if e == nil {
		return false
	}
	if e.Status == http.StatusTooManyRequests || e.Status == http.StatusServiceUnavailable {
		return true
	}
	switch e.Reason {
	case "rateLimitExceeded", "userRateLimitExceeded", "dailyLimitExceeded", "quotaExceeded", "backendError":
		return true
	}
	return e.Status >= 500
}

func (r *Runtime) googleHTTPClient() *http.Client {
	if r != nil && r.client != nil {
		return r.client
	}
	allowPrivate := false
	if r != nil {
		allowPrivate = r.allowPrivateTargets
	}
	return newOutboundClient(allowPrivate)
}

func (r *Runtime) googleGmailBaseURL() (string, error) {
	return googleBaseURL(r.googleGmailAPIBase, defaultGoogleGmailAPIBase, "gmail")
}

func (r *Runtime) googleCalendarBaseURL() (string, error) {
	return googleBaseURL(r.googleCalendarAPIBase, defaultGoogleCalendarAPIBase, "calendar")
}

func googleBaseURL(override, fallback, name string) (string, error) {
	raw := strings.TrimSpace(override)
	if raw == "" {
		raw = fallback
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("google: invalid %s API base URL", name)
	}
	return strings.TrimRight(raw, "/"), nil
}

func googleJSONRequest(ctx context.Context, client *http.Client, method, endpoint, accessToken string, payload any) ([]byte, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(encoded)
	}
	callCtx, cancel := context.WithTimeout(ctx, googleAPITimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(callCtx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if accessToken != "" {
		request.Header.Set("Authorization", "Bearer "+accessToken)
	}
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("google: request failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, googleMaxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("google: reading response: %w", err)
	}
	if len(responseBody) > googleMaxResponseBytes {
		return nil, errors.New("google: API response exceeded size limit")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, googleErrorFromResponse(response, responseBody)
	}
	return responseBody, nil
}

func googleErrorFromResponse(response *http.Response, body []byte) error {
	apiErr := &googleAPIError{Status: response.StatusCode}
	if response != nil {
		if parsed, err := strconv.Atoi(strings.TrimSpace(response.Header.Get("Retry-After"))); err == nil && parsed > 0 {
			apiErr.RetryAfter = time.Duration(parsed) * time.Second
		}
	}
	var envelope struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
			Errors  []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &envelope) == nil {
		apiErr.Message = googleSafeText(envelope.Error.Message, 240)
		apiErr.Reason = envelope.Error.Status
		if len(envelope.Error.Errors) > 0 && envelope.Error.Errors[0].Reason != "" {
			apiErr.Reason = envelope.Error.Errors[0].Reason
		}
	}
	if apiErr.Message == "" {
		apiErr.Message = googleSafeText(string(body), 240)
	}
	return apiErr
}

func googleSafeText(value string, limit int) string {
	value = strings.TrimSpace(strings.Join(strings.Fields(value), " "))
	runes := []rune(value)
	if limit > 0 && len(runes) > limit {
		value = string(runes[:limit]) + "…"
	}
	return value
}

// withGoogleToken runs an API call with the engine-resolved token and retries
// once after a forced, serialized refresh when Google rejects the token.
func (r *Runtime) withGoogleToken(ctx context.Context, node workflow.NodeContext, call func(accessToken string) (map[string]any, error)) (map[string]any, error) {
	if err := requireGoogleAccount(node); err != nil {
		return nil, err
	}
	accessToken := node.Account.AccessToken
	out, err := call(accessToken)
	var apiErr *googleAPIError
	if err == nil || !errors.As(err, &apiErr) || !apiErr.unauthorized() {
		return out, err
	}
	fresh, refreshErr := r.accountTokenForProvider(ctx, node.UserID, node.Account.ID, googleService, accessToken)
	if refreshErr != nil {
		return nil, refreshErr
	}
	return call(fresh)
}

// googlePollToken resolves and refreshes a token for polling. rejectedToken is
// set after a 401 so a concurrent refresh is reused instead of repeated.
func (r *Runtime) googlePollToken(ctx context.Context, userID, accountID int64, rejectedToken string) (string, error) {
	return r.accountTokenForProvider(ctx, userID, accountID, googleService, rejectedToken)
}
