package connectors

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hugoschool/area/backend/workflow"
)

const (
	defaultDiscordOutboxQueueSize      = 256
	defaultDiscordOutboxInsertTimeout  = 5 * time.Second
	defaultDiscordOutboxRetryDelay     = 250 * time.Millisecond
	defaultDiscordOutboxMaxRetryDelay  = 5 * time.Second
	defaultDiscordOutboxShutdownBudget = 5 * time.Second
)

var errDiscordOutboxQueueFull = errors.New("discord: outbox writer queue is full")

type discordOutboxWriterConfig struct {
	queueSize     int
	insertTimeout time.Duration
	retryDelay    time.Duration
	maxRetryDelay time.Duration
	logf          func(string, ...any)
}

type discordOutboxWriterStats struct {
	Accepted       uint64
	Persisted      uint64
	InsertFailures uint64
	OverflowDrops  uint64
	ShutdownDrops  uint64
}

// discordOutboxWriter decouples the Gateway read loop from PostgreSQL outbox
// inserts. Gateway event handlers only perform a non-blocking in-memory enqueue;
// one fixed writer goroutine persists events with a bounded per-insert timeout
// and retries failures with bounded backoff.
type discordOutboxWriter struct {
	insert        workflow.ProviderEventDispatcher
	queue         chan workflow.ProviderEvent
	insertTimeout time.Duration
	retryDelay    time.Duration
	maxRetryDelay time.Duration
	logf          func(string, ...any)

	mu        sync.Mutex
	closing   bool
	closingCh chan struct{}
	done      chan struct{}
	ctx       context.Context
	cancel    context.CancelFunc

	accepted       atomic.Uint64
	persisted      atomic.Uint64
	insertFailures atomic.Uint64
	overflowDrops  atomic.Uint64
	shutdownDrops  atomic.Uint64
}

func newDiscordOutboxWriter(insert workflow.ProviderEventDispatcher, cfg discordOutboxWriterConfig) *discordOutboxWriter {
	if cfg.queueSize <= 0 {
		cfg.queueSize = defaultDiscordOutboxQueueSize
	}
	if cfg.insertTimeout <= 0 {
		cfg.insertTimeout = defaultDiscordOutboxInsertTimeout
	}
	if cfg.retryDelay <= 0 {
		cfg.retryDelay = defaultDiscordOutboxRetryDelay
	}
	if cfg.maxRetryDelay < cfg.retryDelay {
		cfg.maxRetryDelay = defaultDiscordOutboxMaxRetryDelay
		if cfg.maxRetryDelay < cfg.retryDelay {
			cfg.maxRetryDelay = cfg.retryDelay
		}
	}
	if cfg.logf == nil {
		cfg.logf = log.Printf
	}
	ctx, cancel := context.WithCancel(context.Background())
	writer := &discordOutboxWriter{
		insert:        insert,
		queue:         make(chan workflow.ProviderEvent, cfg.queueSize),
		insertTimeout: cfg.insertTimeout,
		retryDelay:    cfg.retryDelay,
		maxRetryDelay: cfg.maxRetryDelay,
		logf:          cfg.logf,
		closingCh:     make(chan struct{}),
		done:          make(chan struct{}),
		ctx:           ctx,
		cancel:        cancel,
	}
	go writer.run()
	return writer
}

// enqueue is non-blocking. It returns an error when the bounded queue is full,
// closed, or the provided context is already canceled.
func (w *discordOutboxWriter) enqueue(ctx context.Context, event workflow.ProviderEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closing {
		drops := w.shutdownDrops.Add(1)
		w.logf("discord: outbox writer is closed; dropping %s (shutdown_drops=%d)", discordOutboxEventLabel(event), drops)
		return errors.New("discord: outbox writer is closed")
	}
	select {
	case w.queue <- event:
		w.accepted.Add(1)
		return nil
	default:
		drops := w.overflowDrops.Add(1)
		w.logf("discord: outbox queue full (capacity=%d, accepted=%d, overflow_drops=%d); dropping %s",
			cap(w.queue), w.accepted.Load(), drops, discordOutboxEventLabel(event))
		return errDiscordOutboxQueueFull
	}
}

