package connectors

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hugoschool/area/backend/workflow"
)

func TestRegisterRSS(t *testing.T) {
	catalog := workflow.NewCatalog()
	if err := Register(catalog, NewRuntime(Dependencies{})); err != nil {
		t.Fatalf("register connectors: %v", err)
	}

	def, ok := catalog.Action("rss", "new_item")
	if !ok {
		t.Fatal("rss/new_item action is not registered")
	}
	if def.Trigger != workflow.TriggerRSS {
		t.Fatalf("expected trigger %q, got %q", workflow.TriggerRSS, def.Trigger)
	}

	params := make(map[string]workflow.Param, len(def.Params))
	for _, param := range def.Params {
		params[param.Key] = param
	}
	urlParam, ok := params["url"]
	if !ok || !urlParam.Required || urlParam.Type != workflow.ParamURL {
		t.Fatalf("expected required url parameter of type url, got %+v", urlParam)
	}
	interval, ok := params["interval_seconds"]
	if !ok || !interval.Required || interval.Type != workflow.ParamNumber {
		t.Fatalf("expected interval_seconds number parameter, got %+v", interval)
	}
	if interval.Default != 300.0 || interval.Min == nil || interval.Max == nil {
		t.Fatalf("expected bounded interval defaults, got %+v", interval)
	}

	published := make(map[string]bool, len(def.Publishes))
	for _, publish := range def.Publishes {
		published[publish.Key] = true
	}
	for _, key := range []string{"id", "title", "link", "description", "content", "author", "published_at", "feed_title"} {
		if !published[key] {
			t.Errorf("expected rss action to publish %q", key)
		}
	}
}

