package connectors

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/hugoschool/area/backend/workflow"
	"github.com/mmcdole/gofeed"
	gofeedext "github.com/mmcdole/gofeed/extensions"
	gorss "github.com/mmcdole/gofeed/rss"
)

const maxFeedBody = 1 << 20

func registerRSS(catalog *workflow.Catalog) error {
	minInterval := 10.0
	maxInterval := 604800.0
	return catalog.RegisterAction(workflow.ActionDefinition{
		Service:     "rss",
		Name:        "new_item",
		DisplayName: "New feed item",
		Description: "Polls an RSS 2.0 or Atom feed and starts when it publishes a new item.",
		Trigger:     workflow.TriggerRSS,
		Params: []workflow.Param{
			{
				Key:         "url",
				Label:       "Feed URL",
				Type:        workflow.ParamURL,
				Required:    true,
				Description: "Static http(s) URL of an RSS 2.0 or Atom feed.",
			},
			{
				Key:      "interval_seconds",
				Label:    "Polling interval (seconds)",
				Type:     workflow.ParamNumber,
				Required: true,
				Default:  300.0,
				Min:      &minInterval,
				Max:      &maxInterval,
			},
		},
		Publishes: []workflow.Publish{
			{Key: "id", Type: workflow.PublishString, Description: "Stable item identifier."},
			{Key: "title", Type: workflow.PublishString, Description: "Item title."},
			{Key: "link", Type: workflow.PublishString, Description: "Item URL."},
			{Key: "description", Type: workflow.PublishString, Description: "Item summary or description."},
			{Key: "content", Type: workflow.PublishString, Description: "Full item content when provided."},
			{Key: "author", Type: workflow.PublishString, Description: "Item author."},
			{Key: "published_at", Type: workflow.PublishString, Description: "Publication timestamp in RFC3339 when available."},
			{Key: "feed_title", Type: workflow.PublishString, Description: "Feed title."},
		},
	})
}

