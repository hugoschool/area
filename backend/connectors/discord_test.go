package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"golang.org/x/oauth2"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

func setupDiscordServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	t.Setenv("DISCORD_BOT_TOKEN", "bot-secret")
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	t.Setenv("DISCORD_API_BASE_URL", server.URL)
	return server
}

func discordAccount(token string) *workflow.AccountCredentials {
	return &workflow.AccountCredentials{ID: 1, Provider: "discord", AccessToken: token}
}

func allowDiscordAccess(t *testing.T) *[]string {
	t.Helper()
	var channels []string
	previous := discordChannelAccessValidator
	discordChannelAccessValidator = func(_ context.Context, _ int64, channelID string) error {
		channels = append(channels, channelID)
		return nil
	}
	t.Cleanup(func() { discordChannelAccessValidator = previous })
	return &channels
}

func TestRegisterDiscordCapabilities(t *testing.T) {
	catalog := workflow.NewCatalog()
	if err := registerDiscord(catalog, newTestDiscordRuntime()); err != nil {
		t.Fatalf("register discord: %v", err)
	}

	actions := map[string][]string{
		discordActionMessageReceived: {"channel_id"},
		discordActionReactionAdded:   {"channel_id", "emoji", "message_id"},
	}
	messagePublishes := []string{
		"message_id", "channel_id", "guild_id", "content", "author_id", "author", "timestamp", "message",
	}
	reactionPublishes := []string{
		"message_id", "channel_id", "guild_id", "user_id", "username", "emoji", "emoji_id", "emoji_name", "reaction",
	}
	for name, params := range actions {
		def, ok := catalog.Action(discordService, name)
		if !ok {
			t.Fatalf("missing discord action %q", name)
		}
		if def.Trigger != workflow.TriggerEvent {
			t.Errorf("action %q trigger = %q, want %q", name, def.Trigger, workflow.TriggerEvent)
		}
		if !def.RequiresAccount {
			t.Errorf("action %q should require an account", name)
		}
		for _, key := range params {
			if !hasParam(def.Params, key) {
				t.Errorf("action %q missing param %q", name, key)
			}
		}
		wantPublishes := messagePublishes
		if name == discordActionReactionAdded {
			wantPublishes = reactionPublishes
		}
		for _, key := range wantPublishes {
			if !hasPublish(def.Publishes, key) {
				t.Errorf("action %q missing publish %q", name, key)
			}
		}
		if _, ok := catalog.ActionEventHandler(discordService, name); !ok {
			t.Errorf("action %q has no event handler", name)
		}
	}

	reactions := map[string][]string{
		"send_message": {"channel_id", "content"},
		"add_reaction": {"channel_id", "message_id", "emoji"},
	}
	for name, params := range reactions {
		def, ok := catalog.Reaction(discordService, name)
		if !ok {
			t.Fatalf("missing discord reaction %q", name)
		}
		if !def.RequiresAccount {
			t.Errorf("reaction %q should require an account", name)
		}
		if _, ok := catalog.ReactionHandler(discordService, name); !ok {
			t.Errorf("reaction %q has no handler", name)
		}
		for _, key := range params {
			if !hasParam(def.Params, key) {
				t.Errorf("reaction %q missing param %q", name, key)
			}
		}
		if len(def.Publishes) == 0 {
			t.Errorf("reaction %q should publish output keys", name)
		}
	}
	if _, ok := catalog.ProviderNodeValidator(discordService); !ok {
		t.Error("discord node validator is missing")
	}
	if _, ok := catalog.AccountTokenRefresher(discordService); !ok {
		t.Error("discord account token refresher is missing")
	}
	if _, ok := catalog.AccountUnlinkHook(discordService); !ok {
		t.Error("discord account unlink hook is missing")
	}
	foundSource := false
	for _, source := range catalog.ProviderEventSources() {
		if source.Provider() == discordService {
			foundSource = true
		}
	}
	if !foundSource {
		t.Error("discord event source is missing")
	}
}

func TestDiscordSourceConfiguredReadsToken(t *testing.T) {
	source := newDiscordEventSource(newTestDiscordRuntime())
	t.Setenv("DISCORD_BOT_TOKEN", "")
	if source.Configured() {
		t.Fatal("source should not be configured without a bot token")
	}
	t.Setenv("DISCORD_BOT_TOKEN", "token")
	if !source.Configured() {
		t.Fatal("source should be configured with a bot token")
	}
}

