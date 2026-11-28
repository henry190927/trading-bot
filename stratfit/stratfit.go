// Package stratfit answers "which strategy has an edge on this symbol, and
// on how many trades?" for the /chart strategy-fit panel (symbol catalog P3,
// docs/symbol_catalog_design.md §8).
//
// It is cmd/backtest with its defaults, run in-process: the same
// backtest.Run, threshold 3, 24-bar timeout, 6bp round trip, funding history
// on, no MTF bias. One fetch of the longest window is sliced into the others,
// which is exactly what separate fetches would return because
// bingx.KlinesRange keeps the bars whose OpenTime falls in [start, end].
//
// Each strategy is scored on the practiced nested windows (60/90/120d) and on
// four DISJOINT 30-day buckets, then judged by shipgate on absolute grounds —
// there is no baseline arm, which is right for "does anything work here" and
// would be wrong for "is this variant better". A PASS is information only:
// nothing here, or in the panel, adds a symbol to the tradable list.
package stratfit

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/henry190927/trading-bot/backtest"
	"github.com/henry190927/trading-bot/bingx"
	"github.com/henry190927/trading-bot/market"
	"github.com/henry190927/trading-bot/shipgate"
	"github.com/henry190927/trading-bot/signal"
)

// cmd/backtest's defaults. Changing one here without changing it there breaks
// the panel's promise that its numbers match the CLI.
const (
	Threshold = 3
	MaxHold   = 24
	FeeBps    = 6.0
	// minBars is cmd/backtest's skip rule: under 200 bars it prints nothing.
	minBars = 200
)

// Plan is which periods a run scores. Windows are the nested windows,
// longest last. Buckets are disjoint BucketDays-long periods, given by how
// many days before the end each one ends.
type Plan struct {
	Windows       []int
	BucketDays    int
	BucketOffsets []int
}

// DefaultPlan is the practiced 60/90/120d plus four disjoint 30-day buckets.
var DefaultPlan = Plan{Windows: []int{60, 90, 120}, BucketDays: 30, BucketOffsets: []int{0, 30, 60, 90}}

func (p Plan) span() int {
	n := p.Windows[len(p.Windows)-1]
	if b := p.BucketOffsets[len(p.BucketOffsets)-1] + p.BucketDays; b > n {
		n = b
	}
	return n
}

// Steps is how many progress ticks a run reports: one for the fetch, then one
// per (strategy, period).
func (p Plan) Steps() int { return 1 + len(Strategies)*(len(p.Windows)+len(p.BucketOffsets)) }

// Timeframes the panel runs. Both strategies were developed and gated on
// these; below 1h the engine's per-bar cost over a 120-day history is too
// slow for a click-to-run panel (the engine re-reads the whole history each
// bar), and above 4h a 60-day window holds too few bars to warm up.
var Timeframes = []market.Timeframe{"1h", "2h", "4h"}

// Strategy is one engine strategy the panel scores.
type Strategy struct {
	Key   string
	Name  string
	Force signal.StrategyKind
}

// Strategies: the two the engine can run per call. The other live rules
// (sweep-reject, htf-snr, range, htf-trend) have their own harnesses under
// cmd/ and are not in the panel yet.
var Strategies = []Strategy{
	{Key: "mr", Name: "Mean reversion (engine)", Force: signal.StrategyMR},
	{Key: "sm", Name: "StructMomentum", Force: signal.StrategyStructMomentum},
}

// Source is the slice of bingx.Client the runner needs; a fake in tests.
type Source interface {
	KlinesRange(ctx context.Context, sym market.Symbol, tf market.Timeframe, start, end time.Time) ([]market.Candle, error)
	FundingRateHistory(ctx context.Context, sym market.Symbol, limit int) ([]bingx.FundingPoint, error)
}

// Period is one window's or bucket's result.
type Period struct {
	Days   int     `json:"days"`   // window length; for a bucket, its end offset in days
	NetR   float64 `json:"net_r"`  // after fees
	Trades int     `json:"trades"` // filled trades: what the gate and R/trade use
	// Signals is every setup the engine took, unfilled limits included —
	// the number cmd/backtest prints as "n=… sig, … filled".
	Signals   int     `json:"signals"`
	WinRate   float64 `json:"win_rate"` // percent
	RPerTrade float64 `json:"r_per_trade"`
	// Bars is 0 when the period was not run: the symbol's history does not
	// reach back to its start. cmd/backtest would run a 60d window on a
	// 40-day listing and print it as 60d; here it is left out, so one period
	// cannot be counted as three confirmations.
	Bars int `json:"bars"`
}

// StrategyResult is one strategy's windows, buckets and gate verdict.
type StrategyResult struct {
	Key     string   `json:"key"`
	Name    string   `json:"name"`
	Windows []Period `json:"windows"`
	Buckets []Period `json:"buckets"`
	Verdict string   `json:"verdict"` // PASS | FAIL | UNDECIDED
	MedRPT  float64  `json:"med_r_per_trade"`
	Reasons []string `json:"reasons,omitempty"`
	Notes   []string `json:"notes,omitempty"`
}

// Report is a whole run.
type Report struct {
	Code       string           `json:"code"`
	TF         string           `json:"tf"`
	End        time.Time        `json:"end"`
	Bars       int              `json:"bars"` // bars in the longest window
	Funding    bool             `json:"funding"`
	Strategies []StrategyResult `json:"strategies"`
	Params     string           `json:"params"`
}

// Supported reports whether tf is one the panel runs.
func Supported(tf market.Timeframe) bool {
	for _, t := range Timeframes {
		if t == tf {
			return true
		}
	}
	return false
}

