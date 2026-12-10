package main

// `qkal events`: the events of a span of days, for scripts and the desktop
// widget (widget/main.swift), grouped by day like khal's agenda.
//
//	qkal events                          today and the 30 days after, as text
//	qkal events --json                   the same as JSON
//	qkal events --from 2026-12-01 --to 2027-03-31 --json
//	qkal events --khal-colors            calendars in khal's config colours

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type jsonEvent struct {
	Time     string `json:"time"` // "13:00-14:00", "all day", "22:00→", "→02:00", "↔"
	Title    string `json:"title"`
	Cal      string `json:"cal"`
	Color    string `json:"color"`
	AllDay   bool   `json:"all_day"`
	Start    string `json:"start"` // RFC 3339; all-day: YYYY-MM-DD
	End      string `json:"end"`   // RFC 3339; all-day: YYYY-MM-DD, inclusive
	Location string `json:"location,omitempty"`
	Repeat   bool   `json:"repeat,omitempty"`
	Alarm    string `json:"alarm,omitempty"`
	Online   string `json:"online,omitempty"`
	UID      string `json:"uid"`
}

type jsonDay struct {
	Date   string      `json:"date"`
	Events []jsonEvent `json:"events"`
}

type jsonEvents struct {
	Today        string    `json:"today"`
	From         string    `json:"from"`
	To           string    `json:"to"`
	FirstWeekday int       `json:"first_weekday"` // 0 Sunday … 6 Saturday
	Days         []jsonDay `json:"days"`          // only days with events, in order
}

func runEvents(args []string) {
	fs := flag.NewFlagSet("events", flag.ExitOnError)
	fromFlag := fs.String("from", "", "first day (YYYY-MM-DD), default today")
	toFlag := fs.String("to", "", "last day (YYYY-MM-DD), default 30 days after from")
	asJSON := fs.Bool("json", false, "print JSON")
	khalColors := fs.Bool("khal-colors", false, "colour calendars as khal's own config does (events' own COLOR ignored, as khal does)")
	fs.Parse(args)

	day := func(s string, def time.Time) time.Time {
		if s == "" {
			return def
		}
		d, err := time.ParseInLocation("2006-01-02", s, time.Local)
		if err != nil {
			fmt.Fprintln(os.Stderr, "qkal events: bad date:", s)
			os.Exit(2)
		}
		return d
	}
	from := day(*fromFlag, today())
	to := day(*toFlag, from.AddDate(0, 0, 30))
	if to.Before(from) {
		fmt.Fprintln(os.Stderr, "qkal events: --to is before --from")
		os.Exit(2)
	}
	cfg := loadConfig()
	if len(cfg.cals) == 0 {
		fmt.Fprintln(os.Stderr, "qkal: no calendars in", khalConfigPath())
		os.Exit(1)
	}
	evs := newStore(cfg).between(from, to)
	if *khalColors {
		colorAsKhal(cfg, evs)
	}
	out := eventsByDay(evs, from, to)
	out.Today = dayKey(today())
	out.FirstWeekday = int(cfg.firstDay)

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(out); err != nil {
			fmt.Fprintln(os.Stderr, "qkal:", err)
			os.Exit(1)
		}
		return
	}
	for _, d := range out.Days {
		t, _ := time.ParseInLocation("2006-01-02", d.Date, time.Local)
		fmt.Println(t.Format("Mon, 2006-01-02"))
		for _, e := range d.Events {
			fmt.Printf("  %-12s %s\n", e.Time, e.Title)
		}
	}
}

// eventsByDay puts each event under every day of [from, to] it occupies,
// days in order, each day's events as the views sort them.
func eventsByDay(evs []Event, from, to time.Time) jsonEvents {
	out := jsonEvents{From: dayKey(from), To: dayKey(to), Days: []jsonDay{}}
	byDay := map[string][]Event{}
	for _, e := range evs {
		for _, d := range e.days() {
			if d.Before(midnight(from)) || d.After(midnight(to)) {
				continue
			}
			byDay[dayKey(d)] = append(byDay[dayKey(d)], e)
		}
	}
	for d := midnight(from); !d.After(midnight(to)); d = d.AddDate(0, 0, 1) {
		k := dayKey(d)
		list := byDay[k]
		if len(list) == 0 {
			continue
		}
		sortEvents(list)
		jd := jsonDay{Date: k}
		for _, e := range list {
			jd.Events = append(jd.Events, toJSONEvent(e, d))
		}
		out.Days = append(out.Days, jd)
	}
	return out
}

func toJSONEvent(e Event, d time.Time) jsonEvent {
	j := jsonEvent{Time: dayTime(e, d), Title: e.Title, Cal: e.Cal, Color: e.Color, AllDay: e.AllDay,
		Location: e.Location, Repeat: e.Repeat, Alarm: e.Alarm, Online: e.Online, UID: e.UID}
	if e.AllDay {
		j.Start, j.End = dayKey(e.Start), dayKey(e.End)
	} else {
		j.Start, j.End = e.Start.Format(time.RFC3339), e.End.Format(time.RFC3339)
	}
	return j
}

// dayTime is how an event's time reads on day d: "13:00-14:00", or for
// one spanning days "22:00→" on its first, "→02:00" on its last and "↔"
// between; "all day" for all-day events.
func dayTime(e Event, d time.Time) string {
	if e.AllDay {
		return "all day"
	}
	s, en := e.Start.In(time.Local), e.End.In(time.Local)
	first := midnight(s).Equal(d)
	ds := e.days()
	last := len(ds) > 0 && ds[len(ds)-1].Equal(d)
	switch {
	case first && last:
		return s.Format("15:04") + "-" + en.Format("15:04")
	case first:
		return s.Format("15:04") + "→"
	case last:
		if en.Equal(midnight(en)) { // ends at midnight: the day is whole
			return "↔"
		}
		return "→" + en.Format("15:04")
	default:
		return "↔"
	}
}

// colorAsKhal gives each event its calendar's colour in khal's own config
// (~/.config/khal/config), where it sets one, as khal would show it.
func colorAsKhal(cfg khalConfig, evs []Event) {
	_, raw := loadKhal(filepath.Join(configDir(), "khal", "config"))
	for i, e := range evs {
		if h := colorHex(raw[e.Cal]); h != "" {
			evs[i].Color = h
		} else {
			evs[i].Color = cfg.info[e.Cal].color
		}
	}
}
