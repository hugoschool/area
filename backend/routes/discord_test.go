package routes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/oauth"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/routes"
	"github.com/hugoschool/area/backend/workflow"
)

func createDiscordAccount(t *testing.T, userID int64, accessToken string, expiry *time.Time) models.OAuthAccount {
	t.Helper()
	account := models.OAuthAccount{
		UserID:         userID,
		Provider:       "discord",
		ProviderUserID: testUsername(t),
		AccessToken:    accessToken,
		RefreshToken:   "refresh-token",
		TokenType:      "Bearer",
		TokenExpiry:    expiry,
	}
	if err := testDB(t).Create(&account).Error; err != nil {
		t.Fatalf("create discord account: %v", err)
	}
	t.Cleanup(func() {
		testDB(t).Where("id = ?", account.ID).Delete(&models.OAuthAccount{})
	})
	return account
}

type fakeDiscordAPI struct {
	mu            sync.Mutex
	guilds        []string
	channels      map[string]string
	requests      []string
	messageBodies []map[string]any
	reactionPaths []string
	messageStatus int
	delay         time.Duration
	messageSeq    atomic.Int64
}

func newFakeDiscordAPI() *fakeDiscordAPI {
	return &fakeDiscordAPI{
		guilds:   []string{"900"},
		channels: map[string]string{"123": "900", "456": "900", "999": "999", "111": ""},
	}
}

func (f *fakeDiscordAPI) setGuilds(guilds ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.guilds = append([]string(nil), guilds...)
}

func (f *fakeDiscordAPI) snapshot() (requests []string, messages []map[string]any, reactions []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...),
		append([]map[string]any(nil), f.messageBodies...),
		append([]string(nil), f.reactionPaths...)
}

func (f *fakeDiscordAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
	status := f.messageStatus
	delay := f.delay
	f.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}

	w.Header().Set("Content-Type", "application/json")
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.Method == http.MethodGet && len(parts) == 2 && parts[0] == "channels":
		channelID := parts[1]
		if channelID == "403" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `{"code":50001,"message":"Missing Access"}`)
			return
		}
		f.mu.Lock()
		guildID, ok := f.channels[channelID]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"code":10003,"message":"Unknown Channel"}`)
			return
		}
		if channelID == "111" {
			_, _ = fmt.Fprint(w, `{"id":"111","type":1,"recipients":[]}`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":%q,"type":0,"guild_id":%q,"name":"general"}`, channelID, guildID)
	case r.Method == http.MethodGet && len(parts) == 3 && parts[0] == "users" && parts[1] == "@me" && parts[2] == "guilds":
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		guilds := append([]string(nil), f.guilds...)
		f.mu.Unlock()
		items := make([]map[string]any, 0, len(guilds))
		for _, id := range guilds {
			items = append(items, map[string]any{"id": id, "name": "Guild " + id})
		}
		_ = json.NewEncoder(w).Encode(items)
	case r.Method == http.MethodPost && len(parts) == 3 && parts[0] == "channels" && parts[2] == "messages":
		if got := r.Header.Get("Authorization"); got != "Bot bot-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"message":"401: Unauthorized"}`)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.messageBodies = append(f.messageBodies, body)
		f.mu.Unlock()
		if status != 0 && status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = fmt.Fprint(w, `{"code":50013,"message":"Missing Permissions"}`)
			return
		}
		content, _ := body["content"].(string)
		messageID := strconv.FormatInt(700+f.messageSeq.Add(1), 10)
		_, _ = fmt.Fprintf(w, `{"id":%q,"channel_id":%q,"content":%q,"timestamp":"2024-01-01T00:00:00Z","author":{"id":"1","username":"area-bot","bot":true}}`,
			messageID, parts[1], content)
	case r.Method == http.MethodPut && len(parts) == 7 && parts[0] == "channels" && parts[2] == "messages" && parts[4] == "reactions":
		if got := r.Header.Get("Authorization"); got != "Bot bot-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		f.reactionPaths = append(f.reactionPaths, r.URL.EscapedPath())
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, `{"code":0,"message":"Unknown endpoint"}`)
	}
}

func setupDiscordAPI(t *testing.T) (*fakeDiscordAPI, *httptest.Server) {
	t.Helper()
	api := newFakeDiscordAPI()
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	t.Setenv("DISCORD_API_BASE_URL", server.URL)
	t.Setenv("DISCORD_BOT_TOKEN", "bot-secret")
	t.Setenv("OAUTH_DISCORD_CLIENT_ID", "discord-id")
	t.Setenv("OAUTH_DISCORD_CLIENT_SECRET", "discord-secret")
	return api, server
}

