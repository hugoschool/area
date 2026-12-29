package connectors

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/workflow"
)

func TestInsertCalendarEvent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/calendars/primary/events" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"id":"ev1","htmlLink":"https://cal/ev1","start":{"dateTime":"2026-12-14T10:00:00Z"},"end":{"dateTime":"2026-12-14T11:00:00Z"}}`))
	}))
	defer server.Close()

	out, err := insertCalendarEvent(context.Background(), server.Client(), server.URL, "tok", map[string]any{"summary": "Meeting"})
	if err != nil {
		t.Fatal(err)
	}
	if out["event_id"] != "ev1" || out["end"] != "2026-12-14T11:00:00Z" {
		t.Fatalf("unexpected output %v", out)
	}
}

func TestInsertCalendarEventErrorStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	if _, err := insertCalendarEvent(context.Background(), server.Client(), server.URL, "tok", map[string]any{}); err == nil {
		t.Fatal("expected an error on 401")
	}
}

func TestRegisterGoogleCapabilities(t *testing.T) {
	catalog := workflow.NewCatalog()
	if err := registerGoogle(catalog, NewRuntime(Dependencies{})); err != nil {
		t.Fatalf("register google: %v", err)
	}
	for _, name := range []string{googleActionEmailReceived, googleActionEventCreated} {
		def, ok := catalog.Action("google", name)
		if !ok {
			t.Fatalf("missing google action %q", name)
		}
		if def.Trigger != workflow.TriggerEvent || !def.RequiresAccount {
			t.Fatalf("action %q has trigger=%q requires=%v", name, def.Trigger, def.RequiresAccount)
		}
		if _, ok := catalog.ActionEventHandler("google", name); !ok {
			t.Fatalf("action %q has no event handler", name)
		}
	}
	for _, name := range []string{googleReactionSendEmail, googleReactionCreateEvent} {
		if _, ok := catalog.Reaction("google", name); !ok {
			t.Fatalf("missing google reaction %q", name)
		}
	}
	if _, ok := catalog.AccountTokenRefresher("google"); !ok {
		t.Fatal("google account token refresher is missing")
	}
	foundSource := false
	for _, source := range catalog.ProviderEventSources() {
		if source.Provider() == googleService {
			foundSource = true
		}
	}
	if !foundSource {
		t.Fatal("google event source is missing")
	}
}

func TestHandleGoogleEmailReceivedFilters(t *testing.T) {
	request := workflow.ProviderEventRequest{
		Node:       models.WorkflowNode{Params: map[string]any{"from": "alice", "subject": "invoice"}},
		Event:      googleEventEmailReceived,
		Occurrence: "sub:m1",
		Payload:    map[string]any{"from": "Alice <alice@example.com>", "subject": "Your invoice"},
		UserID:     1,
		AccountID:  2,
	}
	matches, err := handleGoogleEmailReceived(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 || matches[0].EventKey != "google:gmail:sub:m1" {
		t.Fatalf("unexpected matches %+v", matches)
	}
	request.Node.Params["from"] = "bob"
	matches, err = handleGoogleEmailReceived(context.Background(), request)
	if err != nil || len(matches) != 0 {
		t.Fatalf("expected filter miss, matches=%v err=%v", matches, err)
	}
}

func TestBuildGmailRawMessage(t *testing.T) {
	raw, err := buildGmailRawMessage("me@example.com", "Alice <alice@example.com>, bob@example.com", "Hello café", "Line one\nLine two")
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		t.Fatal(err)
	}
	text := string(decoded)
	for _, want := range []string{"From: me@example.com", "To: ", "Subject: ", "MIME-Version: 1.0", "Content-Type: text/plain"} {
		if !strings.Contains(text, want) {
			t.Fatalf("raw message missing %q: %s", want, text)
		}
	}
	if _, err := buildGmailRawMessage("me@example.com", "bad\r\nBcc: evil@example.com", "subject", "body"); err == nil {
		t.Fatal("expected header injection to be rejected")
	}
	if _, err := buildGmailRawMessage("me@example.com", "not-an-address", "subject", "body"); err == nil {
		t.Fatal("expected invalid recipient to be rejected")
	}
}

