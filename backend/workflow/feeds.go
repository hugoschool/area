package workflow

import "context"

// FeedItem is one normalized entry returned by a feed fetcher.
type FeedItem struct {
	ID          string
	Title       string
	Link        string
	Description string
	Content     string
	Author      string
	PublishedAt string
}

// Feed is a parsed RSS or Atom feed.
type Feed struct {
	Title string
	Items []FeedItem
}

// FeedFetcher retrieves and parses a feed for polling triggers. Connectors
// provide the implementation so the workflow package does not depend on them.
type FeedFetcher func(ctx context.Context, feedURL string) (*Feed, error)