func discordWorkflowInput(triggerName string, triggerParams map[string]any, enabled bool) workflow.WorkflowInput {
	return workflow.WorkflowInput{
		Name:    "Discord workflow",
		Enabled: enabled,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "discord", triggerName, triggerParams),
			reactionNode("node_2", "timer", "wait", map[string]any{"seconds": 0.1}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
}

func dispatchDiscordMessage(t *testing.T, service *workflow.Service, id, channelID string, mutate func(map[string]any)) {
	t.Helper()
	payload := map[string]any{
		"message_id": id,
		"channel_id": channelID,
		"guild_id":   "900",
		"content":    "hello " + id,
		"author_id":  "444",
		"author":     "alice",
		"timestamp":  "2024-01-01T00:00:00Z",
		"author_bot": false,
		"webhook_id": "",
		"self":       false,
	}
	if mutate != nil {
		mutate(payload)
	}
	if err := service.DispatchProviderEvent(context.Background(), workflow.ProviderEvent{
		Service:    "discord",
		Event:      "MESSAGE_CREATE",
		Occurrence: id,
		Payload:    payload,
		ReceivedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("dispatch message event: %v", err)
	}
}

func TestDiscordCapabilitiesRequireAccountAndValidateChannelAccess(t *testing.T) {
	api, _ := setupDiscordAPI(t)
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)

	input := discordWorkflowInput("message_received", map[string]any{"channel_id": "123"}, true)
	w := doJSON(router, http.MethodPost, "/workflows", token, input)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "requires a linked account") {
		t.Fatalf("expected linked account validation, got %d: %s", w.Code, w.Body.String())
	}

	draft := createWorkflow(t, router, token, discordWorkflowInput("message_received", map[string]any{"channel_id": "123"}, false))
	cleanupWorkflow(t, draft.ID)

	createDiscordAccount(t, userID, "user-access-token", nil)
	view := createWorkflow(t, router, token, input)
	cleanupWorkflow(t, view.ID)
	if view.WebhookURL != "" {
		t.Errorf("Discord event workflow should not have a generic webhook URL: %q", view.WebhookURL)
	}
	if strings.Contains(fmt.Sprint(view), "user-access-token") || strings.Contains(fmt.Sprint(view), "bot-secret") {
		t.Fatalf("workflow view leaks a token: %+v", view)
	}

	w = doJSON(router, http.MethodPost, "/workflows", token, discordWorkflowInput("message_received", map[string]any{"channel_id": "999"}, true))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "cannot access guild 999") {
		t.Fatalf("expected inaccessible guild rejection, got %d: %s", w.Code, w.Body.String())
	}

	w = doJSON(router, http.MethodPost, "/workflows", token, discordWorkflowInput("message_received", map[string]any{"channel_id": "404"}, true))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "not found") {
		t.Fatalf("expected unknown channel rejection, got %d: %s", w.Code, w.Body.String())
	}

	w = doJSON(router, http.MethodPost, "/workflows", token, discordWorkflowInput("message_received", map[string]any{"channel_id": "111"}, true))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "not a guild channel") {
		t.Fatalf("expected DM channel rejection, got %d: %s", w.Code, w.Body.String())
	}

	reactionView := createWorkflow(t, router, token, discordWorkflowInput("reaction_added", map[string]any{
		"channel_id": "123", "emoji": "party:789", "message_id": "456",
	}, true))
	cleanupWorkflow(t, reactionView.ID)
	_ = api
}

