package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/henry190927/trading-bot/market"
	"github.com/henry190927/trading-bot/stratfit"
)

// Strategy-fit panel (symbol catalog P3, docs/symbol_catalog_design.md §8).
//
// The user clicks, one run starts, the page polls for progress. Nothing runs
// in the background on its own, and a result is never fed back into the
// tradable list or the autotrade book — a PASS here is a reason to run the
// real gate process, not a substitute for it.
//
// One run at a time across the whole process: a run is ~2-3 s of CPU per
// strategy-window on the VPS plus a paged kline fetch, and two at once would
// only race each other for the same cores and the same BingX rate limit.
// A result is cached until the next daily close (00:00 UTC), when new bars
// make it stale.

// fitRun is stratfit.Run; tests swap in a fast fake.
var fitRun = stratfit.Run

const fitTimeout = 5 * time.Minute

type fitJob struct {
	Key      string           `json:"key"`
	Display  string           `json:"display"`
	TF       string           `json:"tf"`
	Tradable bool             `json:"tradable"`
	State    string           `json:"state"` // running | done | error
	Done     int              `json:"done"`
	Total    int              `json:"total"`
	Started  time.Time        `json:"started"`
	Finished time.Time        `json:"finished,omitzero"`
	Expires  time.Time        `json:"expires,omitzero"`
	Error    string           `json:"error,omitempty"`
	Report   *stratfit.Report `json:"report,omitempty"`
}

type fitRunner struct {
	mu      sync.Mutex
	jobs    map[string]*fitJob // key|tf → latest job
	running string             // key|tf of the run in progress, "" when idle
}

var fits = &fitRunner{jobs: map[string]*fitJob{}}

// nextDailyClose is the first 00:00 UTC strictly after t.
func nextDailyClose(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
}

// snapshot returns a copy of the job for id, dropping an expired result.
func (f *fitRunner) snapshot(id string, now time.Time) (fitJob, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	j, ok := f.jobs[id]
	if !ok {
		return fitJob{}, false
	}
	if j.State == "done" && !now.Before(j.Expires) {
		delete(f.jobs, id)
		return fitJob{}, false
	}
	return *j, true
}

// start begins a run for id unless a fresh result exists or a run is in
// progress. It returns the job to show and, when another symbol's run holds
// the slot, an error naming it.
func (f *fitRunner) start(id string, base fitJob, run func(ctx context.Context, progress func(done, total int)) (stratfit.Report, error), now time.Time) (fitJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if j, ok := f.jobs[id]; ok {
		if j.State == "running" || (j.State == "done" && now.Before(j.Expires)) {
			return *j, nil
		}
	}
	if f.running != "" {
		other := f.jobs[f.running]
		return fitJob{}, fmt.Errorf("another strategy fit is running (%s %s, %d/%d); try again when it finishes", other.Display, other.TF, other.Done, other.Total)
	}
	j := base
	j.State, j.Started, j.Total = "running", now, stratfit.DefaultPlan.Steps()
	f.jobs[id], f.running = &j, id
	go f.work(id, run)
	return j, nil
}

func (f *fitRunner) work(id string, run func(ctx context.Context, progress func(done, total int)) (stratfit.Report, error)) {
	ctx, cancel := context.WithTimeout(context.Background(), fitTimeout)
	defer cancel()
	rep, err := run(ctx, func(done, total int) {
		f.mu.Lock()
		if j := f.jobs[id]; j != nil {
			j.Done, j.Total = done, total
		}
		f.mu.Unlock()
	})
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = ""
	j := f.jobs[id]
	j.Finished = time.Now().UTC()
	if err != nil {
		j.State, j.Error = "error", err.Error()
		return
	}
	j.State, j.Report, j.Expires = "done", &rep, nextDailyClose(rep.End)
}

// fitTarget resolves the request's symbol and timeframe.
func (s *server) fitTarget(symbol, tf string) (viewSym, market.Timeframe, error) {
	vs, err := s.resolveViewable(symbol)
	if err != nil {
		return viewSym{}, "", err
	}
	if vs.External() {
		// stratfit replays BingX intraday history (funding included);
		// a daily-only spot venue has neither.
		return viewSym{}, "", fmt.Errorf("strategy fit runs on BingX contracts only; %s is %s", vs.Display, vs.Venue)
	}
	t := market.Timeframe(strings.TrimSpace(tf))
	if t == "" {
		t = "1h"
	}
	if !stratfit.Supported(t) {
		return viewSym{}, "", fmt.Errorf("strategy fit runs on %v; %s is not one of them", stratfit.Timeframes, t)
	}
	return vs, t, nil
}

// handleFitGet — GET /api/fit?symbol=&tf= : the latest job for that pair, or
// {"state":"idle"}.
func (s *server) handleFitGet(c *gin.Context) {
	vs, tf, err := s.fitTarget(c.Query("symbol"), c.Query("tf"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	j, ok := fits.snapshot(vs.Key+"|"+string(tf), time.Now())
	if !ok {
		c.JSON(http.StatusOK, gin.H{"state": "idle", "key": vs.Key, "display": vs.Display, "tf": tf, "total": stratfit.DefaultPlan.Steps()})
		return
	}
	c.JSON(http.StatusOK, j)
}

// handleFitPost — POST /api/fit {"symbol","tf"} : start a run (or return the
// cached / in-progress one). 409 while another symbol's run holds the slot.
func (s *server) handleFitPost(c *gin.Context) {
	var req struct {
		Symbol string `json:"symbol"`
		TF     string `json:"tf"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "want JSON {symbol, tf}"})
		return
	}
	vs, tf, err := s.fitTarget(req.Symbol, req.TF)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if s.client == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "no exchange client"})
		return
	}
	client, sym, runFn := s.client, vs.Sym, fitRun
	run := func(ctx context.Context, progress func(done, total int)) (stratfit.Report, error) {
		return runFn(ctx, client, sym, tf, time.Now(), progress)
	}
	base := fitJob{Key: vs.Key, Display: vs.Display, TF: string(tf), Tradable: vs.Tradable}
	j, err := fits.start(vs.Key+"|"+string(tf), base, run, time.Now())
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusAccepted, j)
}
