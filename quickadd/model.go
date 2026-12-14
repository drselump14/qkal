// Package quickadd is the natural-language event entry screen (formerly the
// standalone quickcal app): type an event the way you'd say it, see a live
// preview with conflicts, press enter. It runs embedded in qkal (n / e) or
// on its own (`qkal add`). The host supplies calendars, existing events and
// the save action, so this package never touches files itself.
package quickadd

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/drselump14/qkal/parse"
)

// Event is an existing event, for the day pane and conflict checks.
type Event struct {
	Start, End time.Time // all-day: midnight dates, End inclusive
	AllDay     bool
	Cal        string
	Title      string
	Color      string // ANSI foreground sequence
}

// Options configure a session.
type Options struct {
	Calendars []string
	Writable  []string // calendars ctrl+t cycles through (default: Calendars)
	Default   string

	// Initial pre-fills the input (editing). Editing makes enter "save"
	// and leaves the edited event (same start, title) out of conflicts.
	Initial string
	Editing bool
	Status  string // shown until something else is

	// Ref is the parser's reference time ("tomorrow", "3pm"); zero = now.
	Ref time.Time

	DayEvents func(day time.Time) []Event // events on a day
	Save      func(ev *parse.Event) error // create or update
	Refresh   func()                      // drop cached events (on focus/ctrl+l)
	Embedded  bool                        // inside qkal: report Saved/Cancel instead of quitting
}

// SavedMsg / CancelMsg tell an embedding host the session ended;
// CalendarMsg asks it to show the calendar (ctrl+o), keeping this draft.
type SavedMsg struct{ Ev *parse.Event }
type CancelMsg struct{}
type CalendarMsg struct{}

type savedMsg struct {
	ev  *parse.Event
	err error
}

type aiMsg struct {
	text string
	res  *aiResult
	err  error
}

var (
	dim     = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	green   = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	cyan    = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	magenta = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
	yellow  = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	red     = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	bold    = lipgloss.NewStyle().Bold(true)

	box = func(c string) lipgloss.Style {
		return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color(c)).Padding(0, 1)
	}
)

// Model is the entry screen.
type Model struct {
	o        Options
	input    textinput.Model
	curCal   string
	ev       *parse.Event
	edited   *parse.Event // the event as it was (editing)
	focus    time.Time    // date shown in month/day panes
	dayCache map[string][]Event
	status   string
	aiOn     bool
	aiState  string
	aiCache  map[string]*aiResult
	confirm  bool
	vi       vi
	w, h     int
}

func New(o Options) Model {
	if len(o.Writable) == 0 {
		o.Writable = o.Calendars
	}
	ti := textinput.New()
	ti.Placeholder = "Lunch with Ana at Sushiro tomorrow 12:30 for 90m /work"
	ti.Prompt = "❯ "
	ti.PromptStyle = green
	ti.CharLimit = 2000
	ti.Focus()
	m := Model{
		o: o, input: ti, curCal: o.Default,
		focus: midnight(o.ref()), dayCache: map[string][]Event{},
		aiOn: aiEnabled(), aiCache: map[string]*aiResult{},
	}
	if o.Status != "" {
		m.status = yellow.Render(o.Status)
	}
	if o.Initial != "" {
		m.input.SetValue(o.Initial)
		m.input.CursorStart() // title first; long notes run off to the right
		m.ev = parse.Parse(o.Initial, o.Calendars, m.curCal, o.ref())
		m.focus = m.ev.StartDate
		if o.Editing {
			orig := *m.ev
			m.edited = &orig
		}
	}
	return m
}

func (o Options) ref() time.Time {
	if o.Ref.IsZero() {
		return time.Now()
	}
	return o.Ref
}

// SetSize lets an embedding host pass its window size.
func (m *Model) SetSize(w, h int) {
	m.w, m.h = w, h
	m.input.Width = m.cw() - 8
}

// content width: one compact column
func (m Model) cw() int { return min(max(m.w-2, 46), 100) }

func midnight(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, fitWindow())
}

// day returns (and caches) a day's events from the host.
func (m *Model) day(d time.Time) []Event {
	k := d.Format("2006-01-02")
	if evs, ok := m.dayCache[k]; ok {
		return evs
	}
	var evs []Event
	if m.o.DayEvents != nil {
		evs = m.o.DayEvents(d)
	}
	m.dayCache[k] = evs
	return evs
}

