package connectors

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/workflow"
)

func TestGooglePollingSourceConfigurationAndInterval(t *testing.T) {
	var nilSource *googleEventSource
	if nilSource.Configured() {
		t.Fatal("nil source should not be configured")
	}
	source := &googleEventSource{runtime: NewRuntime(Dependencies{})}
	if source.Configured() {
		t.Fatal("source without db/providers should not be configured")
	}
	registry := providers.NewRegistry()
	if err := registry.Register(providers.Provider{
		ID: "google", Name: "Google", Auth: providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{AuthURL: "https://example.com/auth", TokenURL: "https://example.com/token"},
	}); err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(Dependencies{DB: setupDiscordTestDB(t), Providers: registry})
	source = &googleEventSource{runtime: runtime}
	if source.Configured() {
		t.Fatal("provider without credentials should not be configured")
	}
	if got := source.Provider(); got != googleService {
		t.Fatalf("Provider() = %q, want %q", got, googleService)
	}
	if got := newGoogleEventSource(runtime).interval(); got != defaultGooglePollInterval {
		t.Fatalf("default interval = %v", got)
	}
	runtime.googlePollInterval = time.Second
	if got := source.interval(); got != minGooglePollInterval {
		t.Fatalf("minimum interval = %v", got)
	}
	runtime.googlePollInterval = time.Hour
	if got := source.interval(); got != maxGooglePollInterval {
		t.Fatalf("maximum interval = %v", got)
	}
	runtime.googlePollInterval = 30 * time.Second
	if got := source.interval(); got != 30*time.Second {
		t.Fatalf("configured interval = %v", got)
	}
}

func TestGooglePollSubscriptionResources(t *testing.T) {
	none := googlePollSubscription{}
	if got := none.resources(); len(got) != 0 {
		t.Fatalf("empty resources = %v", got)
	}
	both := googlePollSubscription{GmailEnabled: true, CalendarEnabled: true}
	if got := both.resources(); len(got) != 2 || got[0] != googleCursorResourceGmail || got[1] != googleCursorResourceCalendar {
		t.Fatalf("both resources = %v", got)
	}
	if got := (googlePollSubscription{GmailEnabled: true}).resources(); len(got) != 1 || got[0] != googleCursorResourceGmail {
		t.Fatalf("gmail resources = %v", got)
	}
	if got := (googlePollSubscription{CalendarEnabled: true}).resources(); len(got) != 1 || got[0] != googleCursorResourceCalendar {
		t.Fatalf("calendar resources = %v", got)
	}
	if googleCredentialFingerprint("a", "b") == googleCredentialFingerprint("a", "c") {
		t.Fatal("different credentials should have different fingerprints")
	}
	if len(googleCredentialFingerprint("a", "b")) != 32 {
		t.Fatal("unexpected fingerprint length")
	}
}

