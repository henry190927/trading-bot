// Package twse reads Taiwan Stock Exchange open data (free, no token).
//
// Two hosts, two shapes:
//
//   - openapi.twse.com.tw serves BULK datasets: one call returns every listed
//     security. Used for the instrument list, the last-day quote and the
//     fundamentals (FetchFundamentals).
//   - www.twse.com.tw serves per-stock history one calendar MONTH per call
//     (FetchMonth). It is rate limited — the commonly reported threshold is
//     about 3 requests per 5 seconds, after which the IP is blocked for a
//     while — so callers must space their calls (venue/twsevenue does).
//
// Prices are as traded: there is no dividend or split adjustment, so an
// ex-dividend day shows as a gap.
//
// Listed (上市) securities only. OTC (上櫃, TPEx) is a different exchange
// with its own source.
package twse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	openAPIBase = "https://openapi.twse.com.tw/v1"
	webBase     = "https://www.twse.com.tw"
)

// Taipei is the exchange's time zone. Falls back to a fixed UTC+8 (Taiwan has
// no DST) when the zone database is missing.
var Taipei = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Taipei"); err == nil {
		return loc
	}
	return time.FixedZone("CST", 8*3600)
}()

// ErrBlocked means TWSE answered with something that is not its JSON — what
// its rate-limit block looks like (an HTML page). Callers should back off.
var ErrBlocked = errors.New("twse: non-JSON answer (rate-limited?)")

// atof parses TWSE's string numbers: strips commas and a leading "+",
// treats ""/"-"/"--"/"N/A" and the "X" placeholder as absent.
func atof(s string) (float64, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	s = strings.TrimPrefix(s, "+")
	switch s {
	case "", "-", "--", "N/A", "X", "X0.00":
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return f, true
}

func getJSON(ctx context.Context, hc *http.Client, url string, v any) error {
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("twse GET %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("twse %s: HTTP %d", url, resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" && !strings.Contains(ct, "json") {
		return ErrBlocked
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return fmt.Errorf("%w: %w", ErrBlocked, err)
	}
	return nil
}

// rocDate parses a Minguo date: "115/11/02" (STOCK_DAY) or "1151102"
// (openapi). Year 115 = 2026.
func rocDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	var y, m, d int
	if strings.Contains(s, "/") {
		parts := strings.Split(s, "/")
		if len(parts) != 3 {
			return time.Time{}, false
		}
		var err1, err2, err3 error
		y, err1 = strconv.Atoi(parts[0])
		m, err2 = strconv.Atoi(parts[1])
		d, err3 = strconv.Atoi(parts[2])
		if err1 != nil || err2 != nil || err3 != nil {
			return time.Time{}, false
		}
	} else {
		if len(s) < 7 {
			return time.Time{}, false
		}
		var err1, err2, err3 error
		y, err1 = strconv.Atoi(s[:len(s)-4])
		m, err2 = strconv.Atoi(s[len(s)-4 : len(s)-2])
		d, err3 = strconv.Atoi(s[len(s)-2:])
		if err1 != nil || err2 != nil || err3 != nil {
			return time.Time{}, false
		}
	}
	if y <= 0 || m < 1 || m > 12 || d < 1 || d > 31 {
		return time.Time{}, false
	}
	return time.Date(y+1911, time.Month(m), d, 0, 0, 0, 0, Taipei), true
}
