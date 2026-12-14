package main

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/drselump14/qkal/parse"
	"github.com/drselump14/qkal/quickadd"
)

// Create, edit and delete are qkal's own (.ics files in the vdir, see
// vdir.go). Editing uses the same quickcal line as adding: `e` fills it with
// the selected event, and only the fields that end up different from that
// starting text are written back.

type writeDoneMsg struct {
	what   string
	day    time.Time
	reopen bool // came from the quickcal line: reopen it on error, clear it on success
	err    error
}

func writeCmd(what string, day time.Time, reopen bool, fn func() error) tea.Cmd {
	return func() tea.Msg { return writeDoneMsg{what, day, reopen, fn()} }
}

// quickText renders an event in quickcal syntax.
func quickText(e Event) string {
	var b strings.Builder
	b.WriteString(parse.Quote(e.Title)) // quoted when it holds date words etc.
	switch {
	case e.AllDay:
		b.WriteString(" " + e.Start.Format("2006-01-02"))
		if e.End.After(e.Start) {
			b.WriteString(" - " + e.End.Format("2006-01-02"))
		}
	case e.End.Sub(e.Start) > 24*time.Hour:
		fmt.Fprintf(&b, " %s for %dm", e.Start.Format("2006-01-02 15:04"), int(e.End.Sub(e.Start).Minutes()))
	default:
		b.WriteString(" " + e.Start.Format("2006-01-02 15:04") + "-" + e.End.Format("15:04"))
	}
	if r := quickRepeat(e.Rule); r != "" {
		b.WriteString(" " + r)
	}
	if e.Alarm != "" {
		b.WriteString(" remind " + e.Alarm)
	}
	if e.Location != "" {
		b.WriteString(" @ " + parse.QuotePlace(e.Location))
	}
	b.WriteString(" /" + e.Cal)
	// notes on one line: line breaks shown as " ⏎ " (turned back on save)
	if d := cleanDesc(e.Description); d != "" {
		var lines []string
		for _, l := range strings.Split(d, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				lines = append(lines, l)
			}
		}
		b.WriteString(" :: " + strings.Join(lines, noteBreak))
	}
	return b.String()
}

func (m model) startEdit() (model, tea.Cmd) {
	e, ok := m.selected()
	if !ok {
		m.err = "no event selected"
		return m, nil
	}
	if _, err := m.calDirFor(e.Cal); err != nil {
		m.err = err.Error()
		return m, nil
	}
	from := quickText(e)
	ref := m.addNow()
	cals := m.cfg.cals
	save := func(ev *parse.Event) error {
		orig := parse.Parse(from, cals, e.Cal, ref)
		if sameEvent(orig, ev) {
			return nil
		}
		return m.updateICS(e, orig, ev)
	}
	return m.openQuick(quickadd.Options{Initial: from, Editing: true, Default: e.Cal, Save: save}, "saved")
}

// openQuick shows the quickadd screen (embedded) over the calendar.
func (m model) openQuick(o quickadd.Options, verb string) (model, tea.Cmd) {
	st, cfg := m.store, m.cfg
	o.Calendars = cfg.cals
	o.Writable = cfg.writable()
	if o.Default == "" {
		o.Default = m.addCal
	}
	o.Ref = m.addNow()
	o.Embedded = true
	if o.Save == nil { // adding
		o.Save = m.createICS
	}
	o.DayEvents = func(d time.Time) []quickadd.Event { return quickEvents(st, d) }
	o.Refresh = st.invalidate
	qa := quickadd.New(o)
	qa.SetSize(m.w, m.h)
	m.qa, m.qaVerb = &qa, verb
	m.mode = modeQuick
	return m, qa.Init()
}

func quickEvents(st *store, d time.Time) []quickadd.Event {
	evs := st.between(d, d)
	sortEvents(evs)
	out := make([]quickadd.Event, 0, len(evs))
	for _, e := range evs {
		out = append(out, quickadd.Event{Start: e.Start, End: e.End, AllDay: e.AllDay, Cal: e.Cal,
			Title: e.Title, Color: colorsFor(e.Color).text})
	}
	return out
}

// updateQuick routes messages to the quickadd screen while it's open.
func (m model) updateQuick(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case quickadd.SavedMsg:
		if m.addOnce && m.qaVerb == "added" {
			m.addedOnce = msg.Ev.Title
			return m, tea.Quit
		}
		if m.addSession && m.qaVerb == "added" { // `qkal add`: stay for the next one
			m.qa.Reset("✓ added '" + msg.Ev.Title + "' · " + msg.Ev.StartDate.Format("Mon Jan 2") + " · " + msg.Ev.Calendar)
			return m, tea.Batch(m.reloadAll(), m.syncAfterWrite())
		}
		m.mode, m.qa = modeNormal, nil
		m.status = m.qaVerb + ": " + msg.Ev.Title
		cmd := m.reloadAll()
		return m, tea.Batch(cmd, m.moveTo(msg.Ev.StartDate), m.syncAfterWrite())
	case quickadd.CancelMsg:
		if m.addSession && m.qaVerb == "added" {
			return m, tea.Quit
		}
		m.mode, m.qa = modeNormal, nil
		return m, nil
	case quickadd.CalendarMsg: // ctrl+o: show the calendar, keep the draft for ctrl+o back
		m.parked, m.parkVerb, m.qa = m.qa, m.qaVerb, nil
		m.mode = modeNormal
		m.status = "draft kept · ctrl+o returns to it"
		return m, m.reloadAll()
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	}
	next, cmd := m.qa.Update(msg)
	qa := next.(quickadd.Model)
	m.qa = &qa
	return m, cmd
}

