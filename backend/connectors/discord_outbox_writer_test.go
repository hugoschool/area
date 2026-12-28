package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/disgoorg/disgo/gateway"
	"github.com/gorilla/websocket"

	"github.com/hugoschool/area/backend/workflow"
)

type discordTestLogCapture struct {
	mu    sync.Mutex
	lines []string
}

func (l *discordTestLogCapture) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *discordTestLogCapture) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

func waitForDiscordTest(t *testing.T, timeout time.Duration, description string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}

func TestDiscordOutboxWriterRetriesFailedInsert(t *testing.T) {
	logs := &discordTestLogCapture{}
	var attempts atomic.Int32
	writer := newDiscordOutboxWriter(func(context.Context, workflow.ProviderEvent) error {
		if attempts.Add(1) < 3 {
			return errors.New("database unavailable")
		}
		return nil
	}, discordOutboxWriterConfig{
		queueSize:     4,
		insertTimeout: 100 * time.Millisecond,
		retryDelay:    5 * time.Millisecond,
		maxRetryDelay: 10 * time.Millisecond,
		logf:          logs.logf,
	})

	event := workflow.ProviderEvent{Service: "discord", Event: "MESSAGE_CREATE", Occurrence: "1"}
	if err := writer.enqueue(context.Background(), event); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	waitForDiscordTest(t, 2*time.Second, "event persistence after transient insert failures", func() bool {
		return writer.stats().Persisted == 1
	})
	writer.closeAndDrain(200 * time.Millisecond)

	stats := writer.stats()
	if stats.Accepted != 1 || stats.Persisted != 1 || stats.InsertFailures != 2 ||
		stats.OverflowDrops != 0 || stats.ShutdownDrops != 0 {
		t.Fatalf("unexpected writer stats: %+v", stats)
	}
	if attempts.Load() != 3 {
		t.Fatalf("insert attempts = %d, want 3", attempts.Load())
	}
	joined := logs.String()
	if !strings.Contains(joined, "database unavailable") || !strings.Contains(joined, "attempt=1") ||
		!strings.Contains(joined, "attempt=2") {
		t.Fatalf("expected insert failure logs, got:\n%s", joined)
	}
}

func TestDiscordOutboxWriterBoundsQueueAndUsesPerInsertTimeout(t *testing.T) {
	t.Run("queue overflow", func(t *testing.T) {
		logs := &discordTestLogCapture{}
		started := make(chan struct{})
		release := make(chan struct{})
		var startOnce sync.Once
		writer := newDiscordOutboxWriter(func(context.Context, workflow.ProviderEvent) error {
			startOnce.Do(func() { close(started) })
			<-release
			return nil
		}, discordOutboxWriterConfig{
			queueSize:     2,
			insertTimeout: time.Second,
			retryDelay:    5 * time.Millisecond,
			maxRetryDelay: 10 * time.Millisecond,
			logf:          logs.logf,
		})
		event := func(id string) workflow.ProviderEvent {
			return workflow.ProviderEvent{Service: "discord", Event: "MESSAGE_CREATE", Occurrence: id}
		}
		if err := writer.enqueue(context.Background(), event("1")); err != nil {
			t.Fatalf("enqueue first event: %v", err)
		}
		<-started
		if err := writer.enqueue(context.Background(), event("2")); err != nil {
			t.Fatalf("enqueue second event: %v", err)
		}
		if err := writer.enqueue(context.Background(), event("3")); err != nil {
			t.Fatalf("enqueue third event: %v", err)
		}
		err := writer.enqueue(context.Background(), event("4"))
		if !errors.Is(err, errDiscordOutboxQueueFull) {
			t.Fatalf("overflow enqueue error = %v, want queue full", err)
		}
		close(release)
		writer.closeAndDrain(500 * time.Millisecond)
		stats := writer.stats()
		if stats.Accepted != 3 || stats.Persisted != 3 || stats.OverflowDrops != 1 || stats.ShutdownDrops != 0 {
			t.Fatalf("unexpected writer stats: %+v", stats)
		}
		joined := logs.String()
		if !strings.Contains(joined, "queue full") || !strings.Contains(joined, "overflow_drops=1") {
			t.Fatalf("expected explicit overflow logs, got:\n%s", joined)
		}
	})

	t.Run("per-insert timeout and shutdown drop", func(t *testing.T) {
		logs := &discordTestLogCapture{}
		var attempts atomic.Int32
		var sawDeadline atomic.Bool
		writer := newDiscordOutboxWriter(func(ctx context.Context, _ workflow.ProviderEvent) error {
			attempts.Add(1)
			if _, ok := ctx.Deadline(); ok {
				sawDeadline.Store(true)
			}
			<-ctx.Done()
			return ctx.Err()
		}, discordOutboxWriterConfig{
			queueSize:     2,
			insertTimeout: 20 * time.Millisecond,
			retryDelay:    2 * time.Millisecond,
			maxRetryDelay: 5 * time.Millisecond,
			logf:          logs.logf,
		})
		if err := writer.enqueue(context.Background(), workflow.ProviderEvent{
			Service: "discord", Event: "MESSAGE_CREATE", Occurrence: "1",
		}); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
		waitForDiscordTest(t, time.Second, "insert timeout retry", func() bool {
			return attempts.Load() >= 2
		})
		writer.closeAndDrain(10 * time.Millisecond)
		stats := writer.stats()
		if !sawDeadline.Load() {
			t.Fatal("insert context had no deadline")
		}
		if stats.InsertFailures < 1 || stats.Persisted != 0 || stats.ShutdownDrops < 1 {
			t.Fatalf("unexpected writer stats: %+v", stats)
		}
		joined := logs.String()
		if !strings.Contains(joined, "deadline exceeded") || !strings.Contains(joined, "shutdown_drops=") {
			t.Fatalf("expected timeout and shutdown drop logs, got:\n%s", joined)
		}
	})
}