func TestGoogleSendEmail(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/gmail/users/me/profile" {
			_, _ = w.Write([]byte(`{"emailAddress":"me@example.com","historyId":"1"}`))
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/gmail/users/me/messages/send" || r.Header.Get("Authorization") != "Bearer token" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			Raw string `json:"raw"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Raw == "" {
			t.Errorf("missing raw message: %v", err)
		}
		_, _ = w.Write([]byte(`{"id":"m1","threadId":"t1","labelIds":["SENT"]}`))
	}))
	defer server.Close()
	runtime := NewRuntime(Dependencies{GoogleGmailAPIBaseURL: server.URL + "/gmail", AllowPrivateTargets: true})
	out, err := runtime.sendGmailMessage(context.Background(), workflow.NodeContext{
		UserID:  1,
		Account: &workflow.AccountCredentials{ID: 2, Provider: "google", AccessToken: "token"},
		Node:    models.WorkflowNode{Params: map[string]any{"to": "bob@example.com", "subject": "Hi", "body": "Hello"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out["message_id"] != "m1" || calls.Load() != 2 {
		t.Fatalf("unexpected result %v calls=%d", out, calls.Load())
	}
}

func TestGoogleAccountTokenRefreshPersistsAndSerializesRequest(t *testing.T) {
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	expired := time.Now().Add(-time.Hour)
	account := models.OAuthAccount{
		UserID:         user.ID,
		Provider:       googleService,
		ProviderUserID: fmt.Sprintf("google-refresh-%d", time.Now().UnixNano()),
		AccessToken:    "expired-access",
		RefreshToken:   "refresh-old",
		TokenType:      "Bearer",
		TokenExpiry:    &expired,
	}
	if err := db.Create(&account).Error; err != nil {
		t.Fatalf("create google account: %v", err)
	}
	t.Cleanup(func() { db.Where("id = ?", account.ID).Delete(&models.OAuthAccount{}) })
	var tokenCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		if err := r.ParseForm(); err != nil || r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "refresh-old" {
			t.Errorf("unexpected token form: %v", r.Form)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"fresh-access","token_type":"Bearer","refresh_token":"refresh-new","expires_in":3600}`))
	}))
	defer server.Close()
	registry := providers.NewRegistry()
	if err := registry.Register(providers.Provider{
		ID: "google", Name: "Google", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID: "client", ClientSecret: "secret",
			AuthURL: server.URL + "/auth", TokenURL: server.URL + "/token",
			Scopes: []string{"email"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(Dependencies{DB: db, Providers: registry, AllowPrivateTargets: true})
	token, err := runtime.accountTokenForProvider(context.Background(), user.ID, account.ID, googleService, "")
	if err != nil {
		t.Fatalf("refresh token: %v", err)
	}
	if token != "fresh-access" || tokenCalls.Load() != 1 {
		t.Fatalf("token=%q calls=%d", token, tokenCalls.Load())
	}
	var updated models.OAuthAccount
	if err := db.First(&updated, account.ID).Error; err != nil {
		t.Fatal(err)
	}
	if updated.AccessToken != "fresh-access" || updated.RefreshToken != "refresh-new" {
		t.Fatalf("tokens not persisted: %+v", updated)
	}
}

func TestGoogleGmailPollingBaselineAndNewMessage(t *testing.T) {
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	account := models.OAuthAccount{
		UserID:         user.ID,
		Provider:       googleService,
		ProviderUserID: fmt.Sprintf("google-sub-%d", time.Now().UnixNano()),
		AccessToken:    "access",
		TokenType:      "Bearer",
	}
	if err := db.Create(&account).Error; err != nil {
		t.Fatalf("create google account: %v", err)
	}
	t.Cleanup(func() { db.Where("id = ?", account.ID).Delete(&models.OAuthAccount{}) })

	var stage atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gmail/users/me/profile":
			if stage.Load() == 2 {
				_, _ = w.Write([]byte(`{"emailAddress":"me@example.com","historyId":"200"}`))
				return
			}
			_, _ = w.Write([]byte(`{"emailAddress":"me@example.com","historyId":"100"}`))
		case "/gmail/users/me/history":
			if stage.Load() == 2 {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"message":"startHistoryId is too old","errors":[{"reason":"notFound"}]}}`))
				return
			}
			if r.URL.Query().Get("startHistoryId") != "100" {
				t.Errorf("startHistoryId = %q", r.URL.Query().Get("startHistoryId"))
			}
			if stage.Load() == 0 {
				_, _ = w.Write([]byte(`{"history":[],"historyId":"100"}`))
				return
			}
			_, _ = w.Write([]byte(`{"history":[{"messagesAdded":[{"message":{"id":"m1","threadId":"t1"}}]}],"historyId":"101"}`))
		case "/gmail/users/me/messages/m1":
			body := base64.RawURLEncoding.EncodeToString([]byte("Hello body"))
			_, _ = fmt.Fprintf(w, `{"id":"m1","threadId":"t1","labelIds":["INBOX"],"snippet":"Hello","internalDate":"1700000000000","payload":{"mimeType":"text/plain","headers":[{"name":"From","value":"Alice <alice@example.com>"},{"name":"Subject","value":"Hi"},{"name":"To","value":"me@example.com"}],"body":{"data":%q}}}`, body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	runtime := NewRuntime(Dependencies{DB: db, GoogleGmailAPIBaseURL: server.URL + "/gmail", AllowPrivateTargets: true})
	subscription := googlePollSubscription{UserID: user.ID, AccountID: account.ID, AccountKey: account.ProviderUserID, GmailEnabled: true}
	var events []workflow.ProviderEvent
	dispatch := func(_ context.Context, event workflow.ProviderEvent) error {
		events = append(events, event)
		return nil
	}
	if err := runtime.pollGmail(context.Background(), subscription, "access", dispatch); err != nil {
		t.Fatalf("baseline poll: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("baseline emitted %d events, want 0", len(events))
	}
	stage.Store(1)
	if err := runtime.pollGmail(context.Background(), subscription, "access", dispatch); err != nil {
		t.Fatalf("incremental poll: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("incremental emitted %d events, want 1", len(events))
	}
	if events[0].UserID != user.ID || events[0].Event != googleEventEmailReceived || events[0].Payload["body"] != "Hello body" {
		t.Fatalf("unexpected event %+v", events[0])
	}
	stage.Store(2)
	if err := runtime.pollGmail(context.Background(), subscription, "access", dispatch); err != nil {
		t.Fatalf("expired history reset poll: %v", err)
	}
	var cursor models.WorkflowProviderCursor
	if err := db.Where("provider = ? AND account_id = ? AND resource = ?", googleService, account.ID, googleCursorResourceGmail).First(&cursor).Error; err != nil {
		t.Fatalf("load reset cursor: %v", err)
	}
	if cursor.Cursor["history_id"] != "200" {
		t.Fatalf("history cursor = %v, want 200", cursor.Cursor["history_id"])
	}
}

func TestGoogleCalendarPollingEmitsOnlyNewEvents(t *testing.T) {
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	account := models.OAuthAccount{
		UserID:         user.ID,
		Provider:       googleService,
		ProviderUserID: fmt.Sprintf("google-cal-%d", time.Now().UnixNano()),
		AccessToken:    "access",
		TokenType:      "Bearer",
	}
	if err := db.Create(&account).Error; err != nil {
		t.Fatalf("create google account: %v", err)
	}
	t.Cleanup(func() { db.Where("id = ?", account.ID).Delete(&models.OAuthAccount{}) })

	var stage atomic.Int32
	recentCreated := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339)
	newCreated := time.Now().UTC().Add(time.Second).Format(time.RFC3339)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/calendar/calendars/primary/events" {
			http.NotFound(w, r)
			return
		}
		if stage.Load() == 0 {
			_, _ = fmt.Fprintf(w, `{"items":[{"id":"recent","status":"confirmed","summary":"Recent","created":%q}],"nextSyncToken":"sync-1"}`, recentCreated)
			return
		}
		if r.URL.Query().Get("syncToken") != "sync-1" {
			t.Errorf("syncToken = %q", r.URL.Query().Get("syncToken"))
		}
		_, _ = fmt.Fprintf(w, `{"items":[{"id":"recent","status":"confirmed","summary":"Recent edited","created":%q},{"id":"old","status":"confirmed","summary":"Old","created":"2020-01-01T00:00:00Z"},{"id":"new","status":"confirmed","summary":"New","created":%q},{"id":"deleted","status":"cancelled","created":%q}],"nextSyncToken":"sync-2"}`, recentCreated, newCreated, newCreated)
	}))
	t.Cleanup(server.Close)
	runtime := NewRuntime(Dependencies{DB: db, GoogleCalendarAPIBaseURL: server.URL + "/calendar", AllowPrivateTargets: true})
	subscription := googlePollSubscription{UserID: user.ID, AccountID: account.ID, AccountKey: account.ProviderUserID, CalendarEnabled: true}
	var events []workflow.ProviderEvent
	dispatch := func(_ context.Context, event workflow.ProviderEvent) error {
		events = append(events, event)
		return nil
	}
	if err := runtime.pollGoogleCalendar(context.Background(), subscription, "access", dispatch); err != nil {
		t.Fatalf("baseline poll: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("baseline emitted %d events", len(events))
	}
	stage.Store(1)
	if err := runtime.pollGoogleCalendar(context.Background(), subscription, "access", dispatch); err != nil {
		t.Fatalf("incremental poll: %v", err)
	}
	if len(events) != 1 || events[0].Payload["event_id"] != "new" || events[0].UserID != user.ID {
		t.Fatalf("unexpected events %+v", events)
	}
}