func TestDiscordMessageTriggerDispatchDedupDisableAndUnlink(t *testing.T) {
	api, _ := setupDiscordAPI(t)
	router, service := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	createDiscordAccount(t, userID, "user-access-token", nil)

	reactionHits := atomic.Int32{}
	reactionServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reactionHits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer reactionServer.Close()

	input := workflow.WorkflowInput{
		Name:    "Discord message trigger",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "discord", "message_received", map[string]any{"channel_id": "123"}),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    reactionServer.URL,
				"body":   `{"content":"{{ trigger.content }}"}`,
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
	view := createWorkflow(t, router, token, input)
	cleanupWorkflow(t, view.ID)
	cleanupWorkflowRuns(t, view.ID)

	ctx := context.Background()
	dispatchDiscordMessage(t, service, "1001", "123", nil)
	runs, err := service.ListRuns(ctx, userID, view.ID, 20)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected one run, got %d", len(runs))
	}
	run := runs[0]
	if run.TriggerSource != "discord" || run.EventKey != "discord:message:1001" || run.Payload["message_id"] != "1001" ||
		run.Payload["channel_id"] != "123" || run.Payload["content"] != "hello 1001" {
		t.Fatalf("unexpected run: %+v", run)
	}
	if reactionHits.Load() != 1 {
		t.Fatalf("expected one reaction hit, got %d", reactionHits.Load())
	}

	dispatchDiscordMessage(t, service, "1001", "123", nil)
	dispatchDiscordMessage(t, service, "1002", "123", func(payload map[string]any) { payload["author_bot"] = true })
	dispatchDiscordMessage(t, service, "1003", "123", func(payload map[string]any) { payload["webhook_id"] = "555" })
	dispatchDiscordMessage(t, service, "1004", "123", func(payload map[string]any) { payload["self"] = true })
	dispatchDiscordMessage(t, service, "1005", "456", nil)
	runs, _ = service.ListRuns(ctx, userID, view.ID, 20)
	if len(runs) != 1 {
		t.Fatalf("duplicates/filtered events created runs: %d", len(runs))
	}

	dispatchDiscordMessage(t, service, "1006", "123", nil)
	runs, _ = service.ListRuns(ctx, userID, view.ID, 20)
	if len(runs) != 2 {
		t.Fatalf("expected second distinct run, got %d", len(runs))
	}

	if _, err := service.SetEnabled(ctx, userID, view.ID, false); err != nil {
		t.Fatalf("disable workflow: %v", err)
	}
	dispatchDiscordMessage(t, service, "1007", "123", nil)
	runs, _ = service.ListRuns(ctx, userID, view.ID, 20)
	if len(runs) != 2 {
		t.Fatalf("disabled workflow received a run: %d", len(runs))
	}

	if _, err := service.SetEnabled(ctx, userID, view.ID, true); err != nil {
		t.Fatalf("re-enable workflow: %v", err)
	}
	dispatchDiscordMessage(t, service, "1008", "123", nil)
	runs, _ = service.ListRuns(ctx, userID, view.ID, 20)
	if len(runs) != 3 {
		t.Fatalf("re-enabled workflow did not receive event: %d", len(runs))
	}

	if err := testDB(t).Where("user_id = ? AND provider = ?", userID, "discord").Delete(&models.OAuthAccount{}).Error; err != nil {
		t.Fatalf("unlink discord account: %v", err)
	}
	dispatchDiscordMessage(t, service, "1009", "123", nil)
	runs, _ = service.ListRuns(ctx, userID, view.ID, 20)
	if len(runs) != 3 {
		t.Fatalf("unlinked account workflow received a run: %d", len(runs))
	}

	if err := service.DeleteWorkflow(ctx, userID, view.ID); err != nil {
		t.Fatalf("delete workflow: %v", err)
	}
	dispatchDiscordMessage(t, service, "1010", "123", nil)
	_ = api
}

func TestDiscordEventDispatchRevalidatesAccess(t *testing.T) {
	t.Setenv("DISCORD_ACCESS_CACHE_TTL", "0s")
	api, _ := setupDiscordAPI(t)
	router, service := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	account := createDiscordAccount(t, userID, "user-access-token", nil)

	view := createWorkflow(t, router, token, discordWorkflowInput("message_received", map[string]any{"channel_id": "123"}, true))
	cleanupWorkflow(t, view.ID)
	cleanupWorkflowRuns(t, view.ID)
	ctx := context.Background()

	runCount := func() int {
		runs, err := service.ListRuns(ctx, userID, view.ID, 20)
		if err != nil {
			t.Fatalf("list runs: %v", err)
		}
		return len(runs)
	}

	dispatchDiscordMessage(t, service, "2001", "123", nil)
	if got := runCount(); got != 1 {
		t.Fatalf("expected first event run, got %d", got)
	}

	api.setGuilds()
	dispatchDiscordMessage(t, service, "2002", "123", nil)
	if got := runCount(); got != 1 {
		t.Fatalf("event dispatched after guild removal: %d runs", got)
	}

	api.setGuilds("900")
	dispatchDiscordMessage(t, service, "2003", "123", nil)
	if got := runCount(); got != 2 {
		t.Fatalf("expected event after access restored, got %d runs", got)
	}

	expired := time.Now().Add(-time.Hour)
	if err := testDB(t).Model(&models.OAuthAccount{}).Where("id = ?", account.ID).Updates(map[string]any{
		"access_token":  "expired-access",
		"refresh_token": "refresh-bad",
		"token_expiry":  expired,
	}).Error; err != nil {
		t.Fatalf("expire discord account: %v", err)
	}
	dispatchDiscordMessage(t, service, "2004", "123", nil)
	if got := runCount(); got != 2 {
		t.Fatalf("event dispatched with expired/unrefreshable account token: %d runs", got)
	}

	if err := testDB(t).Model(&models.OAuthAccount{}).Where("id = ?", account.ID).Updates(map[string]any{
		"access_token":  "user-access-token",
		"refresh_token": "refresh-token",
		"token_expiry":  nil,
	}).Error; err != nil {
		t.Fatalf("restore discord account: %v", err)
	}
	dispatchDiscordMessage(t, service, "2005", "123", nil)
	if got := runCount(); got != 3 {
		t.Fatalf("expected event after token restored, got %d runs", got)
	}
}

