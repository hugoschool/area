package connectors

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

const (
	googleCursorResourceGmail    = "gmail"
	googleCursorResourceCalendar = "calendar"

	defaultGooglePollInterval = 60 * time.Second
	minGooglePollInterval     = 10 * time.Second
	maxGooglePollInterval     = 15 * time.Minute
	googleInitialBackoff      = time.Minute
	googleMaxBackoff          = 30 * time.Minute
	googleAuthPause           = 24 * time.Hour
)

type googlePollSubscription struct {
	UserID                int64
	AccountID             int64
	AccountKey            string
	CredentialFingerprint string
	GmailEnabled          bool
	CalendarEnabled       bool
}

func (subscription googlePollSubscription) resources() []string {
	resources := make([]string, 0, 2)
	if subscription.GmailEnabled {
		resources = append(resources, googleCursorResourceGmail)
	}
	if subscription.CalendarEnabled {
		resources = append(resources, googleCursorResourceCalendar)
	}
	return resources
}

type googleGmailCursor struct {
	HistoryID string `json:"history_id"`
	PageToken string `json:"page_token,omitempty"`
}

type googlePollFailure struct {
	attempts              int
	next                  time.Time
	credentialFingerprint string
}

type googleEventSource struct {
	runtime *Runtime
	logf    func(string, ...any)
}

func newGoogleEventSource(runtime *Runtime) *googleEventSource {
	return &googleEventSource{runtime: runtime}
}

func (s *googleEventSource) Provider() string {
	return googleService
}

func (s *googleEventSource) Configured() bool {
	if s == nil || s.runtime == nil || s.runtime.db == nil || s.runtime.providers == nil {
		return false
	}
	provider, ok := s.runtime.providers.Get(googleService)
	return ok && provider.Configured()
}

func (s *googleEventSource) interval() time.Duration {
	interval := defaultGooglePollInterval
	if s.runtime != nil && s.runtime.googlePollInterval > 0 {
		interval = s.runtime.googlePollInterval
	}
	if interval < minGooglePollInterval {
		interval = minGooglePollInterval
	}
	if interval > maxGooglePollInterval {
		interval = maxGooglePollInterval
	}
	return interval
}

