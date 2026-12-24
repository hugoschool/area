package workflow

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/hugoschool/area/backend/models"
)

const (
	cursorTriggerKey     = "trigger"
	cursorRSSURLKey      = "url"
	cursorRSSIntervalKey = "interval_seconds"
	cursorRSSInitKey     = "initialized"
	cursorRSSSeenKey     = "seen"

	maxTrackedFeedItems = 1000
	rssTickBatch        = 100
)

func (m *triggerManager) syncRSSState(ctx context.Context, graph *Graph, trigger *models.WorkflowNode) error {
	feedURL := strings.TrimSpace(stringParamValue(trigger.Params, "url"))
	interval := intervalFor(trigger)
	now := time.Now()

	existing, err := m.store.TriggerState(ctx, graph.Workflow.ID)
	if err != nil {
		return err
	}
	if existing != nil &&
		existing.NodeID == trigger.ID &&
		cursorTrigger(existing.Cursor) == TriggerRSS &&
		stringParamValue(existing.Cursor, cursorRSSURLKey) == feedURL {
		cursor := cloneMap(existing.Cursor)
		cursor[cursorTriggerKey] = TriggerRSS
		cursor[cursorRSSURLKey] = feedURL

		nextRun := existing.NextRunAt
		previousInterval, hasInterval := numberValue(cursor[cursorRSSIntervalKey])
		if !hasInterval || previousInterval != interval.Seconds() || nextRun == nil {
			cursor[cursorRSSIntervalKey] = interval.Seconds()
			if existing.LastRunAt != nil {
				candidate := existing.LastRunAt.Add(interval)
				if candidate.Before(now) {
					candidate = now
				}
				nextRun = &candidate
			} else {
				nextRun = &now
			}
		}
		return m.store.SaveRSSTriggerState(ctx, &models.WorkflowTriggerState{
			WorkflowID: graph.Workflow.ID,
			NodeID:     trigger.ID,
			Cursor:     cursor,
			LastRunAt:  existing.LastRunAt,
			NextRunAt:  nextRun,
		})
	}

	nextRun := now
	return m.store.SaveRSSTriggerState(ctx, &models.WorkflowTriggerState{
		WorkflowID: graph.Workflow.ID,
		NodeID:     trigger.ID,
		Cursor: map[string]any{
			cursorTriggerKey:     TriggerRSS,
			cursorRSSURLKey:      feedURL,
			cursorRSSIntervalKey: interval.Seconds(),
			cursorRSSInitKey:     false,
			cursorRSSSeenKey:     []string{},
		},
		NextRunAt: &nextRun,
	})
}

// TickRSS polls enabled RSS workflows whose next poll time is due. A failing
// feed is rescheduled instead of stopping the rest of the batch.
func (s *Service) TickRSS(ctx context.Context, now time.Time) error {
	return s.triggers.tickRSS(ctx, now)
}

func (m *triggerManager) tickRSS(ctx context.Context, now time.Time) error {
	due, err := m.store.DueRSS(ctx, now, rssTickBatch)
	if err != nil {
		return err
	}
	for _, state := range due {
		if ctx.Err() != nil {
			return nil
		}
		m.pollRSS(ctx, state, now)
	}
	return nil
}

