package workflow

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/hugoschool/area/backend/models"
)

const (
	defaultOutboxInterval      = 200 * time.Millisecond
	defaultOutboxLeaseDuration = 30 * time.Second
	defaultOutboxBatchSize     = 50
	outboxCleanupTimeout       = 5 * time.Second
	outboxRetryBaseDelay       = time.Second
	outboxRetryMaxDelay        = 5 * time.Minute
)

func (s *Store) EnqueueProviderEvent(ctx context.Context, event ProviderEvent) error {
	now := s.now()
	if event.ReceivedAt.IsZero() {
		event.ReceivedAt = now
	}
	var targetUserID, targetAccountID *int64
	if event.UserID > 0 {
		id := event.UserID
		targetUserID = &id
	}
	if event.AccountID > 0 {
		id := event.AccountID
		targetAccountID = &id
	}
	record := models.ProviderEventOutbox{
		Service:         event.Service,
		TargetUserID:    targetUserID,
		TargetAccountID: targetAccountID,
		Event:           event.Event,
		Occurrence:      event.Occurrence,
		Payload:         cloneMap(event.Payload),
		ReceivedAt:      event.ReceivedAt,
		AvailableAt:     now,
	}
	return s.db.WithContext(ctx).Create(&record).Error
}

func (s *Store) ClaimProviderEvents(ctx context.Context, workerID string, lease time.Duration, limit int, now time.Time) ([]models.ProviderEventOutbox, error) {
	if limit <= 0 {
		limit = defaultOutboxBatchSize
	}
	if lease <= 0 {
		lease = defaultOutboxLeaseDuration
	}
	var claimed []models.ProviderEventOutbox
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []models.ProviderEventOutbox
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("available_at <= ? AND (lease_expires_at IS NULL OR lease_expires_at <= ?)", now, now).
			Order("id").
			Limit(limit).
			Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		ids := make([]int64, len(rows))
		for index := range rows {
			ids[index] = rows[index].ID
		}
		expires := now.Add(lease)
		if err := tx.Model(&models.ProviderEventOutbox{}).
			Where("id IN ?", ids).
			Updates(map[string]any{
				"claimed_by":       workerID,
				"lease_expires_at": expires,
			}).Error; err != nil {
			return err
		}
		for index := range rows {
			rows[index].ClaimedBy = workerID
			rows[index].LeaseExpiresAt = &expires
		}
		claimed = rows
		return nil
	})
	return claimed, err
}

func (s *Store) DeleteProviderEvent(ctx context.Context, id int64, workerID string) (bool, error) {
	result := s.db.WithContext(ctx).
		Where("id = ? AND claimed_by = ?", id, workerID).
		Delete(&models.ProviderEventOutbox{})
	return result.RowsAffected > 0, result.Error
}

func (s *Store) RenewProviderEvents(ctx context.Context, ids []int64, workerID string, lease time.Duration, now time.Time) (int64, error) {
	if len(ids) == 0 || workerID == "" {
		return 0, nil
	}
	if lease <= 0 {
		lease = defaultOutboxLeaseDuration
	}
	result := s.db.WithContext(ctx).Model(&models.ProviderEventOutbox{}).
		Where("id IN ? AND claimed_by = ?", ids, workerID).
		Update("lease_expires_at", now.Add(lease))
	return result.RowsAffected, result.Error
}

func (s *Store) FailProviderEvent(ctx context.Context, id int64, workerID, message string, availableAt time.Time) error {
	message = strings.TrimSpace(message)
	if runes := []rune(message); len(runes) > 500 {
		message = string(runes[:500]) + "…"
	}
	return s.db.WithContext(ctx).Model(&models.ProviderEventOutbox{}).
		Where("id = ? AND claimed_by = ?", id, workerID).
		Updates(map[string]any{
			"attempts":         gorm.Expr("attempts + 1"),
			"last_error":       message,
			"available_at":     availableAt,
			"claimed_by":       "",
			"lease_expires_at": nil,
		}).Error
}

func (s *Store) ReleaseProviderEvent(ctx context.Context, id int64, workerID string, now time.Time) error {
	return s.db.WithContext(ctx).Model(&models.ProviderEventOutbox{}).
		Where("id = ? AND claimed_by = ?", id, workerID).
		Updates(map[string]any{
			"available_at":     now,
			"claimed_by":       "",
			"lease_expires_at": nil,
		}).Error
}

