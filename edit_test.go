package main

import (
	"testing"
	"time"

	"github.com/drselump14/qkal/parse"
)

// Editing writes an event out as quick-add text and parses it back; words in
// the title or place must not turn into dates, times, repeats, alarms or
// calendars, for timed and all-day events alike.
func TestQuickTextRoundTrip(t *testing.T) {
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.Local)
	day := time.Date(2026, 12, 7, 0, 0, 0, 0, time.Local)
	for _, c := range []struct{ title, loc string }{
		{"Friday drinks", ""},
		{"Daily standup", ""},
		{"All day workshop", ""},
		{"Remind me to call mom", ""},
		{"Planning for 2 hours", ""},
		{"月曜会", ""},
		{"明日の準備", "渋谷"},
		{"Rapat besok", "Kantor"},
		{"Lunch", "Friday Market"},
		{"Team sync", "Room 5 /B"},
		{"Notes :: draft", ""},
		{"Plain title", "Plain place"},
		{"Dinner jam", ""},               // "jam" + the date must not become a time
		{"Office", "101 Main St, Tokyo"}, // a place starting with a digit
		{"Visit", "3F"},
		{"Trip", "Gate 2p, Terminal 1"}, // "2p" must not become a time
	} {
		for _, allDay := range []bool{false, true} {
			e := Event{Title: c.title, Location: c.loc, Cal: "work", AllDay: allDay, Start: day, End: day}
			if !allDay {
				e.Start = day.Add(10 * time.Hour)
				e.End = e.Start.Add(time.Hour)
			}
			text := quickText(e)
			ev := parse.Parse(text, []string{"work"}, "work", now)
			start := ev.StartDate
			if !allDay {
				start, _ = ev.Start()
			}
			if ev.Title != c.title || ev.Location != c.loc || !start.Equal(e.Start) || ev.AllDay != allDay ||
				ev.Repeat != "" || ev.Alarm != "" || !ev.EndDate.IsZero() || ev.Calendar != "work" {
				t.Errorf("%q -> %q\n  title=%q loc=%q start=%v allDay=%v repeat=%q alarm=%q end=%v cal=%q",
					c.title, text, ev.Title, ev.Location, start, ev.AllDay, ev.Repeat, ev.Alarm, ev.EndDate, ev.Calendar)
			}
		}
	}
}