func TestDiscordGatewaySlowFailingOutboxKeepsHeartbeatResponsive(t *testing.T) {
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	logs := &discordTestLogCapture{}
	var heartbeats atomic.Int32
	var server *httptest.Server
	server = testGatewayServer(t, func(conn *websocket.Conn, _ int) {
		if !writeTestGateway(t, conn, map[string]any{
			"op": 10,
			"d":  map[string]any{"heartbeat_interval": 40},
		}) {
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
				"session_id":         "sess-slow-db",
				"resume_gateway_url": testGatewayURL(server),
				"application":        map[string]any{"id": "123", "name": "AREA"},
			},
		}) {
			return
		}
		for index := 0; index < 20; index++ {
			if !writeTestGateway(t, conn, map[string]any{
				"op": 0, "s": index + 2, "t": "MESSAGE_CREATE",
				"d": map[string]any{
					"id":         fmt.Sprintf("%d", 5000+index),
					"channel_id": "222",
					"guild_id":   "333",
					"content":    "slow db burst",
					"timestamp":  "2024-01-01T00:00:00Z",
					"author":     map[string]any{"id": "444", "username": "alice", "bot": false},
				},
			}) {
				return
			}
		}
		for {
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var payload map[string]any
			if json.Unmarshal(data, &payload) != nil {
				continue
			}
			if op, _ := payload["op"].(float64); int(op) == 1 {
				heartbeats.Add(1)
				if !writeTestGateway(t, conn, map[string]any{"op": 11, "d": map[string]any{}}) {
					return
				}
			}
		}
	})

	source := &discordGatewaySource{
		token:                 "bot-secret",
		gatewayURL:            testGatewayURL(server),
		compression:           gateway.CompressionNone,
		outboxQueueSize:       2,
		outboxInsertTimeout:   15 * time.Millisecond,
		outboxRetryDelay:      5 * time.Millisecond,
		outboxMaxRetryDelay:   10 * time.Millisecond,
		outboxShutdownTimeout: 50 * time.Millisecond,
		logf:                  logs.logf,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- source.Run(ctx, func(ctx context.Context, _ workflow.ProviderEvent) error {
			<-ctx.Done()
			return ctx.Err()
		})
	}()

	waitForDiscordTest(t, 3*time.Second, "heartbeats during slow failing outbox", func() bool {
		return heartbeats.Load() >= 2
	})
	waitForDiscordTest(t, 3*time.Second, "outbox failure and overflow logs", func() bool {
		joined := logs.String()
		return strings.Contains(joined, "outbox insert for discord") &&
			strings.Contains(joined, "failed") &&
			strings.Contains(joined, "queue full") &&
			strings.Contains(joined, "overflow_drops=")
	})
	select {
	case err := <-done:
		t.Fatalf("gateway source exited while database was slow/failing: %v", err)
	default:
	}

	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("source.Run returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("source.Run did not stop after cancellation")
	}
	if !strings.Contains(logs.String(), "shutdown_drops=") {
		t.Fatalf("expected shutdown drop/summary logs, got:\n%s", logs.String())
	}
}
