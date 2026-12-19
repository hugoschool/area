package routes_test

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
	"time"

	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/database"
	"github.com/hugoschool/area/backend/models"
	"github.com/hugoschool/area/backend/workflow"
)

type mutableFeed struct {
	mu       sync.Mutex
	body     string
	status   int
	requests int
}

func (f *mutableFeed) set(body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.body = body
	f.status = http.StatusOK
}

func (f *mutableFeed) setStatus(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = status
	f.body = ""
}

func (f *mutableFeed) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	f.mu.Lock()
	body := f.body
	status := f.status
	f.requests++
	f.mu.Unlock()

	if status == 0 {
		status = http.StatusOK
	}
	if status < 200 || status >= 300 {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/rss+xml")
	_, _ = w.Write([]byte(body))
}

func rssFeedXML(items ...string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Test Feed</title>` + strings.Join(items, "") + `</channel></rss>`
}

func rssItemXML(id, title string) string {
	return fmt.Sprintf(`<item><guid>%s</guid><title>%s</title><link>https://example.com/%s</link><description>Description %s</description><pubDate>Mon, 02 Jan 2006 15:04:05 +0000</pubDate></item>`, id, title, id, id)
}

func loadTriggerState(t *testing.T, workflowID int64) (*models.WorkflowTriggerState, bool) {
	t.Helper()
	var state models.WorkflowTriggerState
	err := database.DB().Where("workflow_id = ?", workflowID).First(&state).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false
		}
		t.Fatalf("load trigger state: %v", err)
	}
	return &state, true
}

func workflowRuns(t *testing.T, workflowID int64) []models.WorkflowRun {
	t.Helper()
	var runs []models.WorkflowRun
	if err := database.DB().Where("workflow_id = ?", workflowID).Order("id").Find(&runs).Error; err != nil {
		t.Fatalf("list runs: %v", err)
	}
	return runs
}

func seenContains(value any, id string) bool {
	switch seen := value.(type) {
	case []any:
		for _, item := range seen {
			if text, ok := item.(string); ok && text == id {
				return true
			}
		}
	case []string:
		for _, item := range seen {
			if item == id {
				return true
			}
		}
	}
	return false
}

