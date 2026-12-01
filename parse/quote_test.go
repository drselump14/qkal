package parse

import (
	"testing"
	"time"
)

func TestQuotes(t *testing.T) {
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.Local) // a Wednesday
	cases := []struct{ in, title, loc, desc, date string }{
		{`"Friday drinks" tomorrow 7pm`, "Friday drinks", "", "", "2026-12-03"},
		{`Friday drinks`, "drinks", "", "", "2026-12-04"}, // unquoted: Friday is the date
		{`“Daily standup” 10am`, "Daily standup", "", "", "2026-12-02"},
		{`「月曜会」 来週`, "月曜会", "", "", "2026-12-07"},
		{`lunch @ "Friday Market" sat`, "lunch", "Friday Market", "", "2026-12-05"},
		{`call :: say "hi :: there" tomorrow`, "call", "", `say "hi :: there" tomorrow`, "2026-12-02"},
		{`"note :: not a description" today`, "note :: not a description", "", "", "2026-12-02"},
	}
	for _, c := range cases {
		ev := Parse(c.in, nil, "cal", now)
		if ev.Title != c.title || ev.Location != c.loc || ev.Description != c.desc || ev.StartDate.Format("2006-01-02") != c.date {
			t.Errorf("%s\n got title=%q loc=%q desc=%q date=%s", c.in, ev.Title, ev.Location, ev.Description, ev.StartDate.Format("2006-01-02"))
		}
	}
	for in, want := range map[string]string{
		"Team sync":       "Team sync",
		"Friday drinks":   `"Friday drinks"`,
		"月曜会":             `"月曜会"`,
		`Say "hi" Friday`: "「Say \"hi\" Friday」",
		"Notes :: x":      `"Notes :: x"`,
		"  ":              "",
	} {
		if got := Quote(in); got != want {
			t.Errorf("Quote(%q) = %q, want %q", in, got, want)
		}
	}
}
