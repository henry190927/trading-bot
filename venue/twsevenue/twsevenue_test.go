package twsevenue

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/henry190927/trading-bot/market"
	"github.com/henry190927/trading-bot/twse"
)

// fakeMarket trades every weekday from listed onward, close = day of month.
type fakeMarket struct {
	mu     sync.Mutex
	listed time.Time
	calls  map[string]int
	err    error
}

func (f *fakeMarket) fetch(_ context.Context, _ string, m time.Time) ([]twse.Bar, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[m.Format("200601")]++
	if f.err != nil {
		return nil, f.err
	}
	var out []twse.Bar
	for d := m; d.Month() == m.Month(); d = d.AddDate(0, 0, 1) {
		if d.Before(f.listed) || d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			continue
		}
		c := float64(d.Day())
		out = append(out, twse.Bar{Date: d, Open: c, High: c + 1, Low: c - 1, Close: c, Shares: 1000})
	}
	return out, nil
}

func (f *fakeMarket) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, v := range f.calls {
		n += v
	}
	return n
}

func newTest(t *testing.T, now time.Time, f *fakeMarket, dir string) *Adapter {
	t.Helper()
	a := New(dir)
	a.minGap = 0
	a.now = func() time.Time { return now }
	a.fetchMonth = f.fetch
	return a
}

func tpe(y int, m time.Month, d, hh, mm int) time.Time {
	return time.Date(y, m, d, hh, mm, 0, 0, twse.Taipei)
}

func TestKlinesWalksBackAndStopsBeforeListing(t *testing.T) {
	f := &fakeMarket{listed: tpe(2026, 9, 1, 0, 0)}
	a := newTest(t, tpe(2026, 12, 14, 15, 0), f, "")
	cs, err := a.Klines(context.Background(), "2330", market.TF1d, 300)
	if err != nil {
		t.Fatal(err)
	}
	// Sep..Dec 14 2026 weekdays: 22 + 22 + 21 + 10 = 75.
	if len(cs) != 75 {
		t.Fatalf("got %d bars, want 75", len(cs))
	}
	if got := cs[0].OpenTime; !got.Equal(tpe(2026, 9, 1, 9, 0)) {
		t.Fatalf("first bar opens %v, want 2026-09-01 09:00 Taipei", got.In(twse.Taipei))
	}
	for i := 1; i < len(cs); i++ {
		if !cs[i].OpenTime.After(cs[i-1].OpenTime) {
			t.Fatalf("not ascending at %d", i)
		}
	}
	// Dec, Nov, Oct, Sep, then Aug + Jul empty → stop. 6 months asked.
	if n := f.total(); n != 6 {
		t.Fatalf("%d month requests, want 6", n)
	}
}