func TestGoogleEventSourcePollOnceBaselinesAndEmits(t *testing.T) {
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	account := models.OAuthAccount{
		UserID:         user.ID,
		Provider:       googleService,
		ProviderUserID: fmt.Sprintf("google-poll-%d", time.Now().UnixNano()),
		AccessToken:    "access",
		RefreshToken:   "refresh",
		TokenType:      "Bearer",
	}
	if err := db.Create(&account).Error; err != nil {
		t.Fatalf("create account: %v", err)
	}
	t.Cleanup(func() {
		db.Where("account_id = ?", account.ID).Delete(&models.WorkflowProviderCursor{})
		db.Where("id = ?", account.ID).Delete(&models.OAuthAccount{})
	})
	workflowModel := models.Workflow{UserID: user.ID, Name: "google poll", Enabled: true}
	if err := db.Create(&workflowModel).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("workflow_id = ?", workflowModel.ID).Delete(&models.WorkflowNode{})
		db.Where("id = ?", workflowModel.ID).Delete(&models.Workflow{})
	})
	nodes := []models.WorkflowNode{
		{WorkflowID: workflowModel.ID, NodeRef: "trigger", Kind: workflow.KindAction, Service: googleService, Name: googleActionEmailReceived, Params: map[string]any{}},
		{WorkflowID: workflowModel.ID, NodeRef: "calendar", Kind: workflow.KindAction, Service: googleService, Name: googleActionEventCreated, Params: map[string]any{}},
	}
	if err := db.Create(&nodes).Error; err != nil {
		t.Fatal(err)
	}

	staleCursor := models.WorkflowProviderCursor{
		Provider:  googleService,
		AccountID: account.ID,
		Resource:  "stale-resource",
		Cursor:    map[string]any{"x": "y"},
	}
	if err := db.Create(&staleCursor).Error; err != nil {
		t.Fatal(err)
	}

	var stage atomic.Int32
	recentCreated := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339)
	newCreated := time.Now().UTC().Add(time.Second).Format(time.RFC3339)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gmail/users/me/profile":
			_, _ = w.Write([]byte(`{"emailAddress":"me@example.com","historyId":"100"}`))
		case "/gmail/users/me/history":
			if r.URL.Query().Get("startHistoryId") != "100" {
				t.Errorf("startHistoryId = %q", r.URL.Query().Get("startHistoryId"))
			}
			if stage.Load() == 0 {
				_, _ = w.Write([]byte(`{"history":[],"historyId":"100"}`))
				return
			}
			_, _ = w.Write([]byte(`{"history":[{"messagesAdded":[{"message":{"id":"m1"}}]}],"historyId":"101"}`))
		case "/gmail/users/me/messages/m1":
			body := "SGVsbG8"
			_, _ = fmt.Fprintf(w, `{"id":"m1","threadId":"t1","labelIds":["INBOX"],"payload":{"mimeType":"text/plain","headers":[{"name":"Subject","value":"Hi"}],"body":{"data":%q}}}`, body)
		case "/calendar/calendars/primary/events":
			if r.URL.Query().Get("syncToken") == "" {
				_, _ = fmt.Fprintf(w, `{"items":[{"id":"recent","status":"confirmed","created":%q}],"nextSyncToken":"sync-1"}`, recentCreated)
				return
			}
			_, _ = fmt.Fprintf(w, `{"items":[{"id":"new","status":"confirmed","summary":"New","created":%q}],"nextSyncToken":"sync-2"}`, newCreated)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	runtime := NewRuntime(Dependencies{
		DB:                       db,
		GoogleGmailAPIBaseURL:    server.URL + "/gmail",
		GoogleCalendarAPIBaseURL: server.URL + "/calendar",
		AllowPrivateTargets:      true,
	})
	source := newGoogleEventSource(runtime)
	var events []workflow.ProviderEvent
	dispatch := func(_ context.Context, event workflow.ProviderEvent) error {
		events = append(events, event)
		return nil
	}
	var logs []string
	logf := func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	failures := map[string]googlePollFailure{
		"stale:gmail": {attempts: 1, next: time.Now().Add(time.Hour)},
		fmt.Sprintf("%d:gmail", account.ID): {
			attempts:              1,
			credentialFingerprint: "different",
			next:                  time.Now().Add(time.Hour),
		},
	}
	if err := source.pollOnce(context.Background(), dispatch, failures, logf); err != nil {
		t.Fatalf("baseline pollOnce: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("baseline events = %d, want 0", len(events))
	}
	if _, ok := failures["stale:gmail"]; ok {
		t.Fatal("stale failure should be removed")
	}
	if _, ok := failures[fmt.Sprintf("%d:gmail", account.ID)]; ok {
		t.Fatal("failure with changed fingerprint should be removed")
	}
	var staleCount int64
	db.Model(&models.WorkflowProviderCursor{}).Where("account_id = ? AND resource = ?", account.ID, "stale-resource").Count(&staleCount)
	if staleCount != 0 {
		t.Fatal("stale cursor should be removed")
	}

	stage.Store(1)
	if err := source.pollOnce(context.Background(), dispatch, failures, logf); err != nil {
		t.Fatalf("incremental pollOnce: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("incremental events = %d, want 2: %+v", len(events), events)
	}
	var sawGmail, sawCalendar bool
	for _, event := range events {
		switch event.Event {
		case googleEventEmailReceived:
			sawGmail = event.Payload["body"] == "Hello"
		case googleEventCalendarCreated:
			sawCalendar = event.Payload["event_id"] == "new"
		}
	}
	if !sawGmail || !sawCalendar {
		t.Fatalf("unexpected events: %+v", events)
	}
}

func TestGoogleEventSourcePollOnceClassifiesFailuresAndRefreshes(t *testing.T) {
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	account := models.OAuthAccount{
		UserID:         user.ID,
		Provider:       googleService,
		ProviderUserID: fmt.Sprintf("google-fail-%d", time.Now().UnixNano()),
		AccessToken:    "old-access",
		RefreshToken:   "refresh-old",
		TokenType:      "Bearer",
	}
	if err := db.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("account_id = ?", account.ID).Delete(&models.WorkflowProviderCursor{})
		db.Where("id = ?", account.ID).Delete(&models.OAuthAccount{})
	})
	workflowModel := models.Workflow{UserID: user.ID, Name: "google failure", Enabled: true}
	if err := db.Create(&workflowModel).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("workflow_id = ?", workflowModel.ID).Delete(&models.WorkflowNode{})
		db.Where("id = ?", workflowModel.ID).Delete(&models.Workflow{})
	})
	node := models.WorkflowNode{WorkflowID: workflowModel.ID, NodeRef: "trigger", Kind: workflow.KindAction, Service: googleService, Name: googleActionEmailReceived, Params: map[string]any{}}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}

	var mode atomic.Int32
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gmail/users/me/profile":
			calls.Add(1)
			switch mode.Load() {
			case 0:
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"message":"Insufficient Permission","errors":[{"reason":"insufficientPermissions"}]}}`))
			case 1:
				w.Header().Set("Retry-After", "7")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
			case 2:
				if r.Header.Get("Authorization") == "Bearer fresh-access" {
					_, _ = w.Write([]byte(`{"emailAddress":"me@example.com","historyId":"99"}`))
					return
				}
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"message":"invalid token"}}`))
			case 3:
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":{"message":"server error"}}`))
			default:
				_, _ = w.Write([]byte(`{"emailAddress":"me@example.com","historyId":"99"}`))
			}
		case "/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"fresh-access","token_type":"Bearer","expires_in":3600}`))
		default:
			http.NotFound(w, r)
		}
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
	runtime := NewRuntime(Dependencies{
		DB:                    db,
		Providers:             registry,
		GoogleGmailAPIBaseURL: server.URL + "/gmail",
		AllowPrivateTargets:   true,
	})
	source := newGoogleEventSource(runtime)
	dispatch := func(context.Context, workflow.ProviderEvent) error { return nil }
	stateKey := fmt.Sprintf("%d:gmail", account.ID)
	failures := map[string]googlePollFailure{}
	var logs []string
	logf := func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }

	mode.Store(0)
	if err := source.pollOnce(context.Background(), dispatch, failures, logf); err != nil {
		t.Fatal(err)
	}
	failure, ok := failures[stateKey]
	if !ok || failure.attempts != 1 {
		t.Fatalf("missing failure after forbidden: %+v", failures)
	}
	if until := time.Until(failure.next); until < googleAuthPause-time.Minute || until > googleAuthPause+time.Minute {
		t.Fatalf("permanent failure delay = %v", until)
	}
	if len(logs) == 0 || !strings.Contains(logs[0], "requires relinking") {
		t.Fatalf("logs = %v", logs)
	}
	if err := source.pollOnce(context.Background(), dispatch, failures, logf); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("backoff failure should skip polling, calls = %d", calls.Load())
	}

	// Changing the stored token invalidates the failure fingerprint and retries.
	if err := db.Model(&models.OAuthAccount{}).Where("id = ?", account.ID).Update("access_token", "new-access").Error; err != nil {
		t.Fatal(err)
	}
	mode.Store(1)
	failures = map[string]googlePollFailure{}
	if err := source.pollOnce(context.Background(), dispatch, failures, logf); err != nil {
		t.Fatal(err)
	}
	failure = failures[stateKey]
	if failure.attempts != 1 || time.Until(failure.next) > 10*time.Second || time.Until(failure.next) <= 0 {
		t.Fatalf("retry-after failure = %+v", failure)
	}

	// Another failure doubles the backoff from the previous attempt.
	mode.Store(3)
	failures[stateKey] = googlePollFailure{
		attempts:              2,
		credentialFingerprint: failure.credentialFingerprint,
		next:                  time.Now().Add(-time.Second),
	}
	if err := source.pollOnce(context.Background(), dispatch, failures, logf); err != nil {
		t.Fatal(err)
	}
	if got := time.Until(failures[stateKey].next); got < 3*time.Minute || got > 5*time.Minute {
		t.Fatalf("backed-off delay = %v", got)
	}

	// A 401 triggers a forced refresh and retries the poll in the same pass.
	mode.Store(2)
	failures = map[string]googlePollFailure{}
	beforeCalls := calls.Load()
	if err := source.pollOnce(context.Background(), dispatch, failures, logf); err != nil {
		t.Fatal(err)
	}
	if len(failures) != 0 {
		t.Fatalf("unexpected failures after refresh: %+v logs=%v", failures, logs)
	}
	if calls.Load() < beforeCalls+2 {
		t.Fatalf("expected poll retry after refresh, calls before=%d after=%d", beforeCalls, calls.Load())
	}
	var updated models.OAuthAccount
	if err := db.First(&updated, account.ID).Error; err != nil {
		t.Fatal(err)
	}
	if updated.AccessToken != "fresh-access" {
		t.Fatalf("access token = %q", updated.AccessToken)
	}
}