func TestGooglePermanentPollFailureClassification(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "context canceled", err: context.Canceled, want: false},
		{name: "missing scope", err: &googleAPIError{Status: http.StatusForbidden, Reason: "insufficientPermissions"}, want: true},
		{name: "forbidden rate limit", err: &googleAPIError{Status: http.StatusForbidden, Reason: "rateLimitExceeded"}, want: false},
		{name: "forbidden user rate limit", err: &googleAPIError{Status: http.StatusForbidden, Reason: "userRateLimitExceeded"}, want: false},
		{name: "forbidden quota", err: &googleAPIError{Status: http.StatusForbidden, Reason: "quotaExceeded"}, want: false},
		{name: "forbidden generic", err: &googleAPIError{Status: http.StatusForbidden, Message: "forbidden"}, want: true},
		{name: "too many requests", err: &googleAPIError{Status: http.StatusTooManyRequests}, want: false},
		{name: "backend error", err: &googleAPIError{Status: http.StatusBadGateway}, want: false},
		{name: "transient relink", err: markProviderTransient(errors.New("google: temporary error; relink Google")), want: false},
		{name: "refresh relink", err: errors.New("google: linked Google account has no refresh token; relink Google"), want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := googlePermanentPollFailure(test.err); got != test.want {
				t.Fatalf("googlePermanentPollFailure(%v) = %v, want %v", test.err, got, test.want)
			}
		})
	}
}

