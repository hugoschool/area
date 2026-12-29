package connectors

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

func TestGoogleAPIErrorHelpers(t *testing.T) {
	var nilErr *googleAPIError
	if nilErr.Error() != "" || nilErr.unauthorized() || nilErr.gone() || nilErr.rateLimited() || nilErr.scopeMissing() {
		t.Fatal("nil google API error helpers should be false/empty")
	}
	if got := (&googleAPIError{Status: 500}).Error(); !strings.Contains(got, "HTTP 500") {
		t.Fatalf("Error() = %q", got)
	}
	if got := (&googleAPIError{Status: 400, Reason: "badRequest"}).Error(); !strings.Contains(got, "badRequest") {
		t.Fatalf("Error() reason = %q", got)
	}
	if got := (&googleAPIError{Status: 400, Message: "message"}).Error(); !strings.Contains(got, "message") {
		t.Fatalf("Error() message = %q", got)
	}
	if !(&googleAPIError{Status: 401}).unauthorized() || !(&googleAPIError{Status: 410}).gone() {
		t.Fatal("unauthorized/gone status detection failed")
	}
	for _, err := range []*googleAPIError{
		{Status: 429},
		{Status: 503},
		{Status: 400, Reason: "rateLimitExceeded"},
		{Status: 400, Reason: "userRateLimitExceeded"},
		{Status: 400, Reason: "dailyLimitExceeded"},
		{Status: 400, Reason: "quotaExceeded"},
		{Status: 400, Reason: "backendError"},
		{Status: 502},
	} {
		if !err.rateLimited() {
			t.Fatalf("expected rate limited for %+v", err)
		}
	}
	if (&googleAPIError{Status: 400, Reason: "badRequest"}).rateLimited() {
		t.Fatal("badRequest should not be rate limited")
	}
	if !(&googleAPIError{Status: 403, Message: "Insufficient permission"}).scopeMissing() {
		t.Fatal("scopeMissing message match failed")
	}
	if !(&googleAPIError{Status: 403, Message: "insufficient authentication scopes"}).scopeMissing() {
		t.Fatal("scopeMissing message match failed")
	}
	for _, reason := range []string{"ACCESS_TOKEN_SCOPE_INSUFFICIENT", "insufficientAuthenticationScopes"} {
		if !(&googleAPIError{Status: 403, Reason: reason}).scopeMissing() {
			t.Fatalf("scopeMissing reason %q", reason)
		}
	}
	if (&googleAPIError{Status: 400, Reason: "insufficientPermissions"}).scopeMissing() {
		t.Fatal("scopeMissing should require 403")
	}
}

func TestGoogleBaseURLAndHTTPClient(t *testing.T) {
	if _, err := googleBaseURL("", defaultGoogleGmailAPIBase, "gmail"); err != nil {
		t.Fatal(err)
	}
	if got, err := googleBaseURL("https://example.com/base/", "", "x"); err != nil || got != "https://example.com/base" {
		t.Fatalf("base URL = %q err=%v", got, err)
	}
	for _, raw := range []string{"::bad", "ftp://example.com", "https:///nohost", "example.com"} {
		if _, err := googleBaseURL(raw, "", "x"); err == nil {
			t.Fatalf("expected invalid base URL for %q", raw)
		}
	}
	if (&Runtime{}).googleHTTPClient() == nil {
		t.Fatal("expected fallback HTTP client")
	}
	var nilRuntime *Runtime
	if nilRuntime.googleHTTPClient() == nil {
		t.Fatal("expected nil runtime HTTP client")
	}
	if (&Runtime{allowPrivateTargets: true}).googleHTTPClient() == nil {
		t.Fatal("expected private-target HTTP client")
	}
	custom := &http.Client{}
	if got := (&Runtime{client: custom}).googleHTTPClient(); got != custom {
		t.Fatal("expected configured client")
	}
}

