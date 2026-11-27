package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testICS = `BEGIN:VCALENDAR
VERSION:2.0
PRODID:test
BEGIN:VEVENT
UID:weekly
DTSTAMP:20260101T000000Z
SUMMARY:Weekly
DTSTART;TZID=Asia/Tokyo:20261102T100000
DTEND;TZID=Asia/Tokyo:20261102T110000
RRULE:FREQ=WEEKLY;COUNT=5
EXDATE;TZID=Asia/Tokyo:20261109T100000
END:VEVENT
BEGIN:VEVENT
UID:weekly
DTSTAMP:20260101T000000Z
SUMMARY:Weekly (moved)
RECURRENCE-ID;TZID=Asia/Tokyo:20261116T100000
DTSTART;TZID=Asia/Tokyo:20261117T150000
DTEND;TZID=Asia/Tokyo:20261117T160000
END:VEVENT
BEGIN:VEVENT
UID:weekly
DTSTAMP:20260101T000000Z
SUMMARY:Weekly
RECURRENCE-ID;TZID=Asia/Tokyo:20261123T100000
DTSTART;TZID=Asia/Tokyo:20261123T100000
DTEND;TZID=Asia/Tokyo:20261123T110000
STATUS:CANCELLED
END:VEVENT
BEGIN:VEVENT
UID:trip
DTSTAMP:20260101T000000Z
SUMMARY:Trip
DTSTART;VALUE=DATE:20261105
DTEND;VALUE=DATE:20261108
END:VEVENT
END:VCALENDAR
`

func TestStoreExpand(t *testing.T) {
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	time.Local = tokyo
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.ics"), []byte(strings.ReplaceAll(testICS, "\n", "\r\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := khalConfig{cals: []string{"t"}, info: map[string]calInfo{"t": {name: "t", path: dir}}}
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, tokyo)
	evs := newStore(cfg).between(from, from.AddDate(0, 1, -1))
	sortEvents(evs)
	var got []string
	for _, e := range evs {
		got = append(got, e.Start.Format("01-02 15:04")+" "+e.End.Format("01-02 15:04")+" "+e.Title)
	}
	want := []string{
		"11-05 00:00 11-07 00:00 Trip",           // all-day, end inclusive
		"11-02 10:00 11-02 11:00 Weekly",         // 11-09 excluded
		"11-17 15:00 11-17 16:00 Weekly (moved)", // 11-16 moved
		"11-30 10:00 11-30 11:00 Weekly",         // 11-23 cancelled
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestColorHex(t *testing.T) {
	for in, want := range map[string]string{
		"yellow": "#ffff00", "light green": "#00ff00", "172": "#d78700", "160": "#d70000",
		"#FF8800": "#ff8800", "tomato": "#ff6347", "nope": "",
	} {
		if got := colorHex(in); got != want {
			t.Errorf("colorHex(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormKana(t *testing.T) {
	if got := normKana("会議室-2F_ｸﾞﾘｰﾝ_来客 (8) ﾊﾟﾝ"); got != "会議室-2F_グリーン_来客 (8) パン" {
		t.Fatalf("got %q", got)
	}
}

func TestQuickRepeat(t *testing.T) {
	for in, want := range map[string]string{
		"FREQ=WEEKLY":                       "every week",
		"FREQ=WEEKLY;BYDAY=FR":              "every week",
		"FREQ=DAILY;UNTIL=20261231T145959Z": "every day until 2026-12-31",
		"FREQ=WEEKLY;INTERVAL=2":            "",
		"FREQ=MONTHLY;BYDAY=2TU":            "",
		"FREQ=WEEKLY;BYDAY=MO,WE":           "",
	} {
		if got := quickRepeat(in); got != want {
			t.Errorf("quickRepeat(%q) = %q, want %q", in, got, want)
		}
	}
	if got := noteLines("a ⏎ b ⏎ c"); got != "a\nb\nc" {
		t.Errorf("noteLines = %q", got)
	}
}

func TestLoadTOML(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(p, []byte(`default_calendar = "work"
first_weekday = "sunday"

[[calendars]]
name = "work"
path = "/tmp/work"
color = "tomato"

[[calendars]]
name = "hol"
path = "/tmp/hol"
readonly = true
`), 0o644)
	c, colors, err := loadTOML(p)
	if err != nil {
		t.Fatal(err)
	}
	c = finishConfig(c, colors)
	if strings.Join(c.cals, ",") != "work,hol" || c.defaultCal != "work" || c.firstDay != time.Sunday ||
		c.info["work"].color != "#ff6347" || !c.info["hol"].readonly {
		t.Fatalf("bad config: %+v", c)
	}
	os.WriteFile(p, []byte("[[calendars]]\nname = \"x\"\npath = \"/x\"\ncolour = \"red\"\n"), 0o644)
	if _, _, err := loadTOML(p); err == nil || !strings.Contains(err.Error(), "colour") {
		t.Fatalf("want unknown-key error, got %v", err)
	}
}
