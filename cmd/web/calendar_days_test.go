package main

import (
	"testing"
	"time"
)

// "Today" and "in N days" follow the Taipei calendar, not 24-hour periods
// (UX audit 2026-12-01, A7: 12/02 08:30 seen at 12/01 11:46 said "today").
func TestCalendarDaysByTaipeiDate(t *testing.T) {
	tpe := time.FixedZone("Asia/Taipei", 8*3600)
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, tpe)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	now := at("2026-12-01 11:46")
	for _, c := range []struct {
		when string
		want int
	}{
		{"2026-12-01 23:59", 0},
		{"2026-12-02 08:30", 1}, // 20h away: was 0 ("today")
		{"2026-12-02 15:30", 1},
		{"2026-12-03 00:10", 2}, // 36h away: was 1
	} {
		if got := calendarDays(now, at(c.when).UTC(), tpe); got != c.want {
			t.Errorf("%s: %d days, want %d", c.when, got, c.want)
		}
	}
}
