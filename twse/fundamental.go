package twse

import (
	"context"
	"net/http"
)

// Fundamental is one stock's numbers from the bulk open-data sets, joined by
// 公司代號. Has* flags tell "zero" from "not published".
//
// Numbers only — there is no rating here. The /tw board that scored these
// was removed on 2026-10-18 (1978d31); the chart's side panel shows them raw.
type Fundamental struct {
	Code           string  `json:"code"`
	Name           string  `json:"name"`
	Industry       string  `json:"industry,omitempty"`
	PE             float64 `json:"pe"`
	PB             float64 `json:"pb"`
	DividendYield  float64 `json:"dividend_yield"` // percent
	RevYoYPct      float64 `json:"rev_yoy_pct"`    // latest monthly revenue vs the same month last year, %
	RevMonth       string  `json:"rev_month,omitempty"`
	GrossMarginPct float64 `json:"gross_margin_pct"` // latest quarter's income statement
	HasPE          bool    `json:"has_pe"`
	HasPB          bool    `json:"has_pb"`
	HasYield       bool    `json:"has_yield"`
	HasRev         bool    `json:"has_rev"`
	HasMargin      bool    `json:"has_margin"`
}

// FetchFundamentals pulls three bulk datasets and joins them by code.
// Valuation (BWIBBU_ALL) is the spine; revenue and margin are best-effort
// overlays — a failure there leaves their Has* false rather than failing the
// whole board. ETFs are not in BWIBBU_ALL, so they have no row.
func FetchFundamentals(ctx context.Context, hc *http.Client) (map[string]*Fundamental, error) {
	var val []struct {
		Code, Name, PEratio, DividendYield, PBratio string
	}
	if err := getJSON(ctx, hc, openAPIBase+"/exchangeReport/BWIBBU_ALL", &val); err != nil {
		return nil, err
	}
	out := make(map[string]*Fundamental, len(val))
	for _, r := range val {
		f := &Fundamental{Code: r.Code, Name: r.Name}
		f.PE, f.HasPE = atof(r.PEratio)
		f.PB, f.HasPB = atof(r.PBratio)
		f.DividendYield, f.HasYield = atof(r.DividendYield)
		out[r.Code] = f
	}

	var rev []map[string]string
	if err := getJSON(ctx, hc, openAPIBase+"/opendata/t187ap05_L", &rev); err == nil {
		for _, r := range rev {
			f := out[r["公司代號"]]
			if f == nil {
				continue
			}
			if f.Industry == "" {
				f.Industry = r["產業別"]
			}
			if v, ok := atof(r["營業收入-去年同月增減(%)"]); ok {
				f.RevYoYPct, f.HasRev = v, true
				f.RevMonth = r["資料年月"]
			}
		}
	}

	var inc []map[string]string
	if err := getJSON(ctx, hc, openAPIBase+"/opendata/t187ap06_L_ci", &inc); err == nil {
		for _, r := range inc {
			f := out[r["公司代號"]]
			if f == nil {
				continue
			}
			revenue, okR := atof(r["營業收入"])
			gross, okG := atof(r["營業毛利（毛損）淨額"])
			if okR && okG && revenue != 0 {
				f.GrossMarginPct, f.HasMargin = gross/revenue*100, true
			}
		}
	}
	return out, nil
}