func TestGoogleCalendarListUsesBoundedPageAndAcceptsLargeResponse(t *testing.T) {
	largeSummary := strings.Repeat("a", (2<<20)+1024)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/calendar/calendars/primary/events" {
			http.NotFound(w, r)
			return
		}
		query := r.URL.Query()
		if got := query.Get("maxResults"); got != fmt.Sprint(googleCalendarPollPageResults) {
			t.Errorf("maxResults = %q, want %d", got, googleCalendarPollPageResults)
		}
		if query.Get("singleEvents") != "true" || query.Get("showDeleted") != "true" {
			t.Errorf("unexpected query: %s", r.URL.RawQuery)
		}
		_, _ = fmt.Fprintf(w, `{"items":[{"id":"big","status":"confirmed","summary":%q,"created":"2026-01-01T00:00:00Z"}],"nextSyncToken":"sync-big"}`, largeSummary)
	}))
	t.Cleanup(server.Close)

	runtime := NewRuntime(Dependencies{GoogleCalendarAPIBaseURL: server.URL + "/calendar", AllowPrivateTargets: true})
	listed, err := runtime.googleCalendarListEvents(context.Background(), "token", "")
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(listed.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(listed.Items))
	}
	if listed.Items[0].Summary != largeSummary || listed.NextSyncToken != "sync-big" {
		t.Fatalf("unexpected list result: summary_len=%d next=%q", len(listed.Items[0].Summary), listed.NextSyncToken)
	}
}