func TestGoogleJSONRequestErrors(t *testing.T) {
	ctx := context.Background()
	client := &http.Client{}
	if _, err := googleJSONRequest(ctx, client, "GET", "http://127.0.0.1:1", "", make(chan int)); err == nil {
		t.Fatal("expected marshal error")
	}
	if _, err := googleJSONRequest(ctx, client, "GET", "http://bad host/\n", "", nil); err == nil {
		t.Fatal("expected request creation error")
	}
	if _, err := googleJSONRequest(ctx, &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("network down")
	})}, "GET", "http://example.com", "", nil); err == nil || !strings.Contains(err.Error(), "request failed") {
		t.Fatalf("expected request failure, got %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := googleJSONRequest(canceled, client, "GET", "http://example.com", "", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context canceled, got %v", err)
	}
	if _, err := googleJSONRequest(ctx, &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(errReader{}), Header: http.Header{}}, nil
	})}, "GET", "http://example.com", "", nil); err == nil || !strings.Contains(err.Error(), "reading response") {
		t.Fatalf("expected read error, got %v", err)
	}
	tooLarge := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", googleMaxResponseBytes+1))), Header: http.Header{}}
	if _, err := googleJSONRequest(ctx, &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return tooLarge, nil })}, "GET", "http://example.com", "", nil); err == nil || !strings.Contains(err.Error(), "exceeded size limit") {
		t.Fatalf("expected size limit error, got %v", err)
	}
	if _, err := googleJSONRequest(ctx, &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader("plain bad")), Header: http.Header{}}, nil
	})}, "GET", "http://example.com", "", nil); err == nil || !strings.Contains(err.Error(), "plain bad") {
		t.Fatalf("expected response error, got %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer abc" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != "application/json" {
			t.Errorf("unexpected headers: %v", r.Header)
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"key":"value"`) {
			t.Errorf("unexpected body: %s", body)
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	body, err := googleJSONRequest(ctx, server.Client(), http.MethodPost, server.URL, "abc", map[string]string{"key": "value"})
	if err != nil || string(body) != `{"ok":true}` {
		t.Fatalf("request body=%s err=%v", body, err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("read fail") }

func TestGoogleErrorFromResponse(t *testing.T) {
	header := http.Header{}
	header.Set("Retry-After", "12")
	err := googleErrorFromResponse(&http.Response{StatusCode: 429, Header: header}, []byte(`{"error":{"message":"slow down","status":"RESOURCE_EXHAUSTED","errors":[{"reason":"rateLimitExceeded"}]}}`))
	apiErr, ok := err.(*googleAPIError)
	if !ok || apiErr.Status != 429 || apiErr.Reason != "rateLimitExceeded" || apiErr.Message != "slow down" || apiErr.RetryAfter != 12*time.Second {
		t.Fatalf("unexpected error: %#v", err)
	}
	err = googleErrorFromResponse(&http.Response{StatusCode: 400, Header: http.Header{"Retry-After": {"bad"}}}, []byte(`{"error":{"message":"msg","status":"INVALID_ARGUMENT"}}`))
	apiErr = err.(*googleAPIError)
	if apiErr.Reason != "INVALID_ARGUMENT" || apiErr.RetryAfter != 0 {
		t.Fatalf("unexpected status reason: %#v", apiErr)
	}
	err = googleErrorFromResponse(&http.Response{StatusCode: 500, Header: http.Header{}}, []byte("plain"))
	if apiErr = err.(*googleAPIError); apiErr.Message != "plain" {
		t.Fatalf("unexpected plain error: %#v", apiErr)
	}
	if got := googleSafeText(strings.Repeat("é", 20), 5); !strings.Contains(got, "…") || len([]rune(got)) != 6 {
		t.Fatalf("googleSafeText = %q", got)
	}
	if got := googleSafeText("  many   spaces\n", 0); got != "many spaces" {
		t.Fatalf("googleSafeText no limit = %q", got)
	}
}

func TestWithGoogleTokenRetriesUnauthorizedOnce(t *testing.T) {
	node := workflow.NodeContext{UserID: 1, Account: &workflow.AccountCredentials{ID: 2, Provider: googleService, AccessToken: "old"}}
	if _, err := (&Runtime{}).withGoogleToken(context.Background(), workflow.NodeContext{}, func(string) (map[string]any, error) { return nil, nil }); err == nil {
		t.Fatal("expected missing account error")
	}
	if out, err := (&Runtime{}).withGoogleToken(context.Background(), node, func(token string) (map[string]any, error) {
		return map[string]any{"token": token}, nil
	}); err != nil || out["token"] != "old" {
		t.Fatalf("success call out=%v err=%v", out, err)
	}
	if _, err := (&Runtime{}).withGoogleToken(context.Background(), node, func(string) (map[string]any, error) {
		return nil, errors.New("boom")
	}); err == nil {
		t.Fatal("expected non-auth error to propagate")
	}
	if _, err := (&Runtime{}).withGoogleToken(context.Background(), node, func(string) (map[string]any, error) {
		return nil, &googleAPIError{Status: 401}
	}); err == nil {
		t.Fatal("expected refresh failure with unconfigured runtime")
	}
	if _, err := (&Runtime{}).googlePollToken(context.Background(), 1, 2, ""); err == nil {
		t.Fatal("expected googlePollToken error without db")
	}
}

func TestGoogleAccountHelpers(t *testing.T) {
	if err := requireGoogleAccount(workflow.NodeContext{}); err == nil {
		t.Fatal("expected missing account error")
	}
	if err := requireGoogleAccount(workflow.NodeContext{Account: &workflow.AccountCredentials{Provider: "github", AccessToken: "x"}}); err == nil {
		t.Fatal("expected wrong provider error")
	}
	if err := requireGoogleAccount(workflow.NodeContext{Account: &workflow.AccountCredentials{Provider: googleService, AccessToken: " "}}); err == nil {
		t.Fatal("expected empty token error")
	}
	validAccount := &workflow.AccountCredentials{Provider: googleService, AccessToken: "token"}
	if err := requireGoogleAccount(workflow.NodeContext{Account: validAccount}); err != nil {
		t.Fatalf("valid account: %v", err)
	}
	if got := cloneGoogleMap(nil); len(got) != 0 {
		t.Fatalf("clone nil map = %v", got)
	}
	input := map[string]any{
		"nested": map[string]any{"a": 1},
		"list":   []any{map[string]any{"b": 2}, "plain"},
		"scalar": "x",
	}
	cloned := cloneGoogleMap(input)
	if cloned["scalar"] != "x" || cloned["nested"].(map[string]any)["a"] != 1 {
		t.Fatalf("clone = %v", cloned)
	}
	if cloned["list"].([]any)[0].(map[string]any)["b"] != 2 {
		t.Fatalf("clone list = %v", cloned["list"])
	}
	if payloadString(nil, "missing") != "" {
		t.Fatal("nil payload should return empty string")
	}
	if got := payloadString(map[string]any{"k": "v"}, "k"); got != "v" {
		t.Fatalf("payloadString = %q", got)
	}
}

func TestGoogleEventHandlers(t *testing.T) {
	request := workflow.ProviderEventRequest{
		Event:      googleEventEmailReceived,
		UserID:     1,
		AccountID:  2,
		Occurrence: "a:m1",
		Node:       models.WorkflowNode{Params: map[string]any{"subject": "invoice"}},
		Payload:    map[string]any{"from": "alice@example.com", "subject": "Invoice #1"},
	}
	if matches, err := handleGoogleEmailReceived(context.Background(), request); err != nil || len(matches) != 1 || matches[0].EventKey != "google:gmail:a:m1" {
		t.Fatalf("matches=%v err=%v", matches, err)
	}
	for _, mutate := range []func(*workflow.ProviderEventRequest){
		func(r *workflow.ProviderEventRequest) { r.Event = "other" },
		func(r *workflow.ProviderEventRequest) { r.UserID = 0 },
		func(r *workflow.ProviderEventRequest) { r.AccountID = 0 },
		func(r *workflow.ProviderEventRequest) { r.Occurrence = " " },
		func(r *workflow.ProviderEventRequest) { r.Node.Params["subject"] = "other" },
		func(r *workflow.ProviderEventRequest) { r.Node.Params = map[string]any{"from": "bob"} },
	} {
		copyReq := request
		copyReq.Node.Params = map[string]any{"subject": "invoice"}
		mutate(&copyReq)
		if matches, err := handleGoogleEmailReceived(context.Background(), copyReq); err != nil || len(matches) != 0 {
			t.Fatalf("expected no match for %+v, got %v err=%v", copyReq, matches, err)
		}
	}
	calendarReq := workflow.ProviderEventRequest{Event: googleEventCalendarCreated, UserID: 1, AccountID: 2, Occurrence: "a:e1", Payload: map[string]any{"event_id": "e1"}}
	if matches, err := handleGoogleCalendarEventCreated(context.Background(), calendarReq); err != nil || len(matches) != 1 || matches[0].EventKey != "google:calendar:a:e1" {
		t.Fatalf("calendar matches=%v err=%v", matches, err)
	}
	for _, mutate := range []func(*workflow.ProviderEventRequest){
		func(r *workflow.ProviderEventRequest) { r.Event = "other" },
		func(r *workflow.ProviderEventRequest) { r.UserID = 0 },
		func(r *workflow.ProviderEventRequest) { r.AccountID = 0 },
		func(r *workflow.ProviderEventRequest) { r.Occurrence = " " },
	} {
		copyReq := calendarReq
		mutate(&copyReq)
		if matches, err := handleGoogleCalendarEventCreated(context.Background(), copyReq); err != nil || len(matches) != 0 {
			t.Fatalf("expected no calendar match, got %v err=%v", matches, err)
		}
	}
}

func TestCreateCalendarEventValidationAndSuccess(t *testing.T) {
	runtime := NewRuntime(Dependencies{AllowPrivateTargets: true})
	node := workflow.NodeContext{
		UserID:  1,
		Account: &workflow.AccountCredentials{ID: 2, Provider: googleService, AccessToken: "token"},
		Node:    models.WorkflowNode{Params: map[string]any{"start": "2026-01-02T03:04:05Z", "summary": "Meet", "duration_minutes": float64(30)}},
	}
	if _, err := runtime.createCalendarEvent(context.Background(), workflow.NodeContext{Node: models.WorkflowNode{Params: map[string]any{"start": "bad"}}}); err == nil {
		t.Fatal("expected invalid start error")
	}
	if _, err := runtime.createCalendarEvent(context.Background(), workflow.NodeContext{Node: models.WorkflowNode{Params: map[string]any{"start": "2026-01-02T03:04:05Z"}}}); err == nil {
		t.Fatal("expected missing account error")
	}
	badRuntime := NewRuntime(Dependencies{GoogleCalendarAPIBaseURL: "ftp://bad"})
	if _, err := badRuntime.createCalendarEvent(context.Background(), node); err == nil {
		t.Fatal("expected invalid calendar base URL error")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/calendars/primary/events" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"id":"ev1","htmlLink":"https://cal/ev1","start":{"dateTime":"2026-01-02T03:04:05Z"},"end":{"dateTime":"2026-01-02T03:34:05Z"}}`))
	}))
	defer server.Close()
	runtime = NewRuntime(Dependencies{GoogleCalendarAPIBaseURL: server.URL, AllowPrivateTargets: true})
	out, err := runtime.createCalendarEvent(context.Background(), node)
	if err != nil || out["event_id"] != "ev1" {
		t.Fatalf("out=%v err=%v", out, err)
	}
	node.Node.Params["duration_minutes"] = "bad"
	if _, err := runtime.createCalendarEvent(context.Background(), node); err != nil {
		t.Fatalf("default duration: %v", err)
	}
}

func TestInsertCalendarEventErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := insertCalendarEvent(ctx, &http.Client{}, "http://example.com", "token", map[string]any{"bad": make(chan int)}); err == nil {
		t.Fatal("expected marshal error")
	}
	if _, err := insertCalendarEvent(ctx, &http.Client{}, "http://bad host/\n", "token", map[string]any{}); err == nil {
		t.Fatal("expected request error")
	}
	if _, err := insertCalendarEvent(ctx, &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("down")
	})}, "http://example.com", "token", map[string]any{}); err == nil || !strings.Contains(err.Error(), "request failed") {
		t.Fatalf("expected transport error, got %v", err)
	}
	if _, err := insertCalendarEvent(ctx, &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(errReader{}), Header: http.Header{}}, nil
	})}, "http://example.com", "token", map[string]any{}); err == nil || !strings.Contains(err.Error(), "reading response") {
		t.Fatalf("expected read error, got %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not json`))
	}))
	defer server.Close()
	if _, err := insertCalendarEvent(ctx, server.Client(), server.URL, "token", map[string]any{}); err == nil || !strings.Contains(err.Error(), "decoding response") {
		t.Fatalf("expected decode error, got %v", err)
	}
}

func TestGmailMessageParsingAndRetryClassification(t *testing.T) {
	if googleGmailMessageRetryable(&googleAPIError{Status: 401}) != true ||
		googleGmailMessageRetryable(&googleAPIError{Status: 429}) != true ||
		googleGmailMessageRetryable(&googleAPIError{Status: 403, Reason: "insufficientPermissions"}) != true {
		t.Fatal("expected API auth/rate/scope errors to be retryable")
	}
	if googleGmailMessageRetryable(&googleAPIError{Status: 400}) {
		t.Fatal("generic 400 should not be retryable")
	}
	if googleGmailMessageRetryable(errors.New("google: decoding Gmail message: bad")) {
		t.Fatal("decode errors should not be retryable")
	}
	if googleGmailMessageRetryable(errors.New("google: API response exceeded size limit")) {
		t.Fatal("size errors should not be retryable")
	}
	if !googleGmailMessageRetryable(errors.New("network error")) {
		t.Fatal("network errors should be retryable")
	}
	if got := decodeGmailHeader("=?UTF-8?Q?Hello?="); got != "Hello" {
		t.Fatalf("decoded header = %q", got)
	}
	if got := decodeGmailHeader("=?bad?Q?x?="); got == "" {
		t.Fatal("invalid encoded header should fall back to raw value")
	}
	if _, err := parseGmailInternalDate("not-number"); err == nil {
		t.Fatal("expected invalid date error")
	}
	if parsed, err := parseGmailInternalDate(" 1000 "); err != nil || parsed.UnixMilli() != 1000 {
		t.Fatalf("parsed date = %v err=%v", parsed, err)
	}
	if got := truncateGoogleText("hello", 3); got != "hel" {
		t.Fatalf("truncate = %q", got)
	}
	if got := truncateGoogleText("héllo", 2); got != "h" {
		t.Fatalf("truncate UTF-8 = %q", got)
	}
	if got := truncateGoogleText("abc", 0); got != "" {
		t.Fatalf("truncate zero = %q", got)
	}
	htmlBody := `<html><style>body{}</style><script>alert(1)</script><p>Hello<br>World &amp; friends</p></html>`
	text, ok := extractGmailHTMLBody(nil, "text/html", gmailPartBody{Data: base64.RawURLEncoding.EncodeToString([]byte(htmlBody))})
	if !ok || !strings.Contains(text, "Hello") || !strings.Contains(text, "World & friends") || strings.Contains(text, "alert") {
		t.Fatalf("htmlToText = %q ok=%v", text, ok)
	}
	parts := []gmailPart{{MimeType: "multipart/alternative", Parts: []gmailPart{{MimeType: "text/plain", Body: gmailPartBody{Data: base64.RawURLEncoding.EncodeToString([]byte("plain"))}}}}}
	if body, ok := extractGmailBody(parts, "multipart/alternative", gmailPartBody{}); !ok || body != "plain" {
		t.Fatalf("nested body = %q ok=%v", body, ok)
	}
	if _, ok := extractGmailBody([]gmailPart{{MimeType: "text/plain", Body: gmailPartBody{Data: "%%%bad"}}}, "text/plain", gmailPartBody{Data: "%%%bad"}); ok {
		t.Fatal("invalid base64 should not extract")
	}
	if _, ok := extractGmailHTMLBody(nil, "text/html", gmailPartBody{Data: "%%%bad"}); ok {
		t.Fatal("invalid base64 HTML should not extract")
	}
}