// Run fetches history ending at end and scores every strategy on
// DefaultPlan. progress, if non-nil, is called after each step with
// (done, total).
func Run(ctx context.Context, src Source, code market.Symbol, tf market.Timeframe, end time.Time, progress func(done, total int)) (Report, error) {
	return run(ctx, src, code, tf, end, DefaultPlan, progress)
}

func run(ctx context.Context, src Source, code market.Symbol, tf market.Timeframe, end time.Time, plan Plan, progress func(done, total int)) (Report, error) {
	if !Supported(tf) {
		return Report{}, fmt.Errorf("strategy fit runs on %v, not %s", Timeframes, tf)
	}
	total, done := plan.Steps(), 0
	tick := func() {
		done++
		if progress != nil {
			progress(done, total)
		}
	}

	start := end.AddDate(0, 0, -plan.span())
	var candles []market.Candle
	err := withRetry(ctx, func() (e error) {
		candles, e = src.KlinesRange(ctx, code, tf, start, end)
		return e
	})
	if err != nil {
		return Report{}, fmt.Errorf("history: %w", err)
	}
	// Same call cmd/backtest makes: 1000 points × 8h ≈ 333 days. A failure
	// runs without funding context, as the CLI does.
	var funding []bingx.FundingPoint
	if ferr := withRetry(ctx, func() (e error) {
		funding, e = src.FundingRateHistory(ctx, code, 1000)
		return e
	}); ferr != nil {
		funding = nil
	}
	tick()

	rep := Report{
		Code: string(code), TF: string(tf), End: end, Bars: len(candles), Funding: len(funding) > 0,
		Params: fmt.Sprintf("cmd/backtest defaults: min-score %d, hold %d bars, fee %.0fbp, funding %v, no MTF bias", Threshold, MaxHold, FeeBps, len(funding) > 0),
	}
	for _, st := range Strategies {
		opts := backtest.Options{FeeBpsRoundTrip: FeeBps, FundingHistory: funding, Strategy: st.Force}
		sr := StrategyResult{Key: st.Key, Name: st.Name}
		for _, d := range plan.Windows {
			if err := ctx.Err(); err != nil {
				return Report{}, err
			}
			p := score(code, tf, candles, end.AddDate(0, 0, -d), end, opts)
			p.Days = d
			sr.Windows = append(sr.Windows, p)
			tick()
		}
		for _, off := range plan.BucketOffsets {
			if err := ctx.Err(); err != nil {
				return Report{}, err
			}
			bEnd := end.AddDate(0, 0, -off)
			p := score(code, tf, candles, bEnd.AddDate(0, 0, -plan.BucketDays), bEnd, opts)
			p.Days = off
			sr.Buckets = append(sr.Buckets, p)
			tick()
		}
		judge(&sr)
		rep.Strategies = append(rep.Strategies, sr)
	}
	return rep, nil
}

// retryWait is the backoff before retry `attempt` (1-based); tests shorten it.
var retryWait = func(attempt int) time.Duration { return time.Duration(attempt) * 3 * time.Second }

const maxAttempts = 5

// withRetry retries BingX's rate-limit error (code 100410), the one a
// paged fetch inside the busy web process runs into — the ticker strip and
// the chart poll the same API. Any other error returns at once.
func withRetry(ctx context.Context, f func() error) error {
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err = f(); err == nil || !strings.Contains(err.Error(), "100410") {
			return err
		}
		if attempt == maxAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retryWait(attempt)):
		}
	}
	return err
}

// slice keeps the candles whose OpenTime is in [start, end] — KlinesRange's
// own filter, so a slice equals a separate fetch of that range.
func slice(cs []market.Candle, start, end time.Time) []market.Candle {
	var out []market.Candle
	for _, c := range cs {
		if c.OpenTime.Before(start) || c.OpenTime.After(end) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// score runs [start, end] of all. A period is skipped when the history does
// not cover its start (the first bar opens more than a day after it) or holds
// fewer than cmd/backtest's 200 bars.
func score(code market.Symbol, tf market.Timeframe, all []market.Candle, start, end time.Time, opts backtest.Options) Period {
	cs := slice(all, start, end)
	if len(cs) < minBars || cs[0].OpenTime.After(start.Add(24*time.Hour)) {
		return Period{}
	}
	res := backtest.Run(code, tf, cs, nil, Threshold, MaxHold, opts)
	n := 0
	for _, t := range res.Trades {
		if t.Outcome != "no-fill" && t.Outcome != "open" {
			n++
		}
	}
	p := Period{NetR: res.TotalR, Trades: n, Signals: res.NumSignals, WinRate: res.WinRate * 100, Bars: len(cs)}
	if n > 0 {
		p.RPerTrade = res.TotalR / float64(n)
	}
	return p
}

// judge runs the absolute gate. Periods that could not run (too little
// history) are left out, so a young listing comes back UNDECIDED for missing
// windows rather than FAIL for zero trades.
func judge(sr *StrategyResult) {
	arm := shipgate.Arm{Name: sr.Name}
	for _, p := range sr.Windows {
		if p.Bars > 0 {
			arm.Windows = append(arm.Windows, shipgate.Window{Days: p.Days, NetR: p.NetR, Trades: p.Trades, WinRate: p.WinRate})
		}
	}
	for _, p := range sr.Buckets {
		if p.Bars > 0 {
			arm.Buckets = append(arm.Buckets, shipgate.Window{Days: p.Days, NetR: p.NetR, Trades: p.Trades, WinRate: p.WinRate})
		}
	}
	v := shipgate.Evaluate(arm, nil, shipgate.Default())
	sr.Verdict, sr.MedRPT, sr.Reasons, sr.Notes = string(v.Result), v.MedRPT, v.Reasons, v.Notes
}