func TestGoogleRefreshTokenForUnexpiredRejectedTokenCallsEndpoint(t *testing.T) {
	var tokenCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		if err := r.ParseForm(); err != nil || r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "refresh-old" {
			t.Errorf("unexpected token form: %v", r.Form)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"fresh-access","token_type":"Bearer","expires_in":3600}`))
	}))
	defer server.Close()
	registry := providers.NewRegistry()
	if err := registry.Register(providers.Provider{
		ID: "google", Name: "Google", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID: "client", ClientSecret: "secret",
			AuthURL: server.URL + "/auth", TokenURL: server.URL + "/token",
			Scopes: []string{"email"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(Dependencies{Providers: registry, AllowPrivateTargets: true})
	stored := &oauth2.Token{
		AccessToken:  "rejected-access",
		RefreshToken: "refresh-old",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(time.Hour),
	}
	fresh, err := runtime.refreshProviderOAuthToken(context.Background(), googleService, stored, "rejected-access", "refresh-old")
	if err != nil {
		t.Fatalf("refresh unexpired rejected token: %v", err)
	}
	if fresh.AccessToken != "fresh-access" || tokenCalls.Load() != 1 {
		t.Fatalf("token=%q calls=%d, want fresh-access and 1 token call", fresh.AccessToken, tokenCalls.Load())
	}
}

func TestGoogleAccountTokenRefreshConcurrentRefreshIsSerialized(t *testing.T) {
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	expired := time.Now().Add(-time.Hour)
	account := models.OAuthAccount{
		UserID:         user.ID,
		Provider:       googleService,
		ProviderUserID: fmt.Sprintf("google-concurrent-refresh-%d", time.Now().UnixNano()),
		AccessToken:    "expired-access",
		RefreshToken:   "refresh-old",
		TokenType:      "Bearer",
		TokenExpiry:    &expired,
	}
	if err := db.Create(&account).Error; err != nil {
		t.Fatalf("create google account: %v", err)
	}
	t.Cleanup(func() { db.Where("id = ?", account.ID).Delete(&models.OAuthAccount{}) })

	var tokenCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		time.Sleep(100 * time.Millisecond)
		if err := r.ParseForm(); err != nil || r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "refresh-old" {
			t.Errorf("unexpected token form: %v", r.Form)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"fresh-access","token_type":"Bearer","refresh_token":"refresh-new","expires_in":3600}`))
	}))
	t.Cleanup(server.Close)

	registry := providers.NewRegistry()
	if err := registry.Register(providers.Provider{
		ID: "google", Name: "Google", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID: "client", ClientSecret: "secret",
			AuthURL: server.URL + "/auth", TokenURL: server.URL + "/token",
			Scopes: []string{"email"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(Dependencies{DB: db, Providers: registry, AllowPrivateTargets: true})

	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			token, err := runtime.accountTokenForProvider(context.Background(), user.ID, account.ID, googleService, "")
			if err != nil {
				errs <- err
				return
			}
			if token != "fresh-access" {
				errs <- fmt.Errorf("token = %q, want fresh-access", token)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent token refresh: %v", err)
		}
	}
	if calls := tokenCalls.Load(); calls != 1 {
		t.Fatalf("token endpoint calls = %d, want 1", calls)
	}
	var updated models.OAuthAccount
	if err := db.First(&updated, account.ID).Error; err != nil {
		t.Fatal(err)
	}
	if updated.AccessToken != "fresh-access" || updated.RefreshToken != "refresh-new" {
		t.Fatalf("tokens not persisted: %+v", updated)
	}
}