// submitLine creates or updates from the quickcal line.
func (m model) submitLine() (model, tea.Cmd) {
	ev := m.parsed()
	if ev == nil {
		return m, nil
	}
	m.mode = modeNormal
	m.input.Blur()
	if m.editing == nil {
		m.status = "adding…"
		return m, writeCmd("added: "+ev.Title, ev.StartDate, true, func() error { return m.createICS(ev) })
	}
	e := *m.editing
	if strings.TrimSpace(m.input.Value()) == strings.TrimSpace(m.editFrom) {
		m.editing = nil
		m.input.SetValue("")
		m.input.Prompt = "+ "
		m.status = "no changes"
		return m, nil
	}
	orig := parse.Parse(m.editFrom, m.cfg.cals, e.Cal, m.addNow())
	m.status = "saving…"
	title := e.Title
	if ev.Title != orig.Title {
		title = ev.Title
	}
	return m, writeCmd("saved: "+title, ev.StartDate, true, func() error { return m.updateICS(e, orig, ev) })
}

func (m model) selected() (Event, bool) {
	evs := m.dayEvents(m.cur)
	if m.sel < 0 || m.sel >= len(evs) {
		return Event{}, false
	}
	return evs[m.sel], true
}

func evStamp(t time.Time, allDay bool) string {
	if allDay {
		return t.Format("2006-01-02")
	}
	return t.Format("2006-01-02 15:04")
}

func (m model) updateConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	e, ok := m.selected()
	m.mode = modeNormal
	if !ok {
		return m, nil
	}
	onlyThis := false
	switch k := msg.String(); {
	case !e.Repeat && (k == "y" || k == "Y"):
	case e.Repeat && k == "o":
		onlyThis = true
	case e.Repeat && k == "a":
	default:
		m.status = "not deleted"
		return m, nil
	}
	m.status = "deleting…"
	return m, writeCmd("deleted: "+e.Title, m.cur, false, func() error { return m.deleteICS(e, onlyThis) })
}

func (m model) confirmText() string {
	e, _ := m.selected()
	if e.Repeat {
		return fmt.Sprintf(" Delete repeating “%s”: [o] this occurrence (%s) · [a] all occurrences · any other key cancels",
			e.Title, evStamp(e.Start, e.AllDay))
	}
	return fmt.Sprintf(" Delete “%s” (%s)? [y] yes · any other key cancels", e.Title, evStamp(e.Start, e.AllDay))
}

// sameEvent: nothing updateICS would write differs.
func sameEvent(a, b *parse.Event) bool {
	as, ae, aAll := pspan(a)
	bs, be, bAll := pspan(b)
	return a.Title == b.Title && a.Location == b.Location && a.Description == b.Description &&
		a.Calendar == b.Calendar && a.Repeat == b.Repeat && a.Until.Equal(b.Until) && a.Alarm == b.Alarm &&
		as.Equal(bs) && ae.Equal(be) && aAll == bAll
}

const noteBreak = " ⏎ "

// noteLines turns the one-line " ⏎ " form back into real line breaks.
func noteLines(s string) string {
	return strings.NewReplacer(noteBreak, "\n", "⏎", "\n").Replace(s)
}

// quickRepeat renders an RRULE in quickcal words when quickcal can express
// it (FREQ + optional UNTIL, plain weekly BYDAY on the start's weekday);
// anything richer is left out, and since edits only write changed fields,
// the original rule stays as it is.
func quickRepeat(rule string) string {
	if rule == "" {
		return ""
	}
	words := map[string]string{"DAILY": "every day", "WEEKLY": "every week", "MONTHLY": "every month", "YEARLY": "every year"}
	var out, until, freq, byday string
	for _, part := range strings.Split(rule, ";") {
		k, v, _ := strings.Cut(part, "=")
		switch strings.ToUpper(k) {
		case "FREQ":
			freq = strings.ToUpper(v)
			out = words[freq]
		case "UNTIL":
			if len(v) >= 8 {
				until = v[:4] + "-" + v[4:6] + "-" + v[6:8]
			}
		case "INTERVAL":
			if v != "1" {
				return ""
			}
		case "WKST":
		case "BYDAY":
			byday = v
		default:
			return ""
		}
	}
	if byday != "" && (freq != "WEEKLY" || strings.Contains(byday, ",")) {
		return "" // e.g. "2nd Tuesday" or several weekdays: not expressible
	}
	if out != "" && until != "" {
		out += " until " + until
	}
	return out
}

// copyTo builds a new single event from e on day: same time of day and
// length, title, location, notes, reminder and calendar (read-only
// calendars fall back to the default one).
func copyTo(e Event, day time.Time, cfg khalConfig) *parse.Event {
	cal := e.Cal
	if cfg.info[cal].readonly {
		cal = cfg.defaultCal
	}
	ev := &parse.Event{Title: e.Title, Location: e.Location, Description: e.Description,
		Calendar: cal, Alarm: e.Alarm, StartDate: midnight(day), StartMin: -1, EndMin: -1}
	if e.AllDay {
		ev.AllDay = true
		if n := int(e.End.Sub(e.Start).Hours()/24 + 0.5); n > 0 {
			ev.EndDate = ev.StartDate.AddDate(0, 0, n)
		}
		return ev
	}
	ev.StartMin = e.Start.Hour()*60 + e.Start.Minute()
	ev.Duration = e.End.Sub(e.Start)
	if ev.Duration <= 0 {
		ev.Duration = time.Minute // keep zero-length events (reminders) short
	}
	return ev
}
