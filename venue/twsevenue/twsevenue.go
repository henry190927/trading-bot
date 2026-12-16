// Package twsevenue is the Taiwan Stock Exchange MarketData adapter: listed
// stocks and ETFs, daily bars only, from TWSE open data (package twse).
//
// The cost to design around is the history source: one stock, one calendar
// month per request, on a host that blocks an IP sending more than about
// three requests in five seconds. So:
//
//   - every request to that host goes through one gate that spaces them
//     minGap apart, and an answer that looks like a block stops all requests
//     for blockCooldown;
//   - a month that has fully ended never changes, so it is fetched once and
//     kept on disk; only the current month is re-asked, at most every
//     curTTL;
//   - one stock is filled by one caller at a time (the chart's poll, the
//     data load and the ticker strip would otherwise fetch the same months
//     in parallel).
//
// The first view of a stock therefore costs about 1.7s per month of history
// (≈ 25s for the engine's 300 bars); every later view costs at most one
// request.
package twsevenue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/henry190927/trading-bot/market"
	"github.com/henry190927/trading-bot/twse"
	"github.com/henry190927/trading-bot/venue"
)

// Name is this venue's ID prefix.
const Name = "twse"

const (
	defaultMinGap = 1700 * time.Millisecond
	blockCooldown = 10 * time.Minute
	curTTL        = 10 * time.Minute
	listingsTTL   = 30 * time.Minute
	maxCodes      = 64 // in-memory month cache, least recently used stocks dropped
	// maxEmptyRun ends a backward walk: this many months in a row with no
	// trading means the stock was not listed yet.
	maxEmptyRun = 2
)

// Adapter implements venue.MarketData.
type Adapter struct {
	hc     *http.Client
	dir    string // closed-month disk cache; "" = memory only
	minGap time.Duration
	now    func() time.Time

	// fetch hooks, replaced in tests
	fetchMonth    func(ctx context.Context, code string, month time.Time) ([]twse.Bar, error)
	fetchListings func(ctx context.Context) ([]twse.Listing, error)

	gate         sync.Mutex // held while waiting for a request slot
	lastReq      time.Time
	blockedUntil time.Time

	mu    sync.Mutex
	codes map[string]*codeCache

	lmu        sync.Mutex
	listings   map[string]twse.Listing
	listingsAt time.Time
}

type codeCache struct {
	fill     sync.Mutex // one filler per stock
	lastUsed time.Time
	months   map[string]monthEntry // "200611" → bars
}

type monthEntry struct {
	bars      []twse.Bar
	fetchedAt time.Time
	final     bool // the month had ended when fetched
}

// New returns an adapter. cacheDir may be "" (no disk cache).
func New(cacheDir string) *Adapter {
	hc := &http.Client{Timeout: 15 * time.Second}
	a := &Adapter{
		hc:     hc,
		dir:    cacheDir,
		minGap: defaultMinGap,
		now:    time.Now,
		codes:  map[string]*codeCache{},
	}
	a.fetchMonth = func(ctx context.Context, code string, m time.Time) ([]twse.Bar, error) {
		return twse.FetchMonth(ctx, a.hc, code, m)
	}
	a.fetchListings = func(ctx context.Context) ([]twse.Listing, error) {
		return twse.FetchListings(ctx, a.hc)
	}
	return a
}

func (a *Adapter) Venue() string { return Name }

// Timeframes: daily only. Free TWSE data has no intraday bars.
func (a *Adapter) Timeframes() []market.Timeframe { return []market.Timeframe{market.TF1d} }

// Session is the regular trading session.
var Session = &venue.Session{TZ: "Asia/Taipei", Open: twse.SessionOpenHM, Close: twse.SessionCloseHM}

// Instruments lists every stock and ETF in the last trading day's bulk quote.
func (a *Adapter) Instruments(ctx context.Context) ([]venue.Instrument, error) {
	ls, err := a.refreshListings(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]venue.Instrument, 0, len(ls))
	for _, l := range ls {
		out = append(out, venue.Instrument{
			ID:             venue.MakeID(Name, l.Code),
			Venue:          Name,
			Code:           strings.ToUpper(l.Code),
			Display:        strings.TrimSpace(l.Code + " " + l.Name),
			Asset:          l.Name,
			Class:          venue.ClassTWStock,
			Quote:          "TWD",
			PricePrecision: 2,
			Session:        Session,
		})
	}
	return out, nil
}

