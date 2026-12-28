package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/disgoorg/disgo/gateway"
	"github.com/gorilla/websocket"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

func testGatewayServer(t *testing.T, handler func(conn *websocket.Conn, connection int)) *httptest.Server {
	t.Helper()
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	var connections atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		connection := int(connections.Add(1))
		handler(conn, connection)
	}))
	t.Cleanup(server.Close)
	return server
}

func testGatewayURL(server *httptest.Server) string {
	return "ws" + strings.TrimPrefix(server.URL, "http")
}

func writeTestGateway(t *testing.T, conn *websocket.Conn, payload any) bool {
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

func readTestGateway(t *testing.T, conn *websocket.Conn) (map[string]any, bool) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		return nil, false
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Errorf("decode gateway payload %q: %v", string(data), err)
		return nil, false
	}
	return payload, true
}

func readGatewayUntil(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	for {
		_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}

func TestDiscordGatewaySourceHandshakeAndDispatch(t *testing.T) {
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	var server *httptest.Server
	server = testGatewayServer(t, func(conn *websocket.Conn, _ int) {
		if !writeTestGateway(t, conn, map[string]any{
			"op": 10,
			"d":  map[string]any{"heartbeat_interval": 60000},
		}) {
			return
		}
		identify, ok := readTestGateway(t, conn)
		if !ok {
			return
		}
		if identify["op"] != float64(2) {
			t.Errorf("expected identify opcode 2, got %v", identify["op"])
		}
		d, _ := identify["d"].(map[string]any)
		if d["token"] != "bot-secret" {
			t.Errorf("identify token = %v", d["token"])
		}
		intents, _ := d["intents"].(float64)
		intentBits := int64(intents)
		for _, bit := range []int64{1 << 9, 1 << 10, 1 << 15} {
			if intentBits&bit == 0 {
				t.Errorf("identify intents %v missing bit %v", intents, bit)
			}
		}
		if !writeTestGateway(t, conn, map[string]any{
			"op": 0, "s": 1, "t": "READY",
			"d": map[string]any{
				"v":                  10,
				"user":               map[string]any{"id": "999", "username": "area-bot", "bot": true},
				"guilds":             []any{},
				"session_id":         "sess-1",
				"resume_gateway_url": testGatewayURL(server),
				"application":        map[string]any{"id": "123", "name": "AREA"},
			},
		}) {
			return
		}
		if !writeTestGateway(t, conn, map[string]any{
			"op": 0, "s": 2, "t": "MESSAGE_CREATE",
			"d": map[string]any{
				"id":         "111",
				"channel_id": "222",
				"guild_id":   "333",
				"content":    "hello",
				"timestamp":  "2024-01-01T00:00:00Z",
				"author":     map[string]any{"id": "444", "username": "alice", "bot": false},
			},
		}) {
			return
		}
		if !writeTestGateway(t, conn, map[string]any{
			"op": 0, "s": 3, "t": "MESSAGE_REACTION_ADD",
			"d": map[string]any{
				"user_id":    "555",
				"channel_id": "222",
				"message_id": "111",
				"guild_id":   "333",
				"member": map[string]any{
					"user": map[string]any{"id": "555", "username": "bob", "bot": false},
				},
				"emoji":             map[string]any{"name": "🔥"},
				"message_author_id": "444",
				"type":              0,
			},
		}) {
			return
		}
		readGatewayUntil(t, conn)
	})

	source := &discordGatewaySource{
		token:       "bot-secret",
		gatewayURL:  testGatewayURL(server),
		compression: gateway.CompressionNone,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan workflow.ProviderEvent, 4)
	done := make(chan error, 1)
	go func() {
		done <- source.Run(ctx, func(_ context.Context, event workflow.ProviderEvent) error {
			events <- event
			return nil
		})
	}()

	var received []workflow.ProviderEvent
	deadline := time.After(5 * time.Second)
	for len(received) < 2 {
		select {
		case event := <-events:
			received = append(received, event)
		case err := <-done:
			t.Fatalf("gateway source exited early: %v", err)
		case <-deadline:
			t.Fatalf("timed out waiting for gateway events, got %d", len(received))
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("source.Run returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("source.Run did not stop after context cancellation")
	}

	message := received[0]
	if message.Service != discordService || message.Event != discordEventMessageCreate || message.Occurrence != "111" {
		t.Fatalf("unexpected message event metadata: %+v", message)
	}
	if message.Payload["message_id"] != "111" || message.Payload["channel_id"] != "222" ||
		message.Payload["guild_id"] != "333" || message.Payload["content"] != "hello" ||
		message.Payload["author_id"] != "444" || message.Payload["author"] != "alice" ||
		message.Payload["timestamp"] != "2024-01-01T00:00:00Z" ||
		message.Payload["author_bot"] != false || message.Payload["self"] != false {
		t.Errorf("unexpected message payload: %+v", message.Payload)
	}
	reaction := received[1]
	if reaction.Service != discordService || reaction.Event != discordEventReactionAdd ||
		!strings.Contains(reaction.Occurrence, "sess-1:3") {
		t.Fatalf("unexpected reaction event metadata: %+v", reaction)
	}
	if reaction.Payload["message_id"] != "111" || reaction.Payload["channel_id"] != "222" ||
		reaction.Payload["guild_id"] != "333" || reaction.Payload["user_id"] != "555" ||
		reaction.Payload["username"] != "bob" || reaction.Payload["emoji"] != "🔥" ||
		reaction.Payload["emoji_name"] != "🔥" || reaction.Payload["user_bot"] != false ||
		reaction.Payload["self"] != false {
		t.Errorf("unexpected reaction payload: %+v", reaction.Payload)
	}
}

func TestDiscordGatewaySourceReconnectsAndResumes(t *testing.T) {
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	var server *httptest.Server
	resumed := make(chan struct{})
	server = testGatewayServer(t, func(conn *websocket.Conn, connection int) {
		if !writeTestGateway(t, conn, map[string]any{
			"op": 10,
			"d":  map[string]any{"heartbeat_interval": 60000},
		}) {
			return
		}
		first, ok := readTestGateway(t, conn)
		if !ok {
			return
		}
		if connection == 1 {
			if first["op"] != float64(2) {
				t.Errorf("first connection expected identify, got %v", first)
				return
			}
			if !writeTestGateway(t, conn, map[string]any{
				"op": 0, "s": 1, "t": "READY",
				"d": map[string]any{
					"v":                  10,
					"user":               map[string]any{"id": "999", "username": "area-bot", "bot": true},
					"guilds":             []any{},
					"session_id":         "sess-r",
					"resume_gateway_url": testGatewayURL(server),
					"application":        map[string]any{"id": "123", "name": "AREA"},
				},
			}) {
				return
			}
			_ = conn.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(1012, "restart"),
				time.Now().Add(time.Second))
			time.Sleep(50 * time.Millisecond)
			return
		}

		if first["op"] != float64(6) {
			t.Errorf("reconnect expected resume opcode 6, got %v", first)
			return
		}
		d, _ := first["d"].(map[string]any)
		if d["session_id"] != "sess-r" || d["seq"] != float64(1) || d["token"] != "bot-secret" {
			t.Errorf("unexpected resume payload: %v", d)
		}
		if !writeTestGateway(t, conn, map[string]any{"op": 0, "s": 2, "t": "RESUMED", "d": map[string]any{}}) {
			return
		}
		close(resumed)
		if !writeTestGateway(t, conn, map[string]any{
			"op": 0, "s": 3, "t": "MESSAGE_CREATE",
			"d": map[string]any{
				"id":         "112",
				"channel_id": "222",
				"guild_id":   "333",
				"content":    "after reconnect",
				"timestamp":  "2024-01-01T00:00:01Z",
				"author":     map[string]any{"id": "444", "username": "alice", "bot": false},
			},
		}) {
			return
		}
		readGatewayUntil(t, conn)
	})

	source := &discordGatewaySource{
		token:       "bot-secret",
		gatewayURL:  testGatewayURL(server),
		compression: gateway.CompressionNone,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eventCh := make(chan workflow.ProviderEvent, 2)
	done := make(chan error, 1)
	go func() {
		done <- source.Run(ctx, func(_ context.Context, event workflow.ProviderEvent) error {
			eventCh <- event
			return nil
		})
	}()

	select {
	case <-resumed:
	case <-time.After(8 * time.Second):
		t.Fatal("gateway did not reconnect and resume")
	}
	select {
	case event := <-eventCh:
		if event.Payload["message_id"] != "112" || event.Payload["content"] != "after reconnect" {
			t.Fatalf("unexpected reconnected event: %+v", event)
		}
	case err := <-done:
		t.Fatalf("source exited before dispatch: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for event after reconnect")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("source did not stop")
	}
}

func TestDiscordGatewaySourceFiltersBotWebhookAndSelfEvents(t *testing.T) {
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	var server *httptest.Server
	server = testGatewayServer(t, func(conn *websocket.Conn, _ int) {
		if !writeTestGateway(t, conn, map[string]any{"op": 10, "d": map[string]any{"heartbeat_interval": 60000}}) {
			return
		}
		if _, ok := readTestGateway(t, conn); !ok {
			return
		}
		if !writeTestGateway(t, conn, map[string]any{
			"op": 0, "s": 1, "t": "READY",
			"d": map[string]any{
				"v":                  10,
				"user":               map[string]any{"id": "999", "username": "area-bot", "bot": true},
				"guilds":             []any{},
				"session_id":         "sess-filter",
				"resume_gateway_url": testGatewayURL(server),
				"application":        map[string]any{"id": "123", "name": "AREA"},
			},
		}) {
			return
		}
		messages := []map[string]any{
			{
				"id": "301", "channel_id": "222", "guild_id": "333", "content": "valid",
				"timestamp": "2024-01-01T00:00:00Z",
				"author":    map[string]any{"id": "444", "username": "alice", "bot": false},
			},
			{
				"id": "302", "channel_id": "222", "guild_id": "333", "content": "bot",
				"timestamp": "2024-01-01T00:00:01Z",
				"author":    map[string]any{"id": "999", "username": "area-bot", "bot": true},
			},
			{
				"id": "303", "channel_id": "222", "guild_id": "333", "content": "webhook",
				"timestamp": "2024-01-01T00:00:02Z", "webhook_id": "777",
				"author": map[string]any{"id": "555", "username": "hook", "bot": false},
			},
		}
		for index, message := range messages {
			if !writeTestGateway(t, conn, map[string]any{
				"op": 0, "s": index + 2, "t": "MESSAGE_CREATE", "d": message,
			}) {
				return
			}
		}
		reactions := []map[string]any{
			{
				"user_id": "555", "channel_id": "222", "message_id": "301", "guild_id": "333",
				"member":            map[string]any{"user": map[string]any{"id": "555", "username": "bob", "bot": false}},
				"emoji":             map[string]any{"name": "👍"},
				"message_author_id": "444", "type": 0,
			},
			{
				"user_id": "999", "channel_id": "222", "message_id": "301", "guild_id": "333",
				"member":            map[string]any{"user": map[string]any{"id": "999", "username": "area-bot", "bot": false}},
				"emoji":             map[string]any{"name": "👍"},
				"message_author_id": "444", "type": 0,
			},
		}
		for index, reaction := range reactions {
			if !writeTestGateway(t, conn, map[string]any{
				"op": 0, "s": index + 6, "t": "MESSAGE_REACTION_ADD", "d": reaction,
			}) {
				return
			}
		}
		readGatewayUntil(t, conn)
	})

	source := &discordGatewaySource{
		token:       "bot-secret",
		gatewayURL:  testGatewayURL(server),
		compression: gateway.CompressionNone,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan workflow.ProviderEvent, 8)
	done := make(chan error, 1)
	go func() {
		done <- source.Run(ctx, func(_ context.Context, event workflow.ProviderEvent) error {
			events <- event
			return nil
		})
	}()

	var received []workflow.ProviderEvent
	deadline := time.After(5 * time.Second)
	for len(received) < 5 {
		select {
		case event := <-events:
			received = append(received, event)
		case err := <-done:
			t.Fatalf("source exited early: %v", err)
		case <-deadline:
			t.Fatalf("timed out waiting for events, got %d", len(received))
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("source did not stop")
	}

	node := models.WorkflowNode{Params: map[string]any{"channel_id": "222"}}
	matchedMessages := 0
	matchedReactions := 0
	for _, event := range received {
		switch event.Event {
		case discordEventMessageCreate:
			matches, err := handleDiscordMessageEvent(context.Background(), workflow.ProviderEventRequest{
				Node: node, Event: event.Event, Payload: event.Payload, Occurrence: event.Occurrence,
			})
			if err != nil {
				t.Fatalf("message match: %v", err)
			}
			matchedMessages += len(matches)
		case discordEventReactionAdd:
			matches, err := handleDiscordReactionEvent(context.Background(), workflow.ProviderEventRequest{
				Node: node, Event: event.Event, Payload: event.Payload, Occurrence: event.Occurrence,
			})
			if err != nil {
				t.Fatalf("reaction match: %v", err)
			}
			matchedReactions += len(matches)
		}
	}
	if matchedMessages != 1 || matchedReactions != 1 {
		t.Fatalf("expected one valid message and reaction, got %d messages and %d reactions", matchedMessages, matchedReactions)
	}
}

func TestDiscordGatewaySourceBurstDispatch(t *testing.T) {
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	const burst = 40
	var server *httptest.Server
	server = testGatewayServer(t, func(conn *websocket.Conn, _ int) {
		if !writeTestGateway(t, conn, map[string]any{"op": 10, "d": map[string]any{"heartbeat_interval": 60000}}) {
			return
		}
		if _, ok := readTestGateway(t, conn); !ok {
			return
		}
		if !writeTestGateway(t, conn, map[string]any{
			"op": 0, "s": 1, "t": "READY",
			"d": map[string]any{
				"v":                  10,
				"user":               map[string]any{"id": "999", "username": "area-bot", "bot": true},
				"guilds":             []any{},
				"session_id":         "sess-burst",
				"resume_gateway_url": testGatewayURL(server),
				"application":        map[string]any{"id": "123", "name": "AREA"},
			},
		}) {
			return
		}
		for index := 0; index < burst; index++ {
			if !writeTestGateway(t, conn, map[string]any{
				"op": 0, "s": index + 2, "t": "MESSAGE_CREATE",
				"d": map[string]any{
					"id":         strconv.Itoa(1000 + index),
					"channel_id": "222",
					"guild_id":   "333",
					"content":    "burst",
					"timestamp":  "2024-01-01T00:00:00Z",
					"author":     map[string]any{"id": "444", "username": "alice", "bot": false},
				},
			}) {
				return
			}
		}
		readGatewayUntil(t, conn)
	})
	source := &discordGatewaySource{
		token:       "bot-secret",
		gatewayURL:  testGatewayURL(server),
		compression: gateway.CompressionNone,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan workflow.ProviderEvent, burst)
	done := make(chan error, 1)
	go func() {
		done <- source.Run(ctx, func(_ context.Context, event workflow.ProviderEvent) error {
			events <- event
			return nil
		})
	}()
	seen := map[string]bool{}
	deadline := time.After(6 * time.Second)
	for len(seen) < burst {
		select {
		case event := <-events:
			id, _ := event.Payload["message_id"].(string)
			if id == "" || seen[id] {
				t.Fatalf("unexpected duplicate or empty burst event: %+v", event)
			}
			seen[id] = true
		case err := <-done:
			t.Fatalf("source exited during burst: %v", err)
		case <-deadline:
			t.Fatalf("timed out after %d/%d burst events", len(seen), burst)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("source did not stop after burst")
	}
}

func TestDiscordGatewayDialerSSRFGuard(t *testing.T) {
	server := testGatewayServer(t, func(conn *websocket.Conn, _ int) {
		readGatewayUntil(t, conn)
	})
	dialer := discordGatewayDialer()
	dialer.HandshakeTimeout = 2 * time.Second
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "false")
	if _, _, err := dialer.Dial(testGatewayURL(server), nil); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("expected guard to block loopback, got %v", err)
	}
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	conn, _, err := dialer.Dial(testGatewayURL(server), nil)
	if err != nil {
		t.Fatalf("expected guard escape hatch to allow loopback: %v", err)
	}
	_ = conn.Close()
}

func TestDiscordGatewaySourceValidatesConfig(t *testing.T) {
	source := newDiscordEventSource(newTestDiscordRuntime())
	t.Setenv("DISCORD_BOT_TOKEN", "")
	if err := source.Run(context.Background(), func(context.Context, workflow.ProviderEvent) error { return nil }); err == nil ||
		!strings.Contains(err.Error(), "DISCORD_BOT_TOKEN") {
		t.Fatalf("expected missing token error, got %v", err)
	}
	source.token = "token"
	source.gatewayURL = "https://example.com"
	if err := source.Run(context.Background(), func(context.Context, workflow.ProviderEvent) error { return nil }); err == nil ||
		!strings.Contains(err.Error(), "invalid gateway URL") {
		t.Fatalf("expected invalid URL error, got %v", err)
	}
	t.Setenv("DISCORD_GATEWAY_URL", "wss://gateway.example")
	if got, err := source.resolvedGatewayURLForTest(); err != nil || got != "wss://gateway.example" {
		t.Fatalf("resolvedGatewayURLForTest = %q, %v", got, err)
	}
}

func (s *discordGatewaySource) resolvedGatewayURLForTest() (string, error) {
	saved := s.gatewayURL
	s.gatewayURL = ""
	defer func() { s.gatewayURL = saved }()
	return s.resolvedGatewayURL()
}