func (m *Model) refresh() {
	if m.o.Refresh != nil {
		m.o.Refresh()
	}
	m.dayCache = map[string][]Event{}
}

func (m *Model) reparse() tea.Cmd {
	text := strings.TrimSpace(m.input.Value())
	if text == "" {
		m.ev = nil
		m.focus = midnight(m.o.ref())
		return nil
	}
	m.ev = parse.Parse(text, m.o.Calendars, m.curCal, m.o.ref())
	m.aiState, m.confirm = "", false
	m.focus = m.ev.StartDate
	return m.maybeAI(false)
}

func runAI(text string) tea.Cmd {
	return func() tea.Msg {
		r, err := aiParse(text, time.Now())
		return aiMsg{text, r, err}
	}
}

// maybeAI applies a cached AI result; otherwise it asks aichat only when
// forced (ctrl+a). Without ctrl+a nothing is sent: when the regex result
// looks incomplete it just shows a hint.
func (m *Model) maybeAI(force bool) tea.Cmd {
	if !m.aiOn || m.ev == nil {
		return nil
	}
	raw := m.input.Value()
	if !force && !needsAI(raw, m.ev) {
		return nil
	}
	key := aiInput(raw)
	if key == "" {
		return nil
	}
	if r, ok := m.aiCache[key]; ok {
		m.useAI(r)
		return nil
	}
	if !force {
		m.aiState = "hint"
		return nil
	}
	m.aiState = "asking"
	return runAI(key)
}

func (m *Model) useAI(r *aiResult) {
	ev, err := applyAI(m.ev, r)
	if err != nil {
		m.aiState = err.Error()
		return
	}
	m.ev, m.aiState = ev, "done"
	m.focus = ev.StartDate
}

func (m Model) saveCmd(ev *parse.Event) tea.Cmd {
	save := m.o.Save
	return func() tea.Msg {
		if save == nil {
			return savedMsg{ev, fmt.Errorf("no save action")}
		}
		return savedMsg{ev, save(ev)}
	}
}

func (m Model) cancel() (tea.Model, tea.Cmd) {
	if m.o.Embedded {
		return m, func() tea.Msg { return CancelMsg{} }
	}
	return m, tea.Quit
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.SetSize(msg.Width, msg.Height)
		return m, nil

	case tea.FocusMsg: // back from another window: events may have changed
		m.refresh()
		return m, nil

	case aiMsg:
		current := m.ev != nil && aiInput(m.input.Value()) == msg.text
		if msg.err != nil {
			if current {
				m.aiState = msg.err.Error()
			}
			return m, nil
		}
		m.aiCache[msg.text] = msg.res
		if current {
			m.useAI(msg.res)
		}
		return m, nil

	case savedMsg:
		if msg.err != nil {
			m.status = red.Bold(true).Render("✗ " + msg.err.Error())
			return m, nil
		}
		if m.o.Embedded {
			return m, func() tea.Msg { return SavedMsg{msg.ev} }
		}
		ev := msg.ev
		when := ev.StartDate.Format("2006-01-02")
		if s, ok := ev.Start(); ok {
			when += s.Format(" 15:04")
		}
		m.status = green.Bold(true).Render(fmt.Sprintf("✓ added '%s' · %s · %s", ev.Title, when, ev.Calendar))
		m.refresh()
		m.vi.Clear(&m.input) // undoable: esc u brings the text back
		m.ev = nil
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "ctrl+q":
			return m.cancel()
		case "enter":
			verb := "adding…"
			if m.o.Editing {
				verb = "saving…"
			}
			switch {
			case m.ev == nil:
				m.status = yellow.Render("nothing to save")
			case m.ev.Title == "":
				m.status = red.Render("need a title")
			case m.aiState == "asking" && !m.confirm:
				m.confirm = true
				m.status = yellow.Render("aichat still parsing… enter again to save as shown")
			default:
				m.status = dim.Render(verb)
				return m, m.saveCmd(m.ev)
			}
			return m, nil
		case "ctrl+t":
			pool := m.o.Writable
			if len(pool) > 0 {
				i := -1
				for j, c := range pool {
					if c == m.curCal {
						i = j
					}
				}
				m.curCal = pool[(i+1)%len(pool)]
				m.status = magenta.Render("calendar → " + m.curCal)
			}
			return m, m.reparse()
		case "ctrl+l":
			m.refresh()
			m.status = dim.Render("refreshed")
			return m, nil
		case "ctrl+z":
			if m.vi.Undo(&m.input) {
				m.vi.clamp(&m.input)
				return m, m.reparse()
			}
			return m, nil
		case "ctrl+o":
			if m.o.Embedded {
				return m, func() tea.Msg { return CalendarMsg{} }
			}
			return m, nil
		case "ctrl+a":
			if !m.aiOn {
				m.status = yellow.Render("AI off (aichat missing or QUICKCAL_AI=off)")
				return m, nil
			}
			if m.ev != nil {
				delete(m.aiCache, aiInput(m.input.Value())) // force a fresh answer
			}
			return m, m.maybeAI(true)
		case "esc":
			if m.vi.mode == insertMode {
				m.vi.EnterNormal(&m.input)
				return m, m.syncPrompt()
			}
			if m.o.Embedded { // esc in normal mode leaves (vim-ish ":q")
				return m.cancel()
			}
			m.status = ""
		}
		// esc+key arriving together is read as alt+key: treat it as esc, then key
		if m.vi.mode == insertMode && msg.Alt && msg.Type == tea.KeyRunes {
			m.vi.EnterNormal(&m.input)
			msg.Alt = false
		}
		if m.vi.mode == normalMode {
			if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 {
				changed := false
				for i, r := range msg.Runes {
					if m.vi.mode == insertMode {
						rest := tea.KeyMsg{Type: tea.KeyRunes, Runes: msg.Runes[i:]}
						m.input, _ = m.input.Update(rest)
						changed = true
						break
					}
					changed = m.vi.Normal(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}, &m.input) || changed
				}
				if changed {
					return m, tea.Batch(m.syncPrompt(), m.reparse())
				}
				return m, m.syncPrompt()
			}
			if m.vi.Normal(msg, &m.input) {
				return m, tea.Batch(m.syncPrompt(), m.reparse())
			}
			return m, m.syncPrompt()
		}
	}

	var cmd tea.Cmd
	before := m.input.Value()
	m.input, cmd = m.input.Update(msg)
	if m.input.Value() == before {
		return m, cmd
	}
	return m, tea.Batch(cmd, m.reparse())
}

