package main

import (
	"testing"
	"time"
)

func TestEventsByDay(t *testing.T) {
	at := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.Local) }
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, time.Local) }
	evs := []Event{
		{Title: "late", Start: at(10, 13), End: at(10, 14)},
		{Title: "trip", Start: at(10, 22), End: at(12, 2)},
		{Title: "holiday", AllDay: true, Start: day(11), End: day(11)},
		{Title: "before", Start: at(1, 9), End: at(1, 10)},
	}
	got := eventsByDay(evs, day(10), day(12))
	want := map[string][]string{
		"2026-12-10": {"13:00-14:00 late", "22:00→ trip"},
		"2026-12-11": {"all day holiday", "↔ trip"},
		"2026-12-12": {"→02:00 trip"},
	}
	if len(got.Days) != len(want) {
		t.Fatalf("days = %d, want %d: %+v", len(got.Days), len(want), got.Days)
	}
	for _, d := range got.Days {
		w := want[d.Date]
		if len(d.Events) != len(w) {
			t.Fatalf("%s: %d events, want %d", d.Date, len(d.Events), len(w))
		}
		for i, e := range d.Events {
			if s := e.Time + " " + e.Title; s != w[i] {
				t.Errorf("%s[%d] = %q, want %q", d.Date, i, s, w[i])
			}
		}
	}
}