func TestDiscordReactionHelpers(t *testing.T) {
	if id, normalized, err := parseDiscordSnowflakeString(" 123456789012345678 "); err != nil || id == 0 || normalized != "123456789012345678" {
		t.Fatalf("parse snowflake = %d %q %v", id, normalized, err)
	}
	for _, raw := range []string{"", "abc", "12.3", "0", "0123", "99999999999999999999", "-1"} {
		if _, _, err := parseDiscordSnowflakeString(raw); err == nil {
			t.Errorf("expected %q to be rejected", raw)
		}
	}

	unicodeEmoji, err := parseDiscordEmoji("🔥")
	if err != nil || unicodeEmoji.Raw != "🔥" || unicodeEmoji.Custom {
		t.Fatalf("unicode emoji = %+v err=%v", unicodeEmoji, err)
	}
	customEmoji, err := parseDiscordEmoji("party:123456789")
	if err != nil || customEmoji.Raw != "party:123456789" || customEmoji.ID != "123456789" || !customEmoji.Custom {
		t.Fatalf("custom emoji = %+v err=%v", customEmoji, err)
	}
	for _, raw := range []string{
		"", "party:", ":123", "party:abc", "a:b:c", "two words",
		"bad-name:123", strings.Repeat("a", 33) + ":123",
	} {
		if _, err := parseDiscordEmoji(raw); err == nil {
			t.Errorf("expected emoji %q to be rejected", raw)
		}
	}

	if _, err := discordMessageContentParam(map[string]any{"content": "hi"}); err != nil {
		t.Fatalf("content: %v", err)
	}
	if _, err := discordMessageContentParam(map[string]any{"content": "   "}); err == nil {
		t.Fatal("whitespace content should be rejected")
	}
	if _, err := discordMessageContentParam(map[string]any{"content": strings.Repeat("a", 2001)}); err == nil {
		t.Fatal("oversized content should be rejected")
	}
}