func TestDiscordUnlinkRouteInvalidatesGuildCache(t *testing.T) {
	t.Setenv("DISCORD_ACCESS_CACHE_TTL", "1m")
	api, _ := setupDiscordAPI(t)
	router, service := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	createDiscordAccount(t, userID, "user-access-token", nil)

	view := createWorkflow(t, router, token, discordWorkflowInput("message_received", map[string]any{"channel_id": "123"}, true))
	cleanupWorkflow(t, view.ID)
	cleanupWorkflowRuns(t, view.ID)
	guildRequests := func() int {
		requests, _, _ := api.snapshot()
		count := 0
		for _, request := range requests {
			if strings.Contains(request, "GET /users/@me/guilds ") {
				count++
			}
		}
		return count
	}
	beforeDispatch := guildRequests()
	if beforeDispatch == 0 {
		t.Fatal("expected initial guild membership check")
	}
	dispatchDiscordMessage(t, service, "7001", "123", nil)
	if got := guildRequests(); got != beforeDispatch {
		t.Fatalf("cached event dispatch fetched guilds %d times, want cache hit (%d)", got, beforeDispatch)
	}

	w := doRequest(router, http.MethodDelete, "/users/me/providers/discord", token, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("unlink discord: expected %d, got %d: %s", http.StatusNoContent, w.Code, w.Body.String())
	}
	// Re-link directly with the same access token so the token fingerprint is
	// unchanged; only the unlink hook can have cleared the cached guild grant.
	createDiscordAccount(t, userID, "user-access-token", nil)
	dispatchDiscordMessage(t, service, "7002", "123", nil)
	if got := guildRequests(); got != beforeDispatch+1 {
		t.Fatalf("guild membership requests after unlink = %d, want %d (cache invalidated)", got, beforeDispatch+1)
	}
}