func TestFetchFeedRSS(t *testing.T) {
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	runtime := testConnectorsRuntime(t)

	const body = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:dc="http://purl.org/dc/elements/1.1/">
  <channel>
    <title>Example Feed</title>
    <link>https://example.com/</link>
    <item>
      <title>First item</title>
      <link>/posts/first?a=1&amp;b=2</link>
      <description><![CDATA[<p>Summary</p>]]></description>
      <content:encoded><![CDATA[<p>Full content</p>]]></content:encoded>
      <author>alice@example.com (Alice)</author>
      <guid isPermaLink="false">item-1</guid>
      <pubDate>Mon, 02 Jan 2006 15:04:05 +0000</pubDate>
    </item>
    <item>
      <title>Second item</title>
      <link>https://example.com/second</link>
      <dc:creator>Bob</dc:creator>
      <pubDate>Tue, 03 Jan 2006 16:05:06 GMT</pubDate>
    </item>
  </channel>
</rss>`

	var accept string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accept = r.Header.Get("Accept")
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	feed, err := runtime.FetchFeed(context.Background(), server.URL+"/feed.xml")
	if err != nil {
		t.Fatalf("fetch feed: %v", err)
	}
	if !strings.Contains(accept, "application/rss+xml") {
		t.Errorf("expected rss accept header, got %q", accept)
	}
	if feed.Title != "Example Feed" || len(feed.Items) != 2 {
		t.Fatalf("unexpected feed: %+v", feed)
	}

	first := feed.Items[0]
	if first.ID != "item-1" || first.Title != "First item" {
		t.Errorf("unexpected first item identity: %+v", first)
	}
	if first.Link != server.URL+"/posts/first?a=1&b=2" {
		t.Errorf("expected resolved link, got %q", first.Link)
	}
	if first.Description != "<p>Summary</p>" || first.Content != "<p>Full content</p>" {
		t.Errorf("unexpected first item content: %+v", first)
	}
	if first.Author != "alice@example.com (Alice)" || first.PublishedAt != "2006-01-02T15:04:05Z" {
		t.Errorf("unexpected first item metadata: %+v", first)
	}

	second := feed.Items[1]
	if second.ID != "https://example.com/second" || second.Author != "Bob" {
		t.Errorf("unexpected second item: %+v", second)
	}
	if second.PublishedAt != "2006-01-03T16:05:06Z" {
		t.Errorf("unexpected second timestamp: %q", second.PublishedAt)
	}
}

func TestFetchFeedAtom(t *testing.T) {
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	runtime := testConnectorsRuntime(t)

	const body = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Atom Example</title>
  <author><name>Feed Author</name></author>
  <entry>
    <id>urn:uuid:1</id>
    <title>Atom entry</title>
    <link rel="self" href="https://example.com/self"/>
    <link rel="alternate" href="/atom/1"/>
    <summary>Summary text</summary>
    <content type="html">&lt;p&gt;Body&lt;/p&gt;</content>
    <published>2024-05-01T10:00:00Z</published>
    <updated>2024-05-01T12:00:00Z</updated>
    <author><name>Entry Author</name></author>
  </entry>
  <entry>
    <id></id>
    <title>Link only</title>
    <link href="https://example.com/no-id"/>
    <updated>2024-05-02T11:00:00+02:00</updated>
  </entry>
</feed>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/atom+xml")
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	feed, err := runtime.FetchFeed(context.Background(), server.URL+"/atom.xml")
	if err != nil {
		t.Fatalf("fetch feed: %v", err)
	}
	if feed.Title != "Atom Example" || len(feed.Items) != 2 {
		t.Fatalf("unexpected feed: %+v", feed)
	}

	first := feed.Items[0]
	if first.ID != "urn:uuid:1" || first.Link != server.URL+"/atom/1" {
		t.Errorf("unexpected first atom item: %+v", first)
	}
	if first.Author != "Entry Author" || first.PublishedAt != "2024-05-01T10:00:00Z" {
		t.Errorf("unexpected first atom metadata: %+v", first)
	}
	if first.Description != "Summary text" || first.Content != "<p>Body</p>" {
		t.Errorf("unexpected first atom content: %+v", first)
	}

	second := feed.Items[1]
	if second.ID != "https://example.com/no-id" || second.Author != "Feed Author" {
		t.Errorf("unexpected second atom item: %+v", second)
	}
	if second.PublishedAt != "2024-05-02T09:00:00Z" {
		t.Errorf("expected updated fallback timestamp, got %q", second.PublishedAt)
	}
}

func TestParseFeedFallbackIDsAndErrors(t *testing.T) {
	rss := `<?xml version="1.0"?>
<rss version="2.0"><channel><title>No IDs</title>
<item><title>Same title</title><description>Same description</description><pubDate>2024-01-01</pubDate></item>
</channel></rss>`
	first, err := parseFeed([]byte(rss))
	if err != nil {
		t.Fatalf("parse rss: %v", err)
	}
	second, err := parseFeed([]byte(rss))
	if err != nil {
		t.Fatalf("parse rss again: %v", err)
	}
	if len(first.Items) != 1 || !strings.HasPrefix(first.Items[0].ID, "sha256:") {
		t.Fatalf("expected deterministic fallback id, got %+v", first.Items)
	}
	if first.Items[0].ID != second.Items[0].ID {
		t.Fatalf("fallback id changed: %q vs %q", first.Items[0].ID, second.Items[0].ID)
	}

	atom := `<feed xmlns="http://www.w3.org/2005/Atom"><title>No IDs</title><entry><title>Only title</title></entry></feed>`
	parsedAtom, err := parseFeed([]byte(atom))
	if err != nil {
		t.Fatalf("parse atom: %v", err)
	}
	if len(parsedAtom.Items) != 1 || !strings.HasPrefix(parsedAtom.Items[0].ID, "sha256:") {
		t.Fatalf("expected atom fallback id, got %+v", parsedAtom.Items)
	}

	if _, err := parseFeed(nil); err == nil {
		t.Fatal("expected empty feed to fail")
	}
	if _, err := parseFeed([]byte("<rss><channel>")); err == nil {
		t.Fatal("expected malformed XML to fail")
	}
	if _, err := parseFeed([]byte(`<opml><body/></opml>`)); err == nil {
		t.Fatal("expected unsupported root to fail")
	}
}

func TestParseFeedRSSCompatibility(t *testing.T) {
	const body = `<?xml version="1.0"?>
<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:content="http://purl.org/rss/1.0/modules/content/">
  <channel>
    <title>Compatibility</title>
    <item>
      <title>Angle author</title>
      <author>Alice &lt;alice@example.com&gt;</author>
    </item>
    <item>
      <title>Paren author</title>
      <author>Alice (alice@example.com)</author>
    </item>
    <item>
      <title>Author precedence</title>
      <author>Alice</author>
      <dc:creator>Bob</dc:creator>
    </item>
    <item>
      <title>Creator fallback</title>
      <dc:creator>Bob</dc:creator>
    </item>
    <item>
      <title>Extension-only values</title>
      <atom:link rel="alternate" href="https://example.com/from-atom"/>
      <dc:description>DC summary</dc:description>
      <dc:date>2024-01-02T03:04:05Z</dc:date>
      <content:encoded><![CDATA[<p>Full content</p>]]></content:encoded>
    </item>
  </channel>
</rss>`

	feed, err := parseFeed([]byte(body))
	if err != nil {
		t.Fatalf("parse rss compatibility feed: %v", err)
	}
	if feed.Title != "Compatibility" || len(feed.Items) != 5 {
		t.Fatalf("unexpected feed: %+v", feed)
	}
	if got := feed.Items[0].Author; got != "Alice <alice@example.com>" {
		t.Errorf("angle author = %q, want raw RSS author text", got)
	}
	if got := feed.Items[1].Author; got != "Alice (alice@example.com)" {
		t.Errorf("paren author = %q, want raw RSS author text", got)
	}
	if got := feed.Items[2].Author; got != "Alice" {
		t.Errorf("author precedence = %q, want Alice", got)
	}
	if got := feed.Items[3].Author; got != "Bob" {
		t.Errorf("creator fallback = %q, want Bob", got)
	}

	item := feed.Items[4]
	if item.Link != "" {
		t.Errorf("atom:link should not populate RSS link, got %q", item.Link)
	}
	if item.Description != "DC summary" {
		t.Errorf("description = %q, want DC summary", item.Description)
	}
	if item.Content != "<p>Full content</p>" {
		t.Errorf("content = %q, want Full content", item.Content)
	}
	if item.PublishedAt != "" {
		t.Errorf("dc:date should not populate published_at, got %q", item.PublishedAt)
	}
	wantID := fallbackItemID("Extension-only values", "", "", "DC summary")
	if item.ID != wantID {
		t.Errorf("fallback id = %q, want %q", item.ID, wantID)
	}
}

func TestParseFeedRSSExtensionAndTimestampCompatibility(t *testing.T) {
	const body = `<?xml version="1.0"?>
<rss version="2.0" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd" xmlns:media="http://search.yahoo.com/mrss/">
  <channel>
    <title>Extensions</title>
    <item>
      <title>iTunes author</title>
      <itunes:author>iTunes Author</itunes:author>
    </item>
    <item>
      <title>Media author</title>
      <media:author>Media Author</media:author>
    </item>
    <item>
      <media:title>Media Title</media:title>
      <media:description>Media Description</media:description>
    </item>
    <item>
      <title>Multiple creators</title>
      <dc:creator>First</dc:creator>
      <dc:creator>Second</dc:creator>
    </item>
    <item>
      <title>Date only</title>
      <pubDate>2024-01-01</pubDate>
    </item>
  </channel>
</rss>`

	feed, err := parseFeed([]byte(body))
	if err != nil {
		t.Fatalf("parse rss extension compatibility feed: %v", err)
	}
	if feed.Title != "Extensions" || len(feed.Items) != 5 {
		t.Fatalf("unexpected feed: %+v", feed)
	}
	if got := feed.Items[0].Author; got != "iTunes Author" {
		t.Errorf("itunes author = %q, want iTunes Author", got)
	}
	if got := feed.Items[1].Author; got != "Media Author" {
		t.Errorf("media author = %q, want Media Author", got)
	}
	if got := feed.Items[2].Title; got != "Media Title" {
		t.Errorf("media title = %q, want Media Title", got)
	}
	if got := feed.Items[2].Description; got != "Media Description" {
		t.Errorf("media description = %q, want Media Description", got)
	}
	if got := feed.Items[3].Author; got != "Second" {
		t.Errorf("multiple creators author = %q, want Second", got)
	}
	if got := feed.Items[4].PublishedAt; got != "2024-01-01" {
		t.Errorf("date-only published_at = %q, want raw 2024-01-01", got)
	}

	const atom = `<feed xmlns="http://www.w3.org/2005/Atom"><title>Atom date</title><entry><id>1</id><title>Date only</title><updated>2024-01-01</updated></entry></feed>`
	atomFeed, err := parseFeed([]byte(atom))
	if err != nil {
		t.Fatalf("parse atom date feed: %v", err)
	}
	if len(atomFeed.Items) != 1 || atomFeed.Items[0].PublishedAt != "2024-01-01" {
		t.Errorf("atom date-only published_at = %+v, want raw 2024-01-01", atomFeed.Items)
	}
}

func TestFetchFeedErrors(t *testing.T) {
	t.Run("invalid URL", func(t *testing.T) {
		runtime := testConnectorsRuntime(t)
		for _, raw := range []string{"", "ftp://example.com/feed", "not a url", "https://example.com/{{ trigger.id }}"} {
			if _, err := runtime.FetchFeed(context.Background(), raw); err == nil {
				t.Errorf("expected %q to be rejected", raw)
			}
		}
	})

	t.Run("non-2xx", func(t *testing.T) {
		t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
		runtime := testConnectorsRuntime(t)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer server.Close()

		if _, err := runtime.FetchFeed(context.Background(), server.URL); err == nil || !strings.Contains(err.Error(), "503") {
			t.Fatalf("expected status error, got %v", err)
		}
	})

	t.Run("oversized body", func(t *testing.T) {
		t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
		runtime := testConnectorsRuntime(t)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(bytes.Repeat([]byte("a"), maxFeedBody+1))
		}))
		defer server.Close()

		if _, err := runtime.FetchFeed(context.Background(), server.URL); err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("expected size limit error, got %v", err)
		}
	})

	t.Run("blocked loopback", func(t *testing.T) {
		t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "false")
		runtime := testConnectorsRuntime(t)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`<rss version="2.0"><channel/></rss>`))
		}))
		defer server.Close()

		if _, err := runtime.FetchFeed(context.Background(), server.URL); err == nil {
			t.Fatal("expected loopback target to be blocked")
		}
	})

	t.Run("context deadline", func(t *testing.T) {
		t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
		runtime := testConnectorsRuntime(t)
		server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		defer server.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if _, err := runtime.FetchFeed(ctx, server.URL); err == nil {
			t.Fatal("expected context deadline error")
		}
	})

	t.Run("malformed xml", func(t *testing.T) {
		t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
		runtime := testConnectorsRuntime(t)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`<rss><channel><item>`))
		}))
		defer server.Close()

		if _, err := runtime.FetchFeed(context.Background(), server.URL); err == nil {
			t.Fatal("expected malformed feed error")
		}
	})
}