func (a *Adapter) refreshListings(ctx context.Context) ([]twse.Listing, error) {
	ls, err := a.fetchListings(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[string]twse.Listing, len(ls))
	for _, l := range ls {
		m[strings.ToUpper(l.Code)] = l
	}
	a.lmu.Lock()
	a.listings, a.listingsAt = m, a.now()
	a.lmu.Unlock()
	return ls, nil
}

// LastDay is the stock's row in the latest bulk quote — the ticker strip's
// price. The bulk set is re-read at most every listingsTTL; on a failed
// re-read the previous one is kept.
func (a *Adapter) LastDay(ctx context.Context, code string) (twse.Listing, bool) {
	a.lmu.Lock()
	stale := a.listings == nil || a.now().Sub(a.listingsAt) > listingsTTL
	a.lmu.Unlock()
	if stale {
		_, _ = a.refreshListings(ctx) // best effort; the old snapshot stays on failure
	}
	a.lmu.Lock()
	defer a.lmu.Unlock()
	l, ok := a.listings[strings.ToUpper(code)]
	return l, ok
}

// Quote implements venue.Quoter from the last trading day's bulk quote.
//
// The bulk set (openapi) is published the next morning, while the per-month
// history has a day's bar soon after the close. When this stock's history is
// cached with a newer bar, that bar wins, so the ticker strip never shows an
// older close than the chart beside it. Reads the cache only — never asks
// TWSE's rate-limited host for a quote.
func (a *Adapter) Quote(ctx context.Context, code string) (venue.Quote, bool) {
	l, ok := a.LastDay(ctx, code)
	var q venue.Quote
	if ok && l.Close > 0 {
		q = venue.Quote{Price: l.Close, High: l.High, Low: l.Low, At: l.Date}
		if prev := l.Close - l.Change; prev > 0 {
			q.ChangePct = l.Change / prev * 100
		}
	}
	if last, prev, ok := a.cachedTail(code); ok && last.Date.After(q.At) {
		q = venue.Quote{Price: last.Close, High: last.High, Low: last.Low, At: last.Date}
		if prev.Close > 0 {
			q.ChangePct = (last.Close - prev.Close) / prev.Close * 100
		}
	}
	return q, q.Price > 0
}

// cachedTail is the newest closed bar in memory and the one before it.
func (a *Adapter) cachedTail(code string) (last, prev twse.Bar, ok bool) {
	a.mu.Lock()
	cc := a.codes[strings.ToUpper(code)]
	var chunks [][]twse.Bar
	if cc != nil {
		cur := monthStart(a.now())
		for i := 0; i < 2; i++ { // newest first, as toCandles expects
			if e, hit := cc.months[cur.AddDate(0, -i, 0).Format("200601")]; hit {
				chunks = append(chunks, e.bars)
			}
		}
	}
	a.mu.Unlock()
	cs := a.toCandles(chunks)
	if len(cs) < 2 {
		return last, prev, false
	}
	toBar := func(c market.Candle) twse.Bar {
		t := c.OpenTime.In(twse.Taipei)
		return twse.Bar{Date: time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, twse.Taipei),
			Open: c.Open, High: c.High, Low: c.Low, Close: c.Close}
	}
	return toBar(cs[len(cs)-1]), toBar(cs[len(cs)-2]), true
}

