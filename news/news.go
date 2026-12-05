// Package news reads crypto-media RSS headlines for the copilot's
// get_crypto_news tool.
//
// It exists because every other copilot tool reads this system's own state
// (candles, the engine, the journal, the curated macro calendar), so a
// question like "what news moved BTC this week" had no source at all and the
// model answered by restating the engine's verdict. Headlines are the cheap,
// deterministic half of that answer: no LLM call, no API key, one cached
// fetch per feed every few minutes.
//
// Everything here is untrusted external text. The tool labels it as data, and
// summaries are stripped to plain text and truncated.
package news

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Feed is one RSS source.
type Feed struct {
	Name string
	URL  string
}

// DefaultFeeds are the sources checked reachable from the VPS on 2026-12-05.
// CoinDesk is left out on purpose: its RSS URL serves an HTML bot wall to a
// non-browser client.
var DefaultFeeds = []Feed{
	{Name: "Cointelegraph", URL: "https://cointelegraph.com/rss"},
	{Name: "Decrypt", URL: "https://decrypt.co/feed"},
	{Name: "The Block", URL: "https://www.theblock.co/rss.xml"},
}

// Item is one headline.
type Item struct {
	Title     string
	Source    string
	Link      string
	Summary   string // plain text, truncated
	Published time.Time
}

const (
	// DefaultTTL bounds how stale a cached headline list may be. Headlines
	// move in minutes, not seconds, and the copilot is asked a few times a day.
	DefaultTTL = 10 * time.Minute
	// maxFeedBytes caps one feed's body; real feeds are 30-60 KB.
	maxFeedBytes = 2 << 20
	// summaryChars caps one item's summary in runes.
	summaryChars = 220
)

// Client fetches and caches the feeds. The zero value is not usable; call New.
type Client struct {
	HTTP  *http.Client
	Feeds []Feed
	TTL   time.Duration
	Now   func() time.Time

	mu      sync.Mutex
	items   []Item
	failed  []string
	fetched time.Time
}

// New returns a client over feeds (nil = DefaultFeeds).
func New(feeds []Feed) *Client {
	if feeds == nil {
		feeds = DefaultFeeds
	}
	return &Client{
		HTTP:  &http.Client{Timeout: 8 * time.Second},
		Feeds: feeds,
		TTL:   DefaultTTL,
		Now:   time.Now,
	}
}

// Recent returns every cached headline, newest first, and the names of the
// feeds that failed on the last fetch. It errors only when every feed failed:
// two sources out of three is still an answer.
func (c *Client) Recent(ctx context.Context) ([]Item, []string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.Now()
	if !c.fetched.IsZero() && now.Sub(c.fetched) < c.TTL {
		return append([]Item(nil), c.items...), append([]string(nil), c.failed...), nil
	}

	type result struct {
		feed  Feed
		items []Item
		err   error
	}
	results := make([]result, len(c.Feeds))
	var wg sync.WaitGroup
	for i, f := range c.Feeds {
		wg.Add(1)
		go func(i int, f Feed) {
			defer wg.Done()
			items, err := c.fetch(ctx, f)
			results[i] = result{feed: f, items: items, err: err}
		}(i, f)
	}
	wg.Wait()

	var all []Item
	var failed []string
	for _, r := range results {
		if r.err != nil {
			failed = append(failed, r.feed.Name)
			continue
		}
		all = append(all, r.items...)
	}
	if len(failed) == len(c.Feeds) {
		// Keep the previous list (if any) but do not refresh its timestamp,
		// so the next call retries instead of serving a dead cache for TTL.
		return nil, failed, errors.New("news: every feed failed")
	}
	all = dedupe(all)
	sort.SliceStable(all, func(i, j int) bool { return all[i].Published.After(all[j].Published) })
	c.items, c.failed, c.fetched = all, failed, now
	return append([]Item(nil), all...), append([]string(nil), failed...), nil
}

func (c *Client) fetch(ctx context.Context, f Feed) ([]Item, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return nil, err
	}
	// A generic client name: no user or project detail leaves the host.
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; rss-reader)")
	req.Header.Set("Accept", "application/rss+xml, application/xml;q=0.9, */*;q=0.5")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", f.Name, resp.StatusCode)
	}
	return Parse(io.LimitReader(resp.Body, maxFeedBytes), f.Name)
}

type rssDoc struct {
	Items []struct {
		Title       string `xml:"title"`
		Link        string `xml:"link"`
		Description string `xml:"description"`
		PubDate     string `xml:"pubDate"`
	} `xml:"channel>item"`
}

// Parse reads an RSS 2.0 document. Items with no title or no parseable date
// are dropped: an undated headline cannot be placed against a price move.
func Parse(r io.Reader, source string) ([]Item, error) {
	dec := xml.NewDecoder(r)
	// Feeds declare utf-8 in assorted spellings; the bytes are UTF-8 either
	// way and encoding/xml refuses any declared charset it does not know.
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	var doc rssDoc
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%s: not an RSS feed: %w", source, err)
	}
	out := make([]Item, 0, len(doc.Items))
	for _, it := range doc.Items {
		title := strings.TrimSpace(html.UnescapeString(it.Title))
		at, ok := parseDate(it.PubDate)
		if title == "" || !ok {
			continue
		}
		out = append(out, Item{
			Title:     title,
			Source:    source,
			Link:      strings.TrimSpace(it.Link),
			Summary:   truncate(plainText(it.Description), summaryChars),
			Published: at,
		})
	}
	return out, nil
}

var dateLayouts = []string{
	time.RFC1123Z,
	time.RFC1123,
	"Mon, 2 Jan 2006 15:04:05 -0700",
	"Mon, 2 Jan 2006 15:04:05 MST",
	time.RFC3339,
}

func parseDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

var (
	tagRe   = regexp.MustCompile(`(?s)<[^>]*>`)
	spaceRe = regexp.MustCompile(`\s+`)
)

// plainText drops markup and collapses whitespace. Feeds put an <img> and
// inline styles ahead of the actual summary.
func plainText(s string) string {
	s = tagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}

// dedupe drops repeated titles (the same wire story on two sites), keeping
// the first seen.
func dedupe(items []Item) []Item {
	seen := map[string]bool{}
	out := items[:0:0]
	for _, it := range items {
		k := strings.ToLower(it.Title)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, it)
	}
	return out
}

// Filter returns items published at or after since whose title or summary
// contains any of query's terms (split on spaces and commas,
// case-insensitive), newest first, at most limit. An empty query matches all.
func Filter(items []Item, query string, since time.Time, limit int) []Item {
	terms := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool { return r == ' ' || r == ',' || r == '，' })
	var out []Item
	for _, it := range items {
		if it.Published.Before(since) {
			continue
		}
		if len(terms) > 0 {
			hay := strings.ToLower(it.Title + " " + it.Summary)
			hit := false
			for _, t := range terms {
				if strings.Contains(hay, t) {
					hit = true
					break
				}
			}
			if !hit {
				continue
			}
		}
		out = append(out, it)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}
