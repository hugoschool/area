package workflow

import (
	"context"
	"strings"
	"testing"
)

func TestRSSActionValidation(t *testing.T) {
	catalog := NewCatalog()
	if err := catalog.RegisterAction(ActionDefinition{
		Service:     "rss",
		Name:        "new_item",
		DisplayName: "New item",
		Trigger:     TriggerRSS,
		Params: []Param{
			{Key: "url", Type: ParamURL, Required: true},
			{Key: "interval_seconds", Type: ParamNumber, Required: true, Default: 300.0},
		},
		Publishes: []Publish{{Key: "title", Type: PublishString}},
	}); err != nil {
		t.Fatalf("register rss action: %v", err)
	}
	if err := catalog.RegisterReaction(ReactionDefinition{
		Service:     "test",
		Name:        "ok",
		DisplayName: "Okay",
		Publishes:   []Publish{},
	}, ReactionFunc(func(context.Context, NodeContext) (map[string]any, error) {
		return map[string]any{}, nil
	})); err != nil {
		t.Fatalf("register reaction: %v", err)
	}

	input := WorkflowInput{
		Name:    "rss",
		Enabled: true,
		Nodes: []NodeInput{
			{Ref: "trigger", Kind: KindAction, Service: "rss", Name: "new_item", Params: map[string]any{"url": "https://example.com/feed.xml"}},
			{Ref: "node_2", Kind: KindReaction, Service: "test", Name: "ok", Params: map[string]any{}},
		},
		Edges: []EdgeInput{{Source: "trigger", Target: "node_2"}},
	}
	if err := ValidateWorkflow(input, catalog, true); err != nil {
		t.Fatalf("expected valid rss workflow, got %v", err)
	}

	for _, raw := range []string{"", "ftp://example.com/feed", "https://example.com/{{ trigger.title }}"} {
		invalid := input
		invalid.Nodes = append([]NodeInput(nil), input.Nodes...)
		invalid.Nodes[0].Params = map[string]any{"url": raw}
		if err := ValidateWorkflow(invalid, catalog, true); err == nil {
			t.Errorf("expected feed URL %q to be rejected", raw)
		}
	}

	badTrigger := ActionDefinition{Service: "rss", Name: "bad", DisplayName: "Bad", Trigger: "unknown"}
	if err := catalog.RegisterAction(badTrigger); err == nil {
		t.Fatal("expected unknown trigger to be rejected")
	}
}

func TestRSSHelpers(t *testing.T) {
	item := FeedItem{
		ID:          "  item-1 ",
		Title:       "Title",
		Link:        "https://example.com/1",
		Description: "Description",
		Content:     "Content",
		Author:      "Author",
		PublishedAt: "2024-01-01T00:00:00Z",
	}
	if got := feedItemID(item); got != "item-1" {
		t.Fatalf("expected trimmed id, got %q", got)
	}
	fallback := feedItemID(FeedItem{Title: "Only title", Link: "https://example.com/only"})
	if !strings.HasPrefix(fallback, "sha256:") || fallback != feedItemID(FeedItem{Title: "Only title", Link: "https://example.com/only"}) {
		t.Fatalf("expected deterministic fallback id, got %q", fallback)
	}

	payload := rssPayload("Feed", item, "item-1")
	if payload["id"] != "item-1" || payload["feed_title"] != "Feed" || payload["title"] != "Title" {
		t.Fatalf("unexpected rss payload: %+v", payload)
	}

	seen := make([]string, 0, 3)
	for _, id := range []string{"a", "b", "c", "d"} {
		seen = append(seen, id)
		if len(seen) > 2 {
			seen = trimSeen(seen, 2)
		}
	}
	if strings.Join(seen, ",") != "c,d" {
		t.Fatalf("expected bounded seen ids, got %v", seen)
	}
	if got := stringSlice([]any{"a", 1, "b"}); strings.Join(got, ",") != "a,b" {
		t.Fatalf("unexpected string slice conversion: %v", got)
	}
}