// Klines returns the last `limit` CLOSED daily bars, oldest first.
func (a *Adapter) Klines(ctx context.Context, code string, tf market.Timeframe, limit int) ([]market.Candle, error) {
	if tf != market.TF1d {
		return nil, fmt.Errorf("twse serves 1d only, not %s", tf)
	}
	if limit <= 0 {
		limit = 300
	}
	cc := a.cacheFor(code)
	cc.fill.Lock()
	defer cc.fill.Unlock()

	cur := monthStart(a.now())
	today := startOfDay(a.now())
	// ~21 trading days a month; the extra months cover holidays and the
	// current month being partial.
	maxMonths := limit/18 + 3
	var chunks [][]twse.Bar
	n, emptyRun := 0, 0
	for i := 0; i < maxMonths && n < limit; i++ {
		m := cur.AddDate(0, -i, 0)
		bars, err := a.month(ctx, cc, code, m)
		if err != nil {
			if n > 0 {
				break // serve what is cached rather than nothing
			}
			return nil, err
		}
		if len(bars) == 0 {
			if i > 0 {
				emptyRun++
				if emptyRun >= maxEmptyRun {
					break
				}
			}
			continue
		}
		emptyRun = 0
		chunks = append(chunks, bars)
		for _, b := range bars {
			if !b.Date.After(today) {
				n++
			}
		}
	}
	out := a.toCandles(chunks)
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

// KlinesRange returns closed daily bars whose open falls in [start, end],
// oldest first — the chart's lazy-load of older history.
func (a *Adapter) KlinesRange(ctx context.Context, code string, tf market.Timeframe, start, end time.Time) ([]market.Candle, error) {
	if tf != market.TF1d {
		return nil, fmt.Errorf("twse serves 1d only, not %s", tf)
	}
	cc := a.cacheFor(code)
	cc.fill.Lock()
	defer cc.fill.Unlock()

	first := monthStart(start)
	var chunks [][]twse.Bar
	emptyRun := 0
	for m, i := monthStart(end), 0; !m.Before(first) && i < 36; m, i = m.AddDate(0, -1, 0), i+1 {
		bars, err := a.month(ctx, cc, code, m)
		if err != nil {
			if len(chunks) > 0 {
				break
			}
			return nil, err
		}
		if len(bars) == 0 {
			emptyRun++
			if emptyRun >= maxEmptyRun && len(chunks) > 0 {
				break
			}
			continue
		}
		emptyRun = 0
		chunks = append(chunks, bars)
	}
	all := a.toCandles(chunks)
	out := all[:0]
	for _, c := range all {
		if !c.OpenTime.Before(start) && !c.OpenTime.After(end) {
			out = append(out, c)
		}
	}
	return out, nil
}

// toCandles flattens newest-month-first chunks into ascending candles and
// drops a bar for today while the session is still open.
//
// A daily bar opens at 09:00 Asia/Taipei (01:00 UTC), so it sits on the same
// calendar date in UTC and in UTC+8.
func (a *Adapter) toCandles(chunks [][]twse.Bar) []market.Candle {
	var bars []twse.Bar
	for i := len(chunks) - 1; i >= 0; i-- {
		bars = append(bars, chunks[i]...)
	}
	sort.SliceStable(bars, func(i, j int) bool { return bars[i].Date.Before(bars[j].Date) })
	now := a.now().In(twse.Taipei)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, twse.Taipei)
	closeAt := today.Add(13*time.Hour + 30*time.Minute)
	out := make([]market.Candle, 0, len(bars))
	var last time.Time
	for _, b := range bars {
		d := time.Date(b.Date.Year(), b.Date.Month(), b.Date.Day(), 0, 0, 0, 0, twse.Taipei)
		if d.Equal(last) {
			continue // duplicate row
		}
		if d.Equal(today) && now.Before(closeAt) {
			continue // forming
		}
		if d.After(today) {
			continue
		}
		last = d
		out = append(out, market.Candle{
			OpenTime:    d.Add(9 * time.Hour).UTC(),
			CloseTime:   d.Add(13*time.Hour + 30*time.Minute).UTC(),
			Open:        b.Open,
			High:        b.High,
			Low:         b.Low,
			Close:       b.Close,
			Volume:      b.Shares,
			QuoteVolume: b.Value,
		})
	}
	return out
}