// FetchFeed retrieves and parses an RSS 2.0 or Atom feed. Outbound HTTP uses
// the runtime's guarded client so timeouts, size limits and SSRF checks apply.
func (r *Runtime) FetchFeed(ctx context.Context, feedURL string) (*workflow.Feed, error) {
	feedURL = strings.TrimSpace(feedURL)
	if feedURL == "" {
		return nil, fmt.Errorf("rss: feed URL is required")
	}
	if strings.Contains(feedURL, "{{") {
		return nil, fmt.Errorf("rss: feed URL must be a static URL")
	}
	if err := validateOutboundURL(feedURL); err != nil {
		return nil, fmt.Errorf("rss: %w", err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return nil, fmt.Errorf("rss: building request: %w", err)
	}
	request.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, text/xml;q=0.9, */*;q=0.8")

	response, err := r.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("rss: request failed: %w", err)
	}
	defer func() {
		_ = response.Body.Close()
	}()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxFeedBody))
		return nil, fmt.Errorf("rss: feed returned status %d", response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, maxFeedBody+1))
	if err != nil {
		return nil, fmt.Errorf("rss: reading feed: %w", err)
	}
	if len(body) > maxFeedBody {
		return nil, fmt.Errorf("rss: feed exceeds %d bytes", maxFeedBody)
	}

	feed, err := parseFeed(body)
	if err != nil {
		return nil, err
	}
	resolveFeedLinks(feedURL, feed)
	return feed, nil
}

func parseFeed(data []byte) (*workflow.Feed, error) {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}))
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("rss: feed is empty")
	}
	parser := gofeed.NewParser()
	parser.KeepOriginalFeed = true
	parser.RSSTranslator = &gofeed.DefaultRSSTranslator{DisableContentImageScan: true}
	parsed, err := parser.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("rss: parsing feed: %w", err)
	}
	if parsed == nil {
		return nil, fmt.Errorf("rss: parsing feed: empty result")
	}
	switch parsed.FeedType {
	case "rss":
		original, ok := parsed.OriginalFeed().(*gorss.Feed)
		if !ok || original == nil {
			return nil, fmt.Errorf("rss: parsing feed: missing original RSS feed")
		}
		return convertRSSFeed(original), nil
	case "atom":
		return convertAtomFeed(parsed), nil
	default:
		return nil, fmt.Errorf("rss: parsing feed: unsupported feed type %q", parsed.FeedType)
	}
}

func convertRSSFeed(parsed *gorss.Feed) *workflow.Feed {
	title := firstNonEmpty(parsed.Title, rssExtensionText(parsed.Extensions, "title"))
	feed := &workflow.Feed{Title: cleanText(title)}
	for _, item := range parsed.Items {
		if item == nil {
			continue
		}
		itemTitle := firstNonEmpty(item.Title, rssExtensionText(item.Extensions, "title"))
		description := firstNonEmpty(item.Description, rssExtensionText(item.Extensions, "description"))
		author := firstNonEmpty(
			item.Author,
			rssExtensionText(item.Extensions, "author"),
			rssExtensionText(item.Extensions, "creator"),
		)
		link := cleanText(item.Link)
		guid := ""
		if item.GUID != nil {
			guid = cleanText(item.GUID.Value)
		}
		id := firstNonEmpty(guid, link)
		if id == "" {
			id = fallbackItemID(itemTitle, link, item.PubDate, description)
		}
		feed.Items = append(feed.Items, workflow.FeedItem{
			ID:          id,
			Title:       cleanText(itemTitle),
			Link:        link,
			Description: cleanText(description),
			Content:     cleanText(item.Content),
			Author:      cleanText(author),
			PublishedAt: normalizeFeedTimestamp(item.PubDate),
		})
	}
	return feed
}

func convertAtomFeed(parsed *gofeed.Feed) *workflow.Feed {
	feed := &workflow.Feed{Title: cleanText(parsed.Title)}
	feedAuthor := ""
	if parsed.Author != nil {
		feedAuthor = cleanText(parsed.Author.Name)
	}
	for _, item := range parsed.Items {
		if item == nil {
			continue
		}
		link := cleanText(item.Link)
		if link == "" {
			for _, candidate := range item.Links {
				if href := cleanText(candidate); href != "" {
					link = href
					break
				}
			}
		}
		author := feedAuthor
		if item.Author != nil {
			if name := cleanText(item.Author.Name); name != "" {
				author = name
			}
		}
		id := firstNonEmpty(item.GUID, link)
		if id == "" {
			id = fallbackItemID(item.Title, link, item.Published, item.Description)
		}
		feed.Items = append(feed.Items, workflow.FeedItem{
			ID:          id,
			Title:       cleanText(item.Title),
			Link:        link,
			Description: cleanText(item.Description),
			Content:     cleanText(item.Content),
			Author:      cleanText(author),
			PublishedAt: normalizeFeedTimestamp(item.Published),
		})
	}
	return feed
}

var rssExtensionPrefixes = []string{"dc", "itunes", "media", "atom"}

func rssExtensionText(extensions gofeedext.Extensions, localName string) string {
	if len(extensions) == 0 {
		return ""
	}
	visited := make(map[string]bool, len(rssExtensionPrefixes))
	for _, prefix := range rssExtensionPrefixes {
		visited[prefix] = true
		if value := lastRSSExtensionValue(extensions[prefix], localName); value != "" {
			return value
		}
	}
	remaining := make([]string, 0, len(extensions))
	for prefix := range extensions {
		if !visited[prefix] {
			remaining = append(remaining, prefix)
		}
	}
	sort.Strings(remaining)
	for _, prefix := range remaining {
		if value := lastRSSExtensionValue(extensions[prefix], localName); value != "" {
			return value
		}
	}
	return ""
}

func lastRSSExtensionValue(group map[string][]gofeedext.Extension, localName string) string {
	values := group[localName]
	for index := len(values) - 1; index >= 0; index-- {
		if value := cleanText(values[index].Value); value != "" {
			return value
		}
	}
	return ""
}

func normalizeFeedTimestamp(raw string) string {
	raw = cleanText(raw)
	if raw == "" {
		return ""
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		time.RFC1123Z,
		time.RFC1123,
		time.RFC822Z,
		time.RFC822,
		time.RFC850,
		time.ANSIC,
	}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed.UTC().Format(time.RFC3339)
		}
	}
	return raw
}

func resolveFeedLinks(feedURL string, feed *workflow.Feed) {
	if feed == nil {
		return
	}
	base, err := url.Parse(feedURL)
	if err != nil {
		return
	}
	for index := range feed.Items {
		if feed.Items[index].Link == "" {
			continue
		}
		reference, err := url.Parse(feed.Items[index].Link)
		if err != nil {
			continue
		}
		feed.Items[index].Link = base.ResolveReference(reference).String()
	}
}

func fallbackItemID(title, link, published, description string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		strings.TrimSpace(title),
		strings.TrimSpace(link),
		strings.TrimSpace(published),
		strings.TrimSpace(description),
	}, "\x00")))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func cleanText(value string) string {
	return strings.TrimSpace(value)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
