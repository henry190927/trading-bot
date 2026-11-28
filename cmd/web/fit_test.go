package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/henry190927/trading-bot/bingx"
	"github.com/henry190927/trading-bot/market"
	"github.com/henry190927/trading-bot/stratfit"
)

func fitRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	s := &server{venues: testCatalog(t), client: bingx.New("", "")}
	r := gin.New()
	r.GET("/api/fit", s.handleFitGet)
	r.POST("/api/fit", s.handleFitPost)
	old := fits
	fits = &fitRunner{jobs: map[string]*fitJob{}}
	t.Cleanup(func() { fits = old })
	return r
}

func fitDo(t *testing.T, r *gin.Engine, method, symbol, tf string) (int, fitJob, string) {
	t.Helper()
	req := httptest.NewRecorder()
	if method == "POST" {
		body, _ := json.Marshal(map[string]string{"symbol": symbol, "tf": tf})
		hr := httptest.NewRequestWithContext(t.Context(), "POST", "/api/fit", strings.NewReader(string(body)))
		hr.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(req, hr)
	} else {
		r.ServeHTTP(req, httptest.NewRequestWithContext(t.Context(), "GET", "/api/fit?symbol="+symbol+"&tf="+tf, nil))
	}
	var j fitJob
	_ = json.Unmarshal(req.Body.Bytes(), &j)
	return req.Code, j, req.Body.String()
}

func waitState(t *testing.T, r *gin.Engine, symbol, tf, want string) fitJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, j, _ := fitDo(t, r, "GET", symbol, tf)
		if j.State == want {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s %s never reached %s", symbol, tf, want)
	return fitJob{}
}

// The whole lifecycle: idle → running (with progress) → done → cached, one
// run at a time across symbols, and a catalog-only symbol is allowed (the
// panel is analysis, not trading).
func TestFitLifecycle(t *testing.T) {
	r := fitRouter(t)
	release := make(chan struct{})
	var calls atomic.Int32
	var gotSym atomic.Value
	old := fitRun
	fitRun = func(ctx context.Context, _ stratfit.Source, sym market.Symbol, tf market.Timeframe, end time.Time, progress func(int, int)) (stratfit.Report, error) {
		calls.Add(1)
		gotSym.Store(sym)
		progress(3, stratfit.DefaultPlan.Steps())
		<-release
		return stratfit.Report{Code: string(sym), TF: string(tf), End: end,
			Strategies: []stratfit.StrategyResult{{Key: "mr", Verdict: "FAIL"}}}, nil
	}
	t.Cleanup(func() { fitRun = old })

	const tsla = "bingx:NCSKTSLA2USD-USDT"
	if _, j, _ := fitDo(t, r, "GET", tsla, "1h"); j.State != "idle" {
		t.Fatalf("before any run: %+v", j)
	}
	code, j, body := fitDo(t, r, "POST", tsla, "1h")
	if code != 202 || j.State != "running" {
		t.Fatalf("start: %d %s", code, body)
	}
	if got := waitState(t, r, tsla, "1h", "running"); got.Done == 0 {
		// progress is reported asynchronously; poll until it lands
		deadline := time.Now().Add(2 * time.Second)
		for got.Done == 0 && time.Now().Before(deadline) {
			_, got, _ = fitDo(t, r, "GET", tsla, "1h")
			time.Sleep(5 * time.Millisecond)
		}
		if got.Done != 3 || got.Total != stratfit.DefaultPlan.Steps() {
			t.Fatalf("progress %d/%d", got.Done, got.Total)
		}
	}
	// Same pair again: the running job, not a second run.
	if code, j, _ := fitDo(t, r, "POST", tsla, "1h"); code != 202 || j.State != "running" {
		t.Fatalf("repeat POST: %d %+v", code, j)
	}
	// Another pair while one runs: refused, naming the busy one.
	if code, _, body := fitDo(t, r, "POST", "BTC", "1h"); code != 409 || !strings.Contains(body, "TSLA") {
		t.Fatalf("second symbol while busy: %d %s", code, body)
	}
	close(release)
	done := waitState(t, r, tsla, "1h", "done")
	if done.Report == nil || done.Report.Code != "NCSKTSLA2USD-USDT" || done.Expires.IsZero() {
		t.Fatalf("done: %+v", done)
	}
	if gotSym.Load().(market.Symbol) != "NCSKTSLA2USD-USDT" {
		t.Fatalf("ran on %v", gotSym.Load())
	}
	// Cached until the daily close: POST returns it without running again.
	if code, j, _ := fitDo(t, r, "POST", tsla, "1h"); code != 202 || j.State != "done" || calls.Load() != 1 {
		t.Fatalf("cached POST: %d %s, %d runs", code, j.State, calls.Load())
	}
	// The slot is free again.
	if code, _, body := fitDo(t, r, "POST", "BTC", "1h"); code != 202 {
		t.Fatalf("after release: %d %s", code, body)
	}
	waitState(t, r, "BTC", "1h", "done")
}

func TestFitRejects(t *testing.T) {
	r := fitRouter(t)
	for _, c := range []struct{ sym, tf, want string }{
		{"BTC", "15m", "strategy fit runs on"},
		{"NOPE-USDT", "1h", "unknown symbol"},
	} {
		code, _, body := fitDo(t, r, "POST", c.sym, c.tf)
		if code != 400 || !strings.Contains(body, c.want) {
			t.Errorf("%s %s: %d %s", c.sym, c.tf, code, body)
		}
	}
}

func TestFitExpiresAtDailyClose(t *testing.T) {
	end := time.Date(2026, 11, 28, 13, 5, 0, 0, time.UTC)
	if got := nextDailyClose(end); !got.Equal(time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("next close %v", got)
	}
	f := &fitRunner{jobs: map[string]*fitJob{"k": {State: "done", Expires: nextDailyClose(end)}}}
	if _, ok := f.snapshot("k", end.Add(time.Hour)); !ok {
		t.Fatal("dropped before the close")
	}
	if _, ok := f.snapshot("k", time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)); ok {
		t.Fatal("kept past the close")
	}
}
