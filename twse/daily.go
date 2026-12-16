package twse

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Bar is one trading day.
type Bar struct {
	Date   time.Time `json:"date"` // midnight Asia/Taipei
	Open   float64   `json:"o"`
	High   float64   `json:"h"`
	Low    float64   `json:"l"`
	Close  float64   `json:"c"`
	Shares float64   `json:"v"`  // 成交股數
	Value  float64   `json:"tv"` // 成交金額, TWD
}

// SessionOpen / SessionClose are the regular session in Asia/Taipei.
const (
	SessionOpenHM  = "09:00"
	SessionCloseHM = "13:30"
)

// noData is what STOCK_DAY says for a month with no trading (before listing,
// or a month that has not started).
const noData = "沒有符合條件的資料"

// FetchMonth returns one stock's daily bars for the calendar month containing
// month (Asia/Taipei), oldest first. A month with no trading returns
// (nil, nil); an upstream fault returns an error, so callers can tell "no
// bars" (cacheable) from "could not ask" (not).
func FetchMonth(ctx context.Context, hc *http.Client, code string, month time.Time) ([]Bar, error) {
	month = month.In(Taipei)
	q := url.Values{}
	q.Set("date", fmt.Sprintf("%04d%02d01", month.Year(), int(month.Month())))
	q.Set("stockNo", code)
	q.Set("response", "json")
	var resp struct {
		Stat string     `json:"stat"`
		Data [][]string `json:"data"`
	}
	if err := getJSON(ctx, hc, webBase+"/rwd/zh/afterTrading/STOCK_DAY?"+q.Encode(), &resp); err != nil {
		return nil, err
	}
	if resp.Stat != "OK" {
		if strings.Contains(resp.Stat, noData) {
			return nil, nil
		}
		return nil, fmt.Errorf("twse STOCK_DAY %s %s: %s", code, q.Get("date"), resp.Stat)
	}
	return parseMonth(resp.Data), nil
}

// parseMonth reads STOCK_DAY rows: 日期, 成交股數, 成交金額, 開盤價, 最高價,
// 最低價, 收盤價, 漲跌價差, 成交筆數, 註記. A day without a trade has "--"
// prices and is skipped.
func parseMonth(rows [][]string) []Bar {
	out := make([]Bar, 0, len(rows))
	for _, r := range rows {
		if len(r) < 7 {
			continue
		}
		d, ok := rocDate(r[0])
		if !ok {
			continue
		}
		o, ok1 := atof(r[3])
		h, ok2 := atof(r[4])
		l, ok3 := atof(r[5])
		c, ok4 := atof(r[6])
		if !ok1 || !ok2 || !ok3 || !ok4 {
			continue
		}
		v, _ := atof(r[1])
		tv, _ := atof(r[2])
		out = append(out, Bar{Date: d, Open: o, High: h, Low: l, Close: c, Shares: v, Value: tv})
	}
	return out
}

// Listing is one row of the last trading day's bulk quote (STOCK_DAY_ALL):
// every listed stock and ETF.
type Listing struct {
	Code   string
	Name   string
	Date   time.Time
	Open   float64
	High   float64
	Low    float64
	Close  float64
	Change float64 // vs the previous close
	Shares float64
	Value  float64
}

// FetchListings is the bulk last-day quote: one call, the whole market.
func FetchListings(ctx context.Context, hc *http.Client) ([]Listing, error) {
	var rows []struct {
		Date, Code, Name                                       string
		TradeVolume, TradeValue                                string
		OpeningPrice, HighestPrice, LowestPrice, ClosingPrice string
		Change                                                 string
	}
	if err := getJSON(ctx, hc, openAPIBase+"/exchangeReport/STOCK_DAY_ALL", &rows); err != nil {
		return nil, err
	}
	out := make([]Listing, 0, len(rows))
	for _, r := range rows {
		code := strings.TrimSpace(r.Code)
		if code == "" {
			continue
		}
		l := Listing{Code: code, Name: strings.TrimSpace(r.Name)}
		l.Date, _ = rocDate(r.Date)
		l.Open, _ = atof(r.OpeningPrice)
		l.High, _ = atof(r.HighestPrice)
		l.Low, _ = atof(r.LowestPrice)
		l.Close, _ = atof(r.ClosingPrice)
		l.Change, _ = atof(r.Change)
		l.Shares, _ = atof(r.TradeVolume)
		l.Value, _ = atof(r.TradeValue)
		out = append(out, l)
	}
	return out, nil
}
