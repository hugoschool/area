package connectors

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hugoschool/area/backend/workflow"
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
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	decoder := xml.NewDecoder(bytes.NewReader(data))

	var start xml.StartElement
	for {
		token, err := decoder.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("rss: feed is empty")
			}
			return nil, fmt.Errorf("rss: parsing feed: %w", err)
		}
		element, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		start = element
		break
	}

	switch strings.ToLower(start.Name.Local) {
	case "rss":
		var document rssDocument
		if err := decoder.DecodeElement(&document, &start); err != nil {
			return nil, fmt.Errorf("rss: parsing RSS feed: %w", err)
		}
		return document.feed(), nil
	case "feed":
		var document atomDocument
		if err := decoder.DecodeElement(&document, &start); err != nil {
			return nil, fmt.Errorf("rss: parsing Atom feed: %w", err)
		}
		return document.feed(), nil
	default:
		return nil, fmt.Errorf("rss: unsupported feed root element <%s>", start.Name.Local)
	}
}

type rssDocument struct {
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title string    `xml:"title"`
	Items []rssItem `xml:"item"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	Description string `xml:"description"`
	Content     string `xml:"encoded"`
	Author      string `xml:"author"`
	Creator     string `xml:"creator"`
	GUID        string `xml:"guid"`
	PubDate     string `xml:"pubDate"`
}

func (d rssDocument) feed() *workflow.Feed {
	feed := &workflow.Feed{Title: cleanText(d.Channel.Title)}
	for _, item := range d.Channel.Items {
		link := cleanText(item.Link)
		id := firstNonEmpty(item.GUID, link)
		if id == "" {
			id = fallbackItemID(item.Title, link, item.PubDate, item.Description)
		}
		feed.Items = append(feed.Items, workflow.FeedItem{
			ID:          id,
			Title:       cleanText(item.Title),
			Link:        link,
			Description: cleanText(item.Description),
			Content:     cleanText(item.Content),
			Author:      cleanText(firstNonEmpty(item.Author, item.Creator)),
			PublishedAt: normalizeTimestamp(item.PubDate),
		})
	}
	return feed
}

type atomDocument struct {
	Title   string      `xml:"title"`
	Author  atomPerson  `xml:"author"`
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	Title     string       `xml:"title"`
	ID        string       `xml:"id"`
	Links     []atomLink   `xml:"link"`
	Summary   string       `xml:"summary"`
	Content   string       `xml:"content"`
	Published string       `xml:"published"`
	Updated   string       `xml:"updated"`
	Authors   []atomPerson `xml:"author"`
}

type atomPerson struct {
	Name string `xml:"name"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
}

func (d atomDocument) feed() *workflow.Feed {
	feedTitle := cleanText(d.Title)
	feedAuthor := cleanText(d.Author.Name)
	feed := &workflow.Feed{Title: feedTitle}
	for _, entry := range d.Entries {
		link := atomEntryLink(entry.Links)
		id := firstNonEmpty(entry.ID, link)
		if id == "" {
			id = fallbackItemID(entry.Title, link, firstNonEmpty(entry.Published, entry.Updated), entry.Summary)
		}
		author := feedAuthor
		if len(entry.Authors) > 0 {
			if name := cleanText(entry.Authors[0].Name); name != "" {
				author = name
			}
		}
		feed.Items = append(feed.Items, workflow.FeedItem{
			ID:          id,
			Title:       cleanText(entry.Title),
			Link:        link,
			Description: cleanText(entry.Summary),
			Content:     cleanText(entry.Content),
			Author:      author,
			PublishedAt: normalizeTimestamp(firstNonEmpty(entry.Published, entry.Updated)),
		})
	}
	return feed
}

func atomEntryLink(links []atomLink) string {
	var fallback string
	for _, link := range links {
		href := cleanText(link.Href)
		if href == "" {
			continue
		}
		rel := cleanText(link.Rel)
		if rel == "" || rel == "alternate" || strings.HasSuffix(rel, "/alternate") {
			return href
		}
		if fallback == "" {
			fallback = href
		}
	}
	return fallback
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

func normalizeTimestamp(raw string) string {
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
