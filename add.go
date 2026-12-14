package main

// `qkal add`: the quickadd screen on its own (what the quickcal app was),
// for a pop-up window bound to a hotkey.
//
//	qkal add                  TUI, stays open for more events
//	qkal add --fit            TUI, sizing (and with yabai centring) its kitty window
//	qkal add --text TEXT      TUI with TEXT filled in; closes once it is added
//	                          (exit status 3: cancelled). With it:
//	                          --cal NAME   start in this calendar, if there is one
//	                          --status S   a message to show under the event
//	qkal add -n TEXT          dry run: print how TEXT parses
//	qkal add -x TEXT          create the event directly

import (
	"fmt"
	"os"
	"slices"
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
	opts, args, err := addFlags(args, m.cfg.writable())
	if err != nil {
		fmt.Fprintln(os.Stderr, "qkal add:", err)
		os.Exit(2)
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
				if c := m.cfg.syncCommand(); c != "" && m.cfg.syncOnWrite {
					if err := runSync(c); err != nil {
						fmt.Fprintln(os.Stderr, "qkal: created, but", err)
					}
				}
			}
			return
		case "-h", "--help":
			fmt.Println("usage: qkal add [--fit]      quick-add TUI\n       qkal add [--fit] --text TEXT [--cal NAME] [--status MESSAGE]\n                            the same with TEXT filled in; closes once added\n       qkal add -n TEXT     dry run (show how TEXT parses)\n       qkal add -x TEXT     create the event")
			return
		}
		fmt.Fprintln(os.Stderr, "qkal add: unknown argument", args[0])
		os.Exit(2)
	}
	// the whole app, starting on the add screen: ctrl+o shows the calendar
	m.addSession = true
	m.addOnce = opts.Initial != ""
	m, _ = m.openQuick(opts, "added")
	end, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithReportFocus()).Run()
	waitSyncs()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if e, ok := end.(model); ok && e.addOnce {
		os.Exit(e.finishOnce())
	}
}

// addFlags reads the TUI's flags; rest is what follows them. A calendar
// that is not among cals is left to the default.
func addFlags(args, cals []string) (o quickadd.Options, rest []string, err error) {
	for len(args) > 0 {
		if args[0] == "--fit" {
			quickadd.FitMode = true
			args = args[1:]
			continue
		}
		if args[0] != "--text" && args[0] != "--cal" && args[0] != "--status" {
			break
		}
		if len(args) < 2 {
			return o, nil, fmt.Errorf("%s needs a value", args[0])
		}
		switch v := args[1]; args[0] {
		case "--text":
			o.Initial = strings.TrimSpace(v)
		case "--cal":
			if slices.Contains(cals, v) {
				o.Default = v
			}
		case "--status":
			o.Status = v
		}
		args = args[2:]
	}
	return o, args, nil
}

// addCancelled is the exit status of `qkal add --text` closed without adding.
const addCancelled = 3

// finishOnce pushes the event of `qkal add --text` after the screen closed
// and returns the exit status.
func (m model) finishOnce() int {
	if m.addedOnce == "" {
		return addCancelled
	}
	fmt.Println("added:", m.addedOnce)
	if c := m.cfg.syncCommand(); c != "" && m.cfg.syncOnWrite {
		fmt.Println("syncing…")
		if err := runSync(c); err != nil { // the window closes when we exit: keep it readable
			fmt.Fprintf(os.Stderr, "qkal: added, but %v\n(press enter)", err)
			fmt.Scanln()
		}
	}
	return 0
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