func (s *googleEventSource) Run(ctx context.Context, dispatch workflow.ProviderEventDispatcher) error {
	if s == nil || s.runtime == nil || s.runtime.db == nil {
		return errors.New("google: polling source is not configured")
	}
	logf := s.logf
	if logf == nil {
		logf = log.Printf
	}
	failures := make(map[string]googlePollFailure)
	for {
		if err := s.pollOnce(ctx, dispatch, failures, logf); err != nil && ctx.Err() == nil {
			logf("google: polling pass failed: %s", googleSafeText(err.Error(), 240))
		}
		timer := time.NewTimer(s.interval())
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (s *googleEventSource) pollOnce(ctx context.Context, dispatch workflow.ProviderEventDispatcher, failures map[string]googlePollFailure, logf func(string, ...any)) error {
	subscriptions, err := s.activeSubscriptions(ctx)
	if err != nil {
		return fmt.Errorf("google: loading active polling subscriptions: %w", err)
	}
	if err := s.removeInactiveCursors(ctx, subscriptions); err != nil {
		return fmt.Errorf("google: cleaning inactive polling cursors: %w", err)
	}
	activeStates := make(map[string]struct{})
	for _, subscription := range subscriptions {
		accountKey := fmt.Sprintf("%d", subscription.AccountID)
		for _, resource := range subscription.resources() {
			activeStates[accountKey+":"+resource] = struct{}{}
		}
	}
	for stateKey := range failures {
		if _, ok := activeStates[stateKey]; !ok {
			delete(failures, stateKey)
		}
	}
	now := time.Now()
	for _, subscription := range subscriptions {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		accountKey := fmt.Sprintf("%d", subscription.AccountID)
		for _, resource := range subscription.resources() {
			stateKey := accountKey + ":" + resource
			if state, ok := failures[stateKey]; ok {
				if state.credentialFingerprint != subscription.CredentialFingerprint {
					delete(failures, stateKey)
				} else if now.Before(state.next) {
					continue
				}
			}
			var pollErr error
			for attempt := 0; attempt < 2; attempt++ {
				token, tokenErr := s.runtime.googlePollToken(ctx, subscription.UserID, subscription.AccountID, "")
				if tokenErr != nil {
					pollErr = tokenErr
					break
				}
				if resource == googleCursorResourceGmail {
					pollErr = s.runtime.pollGmail(ctx, subscription, token, dispatch)
				} else {
					pollErr = s.runtime.pollGoogleCalendar(ctx, subscription, token, dispatch)
				}
				var apiErr *googleAPIError
				if pollErr == nil || !errors.As(pollErr, &apiErr) || !apiErr.unauthorized() || attempt == 1 {
					break
				}
				if _, refreshErr := s.runtime.googlePollToken(ctx, subscription.UserID, subscription.AccountID, token); refreshErr != nil {
					pollErr = refreshErr
					break
				}
			}
			if pollErr == nil {
				delete(failures, stateKey)
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			delay := googleInitialBackoff
			previous := failures[stateKey]
			for i := 0; i < previous.attempts && delay < googleMaxBackoff; i++ {
				delay *= 2
			}
			var apiErr *googleAPIError
			if errors.As(pollErr, &apiErr) && apiErr.RetryAfter > 0 {
				delay = apiErr.RetryAfter
			}
			permanent := googlePermanentPollFailure(pollErr)
			if permanent {
				delay = googleAuthPause
			} else if delay > googleMaxBackoff {
				delay = googleMaxBackoff
			}
			failures[stateKey] = googlePollFailure{
				attempts:              previous.attempts + 1,
				next:                  time.Now().Add(delay),
				credentialFingerprint: subscription.CredentialFingerprint,
			}
			if permanent {
				logf("google: account %d requires relinking for %s; polling paused (retry in %s): %s", subscription.AccountID, resource, delay, googleSafeText(pollErr.Error(), 240))
			} else {
				logf("google: polling %s for account %d failed (retry in %s): %s", resource, subscription.AccountID, delay, googleSafeText(pollErr.Error(), 240))
			}
		}
	}
	return nil
}

func (s *googleEventSource) activeSubscriptions(ctx context.Context) ([]googlePollSubscription, error) {
	var rows []struct {
		UserID         int64
		AccountID      int64
		ProviderUserID string
		AccessToken    string
		RefreshToken   string
		Action         string
	}
	err := s.runtime.db.WithContext(ctx).
		Table("workflow_nodes AS n").
		Joins("JOIN workflows AS w ON w.id = n.workflow_id").
		Joins("JOIN users AS u ON u.id = w.user_id AND u.disabled = ?", false).
		Joins("JOIN oauth_accounts AS a ON a.user_id = w.user_id AND a.provider = ?", googleService).
		Where("w.enabled = ? AND n.kind = ? AND n.service = ? AND n.name IN ?",
			true, workflow.KindAction, googleService,
			[]string{googleActionEmailReceived, googleActionEventCreated}).
		Where("NOT EXISTS (SELECT 1 FROM disabled_services ds WHERE ds.service = ?)", googleService).
		Select("w.user_id, a.id AS account_id, a.provider_user_id, a.access_token, a.refresh_token, n.name AS action").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	byAccount := make(map[int64]*googlePollSubscription)
	for _, row := range rows {
		subscription, ok := byAccount[row.AccountID]
		if !ok {
			key := strings.TrimSpace(row.ProviderUserID)
			if key == "" {
				key = fmt.Sprintf("%d", row.AccountID)
			}
			subscription = &googlePollSubscription{
				UserID:                row.UserID,
				AccountID:             row.AccountID,
				AccountKey:            key,
				CredentialFingerprint: googleCredentialFingerprint(row.AccessToken, row.RefreshToken),
			}
			byAccount[row.AccountID] = subscription
		}
		switch row.Action {
		case googleActionEmailReceived:
			subscription.GmailEnabled = true
		case googleActionEventCreated:
			subscription.CalendarEnabled = true
		}
	}
	result := make([]googlePollSubscription, 0, len(byAccount))
	for _, subscription := range byAccount {
		result = append(result, *subscription)
	}
	return result, nil
}

func (s *googleEventSource) removeInactiveCursors(ctx context.Context, subscriptions []googlePollSubscription) error {
	active := make(map[string]struct{})
	for _, subscription := range subscriptions {
		if subscription.GmailEnabled {
			active[fmt.Sprintf("%d:%s", subscription.AccountID, googleCursorResourceGmail)] = struct{}{}
		}
		if subscription.CalendarEnabled {
			active[fmt.Sprintf("%d:%s", subscription.AccountID, googleCursorResourceCalendar)] = struct{}{}
		}
	}
	var cursors []models.WorkflowProviderCursor
	if err := s.runtime.db.WithContext(ctx).
		Where("provider = ?", googleService).
		Find(&cursors).Error; err != nil {
		return err
	}
	for _, cursor := range cursors {
		if _, ok := active[fmt.Sprintf("%d:%s", cursor.AccountID, cursor.Resource)]; ok {
			continue
		}
		if err := s.runtime.db.WithContext(ctx).
			Where("provider = ? AND account_id = ? AND resource = ?", googleService, cursor.AccountID, cursor.Resource).
			Delete(&models.WorkflowProviderCursor{}).Error; err != nil {
			return err
		}
	}
	return nil
}

func googleCredentialFingerprint(accessToken, refreshToken string) string {
	sum := sha256.Sum256([]byte(accessToken + "\x00" + refreshToken))
	return hex.EncodeToString(sum[:16])
}

func googlePermanentPollFailure(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var transient *providerTransientError
	if errors.As(err, &transient) {
		return false
	}
	var apiErr *googleAPIError
	if errors.As(err, &apiErr) {
		if apiErr.scopeMissing() {
			return true
		}
		if apiErr.rateLimited() {
			return false
		}
		if apiErr.Status == http.StatusForbidden {
			return true
		}
	}
	return strings.Contains(strings.ToLower(err.Error()), "relink google")
}

func (r *Runtime) pollGmail(ctx context.Context, subscription googlePollSubscription, accessToken string, dispatch workflow.ProviderEventDispatcher) error {
	cursor := googleGmailCursor{}
	if raw, ok, err := r.loadGoogleCursor(ctx, subscription.AccountID, googleCursorResourceGmail); err != nil {
		return err
	} else if ok {
		if err := decodeGoogleCursor(raw, &cursor); err != nil {
			return err
		}
	}
	baseline := func() error {
		profile, err := r.googleGmailProfile(ctx, accessToken)
		if err != nil {
			return err
		}
		if strings.TrimSpace(profile.HistoryID) == "" {
			return errors.New("google: Gmail profile is missing a history ID")
		}
		return r.saveGoogleCursor(ctx, subscription.AccountID, googleCursorResourceGmail, googleGmailCursor{HistoryID: profile.HistoryID})
	}
	if strings.TrimSpace(cursor.HistoryID) == "" {
		return baseline()
	}
	history, err := r.googleGmailHistory(ctx, accessToken, cursor.HistoryID, cursor.PageToken)
	var apiErr *googleAPIError
	if err != nil && cursor.PageToken != "" && errors.As(err, &apiErr) && apiErr.Status == 400 {
		return r.saveGoogleCursor(ctx, subscription.AccountID, googleCursorResourceGmail, googleGmailCursor{HistoryID: cursor.HistoryID})
	}
	if err != nil && errors.As(err, &apiErr) && (apiErr.notFound() || apiErr.gone()) {
		return baseline()
	}
	if err != nil {
		return err
	}
	type gmailEvent struct {
		timestamp time.Time
		payload   map[string]any
	}
	events := make([]gmailEvent, 0, len(history.MessageIDs))
	for _, messageID := range history.MessageIDs {
		payload, ok, err := r.googleGmailMessage(ctx, accessToken, messageID)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if googleGmailMessageRetryable(err) {
				return err
			}
			log.Printf("google: skipping unreadable Gmail message %s for account %d: %s", messageID, subscription.AccountID, googleSafeText(err.Error(), 200))
			continue
		}
		if !ok {
			continue
		}
		timestamp := time.Now().UTC()
		if parsed, err := time.Parse(time.RFC3339, payloadString(payload, "timestamp")); err == nil {
			timestamp = parsed
		}
		events = append(events, gmailEvent{timestamp: timestamp, payload: payload})
	}
	for i := 1; i < len(events); i++ {
		for j := i; j > 0 && events[j].timestamp.Before(events[j-1].timestamp); j-- {
			events[j], events[j-1] = events[j-1], events[j]
		}
	}
	for _, event := range events {
		messageID := payloadString(event.payload, "message_id")
		providerEvent := workflow.ProviderEvent{
			Service:    googleService,
			Event:      googleEventEmailReceived,
			Occurrence: subscription.AccountKey + ":" + messageID,
			Payload:    event.payload,
			ReceivedAt: time.Now().UTC(),
			UserID:     subscription.UserID,
			AccountID:  subscription.AccountID,
		}
		if err := dispatch(ctx, providerEvent); err != nil {
			return err
		}
	}
	next := googleGmailCursor{HistoryID: history.HistoryID}
	if strings.TrimSpace(next.HistoryID) == "" {
		next.HistoryID = cursor.HistoryID
	}
	if history.NextPage != "" {
		next = googleGmailCursor{HistoryID: cursor.HistoryID, PageToken: history.NextPage}
	}
	return r.saveGoogleCursor(ctx, subscription.AccountID, googleCursorResourceGmail, next)
}

func (r *Runtime) loadGoogleCursor(ctx context.Context, accountID int64, resource string) (map[string]any, bool, error) {
	if r == nil || r.db == nil {
		return nil, false, errors.New("google: database is not configured")
	}
	var record models.WorkflowProviderCursor
	err := r.db.WithContext(ctx).
		Where("provider = ? AND account_id = ? AND resource = ?", googleService, accountID, resource).
		First(&record).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("google: loading %s cursor: %w", resource, err)
	}
	if record.Cursor == nil {
		return map[string]any{}, true, nil
	}
	return record.Cursor, true, nil
}

func (r *Runtime) saveGoogleCursor(ctx context.Context, accountID int64, resource string, value any) error {
	encoded, err := encodeGoogleCursor(value)
	if err != nil {
		return err
	}
	record := models.WorkflowProviderCursor{
		Provider:  googleService,
		AccountID: accountID,
		Resource:  resource,
		Cursor:    encoded,
		UpdatedAt: time.Now().UTC(),
	}
	if err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "provider"}, {Name: "account_id"}, {Name: "resource"}},
		DoUpdates: clause.Assignments(map[string]any{"cursor": encoded, "updated_at": record.UpdatedAt}),
	}).Create(&record).Error; err != nil {
		return fmt.Errorf("google: saving %s cursor: %w", resource, err)
	}
	return nil
}

func encodeGoogleCursor(value any) (map[string]any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func decodeGoogleCursor(raw map[string]any, target any) error {
	encoded, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(encoded, target); err != nil {
		return fmt.Errorf("google: decoding polling cursor: %w", err)
	}
	return nil
}