// month returns one calendar month for code from memory, disk or TWSE.
// The caller holds cc.fill.
func (a *Adapter) month(ctx context.Context, cc *codeCache, code string, m time.Time) ([]twse.Bar, error) {
	key := m.Format("200601")
	now := a.now()
	a.mu.Lock()
	e, ok := cc.months[key]
	a.mu.Unlock()
	if ok && (e.final || now.Sub(e.fetchedAt) < curTTL) {
		return e.bars, nil
	}
	final := !m.AddDate(0, 1, 0).After(startOfDay(now))
	if final && !ok {
		if bars, ok := a.readDisk(code, key); ok {
			a.store(cc, key, monthEntry{bars: bars, fetchedAt: now, final: true})
			return bars, nil
		}
	}
	if err := a.wait(ctx); err != nil {
		return nil, err
	}
	bars, err := a.fetchMonth(ctx, code, m)
	if err != nil {
		if errors.Is(err, twse.ErrBlocked) {
			a.gate.Lock()
			a.blockedUntil = a.now().Add(blockCooldown)
			a.gate.Unlock()
		}
		if ok {
			return e.bars, nil // the stale current month beats an error
		}
		return nil, err
	}
	a.store(cc, key, monthEntry{bars: bars, fetchedAt: a.now(), final: final})
	if final {
		a.writeDisk(code, key, bars)
	}
	return bars, nil
}

func (a *Adapter) store(cc *codeCache, key string, e monthEntry) {
	a.mu.Lock()
	cc.months[key] = e
	a.mu.Unlock()
}

// wait takes the next request slot on the TWSE web host.
func (a *Adapter) wait(ctx context.Context) error {
	a.gate.Lock()
	defer a.gate.Unlock()
	now := a.now()
	if now.Before(a.blockedUntil) {
		return fmt.Errorf("%w: cooling down until %s", twse.ErrBlocked, a.blockedUntil.In(twse.Taipei).Format("15:04"))
	}
	if d := a.lastReq.Add(a.minGap).Sub(now); d > 0 {
		t := time.NewTimer(d)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
	a.lastReq = a.now()
	return nil
}

// cacheFor returns the stock's cache, evicting the least recently used stock
// when there are too many.
func (a *Adapter) cacheFor(code string) *codeCache {
	code = strings.ToUpper(code)
	a.mu.Lock()
	defer a.mu.Unlock()
	cc, ok := a.codes[code]
	if !ok {
		if len(a.codes) >= maxCodes {
			var oldest string
			var at time.Time
			for k, v := range a.codes {
				if oldest == "" || v.lastUsed.Before(at) {
					oldest, at = k, v.lastUsed
				}
			}
			delete(a.codes, oldest)
		}
		cc = &codeCache{months: map[string]monthEntry{}}
		a.codes[code] = cc
	}
	cc.lastUsed = a.now()
	return cc
}

func (a *Adapter) diskPath(code, key string) string {
	return filepath.Join(a.dir, strings.ToUpper(code), key+".json")
}

func (a *Adapter) readDisk(code, key string) ([]twse.Bar, bool) {
	if a.dir == "" {
		return nil, false
	}
	b, err := os.ReadFile(a.diskPath(code, key))
	if err != nil {
		return nil, false
	}
	var bars []twse.Bar
	if json.Unmarshal(b, &bars) != nil {
		return nil, false
	}
	return bars, true
}

// writeDisk is best effort: a failed write only costs a refetch later.
func (a *Adapter) writeDisk(code, key string, bars []twse.Bar) {
	if a.dir == "" {
		return
	}
	if bars == nil {
		bars = []twse.Bar{} // "no trading that month" is a result worth keeping
	}
	p := a.diskPath(code, key)
	if os.MkdirAll(filepath.Dir(p), 0o755) != nil {
		return
	}
	b, err := json.Marshal(bars)
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0o644) != nil {
		return
	}
	if os.Rename(tmp, p) != nil {
		_ = os.Remove(tmp)
	}
}

func monthStart(t time.Time) time.Time {
	t = t.In(twse.Taipei)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, twse.Taipei)
}

func startOfDay(t time.Time) time.Time {
	t = t.In(twse.Taipei)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, twse.Taipei)
}