func TestRSSWorkflowPollsAndDeduplicates(t *testing.T) {
	router, service := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))

	feed := &mutableFeed{}
	feed.set(rssFeedXML(rssItemXML("item-1", "First")))
	feedServer := httptest.NewServer(feed)
	defer feedServer.Close()

	var mu sync.Mutex
	reactions := 0
	reactionServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		reactions++
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer reactionServer.Close()

	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "RSS polling",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "rss", "new_item", map[string]any{
				"url":              feedServer.URL + "/feed.xml",
				"interval_seconds": 10,
			}),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    reactionServer.URL,
				"body":   `{"id":"{{ trigger.id }}","title":"{{ trigger.title }}","feed":"{{ trigger.feed_title }}"}`,
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})

	start := time.Now().UTC().Truncate(time.Microsecond).Add(time.Minute)

	// Timer ticks must ignore RSS trigger states.
	if err := service.TickTimers(context.Background(), start.Add(time.Hour)); err != nil {
		t.Fatalf("tick timers: %v", err)
	}
	if runs := workflowRuns(t, view.ID); len(runs) != 0 {
		t.Fatalf("timer tick triggered an RSS workflow: %+v", runs)
	}

	// The first successful poll records a baseline without emitting runs.
	if err := service.TickRSS(context.Background(), start); err != nil {
		t.Fatalf("tick rss: %v", err)
	}
	if runs := workflowRuns(t, view.ID); len(runs) != 0 {
		t.Fatalf("first RSS poll should not emit runs, got %+v", runs)
	}
	state, ok := loadTriggerState(t, view.ID)
	if !ok {
		t.Fatal("expected RSS trigger state")
	}
	if state.Cursor["trigger"] != workflow.TriggerRSS || state.Cursor["initialized"] != true {
		t.Fatalf("unexpected RSS cursor after baseline: %+v", state.Cursor)
	}
	if !seenContains(state.Cursor["seen"], "item-1") {
		t.Fatalf("expected baseline item in cursor: %+v", state.Cursor)
	}
	if state.NextRunAt == nil || !state.NextRunAt.Equal(start.Add(10*time.Second)) {
		t.Fatalf("expected next run at %v, got %v", start.Add(10*time.Second), state.NextRunAt)
	}

	// Multiple new items are emitted once each, in feed order from oldest to
	// newest new item.
	feed.set(rssFeedXML(
		rssItemXML("item-3", "Third"),
		rssItemXML("item-2", "Second"),
		rssItemXML("item-1", "First"),
	))
	if err := service.TickRSS(context.Background(), start.Add(time.Minute)); err != nil {
		t.Fatalf("tick rss: %v", err)
	}
	runs := workflowRuns(t, view.ID)
	if len(runs) != 2 {
		t.Fatalf("expected 2 runs for 2 new items, got %d: %+v", len(runs), runs)
	}
	titles := map[string]bool{}
	for _, run := range runs {
		if run.TriggerSource != workflow.SourceRSS {
			t.Errorf("expected rss trigger source, got %q", run.TriggerSource)
		}
		title, _ := run.Payload["title"].(string)
		titles[title] = true
		if run.EventKey == "" {
			t.Error("expected per-item event key")
		}
	}
	if !titles["Second"] || !titles["Third"] || titles["First"] {
		t.Fatalf("unexpected emitted item titles: %+v", titles)
	}
	if runs[0].EventKey == runs[1].EventKey {
		t.Fatalf("expected distinct event keys, got %q twice", runs[0].EventKey)
	}
	mu.Lock()
	if reactions != 2 {
		t.Fatalf("expected 2 reactions, got %d", reactions)
	}
	mu.Unlock()

	// Polling the same feed again emits nothing.
	if err := service.TickRSS(context.Background(), start.Add(2*time.Minute)); err != nil {
		t.Fatalf("tick rss: %v", err)
	}
	if got := len(workflowRuns(t, view.ID)); got != 2 {
		t.Fatalf("expected duplicate poll to emit no runs, got %d", got)
	}
	mu.Lock()
	if reactions != 2 {
		t.Fatalf("expected reactions to stay at 2, got %d", reactions)
	}
	mu.Unlock()

	// A later new item triggers once more.
	feed.set(rssFeedXML(
		rssItemXML("item-4", "Fourth"),
		rssItemXML("item-3", "Third"),
		rssItemXML("item-2", "Second"),
		rssItemXML("item-1", "First"),
	))
	if err := service.TickRSS(context.Background(), start.Add(3*time.Minute)); err != nil {
		t.Fatalf("tick rss: %v", err)
	}
	runs = workflowRuns(t, view.ID)
	if len(runs) != 3 || runs[2].Payload["title"] != "Fourth" {
		t.Fatalf("expected one new run for item-4, got %+v", runs)
	}
	mu.Lock()
	if reactions != 3 {
		t.Fatalf("expected 3 reactions, got %d", reactions)
	}
	mu.Unlock()
}

func TestRSSWorkflowHandlesFeedErrorsAndRetriesBaseline(t *testing.T) {
	router, service := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))

	feed := &mutableFeed{}
	feed.setStatus(http.StatusInternalServerError)
	feedServer := httptest.NewServer(feed)
	defer feedServer.Close()

	reactionServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer reactionServer.Close()

	view := createWorkflow(t, router, token, workflow.WorkflowInput{
		Name:    "RSS errors",
		Enabled: true,
		Nodes: []workflow.NodeInput{
			actionNode("trigger", "rss", "new_item", map[string]any{
				"url":              feedServer.URL + "/feed.xml",
				"interval_seconds": 10,
			}),
			reactionNode("node_2", "webhook", "request", map[string]any{
				"method": "POST",
				"url":    reactionServer.URL,
			}),
		},
		Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
	})

	start := time.Now().UTC().Truncate(time.Microsecond).Add(time.Minute)

	if err := service.TickRSS(context.Background(), start); err != nil {
		t.Fatalf("tick rss with failing feed should not fail: %v", err)
	}
	if runs := workflowRuns(t, view.ID); len(runs) != 0 {
		t.Fatalf("failed fetch should not emit runs: %+v", runs)
	}
	state, ok := loadTriggerState(t, view.ID)
	if !ok {
		t.Fatal("expected RSS trigger state after failed fetch")
	}
	if state.Cursor["initialized"] == true {
		t.Fatalf("failed fetch must not baseline the feed: %+v", state.Cursor)
	}
	if state.NextRunAt == nil || !state.NextRunAt.Equal(start.Add(10*time.Second)) {
		t.Fatalf("expected failed fetch to be rescheduled, got %v", state.NextRunAt)
	}

	feed.set(`<rss><channel><item>`)
	if err := service.TickRSS(context.Background(), start.Add(2*time.Minute)); err != nil {
		t.Fatalf("tick rss with malformed feed should not fail: %v", err)
	}
	if runs := workflowRuns(t, view.ID); len(runs) != 0 {
		t.Fatalf("malformed feed should not emit runs: %+v", runs)
	}
	state, _ = loadTriggerState(t, view.ID)
	if state.Cursor["initialized"] == true {
		t.Fatalf("malformed feed must not baseline the feed: %+v", state.Cursor)
	}

	feed.set(rssFeedXML(rssItemXML("item-1", "First")))
	if err := service.TickRSS(context.Background(), start.Add(4*time.Minute)); err != nil {
		t.Fatalf("tick rss: %v", err)
	}
	if runs := workflowRuns(t, view.ID); len(runs) != 0 {
		t.Fatalf("first successful poll should baseline, got %+v", runs)
	}
	state, _ = loadTriggerState(t, view.ID)
	if state.Cursor["initialized"] != true || !seenContains(state.Cursor["seen"], "item-1") {
		t.Fatalf("expected successful baseline, got %+v", state.Cursor)
	}

	feed.set(rssFeedXML(rssItemXML("item-2", "Second"), rssItemXML("item-1", "First")))
	if err := service.TickRSS(context.Background(), start.Add(6*time.Minute)); err != nil {
		t.Fatalf("tick rss: %v", err)
	}
	runs := workflowRuns(t, view.ID)
	if len(runs) != 1 || runs[0].Payload["title"] != "Second" {
		t.Fatalf("expected one new run for item-2, got %+v", runs)
	}
}

