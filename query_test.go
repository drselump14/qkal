package main

import (
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

func TestParseQuery(t *testing.T) {
	td := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local) // a Wednesday
	d := func(m time.Month, day int) string {
		return time.Date(2026, m, day, 0, 0, 0, 0, time.Local).Format("2006-01-02")
	}
	cases := []struct {
		in, words, lo, hi string
	}{
		{"dentist", "dentist", "", ""},
		{"dentist last month", "dentist", d(11, 1), d(11, 30)},
		{"meeting with tanaka next week", "meeting tanaka", d(12, 7), d(12, 13)},
		{"this week", "", d(11, 30), d(12, 6)},
		{"先週の会議", "会議", d(11, 23), d(11, 29)},
		{"rapat minggu depan", "rapat", d(12, 7), d(12, 13)},
		{"dokter kemarin", "dokter", d(12, 1), d(12, 1)},
		{"lunch march", "lunch", d(3, 1), d(3, 31)},
		{"may", "may", "", ""}, // a name or a word without a year
		{"may 2025 trip", "trip", "2025-05-01", "2025-05-31"},
		{"3月 歯医者", "歯医者", d(3, 1), d(3, 31)},
		{"2025年 旅行", "旅行", "2025-01-01", "2025-12-31"},
		{"invoice 2026-03-05", "invoice", d(3, 5), d(3, 5)},
		{"tax 2025", "tax", "2025-01-01", "2025-12-31"},
		{"report 2025-02", "report", "2025-02-01", "2025-02-28"},
		{"Today", "", d(12, 2), d(12, 2)},
		{"todays plan", "todays plan", "", ""}, // whole words only
	}
	for _, c := range cases {
		q := parseQuery(c.in, td, time.Monday)
		if got := strings.Join(q.words, " "); got != c.words {
			t.Errorf("%q: words %q, want %q", c.in, got, c.words)
		}
		lo, hi := "", ""
		if q.ranged() {
			lo, hi = q.lo.Format("2006-01-02"), q.hi.Format("2006-01-02")
		}
		if lo != c.lo || hi != c.hi {
			t.Errorf("%q: range %s..%s, want %s..%s", c.in, lo, hi, c.lo, c.hi)
		}
	}
	// weeks follow the configured first day
	if q := parseQuery("this week", td, time.Sunday); q.lo.Format("2006-01-02") != d(11, 29) {
		t.Errorf("sunday weeks: lo %s", q.lo.Format("2006-01-02"))
	}
}

func TestPeopleAndOnline(t *testing.T) {
	c := ical.NewComponent(ical.CompEvent)
	org := ical.NewProp(ical.PropOrganizer)
	org.Value = "mailto:me@example.com"
	c.Props.Add(org)
	for _, a := range []struct{ cn, mail, cutype string }{
		{"田中 太郎", "taro.tanaka@example.com", ""},
		{"", "budi_santoso@example.com", ""},
		{"Room 5F", "c_123@resource.calendar.google.com", "RESOURCE"},
	} {
		p := ical.NewProp(ical.PropAttendee)
		p.Value = "mailto:" + a.mail
		if a.cn != "" {
			p.Params.Set(ical.ParamCommonName, a.cn)
		}
		if a.cutype != "" {
			p.Params.Set(ical.ParamCalendarUserType, a.cutype)
		}
		c.Props.Add(p)
	}
	got := peopleText(parsePeople(c), "me@example.com")
	if want := "田中 太郎, taro tanaka, budi santoso"; got != want {
		t.Errorf("people %q, want %q", got, want)
	}
	if k := onlineKind(c, occurrence{desc: "Join: https://us02web.zoom.us/j/123"}); k != "zoom" {
		t.Errorf("online %q, want zoom", k)
	}
	gc := ical.NewProp("X-GOOGLE-CONFERENCE")
	gc.Value = "https://meet.google.com/abc-defg-hij"
	c.Props.Add(gc)
	if k := onlineKind(c, occurrence{}); k != "meet" {
		t.Errorf("online %q, want meet", k)
	}

	all := []Event{
		{Title: "Sync", People: got, Online: "zoom", Start: time.Now(), End: time.Now().Add(time.Hour)},
		{Title: "Lunch", Start: time.Now(), End: time.Now().Add(time.Hour)},
	}
	for _, q := range []string{"tanaka", "田中", "budi", "zoom", "online"} {
		if r := rankLocal(all, q, time.Now().Add(-time.Hour)); len(r) != 1 || r[0].Title != "Sync" {
			t.Errorf("%q should find Sync only, got %d hits", q, len(r))
		}
	}
}
