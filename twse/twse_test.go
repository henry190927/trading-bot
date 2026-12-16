package twse

import (
	"testing"
	"time"
)

func TestRocDate(t *testing.T) {
	for in, want := range map[string]time.Time{
		"115/11/02": time.Date(2026, 11, 2, 0, 0, 0, 0, Taipei),
		"1151211":   time.Date(2026, 12, 11, 0, 0, 0, 0, Taipei),
		"99/01/05":  time.Date(2010, 1, 5, 0, 0, 0, 0, Taipei),
	} {
		got, ok := rocDate(in)
		if !ok || !got.Equal(want) {
			t.Errorf("rocDate(%q) = %v %v, want %v", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "115/13/01", "abc", "115/11"} {
		if _, ok := rocDate(bad); ok {
			t.Errorf("rocDate(%q) accepted", bad)
		}
	}
}

func TestAtof(t *testing.T) {
	if v, ok := atof("2,330.00"); !ok || v != 2330 {
		t.Errorf("commas: %v %v", v, ok)
	}
	if v, ok := atof("+100.00"); !ok || v != 100 {
		t.Errorf("plus sign: %v %v", v, ok)
	}
	for _, s := range []string{"", "--", "N/A", "X"} {
		if _, ok := atof(s); ok {
			t.Errorf("atof(%q) accepted", s)
		}
	}
}

func TestParseMonth(t *testing.T) {
	rows := [][]string{
		{"115/11/02", "41,165,068", "95,950,896,264", "2,310.00", "2,345.00", "2,310.00", "2,330.00", "-40.00", "298,087", ""},
		{"115/11/03", "0", "0", "--", "--", "--", "--", " 0.00", "0", ""}, // no trade that day
		{"bad"},
	}
	bars := parseMonth(rows)
	if len(bars) != 1 {
		t.Fatalf("got %d bars, want 1", len(bars))
	}
	b := bars[0]
	if b.Open != 2310 || b.High != 2345 || b.Low != 2310 || b.Close != 2330 || b.Shares != 41165068 {
		t.Fatalf("bar %+v", b)
	}
}