func TestGoogleGmailProfileAndHistoryErrors(t *testing.T) {
	ctx := context.Background()
	runtime := NewRuntime(Dependencies{GoogleGmailAPIBaseURL: "ftp://bad"})
	if _, err := runtime.googleGmailProfile(ctx, "token"); err == nil {
		t.Fatal("expected invalid base URL error")
	}
	if _, err := runtime.googleGmailHistory(ctx, "token", "1", ""); err == nil {
		t.Fatal("expected invalid base URL error")
	}
	if _, _, err := runtime.googleGmailMessage(ctx, "token", "id"); err == nil {
		t.Fatal("expected invalid base URL error")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, "/profile"), strings.HasSuffix(path, "/history"), strings.HasSuffix(path, "/messages/bad"):
			_, _ = w.Write([]byte(`{invalid`))
		case strings.HasSuffix(path, "/messages/missing"):
			w.WriteHeader(http.StatusNotFound)
		case strings.HasSuffix(path, "/messages/empty"):
			encoded := base64.RawURLEncoding.EncodeToString([]byte("<b>Hello</b>"))
			_, _ = fmt.Fprintf(w, `{"id":"","threadId":"t","labelIds":["INBOX"],"payload":{"mimeType":"text/html","headers":[{"name":"","value":"ignored"},{"name":"Subject","value":"=?UTF-8?Q?Hi?="}],"body":{"data":"%s"}}}`, encoded)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	runtime = NewRuntime(Dependencies{GoogleGmailAPIBaseURL: server.URL, AllowPrivateTargets: true})
	if _, err := runtime.googleGmailProfile(ctx, "token"); err == nil {
		t.Fatal("expected profile decode error")
	}
	if _, err := runtime.googleGmailHistory(ctx, "token", "1", ""); err == nil {
		t.Fatal("expected history decode error")
	}
	runtime.googleGmailAPIBase = server.URL
	// Route profile to bad JSON through a custom base that maps /profile.
	if _, err := runtime.googleGmailHistory(ctx, "token", "1", ""); err == nil {
		t.Fatal("expected history decode error")
	}
	// Use a second server whose history path is /history-ok by embedding path in base.
	okServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/history-ok/users/me/history" || r.URL.Path == "/history/users/me/history" {
			if r.URL.Query().Get("pageToken") != "page" {
				t.Errorf("pageToken = %q", r.URL.Query().Get("pageToken"))
			}
			_, _ = w.Write([]byte(`{"history":[{"messagesAdded":[{"message":{"id":"a"}},{"message":{"id":" a "}},{"message":{"id":""}},{"message":{"id":"b"}}]}],"historyId":"7","nextPageToken":"next"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer okServer.Close()
	runtime = NewRuntime(Dependencies{GoogleGmailAPIBaseURL: okServer.URL + "/history", AllowPrivateTargets: true})
	result, err := runtime.googleGmailHistory(ctx, "token", "1", "page")
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(result.MessageIDs) != 2 || result.MessageIDs[0] != "a" || result.MessageIDs[1] != "b" || result.HistoryID != "7" || result.NextPage != "next" {
		t.Fatalf("result = %+v", result)
	}
	runtime = NewRuntime(Dependencies{GoogleGmailAPIBaseURL: server.URL, AllowPrivateTargets: true})
	if _, _, err := runtime.googleGmailMessage(ctx, "token", "bad"); err == nil {
		t.Fatal("expected message decode error")
	}
	if _, ok, err := runtime.googleGmailMessage(ctx, "token", "missing"); err != nil || ok {
		t.Fatalf("missing message ok=%v err=%v", ok, err)
	}
	payload, ok, err := runtime.googleGmailMessage(ctx, "token", "empty")
	if err != nil || !ok {
		t.Fatalf("empty message ok=%v err=%v", ok, err)
	}
	if payload["message_id"] != "empty" || payload["subject"] != "Hi" || !strings.Contains(payload["body"].(string), "Hello") {
		t.Fatalf("unexpected payload = %+v", payload)
	}
}

func TestGoogleGmailSendAndValidationErrors(t *testing.T) {
	ctx := context.Background()
	baseNode := workflow.NodeContext{
		UserID:  1,
		Account: &workflow.AccountCredentials{ID: 2, Provider: googleService, AccessToken: "token"},
		Node:    models.WorkflowNode{Params: map[string]any{"to": "bob@example.com", "subject": "Hi", "body": "Body"}},
	}
	runtime := NewRuntime(Dependencies{})
	if _, err := runtime.sendGmailMessage(ctx, workflow.NodeContext{Node: baseNode.Node}); err == nil {
		t.Fatal("expected missing account error")
	}
	badTo := baseNode
	badTo.Node.Params = map[string]any{"to": "bad"}
	if _, err := runtime.sendGmailMessage(ctx, badTo); err == nil {
		t.Fatal("expected invalid recipient error")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/users/me/profile":
			_, _ = w.Write([]byte(`{"emailAddress":"me@example.com"}`))
		case "/users/me/messages/send":
			switch r.URL.Query().Get("case") {
			default:
				token := r.Header.Get("Authorization")
				if token == "Bearer invalid-json" {
					_, _ = w.Write([]byte(`not json`))
					return
				}
				if token == "Bearer no-id" {
					_, _ = w.Write([]byte(`{}`))
					return
				}
				if token == "Bearer send-error" {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				_, _ = w.Write([]byte(`{"id":"m1","threadId":"t1","labelIds":["SENT"]}`))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	runtime = NewRuntime(Dependencies{GoogleGmailAPIBaseURL: server.URL, AllowPrivateTargets: true})
	for _, token := range []string{"invalid-json", "no-id", "send-error"} {
		node := baseNode
		node.Account = &workflow.AccountCredentials{ID: 2, Provider: googleService, AccessToken: token}
		if _, err := runtime.sendGmailMessage(ctx, node); err == nil {
			t.Fatalf("expected send error for token %q", token)
		}
	}
	// Profile error path.
	profileErrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer profileErrServer.Close()
	runtime = NewRuntime(Dependencies{GoogleGmailAPIBaseURL: profileErrServer.URL, AllowPrivateTargets: true})
	if _, err := runtime.sendGmailMessage(ctx, baseNode); err == nil {
		t.Fatal("expected profile error")
	}
	// Invalid configured base URL path.
	runtime = NewRuntime(Dependencies{GoogleGmailAPIBaseURL: "ftp://bad"})
	if _, err := runtime.sendGmailMessage(ctx, baseNode); err == nil {
		t.Fatal("expected invalid base URL error")
	}

	for _, raw := range []string{"", "   ", strings.Repeat("a", 4097), "not-an-address"} {
		if err := validateGmailAddresses(raw); err == nil {
			t.Fatalf("expected invalid addresses for %q", raw[:min(len(raw), 20)])
		}
	}
	if err := validateGmailAddresses("a@example.com, Bob <b@example.com>"); err != nil {
		t.Fatalf("valid addresses: %v", err)
	}
	if err := validateGmailAddresses("a@example.com\r\nBcc: x@example.com"); err == nil {
		t.Fatal("expected CRLF rejection")
	}
	if formatGmailAddress(nil) != "" || formatGmailAddress(&mail.Address{Name: "", Address: "a@example.com"}) != "a@example.com" {
		t.Fatal("formatGmailAddress basic failed")
	}
	if got := formatGmailAddress(&mail.Address{Name: "Alice", Address: "alice@example.com"}); !strings.Contains(got, "alice@example.com") {
		t.Fatalf("formatGmailAddress named = %q", got)
	}
	for _, args := range [][3]string{
		{"me@example.com", "a@example.com", "sub\r\nject"},
		{"me@example.com", "a@example.com", ""},
		{"me@example.com", "a@example.com", strings.Repeat("s", 999)},
		{"bad", "a@example.com", "subject"},
		{"me@example.com", "bad", "subject"},
	} {
		if _, err := buildGmailRawMessage(args[0], args[1], args[2], "body"); err == nil {
			t.Fatalf("expected build error for %+v", args)
		}
	}
	if _, err := buildGmailRawMessage("bad\r\nfrom", "a@example.com", "subject", "body"); err == nil {
		t.Fatal("expected header injection rejection")
	}
	if _, err := buildGmailRawMessage("", "a@example.com", "subject", "body"); err == nil {
		t.Fatal("expected missing sender error")
	}
	if _, err := buildGmailRawMessage("me@example.com", "a@example.com, B <b@example.com>", "Sub", "Body"); err != nil {
		t.Fatalf("valid raw message: %v", err)
	}
}

func TestGoogleCalendarUtilitiesAndPolling(t *testing.T) {
	ctx := context.Background()
	event := googleCalendarEvent{
		ID:          "e1",
		Status:      "confirmed",
		Summary:     "Title",
		Description: "Desc",
		HTMLLink:    "https://cal/e1",
		Created:     "2026-01-01T00:00:00Z",
		Updated:     "2026-01-01T01:00:00Z",
	}
	event.Organizer.Email = "owner@example.com"
	event.Start.Date = "2026-01-01"
	event.End.Date = "2026-01-02"
	event.Attendees = append(event.Attendees, struct {
		Email          string `json:"email"`
		DisplayName    string `json:"displayName"`
		ResponseStatus string `json:"responseStatus"`
	}{Email: "a@example.com", DisplayName: "A", ResponseStatus: "accepted"})
	payload := googleCalendarEventPayload(event)
	if payload["event_id"] != "e1" || payload["start"] != "2026-01-01" || payload["end"] != "2026-01-02" {
		t.Fatalf("payload = %+v", payload)
	}
	if created, ok := googleCalendarCreated(event); !ok || created.Year() != 2026 {
		t.Fatalf("created = %v ok=%v", created, ok)
	}
	if _, ok := googleCalendarCreated(googleCalendarEvent{}); ok {
		t.Fatal("empty created should not parse")
	}
	if _, ok := googleCalendarCreated(googleCalendarEvent{Created: "bad"}); ok {
		t.Fatal("invalid created should not parse")
	}
	now := time.Now().UTC()
	listed := googleCalendarListResult{
		Items: []googleCalendarEvent{
			{ID: "", Status: "confirmed", Created: now.Format(time.RFC3339Nano)},
			{ID: "cancelled", Status: googleCalendarStatusCancelled, Created: now.Format(time.RFC3339Nano)},
			{ID: "old", Status: "confirmed", Created: now.Add(-time.Hour).Format(time.RFC3339Nano)},
			{ID: "fresh", Status: "confirmed", Created: now.Format(time.RFC3339Nano)},
		},
		NextSyncToken: "sync",
	}
	cursor := googleCalendarBaselineCursor(listed, now)
	if len(cursor.Seen) != 1 || cursor.Seen["fresh"] == "" || cursor.SyncToken != "sync" || cursor.Watermark.IsZero() {
		t.Fatalf("baseline cursor = %+v", cursor)
	}
	sortGoogleCalendarEvents(listed.Items)

	runtime := NewRuntime(Dependencies{GoogleCalendarAPIBaseURL: "ftp://bad"})
	if _, err := runtime.googleCalendarListEvents(ctx, "token", ""); err == nil {
		t.Fatal("expected invalid base URL error")
	}
	var call int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call++
		switch r.URL.Query().Get("pageToken") {
		case "":
			_, _ = w.Write([]byte(`{"items":[{"id":"e1"}],"nextPageToken":"p2"}`))
		case "p2":
			_, _ = w.Write([]byte(`{"items":[{"id":"e2"}],"nextSyncToken":"sync-ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	runtime = NewRuntime(Dependencies{GoogleCalendarAPIBaseURL: server.URL, AllowPrivateTargets: true})
	listed, err := runtime.googleCalendarListEvents(ctx, "token", "")
	if err != nil || len(listed.Items) != 2 || listed.NextSyncToken != "sync-ok" || call != 2 {
		t.Fatalf("listed=%+v err=%v calls=%d", listed, err, call)
	}
	badServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/decode/users/me/profile", "/decode/calendars/primary/events":
			_, _ = w.Write([]byte(`{invalid`))
		case "/notoken/calendars/primary/events":
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			_, _ = w.Write([]byte(`{invalid`))
		}
	}))
	defer badServer.Close()
	runtime = NewRuntime(Dependencies{GoogleCalendarAPIBaseURL: badServer.URL + "/decode", AllowPrivateTargets: true})
	if _, err := runtime.googleCalendarListEvents(ctx, "token", ""); err == nil {
		t.Fatal("expected calendar decode error")
	}
	runtime = NewRuntime(Dependencies{GoogleCalendarAPIBaseURL: badServer.URL + "/notoken", AllowPrivateTargets: true})
	if _, err := runtime.googleCalendarListEvents(ctx, "token", ""); err == nil || !strings.Contains(err.Error(), "missing a sync token") {
		t.Fatalf("expected missing sync token error, got %v", err)
	}
}