func TestRSSWorkflowTriggerStateLifecycle(t *testing.T) {
	router, service := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))

	feed := &mutableFeed{}
	feed.set(rssFeedXML(rssItemXML("item-1", "First")))
	feedServer := httptest.NewServer(feed)
	defer feedServer.Close()

	reactionServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer reactionServer.Close()

	input := func(name, feedURL string, interval any) workflow.WorkflowInput {
		return workflow.WorkflowInput{
			Name:    name,
			Enabled: true,
			Nodes: []workflow.NodeInput{
				actionNode("trigger", "rss", "new_item", map[string]any{
					"url":              feedURL,
					"interval_seconds": interval,
				}),
				reactionNode("node_2", "webhook", "request", map[string]any{
					"method": "POST",
					"url":    reactionServer.URL,
				}),
			},
			Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
		}
	}

	originalURL := feedServer.URL + "/feed.xml"
	view := createWorkflow(t, router, token, input("RSS lifecycle", originalURL, 10))
	state, ok := loadTriggerState(t, view.ID)
	if !ok || state.Cursor["trigger"] != workflow.TriggerRSS || state.Cursor["initialized"] != false {
		t.Fatalf("expected fresh RSS state, got %+v (exists=%v)", state, ok)
	}

	start := time.Now().UTC().Truncate(time.Microsecond).Add(time.Minute)
	if err := service.TickRSS(context.Background(), start); err != nil {
		t.Fatalf("tick rss: %v", err)
	}
	state, _ = loadTriggerState(t, view.ID)
	if state.Cursor["initialized"] != true || !seenContains(state.Cursor["seen"], "item-1") {
		t.Fatalf("expected baseline cursor, got %+v", state.Cursor)
	}

	// Updating unrelated fields keeps the polling cursor.
	w := doJSON(router, http.MethodPut, "/workflows/"+itoa(view.ID), token, input("RSS renamed", originalURL, 10))
	if w.Code != http.StatusOK {
		t.Fatalf("replace workflow: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	state, ok = loadTriggerState(t, view.ID)
	if !ok || state.Cursor["initialized"] != true || !seenContains(state.Cursor["seen"], "item-1") {
		t.Fatalf("expected cursor to survive workflow update, got %+v", state)
	}

	// Changing the interval keeps seen items but updates the schedule.
	w = doJSON(router, http.MethodPut, "/workflows/"+itoa(view.ID), token, input("RSS interval", originalURL, 60))
	if w.Code != http.StatusOK {
		t.Fatalf("replace interval: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	state, ok = loadTriggerState(t, view.ID)
	if !ok || state.Cursor["initialized"] != true || !seenContains(state.Cursor["seen"], "item-1") {
		t.Fatalf("expected cursor to survive interval change, got %+v", state)
	}
	if interval, _ := state.Cursor["interval_seconds"].(float64); interval != 60 {
		t.Fatalf("expected updated interval in cursor, got %+v", state.Cursor)
	}

	// Changing the feed URL resets the baseline.
	updatedURL := feedServer.URL + "/other.xml"
	w = doJSON(router, http.MethodPut, "/workflows/"+itoa(view.ID), token, input("RSS new feed", updatedURL, 60))
	if w.Code != http.StatusOK {
		t.Fatalf("replace feed: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	state, ok = loadTriggerState(t, view.ID)
	if !ok || state.Cursor["url"] != updatedURL || state.Cursor["initialized"] != false || seenContains(state.Cursor["seen"], "item-1") {
		t.Fatalf("expected reset cursor for new feed, got %+v", state)
	}

	// Disabling removes the polling state; enabling starts a fresh baseline.
	w = doJSON(router, http.MethodPatch, "/workflows/"+itoa(view.ID), token, map[string]any{"enabled": false})
	if w.Code != http.StatusOK {
		t.Fatalf("disable workflow: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if _, ok := loadTriggerState(t, view.ID); ok {
		t.Fatal("expected disabled RSS workflow to have no trigger state")
	}

	w = doJSON(router, http.MethodPatch, "/workflows/"+itoa(view.ID), token, map[string]any{"enabled": true})
	if w.Code != http.StatusOK {
		t.Fatalf("enable workflow: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	state, ok = loadTriggerState(t, view.ID)
	if !ok || state.Cursor["initialized"] != false {
		t.Fatalf("expected fresh state after enable, got %+v (exists=%v)", state, ok)
	}

	// Deleting the workflow removes its trigger state.
	w = doRequest(router, http.MethodDelete, "/workflows/"+itoa(view.ID), token, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete workflow: expected %d, got %d: %s", http.StatusNoContent, w.Code, w.Body.String())
	}
	if _, ok := loadTriggerState(t, view.ID); ok {
		t.Fatal("expected deleted workflow to have no trigger state")
	}

	// Drafts do not create polling resources until enabled.
	draftInput := input("RSS draft", originalURL, 10)
	draftInput.Enabled = false
	draft := createWorkflow(t, router, token, draftInput)
	if _, ok := loadTriggerState(t, draft.ID); ok {
		t.Fatal("expected disabled RSS draft to have no trigger state")
	}
}

func TestRSSWorkflowValidatesFeedURL(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	token := register(t, router, testUsername(t))

	reaction := reactionNode("node_2", "webhook", "request", map[string]any{
		"method": "POST",
		"url":    "http://127.0.0.1:1/never",
	})
	for name, params := range map[string]map[string]any{
		"missing":  {"interval_seconds": 10},
		"scheme":   {"url": "ftp://example.com/feed", "interval_seconds": 10},
		"template": {"url": "https://example.com/{{ trigger.id }}", "interval_seconds": 10},
		"interval": {"url": "https://example.com/feed", "interval_seconds": 1},
	} {
		t.Run(name, func(t *testing.T) {
			w := doJSON(router, http.MethodPost, "/workflows", token, workflow.WorkflowInput{
				Name:    "Invalid RSS " + name,
				Enabled: true,
				Nodes: []workflow.NodeInput{
					actionNode("trigger", "rss", "new_item", params),
					reaction,
				},
				Edges: []workflow.EdgeInput{{Source: "trigger", Target: "node_2"}},
			})
			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected invalid RSS workflow to be rejected, got %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestCatalogIncludesRSSAction(t *testing.T) {
	router, _ := newWorkflowRouter(t)
	w := doRequest(router, http.MethodGet, "/catalog", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("catalog: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	var response struct {
		Services []struct {
			ID         string                        `json:"id"`
			Auth       string                        `json:"auth"`
			Configured bool                          `json:"configured"`
			Actions    []workflow.ActionDefinition   `json:"actions"`
			Reactions  []workflow.ReactionDefinition `json:"reactions"`
		} `json:"services"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("catalog: invalid response: %v", err)
	}
	found := false
	for _, service := range response.Services {
		if service.ID != "rss" {
			continue
		}
		found = true
		if service.Auth != "none" || !service.Configured {
			t.Fatalf("unexpected rss provider metadata: %+v", service)
		}
		for _, action := range service.Actions {
			if action.Name != "new_item" {
				continue
			}
			if action.Trigger != workflow.TriggerRSS {
				t.Fatalf("expected rss trigger, got %q", action.Trigger)
			}
			published := map[string]bool{}
			for _, publish := range action.Publishes {
				published[publish.Key] = true
			}
			for _, key := range []string{"id", "title", "link", "description", "content", "author", "published_at", "feed_title"} {
				if !published[key] {
					t.Errorf("rss action does not publish %q", key)
				}
			}
			return
		}
		t.Fatal("rss service has no new_item action")
	}
	if !found {
		t.Fatal("catalog does not list the rss service")
	}
}