func (w *discordOutboxWriter) run() {
	defer close(w.done)
	for {
		select {
		case event := <-w.queue:
			if !w.persist(event) {
				w.drop(event)
				w.dropQueued()
				return
			}
		case <-w.closingCh:
			w.drain()
			return
		}
	}
}

func (w *discordOutboxWriter) drain() {
	for {
		if w.ctx.Err() != nil {
			w.dropQueued()
			return
		}
		select {
		case event := <-w.queue:
			if !w.persist(event) {
				w.drop(event)
				w.dropQueued()
				return
			}
		default:
			return
		}
	}
}

func (w *discordOutboxWriter) persist(event workflow.ProviderEvent) bool {
	attempt := 0
	for {
		if w.ctx.Err() != nil {
			return false
		}
		attempt++
		insertCtx, cancel := context.WithTimeout(w.ctx, w.insertTimeout)
		err := w.insert(insertCtx, event)
		cancel()
		if err == nil {
			w.persisted.Add(1)
			return true
		}
		failures := w.insertFailures.Add(1)
		delay := w.retryDelay
		for step := 1; step < attempt && delay < w.maxRetryDelay; step++ {
			delay *= 2
		}
		if delay > w.maxRetryDelay {
			delay = w.maxRetryDelay
		}
		w.logf("discord: outbox insert for %s failed (attempt=%d, insert_failures=%d, persisted=%d): %s; retrying in %s",
			discordOutboxEventLabel(event), attempt, failures, w.persisted.Load(), discordSafeText(err.Error()), delay)
		timer := time.NewTimer(delay)
		select {
		case <-w.ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
}

func (w *discordOutboxWriter) drop(event workflow.ProviderEvent) {
	drops := w.shutdownDrops.Add(1)
	w.logf("discord: outbox writer stopped before persisting %s (shutdown_drops=%d)", discordOutboxEventLabel(event), drops)
}

func (w *discordOutboxWriter) dropQueued() {
	for {
		select {
		case event := <-w.queue:
			drops := w.shutdownDrops.Add(1)
			w.logf("discord: discarding buffered %s during shutdown (shutdown_drops=%d)", discordOutboxEventLabel(event), drops)
		default:
			w.logf("discord: outbox writer summary: accepted=%d persisted=%d insert_failures=%d overflow_drops=%d shutdown_drops=%d",
				w.accepted.Load(), w.persisted.Load(), w.insertFailures.Load(), w.overflowDrops.Load(), w.shutdownDrops.Load())
			return
		}
	}
}

// closeAndDrain stops accepting new events and waits up to budget for queued
// events to be persisted. If the budget expires the in-flight insert is
// canceled and any buffered events are explicitly dropped and logged.
func (w *discordOutboxWriter) closeAndDrain(budget time.Duration) {
	if budget <= 0 {
		budget = defaultDiscordOutboxShutdownBudget
	}
	w.mu.Lock()
	if !w.closing {
		w.closing = true
		close(w.closingCh)
	}
	w.mu.Unlock()

	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case <-w.done:
		w.cancel()
	case <-timer.C:
		w.cancel()
		<-w.done
	}
}

func (w *discordOutboxWriter) stats() discordOutboxWriterStats {
	return discordOutboxWriterStats{
		Accepted:       w.accepted.Load(),
		Persisted:      w.persisted.Load(),
		InsertFailures: w.insertFailures.Load(),
		OverflowDrops:  w.overflowDrops.Load(),
		ShutdownDrops:  w.shutdownDrops.Load(),
	}
}

func discordOutboxEventLabel(event workflow.ProviderEvent) string {
	return fmt.Sprintf("%s event %s (occurrence %s)", event.Service, event.Event, event.Occurrence)
}
