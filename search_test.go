package main

import (
	"testing"
	"time"
)

func TestRankLocal(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	ev := func(title, loc, desc string, days int, allDay bool) Event {
		s := now.AddDate(0, 0, days)
		return Event{Title: title, Location: loc, Description: desc, Cal: "work", Start: s, End: s.Add(time.Hour), AllDay: allDay}
	}
	all := []Event{
		ev("Dentist", "Shibuya", "", 30, false),
		ev("Team sync", "", "dentist notes", 1, false),
		ev("Dentist checkup", "", "", -10, false),
		ev("Lunch", "Dentist street", "", 2, false),
		ev("Dentist day off", "", "", 2, true),
	}
	// date order; all-day first within a day
	want := []string{"Dentist checkup", "Team sync", "Dentist day off", "Lunch", "Dentist"}
	got := rankLocal(all, "dentist", now)
	if len(got) != len(want) {
		t.Fatalf("want %d hits, got %d", len(want), len(got))
	}
	for i, w := range want {
		if got[i].Title != w {
			t.Errorf("hit %d = %q, want %q", i, got[i].Title, w)
		}
	}
	if i := firstUpcoming(got, now); got[i].Title != "Team sync" {
		t.Errorf("cursor should start at the first upcoming, got %q", got[i].Title)
	}
	if got := rankLocal(all, "dentist shibuya", now); len(got) != 1 || got[0].Title != "Dentist" {
		t.Errorf("all words must match: %v", got)
	}
	// loose matches drop out when good ones exist
	if got := rankLocal(append(all, ev("Dinner", "", "", 3, false)), "dntst", now); len(got) == 0 {
		t.Error("letters-in-order should still match when nothing better does")
	}
	if got := rankLocal(all, "", now); len(got) != 4 { // upcoming only
		t.Errorf("empty query: want 4 upcoming, got %d", len(got))
	}
}

func TestMatchWord(t *testing.T) {
	cases := []struct {
		w, text string
		ok      bool
	}{
		{"dent", "dentist checkup", true},
		{"dentsit", "dentist checkup", true}, // swapped letters
		{"dentst", "dentist", true},          // missing letter
		{"jakrta", "flight to jakarta", true},
		{"dnr", "dinner with ana", true}, // subsequence
		{"xyz", "dinner with ana", false},
		{"cat", "dinner", false}, // short words: no typo matching
	}
	for _, c := range cases {
		if got := matchWord(c.w, c.text, true) > 0; got != c.ok {
			t.Errorf("matchWord(%q, %q) = %v, want %v", c.w, c.text, got, c.ok)
		}
	}
	if matchWord("dent", "dentist", true) <= matchWord("dentsit", "dentist", true) {
		t.Error("exact should outrank a typo")
	}
}
