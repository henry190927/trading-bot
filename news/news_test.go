package news

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Shaped like the real feeds on 2026-12-05: Cointelegraph wraps an <img> and
// inline styles around the summary inside CDATA; Decrypt sends plain text;
// one item has no date and must be dropped.
const feedA = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>A</title>
<item><title>Binance announces post-quantum upgrade for blockchain security</title>
<link>https://a.example/1</link>
<description><![CDATA[<p style="float:right;"><img src="x.jpg"></p><p>Binance said it will move to quantum-resistant signatures &amp; keys.</p>]]></description>
<pubDate>Sat, 05 Dec 2026 14:23:00 +0000</pubDate></item>
<item><title>Undated item</title><description>no date</description></item>
<item><title>Bitcoin slides below $42K</title><link>https://a.example/2</link>
<description>BTC fell 6% overnight.</description>
<pubDate>Fri, 04 Dec 2026 22:06:02 +0000</pubDate></item>
</channel></rss>`

const feedB = `<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0"><channel>
<item><title>Bitcoin slides below $42K</title><description>duplicate wire story</description>
<pubDate>Fri, 04 Dec 2026 23:00:00 +0000</pubDate></item>
<item><title>ETF flows turn negative</title><description>Outflows for a third day.</description>
<pubDate>Thu, 3 Dec 2026 09:00:00 GMT</pubDate></item>
</channel></rss>`

func TestParse(t *testing.T) {
	items, err := Parse(strings.NewReader(feedA), "A")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2 (undated dropped): %+v", len(items), items)
	}
	q := items[0]
	if q.Summary != "Binance said it will move to quantum-resistant signatures & keys." {
		t.Errorf("summary not reduced to plain text: %q", q.Summary)
	}
	if want := time.Date(2026, 12, 5, 14, 23, 0, 0, time.UTC); !q.Published.Equal(want) || q.Source != "A" {
		t.Errorf("item = %+v", q)
	}
	if _, err := Parse(strings.NewReader("<!DOCTYPE html><html><head>"), "CoinDesk"); err == nil {
		t.Error("an HTML bot wall parsed as a feed")
	}
}

func TestFilter(t *testing.T) {
	a, _ := Parse(strings.NewReader(feedA), "A")
	b, _ := Parse(strings.NewReader(feedB), "B")
	all := dedupe(append(a, b...))
	if len(all) != 3 {
		t.Fatalf("dedupe kept %d, want 3", len(all))
	}
	since := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	if got := Filter(all, "QUANTUM", since, 10); len(got) != 1 || !strings.Contains(got[0].Title, "post-quantum") {
		t.Errorf("case-insensitive title match: %+v", got)
	}
	if got := Filter(all, "etf, quantum", time.Time{}, 10); len(got) != 2 {
		t.Errorf("any-term match: got %d, want 2", len(got))
	}
	if got := Filter(all, "etf", since, 10); len(got) != 0 {
		t.Errorf("ETF item is before the window: %+v", got)
	}
	if got := Filter(all, "", time.Time{}, 1); len(got) != 1 {
		t.Errorf("limit: got %d", len(got))
	}
}

func TestRecentPartialFailureCacheAndTotalFailure(t *testing.T) {
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/a", func(w http.ResponseWriter, _ *http.Request) { hits.Add(1); _, _ = w.Write([]byte(feedA)) })
	mux.HandleFunc("/b", func(w http.ResponseWriter, _ *http.Request) { hits.Add(1); _, _ = w.Write([]byte(feedB)) })
	mux.HandleFunc("/down", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	now := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)
	c := New([]Feed{{"A", srv.URL + "/a"}, {"B", srv.URL + "/b"}, {"Down", srv.URL + "/down"}})
	c.Now = func() time.Time { return now }

	items, failed, err := c.Recent(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 1 || failed[0] != "Down" {
		t.Errorf("failed = %v, want [Down]", failed)
	}
	if len(items) != 3 || !strings.Contains(items[0].Title, "post-quantum") {
		t.Errorf("want 3 deduped items newest first: %+v", items)
	}

	// Inside the TTL: served from cache, no new fetch.
	before := hits.Load()
	now = now.Add(5 * time.Minute)
	if _, _, err := c.Recent(context.Background()); err != nil || hits.Load() != before {
		t.Errorf("refetched inside TTL (hits %d → %d, err %v)", before, hits.Load(), err)
	}
	now = now.Add(DefaultTTL)
	if _, _, _ = c.Recent(context.Background()); hits.Load() == before {
		t.Error("did not refetch after TTL")
	}

	dead := New([]Feed{{"Down", srv.URL + "/down"}})
	if _, failed, err := dead.Recent(context.Background()); err == nil || len(failed) != 1 {
		t.Errorf("every feed down: err=%v failed=%v, want an error", err, failed)
	}
}