func TestGoogleEventSourceRunStopsOnContextCancel(t *testing.T) {
	db := setupDiscordTestDB(t)
	runtime := NewRuntime(Dependencies{DB: db, AllowPrivateTargets: true})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	source := newGoogleEventSource(runtime)
	err := source.Run(ctx, func(context.Context, workflow.ProviderEvent) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context canceled", err)
	}
	var nilSource *googleEventSource
	if err := nilSource.Run(context.Background(), nil); err == nil {
		t.Fatal("expected unconfigured source error")
	}
}

func TestGooglePollingPermanentFailureAndCursorHelpers(t *testing.T) {
	if got := googlePermanentPollFailure(errors.New("google: linked account has no refresh token; relink Google")); !got {
		t.Fatal("relink error should be permanent")
	}
	if got := googlePermanentPollFailure(errors.New("network error")); got {
		t.Fatal("network error should not be permanent")
	}
	if _, err := encodeGoogleCursor(make(chan int)); err == nil {
		t.Fatal("expected encoding channel to fail")
	}
	encoded, err := encodeGoogleCursor(googleGmailCursor{HistoryID: "5"})
	if err != nil || encoded["history_id"] != "5" {
		t.Fatalf("encoded = %v err=%v", encoded, err)
	}
	var decoded googleGmailCursor
	if err := decodeGoogleCursor(encoded, &decoded); err != nil || decoded.HistoryID != "5" {
		t.Fatalf("decoded = %+v err=%v", decoded, err)
	}
	if err := decodeGoogleCursor(map[string]any{"history_id": 5}, &decoded); err == nil {
		t.Fatal("expected decoding wrong type to fail")
	}
	if err := decodeGoogleCursor(map[string]any{"bad": make(chan int)}, &decoded); err == nil {
		t.Fatal("expected marshal error")
	}
	runtime := NewRuntime(Dependencies{})
	if _, _, err := runtime.loadGoogleCursor(context.Background(), 1, googleCursorResourceGmail); err == nil {
		t.Fatal("expected missing db error")
	}
}