func TestKlinesLimitAndClosedOnly(t *testing.T) {
	f := &fakeMarket{listed: tpe(2020, 1, 1, 0, 0)}
	// Monday 2026-12-14 10:00 — the session is open, today's bar is forming.
	a := newTest(t, tpe(2026, 12, 14, 10, 0), f, "")
	cs, err := a.Klines(context.Background(), "2330", market.TF1d, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 30 {
		t.Fatalf("got %d bars, want 30", len(cs))
	}
	if last := cs[len(cs)-1].OpenTime.In(twse.Taipei); last.Day() != 11 {
		t.Fatalf("last bar %v, want Fri 12-11 (today forming)", last)
	}
	// After the close today's bar is in.
	a.now = func() time.Time { return tpe(2026, 12, 14, 14, 0) }
	a.codes = map[string]*codeCache{} // drop the 10:00 copy of the current month
	cs, _ = a.Klines(context.Background(), "2330", market.TF1d, 30)
	if last := cs[len(cs)-1].OpenTime.In(twse.Taipei); last.Day() != 14 {
		t.Fatalf("after close: last bar %v, want 12-14", last)
	}
}

func TestClosedMonthsComeFromDisk(t *testing.T) {
	dir := t.TempDir()
	f := &fakeMarket{listed: tpe(2020, 1, 1, 0, 0)}
	now := tpe(2026, 12, 14, 15, 0)
	a := newTest(t, now, f, dir)
	if cs, err := a.Klines(context.Background(), "2330", market.TF1d, 100); err != nil || len(cs) != 100 {
		t.Fatalf("first run: %d bars, err %v", len(cs), err)
	}
	first := f.total()
	// A fresh process: closed months are on disk, only December is asked.
	b := newTest(t, now, f, dir)
	cs, err := b.Klines(context.Background(), "2330", market.TF1d, 100)
	if err != nil || len(cs) != 100 {
		t.Fatalf("second run: %d bars, err %v", len(cs), err)
	}
	if got := f.total() - first; got != 1 {
		t.Fatalf("second run made %d requests, want 1 (current month only)", got)
	}
}

func TestBlockedCoolsDown(t *testing.T) {
	f := &fakeMarket{err: twse.ErrBlocked}
	a := newTest(t, tpe(2026, 12, 14, 15, 0), f, "")
	if _, err := a.Klines(context.Background(), "2330", market.TF1d, 10); !errors.Is(err, twse.ErrBlocked) {
		t.Fatalf("err %v, want ErrBlocked", err)
	}
	before := f.total()
	if _, err := a.Klines(context.Background(), "2317", market.TF1d, 10); !errors.Is(err, twse.ErrBlocked) {
		t.Fatalf("err %v, want ErrBlocked during cooldown", err)
	}
	if f.total() != before {
		t.Fatal("asked TWSE during the cooldown")
	}
}

func TestRejectsIntraday(t *testing.T) {
	a := newTest(t, time.Now(), &fakeMarket{}, "")
	if _, err := a.Klines(context.Background(), "2330", market.TF1h, 10); err == nil {
		t.Fatal("1h accepted")
	}
}

func TestKlinesRange(t *testing.T) {
	f := &fakeMarket{listed: tpe(2020, 1, 1, 0, 0)}
	a := newTest(t, tpe(2026, 12, 14, 15, 0), f, "")
	cs, err := a.KlinesRange(context.Background(), "2330", market.TF1d, tpe(2026, 10, 1, 0, 0), tpe(2026, 10, 31, 23, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 22 { // October 2026 weekdays
		t.Fatalf("got %d bars, want 22", len(cs))
	}
}

func TestQuotePrefersNewerCachedBar(t *testing.T) {
	f := &fakeMarket{listed: tpe(2020, 1, 1, 0, 0)}
	a := newTest(t, tpe(2026, 12, 14, 15, 0), f, "")
	// The bulk quote still says Friday 12-11, close 11.
	a.fetchListings = func(context.Context) ([]twse.Listing, error) {
		return []twse.Listing{{Code: "2330", Date: tpe(2026, 12, 11, 0, 0), Close: 11, Change: 1, High: 12, Low: 10}}, nil
	}
	q, ok := a.Quote(context.Background(), "2330")
	if !ok || q.Price != 11 || q.ChangePct != 10 {
		t.Fatalf("bulk only: %+v %v", q, ok)
	}
	before := f.total()
	if _, err := a.Klines(context.Background(), "2330", market.TF1d, 20); err != nil {
		t.Fatal(err)
	}
	// History now holds Monday 12-14 (close 14, prev close 11).
	q, ok = a.Quote(context.Background(), "2330")
	if !ok || q.Price != 14 || q.At.Day() != 14 {
		t.Fatalf("with history: %+v", q)
	}
	if want := 300.0 / 11; math.Abs(q.ChangePct-want) > 1e-9 {
		t.Fatalf("change %v, want %v", q.ChangePct, want)
	}
	if f.total() == before {
		t.Fatal("premise: Klines fetched nothing")
	}
}