// syncPrompt shows the vi mode in the prompt and cursor.
func (m *Model) syncPrompt() tea.Cmd {
	want := cursor.CursorBlink
	if m.vi.mode == normalMode {
		m.input.Prompt, m.input.PromptStyle = "● ", yellow
		want = cursor.CursorStatic
	} else {
		m.input.Prompt, m.input.PromptStyle = "❯ ", green
	}
	if m.input.Cursor.Mode() == want {
		return nil
	}
	return m.input.Cursor.SetMode(want)
}

// ------------------------------------------------------------------ view

// fit truncates every line to width w (ANSI- and CJK-aware).
func fit(s string, w int) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = ansi.TruncateWc(l, w, "…")
	}
	return strings.Join(lines, "\n")
}

func (m Model) View() string {
	if m.w == 0 {
		return "loading…"
	}
	mm := &m // day() caches; View works on a copy anyway
	W := m.cw()
	entry := box("12").Width(W - 2).Render(m.input.View())
	hint := fit(dim.Render(" try: 'Dentist next fri 3pm remind 30m' · 'Gym every mon 7pm /work' · ':: notes'"), W)
	if m.o.Editing {
		hint = fit(magenta.Render(" ✎ editing an event: change any part, enter saves it"), W)
	}
	clash := mm.conflictSet()
	border := "4"
	if len(clash) > 0 {
		border = "1"
	}
	preview := box(border).Width(W - 2).Render(mm.previewText(W))
	month := box("8").Render(monthGrid(m.focus, midnight(time.Now())))
	dayTxt := renderDay(mm.day(m.focus), clash)
	monthW := lipgloss.Width(month)
	innerH := lipgloss.Height(month) - 2
	fixed := 3 + 1 + lipgloss.Height(preview) + lipgloss.Height(month) + 2
	innerH += min(max(m.h-fixed-2, 0), 16)
	dayLines := strings.Split(fit(dayTxt, W-monthW-4), "\n")
	if len(dayLines) > innerH-1 {
		dayLines = append(dayLines[:innerH-2], dim.Render(fmt.Sprintf("+%d more", len(dayLines)-innerH+2)))
	}
	dayBox := box("8").Width(W - monthW - 2).Height(innerH).
		Render(bold.Render(m.focus.Format("Mon 02 Jan")) + "\n" + strings.Join(dayLines, "\n"))
	body := lipgloss.JoinVertical(lipgloss.Left, preview, lipgloss.JoinHorizontal(lipgloss.Top, month, dayBox))
	enter, quit := " enter add ·", " ^q quit"
	if m.o.Editing {
		enter = " enter save ·"
	}
	if m.o.Embedded {
		quit = " ^o calendar · ^q back"
	}
	keys := yellow.Render("-- INSERT --") + dim.Render(enter+" esc normal · ^z undo · ^t cal · ^a AI · ^l refresh ·"+quit)
	if m.vi.mode == normalMode {
		pend := ""
		if len(m.vi.pending) > 0 || m.vi.count > 0 {
			pend = " " + bold.Render(strings.TrimLeft(fmt.Sprint(m.vi.count), "0")+string(m.vi.pending))
		}
		keys = yellow.Render("-- NORMAL --") + pend + dim.Render(enter+" i insert · u/^r undo/redo · dd clear · ^t cal · ^a AI ·"+quit)
	}
	ui := lipgloss.JoinVertical(lipgloss.Left, entry, hint, body, " "+fit(m.status, W-1), fit(" "+keys, W))
	return lipgloss.Place(m.w, m.h, lipgloss.Center, lipgloss.Center, ui)
}