func (m *triggerManager) pollRSS(ctx context.Context, state models.WorkflowTriggerState, now time.Time) {
	graph, err := m.store.GetWorkflowByID(ctx, state.WorkflowID)
	if err != nil {
		_ = m.store.DeleteTriggerStates(ctx, state.WorkflowID)
		return
	}
	if !graph.Workflow.Enabled {
		return
	}
	node, ok := graph.NodeByID(state.NodeID)
	if !ok || node.Kind != KindAction {
		_ = m.store.DeleteTriggerStates(ctx, state.WorkflowID)
		return
	}
	def, known := m.catalog.Action(node.Service, node.Name)
	if !known || def.Trigger != TriggerRSS {
		_ = m.store.DeleteTriggerStates(ctx, state.WorkflowID)
		return
	}

	feedURL := strings.TrimSpace(stringParamValue(node.Params, "url"))
	interval := intervalFor(node)
	nextRun := now.Add(interval)
	reschedule := func() {
		state.NextRunAt = &nextRun
		if saveErr := m.store.SaveRSSTriggerState(ctx, &state); saveErr != nil {
			log.Printf("workflow: rescheduling rss workflow %d: %v", state.WorkflowID, saveErr)
		}
	}
	if err := m.checkAvailability(ctx, graph); err != nil {
		if ctx.Err() != nil {
			return
		}
		if !errors.Is(err, ErrServiceDisabled) && !errors.Is(err, ErrUserDisabled) {
			log.Printf("workflow: checking rss workflow %d availability: %v", state.WorkflowID, err)
		}
		reschedule()
		return
	}
	if feedURL == "" {
		log.Printf("workflow: rss workflow %d has no feed URL", state.WorkflowID)
		reschedule()
		return
	}
	if m.feedFetcher == nil {
		log.Printf("workflow: rss fetcher is not configured; skipping workflow %d", state.WorkflowID)
		reschedule()
		return
	}

	feed, err := m.feedFetcher(ctx, feedURL)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		log.Printf("workflow: polling rss workflow %d: %v", state.WorkflowID, err)
		reschedule()
		return
	}
	if feed == nil {
		log.Printf("workflow: polling rss workflow %d: empty feed result", state.WorkflowID)
		reschedule()
		return
	}

	cursor := cloneMap(state.Cursor)
	if stringParamValue(cursor, cursorRSSURLKey) != feedURL {
		cursor = map[string]any{}
	}
	cursor[cursorTriggerKey] = TriggerRSS
	cursor[cursorRSSURLKey] = feedURL
	cursor[cursorRSSIntervalKey] = interval.Seconds()

	seen := stringSlice(cursor[cursorRSSSeenKey])
	seenSet := make(map[string]bool, len(seen))
	for _, id := range seen {
		seenSet[id] = true
	}

	if initialized, _ := cursor[cursorRSSInitKey].(bool); !initialized {
		// The first successful poll records the current feed as a baseline so
		// enabling a workflow does not replay every existing item.
		baseline := make([]string, 0, len(feed.Items))
		baselineSet := make(map[string]bool, len(feed.Items))
		for index := len(feed.Items) - 1; index >= 0; index-- {
			id := feedItemID(feed.Items[index])
			if id == "" || baselineSet[id] {
				continue
			}
			baselineSet[id] = true
			baseline = append(baseline, id)
		}
		cursor[cursorRSSInitKey] = true
		cursor[cursorRSSSeenKey] = trimSeen(baseline, maxTrackedFeedItems)
		m.saveRSSState(ctx, &state, cursor, now, nextRun)
		return
	}

	for index := len(feed.Items) - 1; index >= 0; index-- {
		item := feed.Items[index]
		id := feedItemID(item)
		if id == "" || seenSet[id] {
			continue
		}
		eventKey := fmt.Sprintf("rss:%d:%s", node.ID, id)
		payload := rssPayload(feed.Title, item, id)
		if _, _, triggerErr := m.triggerRun(ctx, graph, node, SourceRSS, eventKey, payload, true); triggerErr != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("workflow: triggering rss workflow %d for item %q: %v", state.WorkflowID, id, triggerErr)
			continue
		}
		seenSet[id] = true
		seen = append(seen, id)
	}
	cursor[cursorRSSSeenKey] = trimSeen(seen, maxTrackedFeedItems)
	m.saveRSSState(ctx, &state, cursor, now, nextRun)
}

func (m *triggerManager) saveRSSState(ctx context.Context, state *models.WorkflowTriggerState, cursor map[string]any, lastRun, nextRun time.Time) {
	state.Cursor = cursor
	state.LastRunAt = &lastRun
	state.NextRunAt = &nextRun
	if err := m.store.SaveRSSTriggerState(ctx, state); err != nil {
		log.Printf("workflow: saving rss state for workflow %d: %v", state.WorkflowID, err)
	}
}

func rssPayload(feedTitle string, item FeedItem, id string) map[string]any {
	return map[string]any{
		"id":           id,
		"title":        item.Title,
		"link":         item.Link,
		"description":  item.Description,
		"content":      item.Content,
		"author":       item.Author,
		"published_at": item.PublishedAt,
		"feed_title":   feedTitle,
	}
}

func feedItemID(item FeedItem) string {
	if id := strings.TrimSpace(item.ID); id != "" {
		return id
	}
	return fingerprint(map[string]any{
		"title":        item.Title,
		"link":         item.Link,
		"description":  item.Description,
		"published_at": item.PublishedAt,
	})
}

func trimSeen(seen []string, limit int) []string {
	if len(seen) > limit {
		seen = seen[len(seen)-limit:]
	}
	out := make([]string, len(seen))
	copy(out, seen)
	return out
}

func stringSlice(value any) []string {
	switch typed := value.(type) {
	case []string:
		return append([]string(nil), typed...)
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
}

func stringParamValue(params map[string]any, key string) string {
	value, _ := params[key].(string)
	return value
}

func cursorTrigger(cursor map[string]any) string {
	value, _ := cursor[cursorTriggerKey].(string)
	return value
}
