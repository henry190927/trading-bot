package main

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/henry190927/trading-bot/market"
	"github.com/henry190927/trading-bot/signal"
	"github.com/henry190927/trading-bot/twse"
	"github.com/henry190927/trading-bot/venue"
	"github.com/henry190927/trading-bot/venue/twsevenue"
)

// Read paths for symbols on a venue other than BingX (viewSym.External):
// candles come from the venue's MarketData, not the BingX client.

// venueScanBars is the engine series length, the same 300 scanOne uses.
const venueScanBars = 300

// venuePageBars caps one lazy-load page of older history. On TWSE each month
// costs a rate-limited request, so a page is ~6 months, not the BingX 400.
const venuePageBars = 120

// scanVenue is scanOne for another venue: the same engine and validator over
// the venue's closed candles. There is no funding, open interest or live
// mark, so the context is empty and the mark is the last close.
func (s *server) scanVenue(ctx context.Context, vs viewSym, tf market.Timeframe) symbolView {
	sym := market.Symbol(vs.Key)
	v := symbolView{Symbol: sym, Short: vs.Key}
	candles, err := vs.MD.Klines(ctx, vs.Code, tf, venueScanBars)
	if err != nil {
		v.Err = err.Error()
		return v
	}
	if len(candles) == 0 {
		v.Err = "no bars from " + vs.Venue
		return v
	}
	v = evalView(v, sym, tf, candles, signal.Context{}, 0)
	v.MarkPrice = candles[len(candles)-1].Close
	return v
}

// venueChartCandles is handleChartData's fetch step for another venue.
// beforeSec > 0 is a lazy-load page (candles only, empty view).
func (s *server) venueChartCandles(ctx context.Context, vs viewSym, tf market.Timeframe, limit int, beforeSec int64) ([]market.Candle, symbolView, error) {
	if beforeSec > 0 {
		r, ok := vs.MD.(venue.Ranger)
		if !ok {
			return nil, symbolView{}, nil // no older history to offer
		}
		n := min(limit, venuePageBars)
		end := time.Unix(beforeSec-1, 0)
		// Calendar time for n daily bars: weekends and holidays make it ~1.45×.
		start := end.Add(-time.Duration(n) * 35 * market.BarDuration(tf) / 24)
		got, err := r.KlinesRange(ctx, vs.Code, tf, start, end)
		if err != nil {
			return nil, symbolView{}, err
		}
		return got, symbolView{}, nil
	}
	view := s.scanVenue(ctx, vs, tf)
	if view.Err != "" {
		return nil, view, errors.New(view.Err)
	}
	candles := view.Candles
	if len(candles) > limit {
		candles = candles[len(candles)-limit:]
	}
	return candles, view, nil
}

// TWSE fundamentals: three bulk calls for the whole market, so one cache for
// every stock. The underlying data changes daily at most.
const twFundTTL = 6 * time.Hour

var twFund struct {
	mu  sync.Mutex
	at  time.Time
	all map[string]*twse.Fundamental
}

func twFundamentals(ctx context.Context) (map[string]*twse.Fundamental, error) {
	twFund.mu.Lock()
	defer twFund.mu.Unlock() // held across the fetch: concurrent callers wait for one
	if twFund.all != nil && time.Since(twFund.at) < twFundTTL {
		return twFund.all, nil
	}
	all, err := twse.FetchFundamentals(ctx, nil)
	if err != nil {
		if twFund.all != nil {
			return twFund.all, nil // stale beats nothing
		}
		return nil, err
	}
	twFund.all, twFund.at = all, time.Now()
	return all, nil
}

// handleTWFundamental — GET /api/tw/fundamental?symbol=twse:2330
// The /chart side card for a TWSE stock: valuation, revenue growth, margin,
// raw numbers with no rating. found=false for ETFs (not in the dataset).
func (s *server) handleTWFundamental(c *gin.Context) {
	vs, err := s.resolveViewable(c.Query("symbol"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if vs.Venue != twsevenue.Name {
		c.JSON(http.StatusBadRequest, gin.H{"error": "not a TWSE symbol"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	all, err := twFundamentals(ctx)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	f, ok := all[vs.Code]
	if !ok {
		c.JSON(http.StatusOK, gin.H{"found": false, "code": vs.Code})
		return
	}
	c.JSON(http.StatusOK, gin.H{"found": true, "fundamental": f})
}