func (m *Model) previewText(W int) string {
	ev := m.ev
	if ev == nil {
		return dim.Render("Type an event above…\n\n\n\n\n")
	}
	var b strings.Builder
	if ev.Title != "" {
		b.WriteString(bold.Render(ev.Title))
	} else {
		b.WriteString(dim.Italic(true).Render("Untitled"))
	}
	b.WriteString("\n\n")
	if s, ok := ev.Start(); ok {
		e := ev.End()
		endS := e.Format("15:04")
		if e.YearDay() != s.YearDay() {
			endS = e.Format("Mon 02 Jan 15:04")
		}
		d := e.Sub(s)
		dur := ""
		if h := int(d.Hours()); h > 0 {
			dur += fmt.Sprintf("%dh", h)
		}
		if mi := int(d.Minutes()) % 60; mi > 0 {
			dur += fmt.Sprintf("%dm", mi)
		}
		b.WriteString("📅 " + cyan.Render(s.Format("Mon, 02 Jan 2006")) + "\n")
		b.WriteString("🕒 " + cyan.Render(s.Format("15:04")+" → "+endS) + dim.Render(" ("+dur+")") + "\n")
	} else {
		when := ev.StartDate.Format("Mon, 02 Jan 2006")
		if !ev.EndDate.IsZero() && !ev.EndDate.Equal(ev.StartDate) {
			when += " → " + ev.EndDate.Format("Mon, 02 Jan 2006")
		}
		b.WriteString("📅 " + cyan.Render(when) + dim.Render("  all-day") + "\n")
	}
	if ev.Location != "" {
		b.WriteString("📍 " + green.Render(ev.Location) + "\n")
	}
	b.WriteString("📒 " + magenta.Render(ev.Calendar) + "\n")
	if ev.Repeat != "" {
		r := ev.Repeat
		if !ev.Until.IsZero() {
			r += " until " + ev.Until.Format("2006-01-02")
		}
		b.WriteString("🔁 " + yellow.Render(r) + "\n")
	}
	if ev.Alarm != "" {
		b.WriteString("⏰ " + yellow.Render(ev.Alarm+" before") + "\n")
	}
	if ev.Description != "" {
		b.WriteString("📝 " + dim.Render(ev.Description) + "\n")
	}
	switch m.aiState {
	case "":
	case "done":
		b.WriteString(magenta.Render("✨ parsed by aichat") + "\n")
	case "hint":
		sent, _ := aiSent(aiInput(m.input.Value()))
		b.WriteString(fit(dim.Render("✨ ctrl+a sends “"+sent+"” to "+aiTarget()), W-4) + "\n")
	case "asking":
		b.WriteString(dim.Render("✨ asking "+aiTarget()+"…") + "\n")
	default:
		b.WriteString(fit(yellow.Render("✨ "+m.aiState), W-4) + "\n")
	}
	for _, n := range ev.Notes {
		b.WriteString(yellow.Bold(true).Render("⚠ "+n) + "\n")
	}
	if _, timed := ev.Start(); timed {
		if conf := m.conflicts(); len(conf) > 0 {
			b.WriteString("\n" + red.Bold(true).Render(fmt.Sprintf("⚠ conflicts with %d event(s):", len(conf))) + "\n")
			for _, k := range conf {
				line := "  " + red.Render(fmtSpan(k, ev.StartDate)) + " " + k.Color + "[" + k.Cal + "]\x1b[0m " + k.Title
				b.WriteString(fit(line, W-4) + "\n")
			}
		} else {
			b.WriteString(green.Render("✓ no conflicts") + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// conflicts returns existing timed events overlapping the input (all-day
// events never conflict), leaving out the event being edited.
func (m *Model) conflicts() []Event {
	ev := m.ev
	if ev == nil {
		return nil
	}
	s, ok := ev.Start()
	if !ok {
		return nil
	}
	e := ev.End()
	var es time.Time
	if m.edited != nil {
		es, _ = m.edited.Start()
	}
	seen := map[string]bool{}
	var out []Event
	for d := midnight(s); d.Before(e); d = d.AddDate(0, 0, 1) {
		for _, k := range m.day(d) {
			key := k.Cal + "|" + k.Title + "|" + k.Start.String()
			if k.AllDay || seen[key] || !(k.Start.Before(e) && s.Before(k.End)) {
				continue
			}
			// the edited event itself: same start, parsed title inside the real
			// one ("Weekly sync" parses as "sync" + weekly)
			if m.edited != nil && k.Start.Equal(es) && strings.Contains(k.Title, m.edited.Title) {
				continue
			}
			seen[key] = true
			out = append(out, k)
		}
	}
	return out
}

func (m *Model) conflictSet() map[string]bool {
	set := map[string]bool{}
	for _, k := range m.conflicts() {
		set[k.Cal+"|"+k.Title+"|"+k.Start.String()] = true
	}
	return set
}

// fmtSpan shows HH:MM-HH:MM, adding the date when the event spans other days.
func fmtSpan(k Event, day time.Time) string {
	if k.AllDay {
		return "all-day"
	}
	f := func(t time.Time) string {
		if t.Year() == day.Year() && t.YearDay() == day.YearDay() {
			return t.Format("15:04")
		}
		return t.Format("01/02 15:04")
	}
	return f(k.Start) + "-" + f(k.End)
}

func renderDay(evs []Event, clash map[string]bool) string {
	if len(evs) == 0 {
		return green.Render("free ✓")
	}
	var lines []string
	for _, k := range evs {
		span := k.Color + fmtSpan(k, k.Start) + "\x1b[0m"
		if clash[k.Cal+"|"+k.Title+"|"+k.Start.String()] {
			span = red.Bold(true).Render("✗ " + fmtSpan(k, k.Start))
		}
		lines = append(lines, span+" "+k.Title)
	}
	return strings.Join(lines, "\n")
}

func monthGrid(focus, today time.Time) string {
	var b strings.Builder
	b.WriteString(bold.Render(fmt.Sprintf("%-20s", centre(focus.Format("January 2006"), 20))) + "\n")
	b.WriteString(dim.Render("Mo Tu We Th Fr Sa Su") + "\n")
	first := time.Date(focus.Year(), focus.Month(), 1, 0, 0, 0, 0, focus.Location())
	d := first.AddDate(0, 0, -((int(first.Weekday()) + 6) % 7)) // back to Monday
	for d.Month() == focus.Month() || d.Before(first) {
		for i := range 7 {
			st := lipgloss.NewStyle()
			switch {
			case d.Equal(focus):
				st = st.Bold(true).Background(lipgloss.Color("#ffd75f")).Foreground(lipgloss.Color("#000000"))
			case d.Equal(today):
				st = st.Bold(true).Underline(true)
			case d.Month() != focus.Month():
				st = dim
			case i >= 5:
				st = red
			}
			b.WriteString(st.Render(fmt.Sprintf("%2d", d.Day())))
			if i < 6 {
				b.WriteString(" ")
			}
			d = d.AddDate(0, 0, 1)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func centre(s string, w int) string {
	pad := max(w-len(s), 0)
	return strings.Repeat(" ", pad/2) + s
}

// Reset clears the input for the next event and shows status (used by
// `qkal add`, which stays open after each save).
func (m *Model) Reset(status string) {
	m.vi.Clear(&m.input) // undoable: esc u brings the text back
	m.ev, m.edited, m.aiState = nil, nil, ""
	m.o.Editing = false
	m.focus = midnight(m.o.ref())
	m.dayCache = map[string][]Event{}
	m.status = green.Bold(true).Render(status)
}
