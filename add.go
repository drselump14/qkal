package main

// `qkal add`: the quickadd screen on its own (what the quickcal app was),
// for a pop-up window bound to a hotkey.
//
//	qkal add                  TUI, stays open for more events
//	qkal add --fit            TUI, sizing (and with yabai centring) its kitty window
//	qkal add -n TEXT          dry run: print how TEXT parses
//	qkal add -x TEXT          create the event directly

import (
	"fmt"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/drselump14/qkal/parse"
	"github.com/drselump14/qkal/quickadd"
)

func runAdd(args []string) {
	m := newModel(viewDay, today())
	if len(m.cfg.cals) == 0 {
		fmt.Fprintln(os.Stderr, "qkal: no calendars in", khalConfigPath())
		os.Exit(1)
	}
	if len(args) > 0 && args[0] == "--fit" {
		quickadd.FitMode = true
		args = args[1:]
	}
	if len(args) > 0 {
		switch args[0] {
		case "-n", "--dry-run", "-x", "--exec":
			ev := parse.Parse(strings.Join(args[1:], " "), m.cfg.cals, m.cfg.defaultCal, time.Now())
			fmt.Println(describe(ev))
			for _, n := range ev.Notes {
				fmt.Fprintln(os.Stderr, "warning:", n)
			}
			if args[0] == "-x" || args[0] == "--exec" {
				if err := m.createICS(ev); err != nil {
					fmt.Fprintln(os.Stderr, "qkal:", err)
					os.Exit(1)
				}
			}
			return
		case "-h", "--help":
			fmt.Println("usage: qkal add [--fit]      quick-add TUI\n       qkal add -n TEXT     dry run (show how TEXT parses)\n       qkal add -x TEXT     create the event")
			return
		}
		fmt.Fprintln(os.Stderr, "qkal add: unknown argument", args[0])
		os.Exit(2)
	}
	st := m.store
	qa := quickadd.New(quickadd.Options{
		Calendars: m.cfg.cals, Writable: m.cfg.writable(), Default: m.cfg.defaultCal,
		DayEvents: func(d time.Time) []quickadd.Event { return quickEvents(st, d) },
		Save: func(ev *parse.Event) error {
			err := m.createICS(ev)
			st.invalidate()
			return err
		},
		Refresh: st.invalidate,
	})
	if _, err := tea.NewProgram(qa, tea.WithAltScreen(), tea.WithReportFocus()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// describe is the dry-run summary of a parsed event.
func describe(ev *parse.Event) string {
	var b strings.Builder
	title := ev.Title
	if title == "" {
		title = "Untitled"
	}
	b.WriteString(title)
	if s, ok := ev.Start(); ok {
		b.WriteString(" · " + s.Format("Mon 2006-01-02 15:04") + "–" + ev.End().Format("15:04"))
	} else {
		b.WriteString(" · " + ev.StartDate.Format("Mon 2006-01-02") + " (all day)")
		if !ev.EndDate.IsZero() && !ev.EndDate.Equal(ev.StartDate) {
			b.WriteString(" – " + ev.EndDate.Format("Mon 2006-01-02"))
		}
	}
	b.WriteString(" · /" + ev.Calendar)
	if ev.Location != "" {
		b.WriteString(" · @ " + ev.Location)
	}
	if ev.Repeat != "" {
		b.WriteString(" · " + ev.Repeat)
	}
	if ev.Alarm != "" {
		b.WriteString(" · remind " + ev.Alarm)
	}
	if ev.Description != "" {
		b.WriteString(" · :: " + ev.Description)
	}
	return b.String()
}