func TestGoogleGmailPollingEdgeCases(t *testing.T) {
	db := setupDiscordTestDB(t)
	user := createDiscordTestUser(t, db)
	account := models.OAuthAccount{UserID: user.ID, Provider: googleService, ProviderUserID: fmt.Sprintf("gmail-edge-%d", time.Now().UnixNano()), AccessToken: "token", TokenType: "Bearer"}
	if err := db.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Where("account_id = ?", account.ID).Delete(&models.WorkflowProviderCursor{})
		db.Where("id = ?", account.ID).Delete(&models.OAuthAccount{})
	})
	subscription := googlePollSubscription{UserID: user.ID, AccountID: account.ID, AccountKey: "acct", GmailEnabled: true}
	dispatch := func(context.Context, workflow.ProviderEvent) error { return nil }

	// Corrupted cursor fails decoding.
	if err := db.Create(&models.WorkflowProviderCursor{
		Provider: googleService, AccountID: account.ID, Resource: googleCursorResourceGmail,
		Cursor: map[string]any{"history_id": []any{"bad"}},
	}).Error; err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(Dependencies{DB: db, AllowPrivateTargets: true})
	if err := runtime.pollGmail(context.Background(), subscription, "token", dispatch); err == nil {
		t.Fatal("expected corrupted cursor error")
	}

	// Missing history ID in baseline profile errors.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/users/me/profile":
			_, _ = w.Write([]byte(`{}`))
		case "/users/me/history":
			_, _ = w.Write([]byte(`{"history":[],"historyId":"10","nextPageToken":"page-2"}`))
		case "/users/me/messages/retry":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"message":"boom"}}`))
		case "/users/me/messages/notfound":
			w.WriteHeader(http.StatusNotFound)
		case "/users/me/messages/skip":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid"}}`))
		case "/users/me/messages/sent":
			_, _ = w.Write([]byte(`{"id":"sent","labelIds":["SENT"]}`))
		case "/users/me/messages/empty":
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	runtime = NewRuntime(Dependencies{DB: db, GoogleGmailAPIBaseURL: server.URL, AllowPrivateTargets: true})
	if err := db.Where("account_id = ?", account.ID).Delete(&models.WorkflowProviderCursor{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := runtime.pollGmail(context.Background(), subscription, "token", dispatch); err == nil || !strings.Contains(err.Error(), "missing a history ID") {
		t.Fatalf("expected missing history ID error, got %v", err)
	}

	// Cursor with empty history ID also goes through baseline and fails the same way.
	if err := runtime.saveGoogleCursor(context.Background(), account.ID, googleCursorResourceGmail, googleGmailCursor{}); err != nil {
		t.Fatal(err)
	}
	if err := runtime.pollGmail(context.Background(), subscription, "token", dispatch); err == nil {
		t.Fatal("expected missing history ID error")
	}

	// History response with NextPage persists the page token with the old history ID.
	if err := db.Model(&models.WorkflowProviderCursor{}).
		Where("provider = ? AND account_id = ? AND resource = ?", googleService, account.ID, googleCursorResourceGmail).
		Update("cursor", map[string]any{"history_id": "10"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := runtime.pollGmail(context.Background(), subscription, "token", dispatch); err != nil {
		t.Fatalf("paged history poll: %v", err)
	}
	raw, ok, err := runtime.loadGoogleCursor(context.Background(), account.ID, googleCursorResourceGmail)
	if err != nil || !ok || raw["page_token"] != "page-2" || raw["history_id"] != "10" {
		t.Fatalf("paged cursor = %v err=%v", raw, err)
	}

	// A 400 on a continued page clears the page token while keeping history.
	server2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/users/me/history" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid page token"}}`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server2.Close)
	runtime = NewRuntime(Dependencies{DB: db, GoogleGmailAPIBaseURL: server2.URL, AllowPrivateTargets: true})
	if err := runtime.pollGmail(context.Background(), subscription, "token", dispatch); err != nil {
		t.Fatalf("bad page token poll: %v", err)
	}
	raw, _, _ = runtime.loadGoogleCursor(context.Background(), account.ID, googleCursorResourceGmail)
	if _, exists := raw["page_token"]; exists || raw["history_id"] != "10" {
		t.Fatalf("cursor after bad page token = %v", raw)
	}

	// History response skips retryable errors, skips non-retryable messages, and
	// propagates dispatch errors after emitting sorted events.
	var messagePaths []string
	server3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/users/me/history":
			_, _ = w.Write([]byte(`{"history":[{"messagesAdded":[{"message":{"id":"retry"}},{"message":{"id":"notfound"}},{"message":{"id":"skip"}},{"message":{"id":"sent"}},{"message":{"id":"empty"}}]}],"historyId":"11"}`))
		case "/users/me/messages/retry":
			messagePaths = append(messagePaths, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"message":"boom"}}`))
		case "/users/me/messages/notfound":
			messagePaths = append(messagePaths, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		case "/users/me/messages/skip":
			messagePaths = append(messagePaths, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid"}}`))
		case "/users/me/messages/sent":
			messagePaths = append(messagePaths, r.URL.Path)
			_, _ = w.Write([]byte(`{"id":"sent","labelIds":["SENT"]}`))
		case "/users/me/messages/empty":
			messagePaths = append(messagePaths, r.URL.Path)
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server3.Close)
	runtime = NewRuntime(Dependencies{DB: db, GoogleGmailAPIBaseURL: server3.URL, AllowPrivateTargets: true})
	err = runtime.pollGmail(context.Background(), subscription, "token", dispatch)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected retryable message error, got %v", err)
	}
	if len(messagePaths) != 1 {
		t.Fatalf("expected stop at retryable message, saw %v", messagePaths)
	}

	// Non-retryable unreadable messages are logged and skipped, and events sort by timestamp.
	server4 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/users/me/history":
			_, _ = w.Write([]byte(`{"history":[{"messagesAdded":[{"message":{"id":"new"}},{"message":{"id":"skip"}},{"message":{"id":"old"}},{"message":{"id":"sent"}}]}],"historyId":"12"}`))
		case "/users/me/messages/new":
			_, _ = w.Write([]byte(`{"id":"new","labelIds":["INBOX"],"internalDate":"2000","payload":{"mimeType":"text/plain","headers":[{"name":"Subject","value":"new"}],"body":{"data":"bmV3"}}}`))
		case "/users/me/messages/old":
			_, _ = w.Write([]byte(`{"id":"old","labelIds":["INBOX"],"internalDate":"1000","payload":{"mimeType":"text/plain","headers":[{"name":"Subject","value":"old"}],"body":{"data":"b2xk"}}}`))
		case "/users/me/messages/skip":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid"}}`))
		case "/users/me/messages/sent":
			_, _ = w.Write([]byte(`{"id":"sent","labelIds":["SENT"]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server4.Close)
	runtime = NewRuntime(Dependencies{DB: db, GoogleGmailAPIBaseURL: server4.URL, AllowPrivateTargets: true})
	if err := db.Model(&models.WorkflowProviderCursor{}).
		Where("provider = ? AND account_id = ? AND resource = ?", googleService, account.ID, googleCursorResourceGmail).
		Update("cursor", map[string]any{"history_id": "10"}).Error; err != nil {
		t.Fatal(err)
	}
	var events []workflow.ProviderEvent
	err = runtime.pollGmail(context.Background(), subscription, "token", func(_ context.Context, event workflow.ProviderEvent) error {
		events = append(events, event)
		if len(events) == 1 {
			return errors.New("dispatch failed")
		}
		return nil
	})
	if err == nil || err.Error() != "dispatch failed" {
		t.Fatalf("expected dispatch error, got %v", err)
	}
	if len(events) != 1 || events[0].Payload["message_id"] != "old" {
		t.Fatalf("events = %+v, want oldest first", events)
	}
}