func TestDiscordReactionRefreshesExpiredTokenAndPersists(t *testing.T) {
	var tokenRequests atomic.Int32
	var sentContent atomic.Value
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/channels/123":
			_, _ = fmt.Fprint(w, `{"id":"123","type":0,"guild_id":"900","name":"general"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/users/@me/guilds":
			if got := r.Header.Get("Authorization"); got != "Bearer fresh-access" && got != "Bearer initial-access" {
				t.Errorf("guilds Authorization = %q", got)
			}
			_, _ = fmt.Fprint(w, `[{"id":"900","name":"Guild"}]`)
		case r.Method == http.MethodPost && r.URL.Path == "/oauth2/token":
			tokenRequests.Add(1)
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse refresh form: %v", err)
			}
			if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "refresh-old" ||
				r.Form.Get("client_id") != "discord-id" || r.Form.Get("client_secret") != "discord-secret" {
				t.Errorf("unexpected refresh form: %v", r.Form)
			}
			_, _ = fmt.Fprint(w, `{"access_token":"fresh-access","token_type":"Bearer","refresh_token":"fresh-refresh","expires_in":3600}`)
		case r.Method == http.MethodPost && r.URL.Path == "/channels/123/messages":
			if got := r.Header.Get("Authorization"); got != "Bot bot-secret" {
				t.Errorf("message Authorization = %q", got)
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			sentContent.Store(fmt.Sprint(body["content"]))
			_, _ = fmt.Fprint(w, `{"id":"900","channel_id":"123","content":"Hello World","timestamp":"2024-01-01T00:00:00Z","author":{"id":"1","username":"area-bot","bot":true}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer apiServer.Close()
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	t.Setenv("DISCORD_API_BASE_URL", apiServer.URL)
	t.Setenv("DISCORD_BOT_TOKEN", "bot-secret")
	t.Setenv("OAUTH_DISCORD_CLIENT_ID", "discord-id")
	t.Setenv("OAUTH_DISCORD_CLIENT_SECRET", "discord-secret")

	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	account := createDiscordAccount(t, userID, "initial-access", nil)

	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "Discord refresh reaction",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "discord", "send_message", map[string]any{
				"channel_id": "123",
				"content":    "Hello {{ trigger.body.name }}",
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})
	cleanupWorkflow(t, view.ID)
	cleanupWorkflowRuns(t, view.ID)

	expired := time.Now().Add(-time.Hour)
	if err := testDB(t).Model(&models.OAuthAccount{}).Where("id = ?", account.ID).Updates(map[string]any{
		"access_token":  "expired-access",
		"refresh_token": "refresh-old",
		"token_expiry":  expired,
	}).Error; err != nil {
		t.Fatalf("expire discord account: %v", err)
	}

	webhookPath := view.WebhookURL[strings.LastIndex(view.WebhookURL, "/")+1:]
	w := doJSON(router, http.MethodPost, "/webhooks/"+webhookPath, "", map[string]any{"name": "World"})
	if w.Code != http.StatusAccepted {
		t.Fatalf("webhook: expected %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
	}
	if tokenRequests.Load() != 1 {
		t.Fatalf("expected one token refresh, got %d", tokenRequests.Load())
	}
	if got, _ := sentContent.Load().(string); got != "Hello World" {
		t.Fatalf("sent content = %q, want %q", got, "Hello World")
	}
	var updated models.OAuthAccount
	if err := testDB(t).First(&updated, account.ID).Error; err != nil {
		t.Fatalf("reload discord account: %v", err)
	}
	if updated.AccessToken != "fresh-access" || updated.RefreshToken != "fresh-refresh" {
		t.Errorf("refreshed tokens not persisted: %+v", updated)
	}
	if updated.TokenExpiry == nil || !updated.TokenExpiry.After(time.Now()) {
		t.Errorf("refreshed token expiry not persisted: %v", updated.TokenExpiry)
	}
}

func TestDiscordReactionTriggerFiltersAndReadditionDedup(t *testing.T) {
	_, _ = setupDiscordAPI(t)
	router, service := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	createDiscordAccount(t, userID, "user-access-token", nil)

	input := discordWorkflowInput("reaction_added", map[string]any{
		"channel_id": "123",
		"message_id": "456",
		"emoji":      "👍",
	}, true)
	view := createWorkflow(t, router, token, input)
	cleanupWorkflow(t, view.ID)
	cleanupWorkflowRuns(t, view.ID)

	dispatchReaction := func(occurrence string, mutate func(map[string]any)) {
		payload := map[string]any{
			"message_id": "456",
			"channel_id": "123",
			"guild_id":   "900",
			"user_id":    "444",
			"username":   "alice",
			"emoji":      "👍",
			"emoji_id":   "",
			"emoji_name": "👍",
			"user_bot":   false,
			"self":       false,
		}
		if mutate != nil {
			mutate(payload)
		}
		if err := service.DispatchProviderEvent(context.Background(), workflow.ProviderEvent{
			Service:    "discord",
			Event:      "MESSAGE_REACTION_ADD",
			Occurrence: occurrence,
			Payload:    payload,
			ReceivedAt: time.Now().UTC(),
		}); err != nil {
			t.Fatalf("dispatch reaction: %v", err)
		}
	}

	ctx := context.Background()
	dispatchReaction("sess:10", nil)
	runs, _ := service.ListRuns(ctx, userID, view.ID, 20)
	if len(runs) != 1 || runs[0].EventKey != "discord:reaction:123:456:444:👍:sess:10" ||
		runs[0].Payload["emoji"] != "👍" || runs[0].Payload["username"] != "alice" {
		t.Fatalf("unexpected reaction run: %+v", runs)
	}
	dispatchReaction("sess:10", nil)
	dispatchReaction("sess:11", nil)
	dispatchReaction("sess:12", func(payload map[string]any) { payload["emoji"] = "🔥" })
	dispatchReaction("sess:13", func(payload map[string]any) { payload["message_id"] = "999" })
	dispatchReaction("sess:14", func(payload map[string]any) { payload["self"] = true })
	runs, _ = service.ListRuns(ctx, userID, view.ID, 20)
	if len(runs) != 2 {
		t.Fatalf("expected duplicate suppression and one re-added reaction, got %d", len(runs))
	}
}

func TestDiscordReactionsRequireAccessAndRecheckAtExecution(t *testing.T) {
	t.Setenv("DISCORD_ACCESS_CACHE_TTL", "0s")
	api, _ := setupDiscordAPI(t)
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	createDiscordAccount(t, userID, "user-access-token", nil)

	input := workflow.WorkflowInput{
		Name:    "Discord send message",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "discord", "send_message", map[string]any{
				"channel_id": "123",
				"content":    "Hello {{ trigger.body.name }}",
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
	view := createWorkflow(t, router, token, input)
	cleanupWorkflow(t, view.ID)
	cleanupWorkflowRuns(t, view.ID)

	if _, messages, _ := api.snapshot(); len(messages) != 0 {
		t.Fatalf("message sent during workflow validation: %+v", messages)
	}
	webhookPath := view.WebhookURL[strings.LastIndex(view.WebhookURL, "/")+1:]
	w := doJSON(router, http.MethodPost, "/webhooks/"+webhookPath, "", map[string]any{"name": "World"})
	if w.Code != http.StatusAccepted {
		t.Fatalf("webhook: expected %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
	}
	_, messages, _ := api.snapshot()
	if len(messages) != 1 || messages[0]["content"] != "Hello World" {
		t.Fatalf("unexpected sent messages: %+v", messages)
	}
	requests, _, _ := api.snapshot()
	sawBotMessage := false
	for _, request := range requests {
		if strings.HasPrefix(request, "POST /channels/123/messages Bot bot-secret") {
			sawBotMessage = true
		}
	}
	if !sawBotMessage {
		t.Fatalf("expected bot-authenticated message request, got %v", requests)
	}

	api.setGuilds()
	w = doJSON(router, http.MethodPost, "/webhooks/"+webhookPath, "", map[string]any{"name": "Blocked"})
	if w.Code != http.StatusAccepted {
		t.Fatalf("second webhook: expected %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
	}
	_, messages, _ = api.snapshot()
	if len(messages) != 1 {
		t.Fatalf("reaction executed without guild access: %+v", messages)
	}
	runs, err := workflow.NewStore(testDB(t)).ListRuns(context.Background(), userID, view.ID, 10)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("expected two runs, got %d", len(runs))
	}
	// ListRuns is newest first.
	if runs[0].Status != models.RunFailed || !strings.Contains(runs[0].Error, "cannot access guild") {
		t.Fatalf("expected access failure on second run, got %+v", runs[0])
	}
}

func discordTestRegistry(tokenURL string) *providers.Registry {
	registry := providers.NewRegistry()
	if err := registry.Register(providers.Provider{
		ID:          "discord",
		Name:        "Discord",
		Description: "Messages and reactions in Discord channels.",
		Auth:        providers.AuthOAuth2,
		OAuth2: &providers.OAuth2Config{
			ClientID:     "discord-client",
			ClientSecret: "discord-secret",
			AuthURL:      "https://discord.example/authorize",
			TokenURL:     tokenURL,
			Scopes:       []string{"identify", "email", "guilds"},
		},
	}); err != nil {
		panic(err)
	}
	return registry
}

func discordProfileServer(t *testing.T, profileID string) *httptest.Server {
	t.Helper()
	username := testUsername(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users/@me" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-access-token" {
			t.Errorf("profile Authorization = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id":%q,"username":%q,"email":"discord@example.com"}`, profileID, username)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestDiscordOAuthLinkIntegration(t *testing.T) {
	setup(t)
	tokenServer := oauthTokenServer(t)
	profileID := strconv.FormatInt(time.Now().UnixNano(), 10)
	profileServer := discordProfileServer(t, profileID)
	handler := routes.NewOAuthHandler(discordTestRegistry(tokenServer.URL+"/token"), testDB(t), testConfig())
	handler.PublicBaseURL = "http://localhost:8080"
	handler.FrontendURL = "http://frontend.example"
	handler.CookieSecure = false
	handler.Fetchers = map[string]oauth.Fetcher{"discord": oauth.NewDiscordFetcher(profileServer.URL)}
	router := gin.New()
	router.POST("/providers/:provider/link", routes.AuthMiddleware(testDB(t), testConfig().Auth.JWTSecret), handler.Link)
	router.GET("/providers/:provider/callback", handler.Callback)
	token, userID := registerLocalUser(t)

	link := doRequest(router, http.MethodPost, "/providers/discord/link", token, nil)
	if link.Code != http.StatusOK {
		t.Fatalf("link: expected %d, got %d: %s", http.StatusOK, link.Code, link.Body.String())
	}
	var response struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(link.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode link response: %v", err)
	}
	authURL, err := url.Parse(response.URL)
	if err != nil {
		t.Fatalf("parse auth URL: %v", err)
	}
	if authURL.Host != "discord.example" || authURL.Query().Get("redirect_uri") != "http://localhost:8080/providers/discord/callback" {
		t.Fatalf("unexpected Discord auth URL: %s", authURL)
	}
	for _, scope := range []string{"identify", "email", "guilds"} {
		if !strings.Contains(authURL.Query().Get("scope"), scope) {
			t.Errorf("Discord auth URL missing scope %q: %s", scope, authURL)
		}
	}
	var stateCookie *http.Cookie
	for _, cookie := range link.Result().Cookies() {
		if cookie.Name == "oauth_state_discord" {
			stateCookie = cookie
			break
		}
	}
	if stateCookie == nil {
		t.Fatal("missing Discord state cookie")
	}
	state := authURL.Query().Get("state")
	callback := httptest.NewRequest(http.MethodGet, "/providers/discord/callback?code=test-code&state="+url.QueryEscape(state), nil)
	callback.AddCookie(&http.Cookie{Name: "oauth_state_discord", Value: stateCookie.Value})
	callbackRecorder := httptest.NewRecorder()
	router.ServeHTTP(callbackRecorder, callback)
	if callbackRecorder.Code != http.StatusSeeOther {
		t.Fatalf("callback: expected %d, got %d: %s", http.StatusSeeOther, callbackRecorder.Code, callbackRecorder.Body.String())
	}
	if strings.Contains(callbackRecorder.Body.String(), "test-access-token") {
		t.Fatal("callback response leaked access token")
	}
	var account models.OAuthAccount
	if err := testDB(t).Where("user_id = ? AND provider = ?", userID, "discord").First(&account).Error; err != nil {
		t.Fatalf("load linked Discord account: %v", err)
	}
	t.Cleanup(func() {
		testDB(t).Where("id = ?", account.ID).Delete(&models.OAuthAccount{})
	})
	if account.ProviderUserID != profileID || account.AccessToken != "test-access-token" {
		t.Fatalf("unexpected linked Discord account: %+v", account)
	}
}

func TestDiscordExternalLoginIntegration(t *testing.T) {
	setup(t)
	tokenServer := oauthTokenServer(t)
	profileID := strconv.FormatInt(time.Now().UnixNano(), 10)
	profileServer := discordProfileServer(t, profileID)
	handler := routes.NewAuthHandler(discordTestRegistry(tokenServer.URL+"/token"), testDB(t), testConfig())
	handler.PublicBaseURL = "http://localhost:8080"
	handler.FrontendURL = "http://frontend.example"
	handler.CookieSecure = false
	handler.Fetchers = map[string]oauth.Fetcher{"discord": oauth.NewDiscordFetcher(profileServer.URL)}
	handler.OIDCProviders = nil
	router := newAuthTestRouter(handler)

	authURL, state, cookie, _ := authStart(t, router, "discord")
	if authURL.Host != "discord.example" || authURL.Query().Get("redirect_uri") != "http://localhost:8080/auth/providers/discord/callback" {
		t.Fatalf("unexpected Discord login URL: %s", authURL)
	}
	code := finishAuthCallback(t, router, "discord", state, cookie.Value)
	exchange := exchangeLoginCode(t, router, code)
	if exchange.Code != http.StatusOK {
		t.Fatalf("exchange: expected %d, got %d: %s", http.StatusOK, exchange.Code, exchange.Body.String())
	}
	var tokenResponse struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(exchange.Body.Bytes(), &tokenResponse); err != nil || tokenResponse.Token == "" {
		t.Fatalf("invalid login exchange response: %s", exchange.Body.String())
	}
	if strings.Contains(exchange.Body.String(), "test-access-token") {
		t.Fatal("login response leaked provider token")
	}
	var account models.OAuthAccount
	if err := testDB(t).Where("provider = ? AND provider_user_id = ?", "discord", profileID).First(&account).Error; err != nil {
		t.Fatalf("load auto-linked Discord account: %v", err)
	}
	t.Cleanup(func() {
		testDB(t).Where("id = ?", account.ID).Delete(&models.OAuthAccount{})
	})
	if account.AccessToken != "test-access-token" {
		t.Fatalf("unexpected auto-linked Discord token state: %+v", account)
	}
}

func writeRouteGateway(t *testing.T, conn *websocket.Conn, payload any) bool {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Errorf("marshal gateway payload: %v", err)
		return false
	}
	if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
		return false
	}
	return true
}

func TestDiscordGatewayBurstUsesDurableOutboxAndKeepsHeartbeatResponsive(t *testing.T) {
	t.Setenv("DISCORD_ACCESS_CACHE_TTL", "0s")
	api, _ := setupDiscordAPI(t)
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	createDiscordAccount(t, userID, "user-access-token", nil)
	view := createWorkflow(t, router, token, discordWorkflowInput("message_received", map[string]any{"channel_id": "123"}, true))
	cleanupWorkflow(t, view.ID)
	cleanupWorkflowRuns(t, view.ID)

	api.mu.Lock()
	api.delay = 120 * time.Millisecond
	api.mu.Unlock()

	const burst = 4
	var connections, heartbeats atomic.Int32
	var server *httptest.Server
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		connections.Add(1)
		if !writeRouteGateway(t, conn, map[string]any{
			"op": 10, "d": map[string]any{"heartbeat_interval": 100},
		}) {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
		if !writeRouteGateway(t, conn, map[string]any{
			"op": 0, "s": 1, "t": "READY",
			"d": map[string]any{
				"v":                  10,
				"user":               map[string]any{"id": "999", "username": "area-bot", "bot": true},
				"guilds":             []any{},
				"session_id":         "sess-routes-burst",
				"resume_gateway_url": wsURL,
				"application":        map[string]any{"id": "123", "name": "AREA"},
			},
		}) {
			return
		}
		for index := 0; index < burst; index++ {
			if !writeRouteGateway(t, conn, map[string]any{
				"op": 0, "s": index + 2, "t": "MESSAGE_CREATE",
				"d": map[string]any{
					"id":         strconv.Itoa(3000 + index),
					"channel_id": "123",
					"guild_id":   "900",
					"content":    "burst",
					"timestamp":  "2024-01-01T00:00:00Z",
					"author":     map[string]any{"id": "444", "username": "alice", "bot": false},
				},
			}) {
				return
			}
		}
		for {
			_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var payload map[string]any
			if json.Unmarshal(data, &payload) != nil {
				continue
			}
			op, _ := payload["op"].(float64)
			if int(op) == 1 {
				heartbeats.Add(1)
				_ = writeRouteGateway(t, conn, map[string]any{"op": 11, "d": map[string]any{}})
			}
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("DISCORD_GATEWAY_URL", "ws"+strings.TrimPrefix(server.URL, "http"))

	asyncService := newTestWorkflowService(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	asyncService.Start(ctx)
	t.Cleanup(func() {
		cancel()
		asyncService.Stop()
	})

	deadline := time.Now().Add(10 * time.Second)
	for {
		runs, err := asyncService.ListRuns(ctx, userID, view.ID, 50)
		if err != nil && ctx.Err() == nil {
			t.Fatalf("list runs: %v", err)
		}
		if len(runs) >= burst {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for outbox burst dispatch, got %d/%d runs", len(runs), burst)
		}
		time.Sleep(40 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
	if got := connections.Load(); got != 1 {
		t.Fatalf("gateway reconnected under burst (%d connections); read loop/heartbeat stalled", got)
	}
	if got := heartbeats.Load(); got == 0 {
		t.Fatal("gateway did not process heartbeats during burst dispatch")
	}
	cancel()
	asyncService.Stop()
}

func TestDiscordAddReactionWorkflow(t *testing.T) {
	api, _ := setupDiscordAPI(t)
	router, _ := newWorkflowRouter(t)
	token, userID := registerLocalUser(t)
	createDiscordAccount(t, userID, "user-access-token", nil)

	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "Discord add reaction",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "webhook", "received", nil),
			reactionNode("node_2", "discord", "add_reaction", map[string]any{
				"channel_id": "123",
				"message_id": "456",
				"emoji":      "party:789",
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})
	cleanupWorkflow(t, view.ID)
	cleanupWorkflowRuns(t, view.ID)

	webhookPath := view.WebhookURL[strings.LastIndex(view.WebhookURL, "/")+1:]
	w := doJSON(router, http.MethodPost, "/webhooks/"+webhookPath, "", map[string]any{})
	if w.Code != http.StatusAccepted {
		t.Fatalf("webhook: expected %d, got %d: %s", http.StatusAccepted, w.Code, w.Body.String())
	}
	_, _, reactions := api.snapshot()
	if len(reactions) != 1 || reactions[0] != "/channels/123/messages/456/reactions/party%3A789/@me" {
		t.Fatalf("unexpected reactions: %v", reactions)
	}
}