func TestDiscordSendMessageReaction(t *testing.T) {
	setupDiscordServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/channels/123/messages" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bot bot-secret" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if body["content"] != "hello world" {
			t.Errorf("content = %v", body["content"])
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"id":"555","channel_id":"123","content":"hello world","timestamp":"2024-01-01T00:00:00Z","author":{"id":"1","username":"area-bot","bot":true}}`)
	}))

	var checked []string
	check := func(_ context.Context, userID int64, channelID string) error {
		if userID != 7 {
			t.Errorf("userID = %d", userID)
		}
		checked = append(checked, channelID)
		return nil
	}
	output, err := sendDiscordMessageWithAccess(context.Background(), workflow.NodeContext{
		UserID: 7,
		Node: models.WorkflowNode{Params: map[string]any{
			"channel_id": "123",
			"content":    "hello world",
		}},
		Account: discordAccount("user-secret"),
	}, check)
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if len(checked) != 1 || checked[0] != "123" {
		t.Fatalf("unexpected access checks: %v", checked)
	}
	if output["channel_id"] != "123" || output["message_id"] != "555" ||
		output["content"] != "hello world" || output["timestamp"] != "2024-01-01T00:00:00Z" {
		t.Fatalf("unexpected output: %+v", output)
	}
}

func TestDiscordSendMessageValidationAndErrors(t *testing.T) {
	cases := []struct {
		name    string
		params  map[string]any
		account *workflow.AccountCredentials
		want    string
	}{
		{"missing channel", map[string]any{"content": "x"}, discordAccount("t"), "channel_id is required"},
		{"numeric channel", map[string]any{"channel_id": float64(123), "content": "x"}, discordAccount("t"), "channel_id must be a snowflake string"},
		{"invalid channel", map[string]any{"channel_id": "abc", "content": "x"}, discordAccount("t"), "numeric snowflake"},
		{"zero channel", map[string]any{"channel_id": "0", "content": "x"}, discordAccount("t"), "valid snowflake"},
		{"leading zero channel", map[string]any{"channel_id": "0123", "content": "x"}, discordAccount("t"), "leading zeros"},
		{"missing content", map[string]any{"channel_id": "123"}, discordAccount("t"), "content is required"},
		{"blank content", map[string]any{"channel_id": "123", "content": " \n"}, discordAccount("t"), "content is required"},
		{"content too long", map[string]any{"channel_id": "123", "content": strings.Repeat("a", 2001)}, discordAccount("t"), "at most 2000"},
		{"missing account", map[string]any{"channel_id": "123", "content": "x"}, nil, "linked Discord account is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			_, err := sendDiscordMessageWithAccess(context.Background(), workflow.NodeContext{
				UserID:  1,
				Node:    models.WorkflowNode{Params: tc.params},
				Account: tc.account,
			}, func(context.Context, int64, string) error {
				called = true
				return nil
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
			if called {
				t.Fatal("access check should not run for invalid input")
			}
		})
	}

	t.Run("access check failure", func(t *testing.T) {
		_, err := sendDiscordMessageWithAccess(context.Background(), workflow.NodeContext{
			UserID:  1,
			Node:    models.WorkflowNode{Params: map[string]any{"channel_id": "123", "content": "x"}},
			Account: discordAccount("user-secret"),
		}, func(context.Context, int64, string) error {
			return errors.New("discord: linked Discord account cannot access guild 9")
		})
		if err == nil || !strings.Contains(err.Error(), "cannot access guild") {
			t.Fatalf("expected access error, got %v", err)
		}
	})

	t.Run("provider error redacts tokens", func(t *testing.T) {
		setupDiscordServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `{"code":50013,"message":"Missing Permissions bot-secret user-secret"}`)
		}))
		_, err := sendDiscordMessageWithAccess(context.Background(), workflow.NodeContext{
			UserID:  1,
			Node:    models.WorkflowNode{Params: map[string]any{"channel_id": "123", "content": "x"}},
			Account: discordAccount("user-secret"),
		}, func(context.Context, int64, string) error { return nil })
		if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "Missing Permissions") {
			t.Fatalf("expected provider error, got %v", err)
		}
		if strings.Contains(err.Error(), "bot-secret") || strings.Contains(err.Error(), "user-secret") {
			t.Fatalf("error leaks a token: %v", err)
		}
	})

	t.Run("missing bot token", func(t *testing.T) {
		t.Setenv("DISCORD_BOT_TOKEN", "")
		_, err := sendDiscordMessageWithAccess(context.Background(), workflow.NodeContext{
			UserID:  1,
			Node:    models.WorkflowNode{Params: map[string]any{"channel_id": "123", "content": "x"}},
			Account: discordAccount("user-secret"),
		}, func(context.Context, int64, string) error { return nil })
		if err == nil || !strings.Contains(err.Error(), "DISCORD_BOT_TOKEN") {
			t.Fatalf("expected bot token error, got %v", err)
		}
	})
}

func TestDiscordAddReactionEncodingAndErrors(t *testing.T) {
	var requests []string
	var mu sync.Mutex
	setupDiscordServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.EscapedPath()+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))

	check := func(context.Context, int64, string) error { return nil }
	output, err := addDiscordReactionWithAccess(context.Background(), workflow.NodeContext{
		UserID: 1,
		Node: models.WorkflowNode{Params: map[string]any{
			"channel_id": "123",
			"message_id": "456",
			"emoji":      "🔥",
		}},
		Account: discordAccount("user-secret"),
	}, check)
	if err != nil {
		t.Fatalf("add unicode reaction: %v", err)
	}
	if output["channel_id"] != "123" || output["message_id"] != "456" || output["emoji"] != "🔥" {
		t.Fatalf("unexpected output: %+v", output)
	}
	output, err = addDiscordReactionWithAccess(context.Background(), workflow.NodeContext{
		UserID: 1,
		Node: models.WorkflowNode{Params: map[string]any{
			"channel_id": "123",
			"message_id": "456",
			"emoji":      "party:789",
		}},
		Account: discordAccount("user-secret"),
	}, check)
	if err != nil {
		t.Fatalf("add custom reaction: %v", err)
	}
	if output["emoji"] != "party:789" {
		t.Fatalf("unexpected custom emoji output: %+v", output)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 {
		t.Fatalf("expected two requests, got %v", requests)
	}
	if requests[0] != "PUT /channels/123/messages/456/reactions/%F0%9F%94%A5/@me Bot bot-secret" {
		t.Errorf("unexpected unicode request: %q", requests[0])
	}
	if requests[1] != "PUT /channels/123/messages/456/reactions/party%3A789/@me Bot bot-secret" {
		t.Errorf("unexpected custom request: %q", requests[1])
	}

	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"missing channel", map[string]any{"message_id": "456", "emoji": "🔥"}, "channel_id is required"},
		{"missing message", map[string]any{"channel_id": "123", "emoji": "🔥"}, "message_id is required"},
		{"bad message", map[string]any{"channel_id": "123", "message_id": "x", "emoji": "🔥"}, "numeric snowflake"},
		{"missing emoji", map[string]any{"channel_id": "123", "message_id": "456"}, "emoji is required"},
		{"bad emoji", map[string]any{"channel_id": "123", "message_id": "456", "emoji": "party:abc"}, "custom emoji id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := addDiscordReactionWithAccess(context.Background(), workflow.NodeContext{
				UserID:  1,
				Node:    models.WorkflowNode{Params: tc.params},
				Account: discordAccount("user-secret"),
			}, check)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}

	t.Run("provider error", func(t *testing.T) {
		setupDiscordServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"code":10008,"message":"Unknown Message"}`)
		}))
		_, err := addDiscordReactionWithAccess(context.Background(), workflow.NodeContext{
			UserID:  1,
			Node:    models.WorkflowNode{Params: map[string]any{"channel_id": "123", "message_id": "456", "emoji": "🔥"}},
			Account: discordAccount("user-secret"),
		}, check)
		if err == nil || !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "Unknown Message") {
			t.Fatalf("expected provider error, got %v", err)
		}
	})
}