func (s *Store) PurgeProviderEvents(ctx context.Context, before time.Time) (int64, error) {
	result := s.db.WithContext(ctx).
		Where("created_at < ?", before).
		Delete(&models.ProviderEventOutbox{})
	return result.RowsAffected, result.Error
}

func outboxRetryDelay(attempts int) time.Duration {
	delay := outboxRetryBaseDelay
	for i := 0; i < attempts && delay < outboxRetryMaxDelay; i++ {
		delay *= 2
	}
	if delay > outboxRetryMaxDelay {
		delay = outboxRetryMaxDelay
	}
	return delay
}

func (s *Service) wakeOutbox() {
	select {
	case s.outboxWake <- struct{}{}:
	default:
	}
}

// EnqueueProviderEvent durably records a provider event for asynchronous
// dispatch. It only performs a single insert so event sources return quickly.
func (s *Service) EnqueueProviderEvent(ctx context.Context, event ProviderEvent) error {
	event.Service = strings.TrimSpace(event.Service)
	if event.Service == "" {
		return errors.New("workflow: provider event has no service")
	}
	if event.Payload == nil {
		event.Payload = map[string]any{}
	}
	if event.ReceivedAt.IsZero() {
		event.ReceivedAt = time.Now().UTC()
	}
	if err := s.store.EnqueueProviderEvent(ctx, event); err != nil {
		return err
	}
	s.wakeOutbox()
	return nil
}

func (s *Service) outboxLoop(ctx context.Context) {
	s.processProviderEventOutbox(ctx)
	ticker := time.NewTicker(s.opts.OutboxInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.processProviderEventOutbox(ctx)
		case <-s.outboxWake:
			s.processProviderEventOutbox(ctx)
		}
	}
}

type outboxLeaseKeeper struct {
	store          *Store
	workerID       string
	lease          time.Duration
	interval       time.Duration
	cancelDispatch context.CancelFunc

	mu      sync.Mutex
	ids     map[int64]struct{}
	lostErr error

	stopCh   chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

func startOutboxLeaseKeeper(ctx context.Context, store *Store, workerID string, records []models.ProviderEventOutbox, lease time.Duration, cancelDispatch context.CancelFunc) *outboxLeaseKeeper {
	if lease <= 0 {
		lease = defaultOutboxLeaseDuration
	}
	interval := lease / 3
	if interval <= 0 {
		interval = lease
	}
	keeper := &outboxLeaseKeeper{
		store:          store,
		workerID:       workerID,
		lease:          lease,
		interval:       interval,
		cancelDispatch: cancelDispatch,
		ids:            make(map[int64]struct{}, len(records)),
		stopCh:         make(chan struct{}),
		done:           make(chan struct{}),
	}
	for _, record := range records {
		keeper.ids[record.ID] = struct{}{}
	}
	go keeper.loop(ctx)
	return keeper
}

func (k *outboxLeaseKeeper) loop(ctx context.Context) {
	defer close(k.done)
	ticker := time.NewTicker(k.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-k.stopCh:
			return
		case <-ticker.C:
			if err := k.renewOnce(ctx); err != nil {
				if ctx.Err() != nil {
					return
				}
				k.mu.Lock()
				if k.lostErr == nil {
					k.lostErr = err
				}
				k.mu.Unlock()
				log.Printf("workflow: renewing provider event outbox lease: %v", err)
				if k.cancelDispatch != nil {
					k.cancelDispatch()
				}
				return
			}
		}
	}
}

func (k *outboxLeaseKeeper) renewOnce(ctx context.Context) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.lostErr != nil {
		return k.lostErr
	}
	if len(k.ids) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(k.ids))
	for id := range k.ids {
		ids = append(ids, id)
	}
	renewCtx, cancel := context.WithTimeout(ctx, outboxCleanupTimeout)
	defer cancel()
	renewed, err := k.store.RenewProviderEvents(renewCtx, ids, k.workerID, k.lease, time.Now())
	if err != nil {
		return err
	}
	if renewed != int64(len(ids)) {
		return fmt.Errorf("lease lost (%d/%d rows still owned)", renewed, len(ids))
	}
	return nil
}

