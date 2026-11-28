package stratfit

import (
	"context"
	"errors"
	"math/rand"
	"testing"
	"time"

	"github.com/henry190927/trading-bot/backtest"
	"github.com/henry190927/trading-bot/bingx"
	"github.com/henry190927/trading-bot/market"
)

var end = time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)

// testPlan is DefaultPlan shrunk so a test run takes a second, not twenty.
var testPlan = Plan{Windows: []int{15, 22, 30}, BucketDays: 10, BucketOffsets: []int{0, 10, 20}}

// walk is n hourly bars ending at `end`, a seeded random walk with enough
// swing for the engine to fire.
func walk(n int, seed int64) []market.Candle {
	r := rand.New(rand.NewSource(seed))
	cs := make([]market.Candle, n)
	px := 100.0
	for i := range cs {
		o := px
		px *= 1 + (r.Float64()-0.5)*0.03
		hi, lo := o, px
		if px > o {
			hi, lo = px, o
		}
		ot := end.Add(-time.Duration(n-i) * time.Hour)
		cs[i] = market.Candle{OpenTime: ot, CloseTime: ot.Add(time.Hour - time.Millisecond),
			Open: o, High: hi * (1 + r.Float64()*0.006), Low: lo * (1 - r.Float64()*0.006), Close: px,
			Volume: 50 + r.Float64()*100}
	}
	return cs
}

type fakeSrc struct {
	cs       []market.Candle
	gotStart time.Time
	calls    int
	failN    int   // fail the first failN KlinesRange calls with failErr
	failErr  error // nil = the rate-limit error
}

var errRateLimit = errors.New("bingx KlinesRange: api code 100410: 请稍后重试")

func (f *fakeSrc) KlinesRange(_ context.Context, _ market.Symbol, _ market.Timeframe, start, end time.Time) ([]market.Candle, error) {
	f.calls++
	f.gotStart = start
	if f.calls <= f.failN {
		if f.failErr != nil {
			return nil, f.failErr
		}
		return nil, errRateLimit
	}
	return slice(f.cs, start, end), nil
}
func (f *fakeSrc) FundingRateHistory(context.Context, market.Symbol, int) ([]bingx.FundingPoint, error) {
	return nil, nil
}

// One fetch covers the longest span, and every period is scored on exactly
// the bars a separate fetch of that range would return — so each window's
// numbers equal a direct backtest.Run over that range, which is what
// cmd/backtest -days N does.
func TestRunMatchesDirectBacktest(t *testing.T) {
	src := &fakeSrc{cs: walk(31*24, 3)}
	var ticks []int
	rep, err := run(context.Background(), src, "BTC-USDT", "1h", end, testPlan, func(d, total int) {
		if total != testPlan.Steps() {
			t.Fatalf("total %d != Steps %d", total, testPlan.Steps())
		}
		ticks = append(ticks, d)
	})
	if err != nil {
		t.Fatal(err)
	}
	if src.calls != 1 || !src.gotStart.Equal(end.AddDate(0, 0, -30)) {
		t.Fatalf("fetch: %d calls from %v, want 1 from 30d back", src.calls, src.gotStart)
	}
	if len(ticks) != testPlan.Steps() || ticks[len(ticks)-1] != testPlan.Steps() {
		t.Fatalf("progress ticks %v, want 1..%d", ticks, testPlan.Steps())
	}
	if len(rep.Strategies) != len(Strategies) {
		t.Fatalf("%d strategies", len(rep.Strategies))
	}
	anyTrades := false
	for si, sr := range rep.Strategies {
		for _, p := range sr.Windows {
			cs := slice(src.cs, end.AddDate(0, 0, -p.Days), end)
			want := backtest.Run("BTC-USDT", "1h", cs, nil, Threshold, MaxHold,
				backtest.Options{FeeBpsRoundTrip: FeeBps, Strategy: Strategies[si].Force})
			if p.NetR != want.TotalR || p.Bars != len(cs) {
				t.Errorf("%s %dd: netR %v bars %d, direct run %v bars %d", sr.Key, p.Days, p.NetR, p.Bars, want.TotalR, len(cs))
			}
			anyTrades = anyTrades || p.Trades > 0
		}
		if len(sr.Buckets) != len(testPlan.BucketOffsets) || sr.Verdict == "" {
			t.Errorf("%s: %d buckets, verdict %q", sr.Key, len(sr.Buckets), sr.Verdict)
		}
	}
	if !anyTrades {
		t.Fatal("walk produced no trades; the comparison is vacuous")
	}
	// The two strategies must not be the same run under two names.
	a, b := rep.Strategies[0].Windows, rep.Strategies[1].Windows
	if a[2].NetR == b[2].NetR && a[2].Trades == b[2].Trades {
		t.Errorf("mr and sm identical on the longest window (%+v) — Strategy is not reaching the engine", a[2])
	}
}

// A listing younger than the windows: the periods it cannot fill are not
// run, and the gate says UNDECIDED (missing data), never FAIL (a loss).
func TestYoungListingIsUndecided(t *testing.T) {
	src := &fakeSrc{cs: walk(18*24, 5)} // 18 days: only the 15d window and two buckets fit
	rep, err := run(context.Background(), src, "NEW-USDT", "1h", end, testPlan, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, sr := range rep.Strategies {
		for _, p := range sr.Windows {
			if (p.Bars != 0) != (p.Days == 15) {
				t.Errorf("%s %dd: bars %d on an 18-day listing (only 15d should run)", sr.Key, p.Days, p.Bars)
			}
		}
		if sr.Verdict != "UNDECIDED" {
			t.Errorf("%s: verdict %s, want UNDECIDED", sr.Key, sr.Verdict)
		}
	}
}

func TestUnsupportedTF(t *testing.T) {
	if _, err := Run(context.Background(), &fakeSrc{}, "BTC-USDT", "15m", end, nil); err == nil {
		t.Fatal("15m accepted")
	}
}

// slice is KlinesRange's inclusive [start, end] on OpenTime.
func TestSliceInclusive(t *testing.T) {
	cs := walk(10, 1)
	got := slice(cs, cs[2].OpenTime, cs[5].OpenTime)
	if len(got) != 4 || !got[0].OpenTime.Equal(cs[2].OpenTime) || !got[3].OpenTime.Equal(cs[5].OpenTime) {
		t.Fatalf("got %d bars", len(got))
	}
}

// The rate limit is retried; any other error is not.
func TestFetchRetriesRateLimitOnly(t *testing.T) {
	old := retryWait
	retryWait = func(int) time.Duration { return time.Millisecond }
	t.Cleanup(func() { retryWait = old })

	src := &fakeSrc{cs: walk(31*24, 3), failN: 2}
	if _, err := run(context.Background(), src, "BTC-USDT", "1h", end, testPlan, nil); err != nil || src.calls != 3 {
		t.Fatalf("two 100410s then ok: err %v after %d calls", err, src.calls)
	}
	src = &fakeSrc{cs: walk(31*24, 3), failN: maxAttempts}
	if _, err := run(context.Background(), src, "BTC-USDT", "1h", end, testPlan, nil); err == nil || src.calls != maxAttempts {
		t.Fatalf("always limited: err %v after %d calls, want error after %d", err, src.calls, maxAttempts)
	}
	src = &fakeSrc{cs: walk(31*24, 3), failN: 1, failErr: errors.New("api code 100400: bad symbol")}
	if _, err := run(context.Background(), src, "BTC-USDT", "1h", end, testPlan, nil); err == nil || src.calls != 1 {
		t.Fatalf("other error: err %v after %d calls, want 1 call", err, src.calls)
	}
}