func TestDiscordRESTResponseBodyLimit(t *testing.T) {
	setupDiscordServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(strings.Repeat("x", discordMaxRESTResponseBytes+1024)))
	}))
	err := validateDiscordChannelAccess(context.Background(), 1, "123")
	if err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("expected response size limit error, got %v", err)
	}
	if strings.Contains(err.Error(), "bot-secret") {
		t.Fatalf("error leaks bot token: %v", err)
	}
}

func TestDiscordChannelAccessRejectsNonMessageChannelTypes(t *testing.T) {
	for _, channelType := range []int{2, 4, 13} {
		t.Run(fmt.Sprintf("type-%d", channelType), func(t *testing.T) {
			setupDiscordServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"id":"123","type":%d,"guild_id":"900","name":"channel"}`, channelType)
			}))
			err := validateDiscordChannelAccess(context.Background(), 1, "123")
			if err == nil || !strings.Contains(err.Error(), "message-capable") {
				t.Fatalf("expected non message-capable channel error, got %v", err)
			}
		})
	}
}

func TestDiscordRefreshWithoutRefreshTokenIsPermanent(t *testing.T) {
	r := &Runtime{}
	_, err := r.discordRefreshOAuthToken(context.Background(), &oauth2.Token{AccessToken: "expired"}, "expired", "")
	if err == nil || !strings.Contains(err.Error(), "relink Discord") {
		t.Fatalf("expected permanent relink error, got %v", err)
	}
	var transient *discordTransientError
	if errors.As(err, &transient) {
		t.Fatalf("missing refresh token must not be transient: %v", err)
	}
}

func TestDiscordMessageEventMatching(t *testing.T) {
	payload := func() map[string]any {
		return map[string]any{
			"message_id": "100",
			"channel_id": "200",
			"guild_id":   "300",
			"content":    "hello",
			"author_id":  "400",
			"author":     "alice",
			"timestamp":  "2024-01-01T00:00:00Z",
			"author_bot": false,
			"webhook_id": "",
			"self":       false,
		}
	}
	node := models.WorkflowNode{Params: map[string]any{"channel_id": "200"}}
	matches, err := handleDiscordMessageEvent(context.Background(), workflow.ProviderEventRequest{
		Node: node, Event: discordEventMessageCreate, Payload: payload(),
	})
	if err != nil {
		t.Fatalf("match message: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("expected one match, got %+v", matches)
	}
	match := matches[0]
	if match.EventKey != "discord:message:100" {
		t.Errorf("event key = %q", match.EventKey)
	}
	for key, want := range map[string]any{
		"message_id": "100", "channel_id": "200", "guild_id": "300", "content": "hello",
		"author_id": "400", "author": "alice", "timestamp": "2024-01-01T00:00:00Z",
	} {
		if match.Payload[key] != want {
			t.Errorf("payload %s = %v, want %v", key, match.Payload[key], want)
		}
	}
	message, ok := match.Payload["message"].(map[string]any)
	if !ok || message["id"] != "100" || message["content"] != "hello" {
		t.Errorf("unexpected message object: %+v", match.Payload["message"])
	}

	t.Run("other channel", func(t *testing.T) {
		p := payload()
		p["channel_id"] = "999"
		matches, err := handleDiscordMessageEvent(context.Background(), workflow.ProviderEventRequest{
			Node: node, Event: discordEventMessageCreate, Payload: p,
		})
		if err != nil || len(matches) != 0 {
			t.Fatalf("expected no matches, got %+v err=%v", matches, err)
		}
	})
	for _, field := range []struct {
		key   string
		value any
	}{
		{"author_bot", true},
		{"webhook_id", "555"},
		{"self", true},
	} {
		t.Run("ignored "+field.key, func(t *testing.T) {
			p := payload()
			p[field.key] = field.value
			matches, err := handleDiscordMessageEvent(context.Background(), workflow.ProviderEventRequest{
				Node: node, Event: discordEventMessageCreate, Payload: p,
			})
			if err != nil || len(matches) != 0 {
				t.Fatalf("expected ignored event, got %+v err=%v", matches, err)
			}
		})
	}
	t.Run("nested author fields", func(t *testing.T) {
		p := map[string]any{
			"id":         "100",
			"channel_id": "200",
			"guild_id":   "300",
			"content":    "nested",
			"timestamp":  "2024-01-01T00:00:00Z",
			"author":     map[string]any{"id": "400", "username": "bob", "bot": false},
		}
		matches, err := handleDiscordMessageEvent(context.Background(), workflow.ProviderEventRequest{
			Node: node, Event: "message_received", Payload: p,
		})
		if err != nil || len(matches) != 1 || matches[0].Payload["author"] != "bob" {
			t.Fatalf("unexpected nested result: %+v err=%v", matches, err)
		}
	})
	t.Run("nested bot author ignored", func(t *testing.T) {
		p := map[string]any{
			"id": "100", "channel_id": "200",
			"author": map[string]any{"id": "400", "username": "bot", "bot": true},
		}
		matches, err := handleDiscordMessageEvent(context.Background(), workflow.ProviderEventRequest{
			Node: node, Event: discordEventMessageCreate, Payload: p,
		})
		if err != nil || len(matches) != 0 {
			t.Fatalf("expected bot message ignored, got %+v err=%v", matches, err)
		}
	})
	t.Run("invalid filter", func(t *testing.T) {
		_, err := handleDiscordMessageEvent(context.Background(), workflow.ProviderEventRequest{
			Node: models.WorkflowNode{Params: map[string]any{"channel_id": "abc"}}, Event: discordEventMessageCreate, Payload: payload(),
		})
		if err == nil {
			t.Fatal("expected invalid channel filter error")
		}
	})
}

func TestDiscordReactionEventMatching(t *testing.T) {
	payload := func() map[string]any {
		return map[string]any{
			"message_id": "100",
			"channel_id": "200",
			"guild_id":   "300",
			"user_id":    "400",
			"username":   "alice",
			"user_bot":   false,
			"self":       false,
			"emoji":      "🔥",
			"emoji_id":   "",
			"emoji_name": "🔥",
		}
	}
	node := models.WorkflowNode{Params: map[string]any{"channel_id": "200"}}
	match := func(t *testing.T, node models.WorkflowNode, p map[string]any, occurrence string) []workflow.ProviderEventMatch {
		t.Helper()
		matches, err := handleDiscordReactionEvent(context.Background(), workflow.ProviderEventRequest{
			Node: node, Event: discordEventReactionAdd, Payload: p, Occurrence: occurrence,
		})
		if err != nil {
			t.Fatalf("match reaction: %v", err)
		}
		return matches
	}

	matches := match(t, node, payload(), "session-1:10")
	if len(matches) != 1 {
		t.Fatalf("expected one match, got %+v", matches)
	}
	first := matches[0]
	if first.EventKey != "discord:reaction:200:100:400:🔥:session-1:10" {
		t.Errorf("event key = %q", first.EventKey)
	}
	for key, want := range map[string]any{
		"message_id": "100", "channel_id": "200", "guild_id": "300",
		"user_id": "400", "username": "alice", "emoji": "🔥", "emoji_id": "", "emoji_name": "🔥",
	} {
		if first.Payload[key] != want {
			t.Errorf("payload %s = %v, want %v", key, first.Payload[key], want)
		}
	}
	if _, ok := first.Payload["reaction"].(map[string]any); !ok {
		t.Errorf("reaction object missing: %+v", first.Payload)
	}
	again := match(t, node, payload(), "session-1:10")
	if len(again) != 1 || again[0].EventKey != first.EventKey {
		t.Fatalf("same gateway occurrence should produce same key: %+v", again)
	}
	readded := match(t, node, payload(), "session-1:11")
	if len(readded) != 1 || readded[0].EventKey == first.EventKey {
		t.Fatalf("re-added reaction should have a different key: %+v", readded)
	}

	filtered := node
	filtered.Params = map[string]any{"channel_id": "200", "message_id": "100", "emoji": "🔥"}
	if matches := match(t, filtered, payload(), "1"); len(matches) != 1 {
		t.Fatalf("filters should match: %+v", matches)
	}
	filtered.Params = map[string]any{"channel_id": "200", "message_id": "999"}
	if matches := match(t, filtered, payload(), "1"); len(matches) != 0 {
		t.Fatalf("message filter should not match: %+v", matches)
	}
	filtered.Params = map[string]any{"channel_id": "200", "emoji": "👍"}
	if matches := match(t, filtered, payload(), "1"); len(matches) != 0 {
		t.Fatalf("emoji filter should not match: %+v", matches)
	}

	customPayload := payload()
	customPayload["emoji"] = "party:789"
	customPayload["emoji_id"] = "789"
	customPayload["emoji_name"] = "party"
	customFilter := models.WorkflowNode{Params: map[string]any{"channel_id": "200", "emoji": "party:789"}}
	matches = match(t, customFilter, customPayload, "1")
	if len(matches) != 1 || matches[0].Payload["emoji"] != "party:789" ||
		matches[0].Payload["emoji_id"] != "789" || matches[0].Payload["emoji_name"] != "party" {
		t.Fatalf("unexpected custom emoji match: %+v", matches)
	}
	if matches := match(t, customFilter, payload(), "1"); len(matches) != 0 {
		t.Fatalf("custom emoji filter should not match unicode: %+v", matches)
	}
	t.Run("custom emoji id without name", func(t *testing.T) {
		p := payload()
		p["emoji"] = ""
		p["emoji_id"] = "789"
		p["emoji_name"] = ""
		matches := match(t, node, p, "1")
		if len(matches) != 1 {
			t.Fatalf("expected match, got %+v", matches)
		}
		if matches[0].Payload["emoji"] != "789" || matches[0].Payload["emoji_id"] != "789" || matches[0].Payload["emoji_name"] != "" {
			t.Fatalf("unexpected emoji normalization: %+v", matches[0].Payload)
		}
	})
	t.Run("custom emoji id without name derives name from raw", func(t *testing.T) {
		p := payload()
		p["emoji"] = "party:789"
		p["emoji_id"] = "789"
		p["emoji_name"] = ""
		matches := match(t, customFilter, p, "1")
		if len(matches) != 1 || matches[0].Payload["emoji"] != "party:789" || matches[0].Payload["emoji_name"] != "party" {
			t.Fatalf("unexpected emoji normalization: %+v", matches)
		}
	})

	for _, field := range []struct {
		key   string
		value any
	}{
		{"user_bot", true},
		{"self", true},
	} {
		t.Run("ignored "+field.key, func(t *testing.T) {
			p := payload()
			p[field.key] = field.value
			if matches := match(t, node, p, "1"); len(matches) != 0 {
				t.Fatalf("expected ignored reaction, got %+v", matches)
			}
		})
	}
	t.Run("nested member bot ignored", func(t *testing.T) {
		p := map[string]any{
			"message_id": "100", "channel_id": "200", "user_id": "400",
			"emoji": "🔥",
			"member": map[string]any{
				"user": map[string]any{"id": "400", "username": "bot", "bot": true},
			},
		}
		if matches := match(t, node, p, "1"); len(matches) != 0 {
			t.Fatalf("expected bot member ignored, got %+v", matches)
		}
	})
	t.Run("invalid emoji filter", func(t *testing.T) {
		_, err := handleDiscordReactionEvent(context.Background(), workflow.ProviderEventRequest{
			Node:    models.WorkflowNode{Params: map[string]any{"channel_id": "200", "emoji": "party:abc"}},
			Event:   discordEventReactionAdd,
			Payload: payload(),
		})
		if err == nil {
			t.Fatal("expected invalid emoji filter error")
		}
	})
	t.Run("other channel", func(t *testing.T) {
		p := payload()
		p["channel_id"] = "999"
		if matches := match(t, node, p, "1"); len(matches) != 0 {
			t.Fatalf("expected no match, got %+v", matches)
		}
	})
}

func TestDiscordNodeValidation(t *testing.T) {
	validator := discordNodeValidator{}
	t.Run("disabled validates syntax only", func(t *testing.T) {
		called := false
		previous := discordChannelAccessValidator
		discordChannelAccessValidator = func(context.Context, int64, string) error {
			called = true
			return errors.New("should not be called")
		}
		defer func() { discordChannelAccessValidator = previous }()

		err := validator.ValidateNode(context.Background(), workflow.ProviderNodeValidationRequest{
			UserID: 1,
			Node: models.WorkflowNode{
				Kind:    workflow.KindAction,
				Service: discordService,
				Name:    discordActionMessageReceived,
				Params:  map[string]any{"channel_id": "123"},
			},
			Enabled: false,
		})
		if err != nil {
			t.Fatalf("disabled validation: %v", err)
		}
		if called {
			t.Fatal("disabled validation should not check remote access")
		}
	})
	t.Run("invalid syntax is validation error", func(t *testing.T) {
		err := validator.ValidateNode(context.Background(), workflow.ProviderNodeValidationRequest{
			Node: models.WorkflowNode{
				Kind: workflow.KindReaction, Service: discordService, Name: "send_message",
				Params: map[string]any{"channel_id": "123", "content": strings.Repeat("a", 2001)},
			},
		})
		var validation *workflow.ValidationError
		if !errors.As(err, &validation) {
			t.Fatalf("expected ValidationError, got %v", err)
		}
	})
	t.Run("enabled checks access for trigger and reaction", func(t *testing.T) {
		channels := allowDiscordAccess(t)
		for _, node := range []models.WorkflowNode{
			{Kind: workflow.KindAction, Service: discordService, Name: discordActionReactionAdded, Params: map[string]any{"channel_id": "123", "emoji": "party:789"}},
			{Kind: workflow.KindReaction, Service: discordService, Name: "add_reaction", Params: map[string]any{"channel_id": "456", "message_id": "789", "emoji": "🔥"}},
		} {
			if err := validator.ValidateNode(context.Background(), workflow.ProviderNodeValidationRequest{
				UserID: 1, Node: node, Enabled: true,
			}); err != nil {
				t.Fatalf("valid node rejected: %v", err)
			}
		}
		if len(*channels) != 2 || (*channels)[0] != "123" || (*channels)[1] != "456" {
			t.Fatalf("unexpected access checks: %v", *channels)
		}
	})
	t.Run("access denial is validation error", func(t *testing.T) {
		previous := discordChannelAccessValidator
		discordChannelAccessValidator = func(context.Context, int64, string) error {
			return errors.New("discord: linked Discord account cannot access guild 900")
		}
		defer func() { discordChannelAccessValidator = previous }()
		err := validator.ValidateNode(context.Background(), workflow.ProviderNodeValidationRequest{
			UserID: 1,
			Node: models.WorkflowNode{
				Kind: workflow.KindAction, Service: discordService, Name: discordActionMessageReceived,
				Params: map[string]any{"channel_id": "123"},
			},
			Enabled: true,
		})
		var validation *workflow.ValidationError
		if !errors.As(err, &validation) || !strings.Contains(err.Error(), "cannot access guild") {
			t.Fatalf("expected access ValidationError, got %v", err)
		}
	})
	t.Run("transient access failure is retryable", func(t *testing.T) {
		previous := discordChannelAccessValidator
		discordChannelAccessValidator = func(context.Context, int64, string) error {
			return markDiscordTransient(errors.New("discord: looking up channel 123 failed (HTTP 503)"))
		}
		defer func() { discordChannelAccessValidator = previous }()
		err := validator.ValidateNode(context.Background(), workflow.ProviderNodeValidationRequest{
			UserID: 1,
			Node: models.WorkflowNode{
				Kind: workflow.KindAction, Service: discordService, Name: discordActionMessageReceived,
				Params: map[string]any{"channel_id": "123"},
			},
			Enabled: true,
		})
		var validation *workflow.ValidationError
		if err == nil || errors.As(err, &validation) {
			t.Fatalf("expected retryable non-ValidationError, got %v", err)
		}
	})
}