func (k *outboxLeaseKeeper) remove(id int64) {
	k.mu.Lock()
	delete(k.ids, id)
	k.mu.Unlock()
}

func (k *outboxLeaseKeeper) err() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.lostErr
}

func (k *outboxLeaseKeeper) stop() {
	k.stopOnce.Do(func() { close(k.stopCh) })
	<-k.done
}

func (s *Service) releaseOutboxEvents(records []models.ProviderEventOutbox) {
	if len(records) == 0 {
		return
	}
	releaseCtx, cancel := context.WithTimeout(context.Background(), outboxCleanupTimeout)
	defer cancel()
	now := time.Now()
	for _, record := range records {
		if err := s.store.ReleaseProviderEvent(releaseCtx, record.ID, s.opts.WorkerID, now); err != nil {
			log.Printf("workflow: releasing provider event %d during outbox cleanup: %v", record.ID, err)
		}
	}
}

func (s *Service) processProviderEventOutbox(ctx context.Context) {
	for ctx.Err() == nil {
		events, err := s.store.ClaimProviderEvents(ctx, s.opts.WorkerID, s.opts.OutboxLeaseDuration, s.opts.OutboxBatchSize, time.Now())
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("workflow: claiming provider event outbox rows: %v", err)
			}
			return
		}
		if len(events) == 0 {
			return
		}
		if !s.processOutboxBatch(ctx, events) {
			return
		}
	}
}

func (s *Service) processOutboxBatch(ctx context.Context, events []models.ProviderEventOutbox) bool {
	batchCtx, cancelBatch := context.WithCancel(ctx)
	defer cancelBatch()
	keeper := startOutboxLeaseKeeper(ctx, s.store, s.opts.WorkerID, events, s.opts.OutboxLeaseDuration, cancelBatch)
	defer keeper.stop()

	for index, record := range events {
		if ctx.Err() != nil {
			keeper.stop()
			s.releaseOutboxEvents(events[index:])
			return false
		}
		if err := keeper.err(); err != nil {
			log.Printf("workflow: provider event outbox lease unavailable before event %d: %v", record.ID, err)
			keeper.stop()
			s.releaseOutboxEvents(events[index:])
			return false
		}
		var targetUserID, targetAccountID int64
		if record.TargetUserID != nil {
			targetUserID = *record.TargetUserID
		}
		if record.TargetAccountID != nil {
			targetAccountID = *record.TargetAccountID
		}
		event := ProviderEvent{
			Service:    record.Service,
			Event:      record.Event,
			Occurrence: record.Occurrence,
			Payload:    record.Payload,
			ReceivedAt: record.ReceivedAt,
			UserID:     targetUserID,
			AccountID:  targetAccountID,
		}
		dispatchErr := s.DispatchProviderEvent(batchCtx, event)
		keeper.remove(record.ID)
		if ctx.Err() != nil || keeper.err() != nil {
			if err := keeper.err(); err != nil {
				log.Printf("workflow: provider event outbox lease lost while dispatching %d: %v", record.ID, err)
			}
			keeper.stop()
			s.releaseOutboxEvents(events[index:])
			return false
		}
		finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outboxCleanupTimeout)
		if dispatchErr != nil {
			delay := outboxRetryDelay(record.Attempts)
			availableAt := time.Now().Add(delay)
			if err := s.store.FailProviderEvent(finalCtx, record.ID, s.opts.WorkerID, dispatchErr.Error(), availableAt); err != nil {
				log.Printf("workflow: recording provider event %d failure: %v", record.ID, err)
			}
			log.Printf("workflow: dispatching provider event %d failed (attempt %d): %v", record.ID, record.Attempts+1, dispatchErr)
		} else if deleted, err := s.store.DeleteProviderEvent(finalCtx, record.ID, s.opts.WorkerID); err != nil {
			log.Printf("workflow: deleting dispatched provider event %d: %v", record.ID, err)
		} else if !deleted {
			log.Printf("workflow: provider event %d was not deleted because worker %s no longer owns its lease", record.ID, s.opts.WorkerID)
		}
		cancel()
	}
	return true
}