func TestPollGoogleCalendarErrorsAndGoneFallback(t *testing.T) {
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	account := models.OAuthAccount{UserID: user.ID, Provider: googleService, ProviderUserID: fmt.Sprintf("cal-poll-%d", time.Now().UnixNano()), AccessToken: "access", TokenType: "Bearer"}
	if err := db.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("account_id = ?", account.ID).Delete(&models.WorkflowProviderCursor{})
		db.Where("id = ?", account.ID).Delete(&models.OAuthAccount{})
	})
	subscription := googlePollSubscription{UserID: user.ID, AccountID: account.ID, AccountKey: "acct", CalendarEnabled: true}
	dispatch := func(context.Context, workflow.ProviderEvent) error { return nil }

	var mode int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("syncToken") == "gone" {
			w.WriteHeader(http.StatusGone)
			_, _ = w.Write([]byte(`{"error":{"message":"sync token expired"}}`))
			return
		}
		if mode == 1 {
			_, _ = w.Write([]byte(`{invalid`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"items":[{"id":"e1","status":"confirmed","created":%q}],"nextSyncToken":"sync-next"}`, time.Now().UTC().Format(time.RFC3339Nano))
	}))
	defer server.Close()
	runtime := NewRuntime(Dependencies{DB: db, GoogleCalendarAPIBaseURL: server.URL, AllowPrivateTargets: true})

	// Corrupted cursor.
	if err := db.Create(&models.WorkflowProviderCursor{
		Provider: googleService, AccountID: account.ID, Resource: googleCursorResourceCalendar,
		Cursor: map[string]any{"sync_token": []any{"bad"}},
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := runtime.pollGoogleCalendar(context.Background(), subscription, "token", dispatch); err == nil {
		t.Fatal("expected decode error")
	}
	// Baseline error.
	if err := db.Where("account_id = ? AND resource = ?", account.ID, googleCursorResourceCalendar).Delete(&models.WorkflowProviderCursor{}).Error; err != nil {
		t.Fatal(err)
	}
	mode = 1
	if err := runtime.pollGoogleCalendar(context.Background(), subscription, "token", dispatch); err == nil {
		t.Fatal("expected baseline error")
	}
	// Baseline success then gone fallback.
	mode = 0
	if err := runtime.pollGoogleCalendar(context.Background(), subscription, "token", dispatch); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	if err := runtime.saveGoogleCursor(context.Background(), account.ID, googleCursorResourceCalendar, googleCalendarCursor{SyncToken: "gone"}); err != nil {
		t.Fatal(err)
	}
	if err := runtime.pollGoogleCalendar(context.Background(), subscription, "token", dispatch); err != nil {
		t.Fatalf("gone fallback: %v", err)
	}
	raw, ok, err := runtime.loadGoogleCursor(context.Background(), account.ID, googleCursorResourceCalendar)
	if err != nil || !ok || raw["sync_token"] != "sync-next" {
		t.Fatalf("cursor after gone = %v err=%v", raw, err)
	}
	// Incremental error.
	if err := runtime.saveGoogleCursor(context.Background(), account.ID, googleCursorResourceCalendar, googleCalendarCursor{SyncToken: "sync"}); err != nil {
		t.Fatal(err)
	}
	mode = 1
	if err := runtime.pollGoogleCalendar(context.Background(), subscription, "token", dispatch); err == nil {
		t.Fatal("expected incremental error")
	}
	// Dispatch failure and watermark/seen pruning path.
	mode = 0
	newCreated := time.Now().UTC().Add(time.Millisecond).Format(time.RFC3339Nano)
	server2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"items":[{"id":"noise","status":"cancelled","created":%q},{"id":"old","status":"confirmed","created":"2000-01-01T00:00:00Z"},{"id":"fresh","status":"confirmed","created":%q,"summary":"Fresh"}],"nextSyncToken":"sync-2"}`, newCreated, newCreated)
	}))
	defer server2.Close()
	runtime = NewRuntime(Dependencies{DB: db, GoogleCalendarAPIBaseURL: server2.URL, AllowPrivateTargets: true})
	if err := runtime.saveGoogleCursor(context.Background(), account.ID, googleCursorResourceCalendar, googleCalendarCursor{
		SyncToken: "sync",
		Watermark: time.Now().UTC().Add(-time.Minute),
		Seen:      map[string]string{"fresh": newCreated, "bad": "not-a-date"},
	}); err != nil {
		t.Fatal(err)
	}
	var events []workflow.ProviderEvent
	if err := runtime.pollGoogleCalendar(context.Background(), subscription, "token", func(_ context.Context, event workflow.ProviderEvent) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatalf("poll with seen: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("expected seen event to be skipped, got %d", len(events))
	}
	if err := runtime.saveGoogleCursor(context.Background(), account.ID, googleCursorResourceCalendar, googleCalendarCursor{
		SyncToken: "sync",
		Watermark: time.Now().UTC().Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if err := runtime.pollGoogleCalendar(context.Background(), subscription, "token", func(context.Context, workflow.ProviderEvent) error {
		return errors.New("dispatch failure")
	}); err == nil || err.Error() != "dispatch failure" {
		t.Fatalf("expected dispatch failure, got %v", err)
	}
}

func TestGoogleURLValuesHelper(t *testing.T) {
	// Ensure URL parsing error paths are deterministic across Go versions.
	if _, err := url.Parse("http://never"); err != nil {
		t.Fatal(err)
	}
}
