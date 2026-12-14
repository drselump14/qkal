// qkal: a small ikhal-like calendar TUI for khal with day/week/month views,
// vim keys and a natural-language add/edit screen (package quickadd).
package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/drselump14/qkal/parse"
	"github.com/drselump14/qkal/quickadd"
)

type viewKind int

const (
	viewDay viewKind = iota
	viewWeek
	viewMonth
	viewAgenda
)

var viewNames = []string{"Day", "Week", "Month", "Agenda"}

type mode int

const (
	modeNormal mode = iota
	modeAdd
	modeDetail
	modeHelp
	modeConfirm
	modeQuick // quickadd screen (n / e)
	modeSearch
)

type model struct {
	cfg  khalConfig
	view viewKind
	mode mode
	cur  time.Time // cursor date (midnight)
	sel  int       // selected event index in cache[cur], -1 = none
	w, h int

	scroll int // first visible slot of the timeline

	cache   map[string][]Event // "2006-01-02" -> sorted events
	loaded  map[string]bool    // "2006-01" months fetched
	loading map[string]bool

	count   string // vim count prefix
	pending string // first key of a two-key command (g)

	input      textinput.Model
	addCal     string          // default calendar for quick add (ctrl+t cycles)
	store      *store          // parsed .ics files, shared across model copies
	qa         *quickadd.Model // open quickadd screen (modeQuick)
	qaVerb     string          // "added" / "saved" for the status line
	parked     *quickadd.Model // add/edit draft hidden by ctrl+o
	parkVerb   string          // its qaVerb
	yanked     *Event          // y: event to paste with p
	addSession bool            // started as `qkal add`: stays on the add screen
	addOnce    bool            // `qkal add --text`: closes once the event is added
	addedOnce  string          // its title, then
	editing    *Event          // event being edited on the quickcal line, nil when adding
	editFrom   string          // the quickcal text the edit started from
	srch       *search         // `/` search state, kept between opens
	focus      *Event          // search hit to select once its month is loaded
	syncing    bool            // sync command running (syncer.go)
	syncAgain  bool            // a write came in mid-sync: run once more
	status     string
	err        string
}

// slot is the minutes per timeline row: as few as possible while the whole
// day still fits the window (5..60); below 24 rows the timeline scrolls.
func (m model) slot() int {
	rows := m.timelineRows()
	if rows <= 0 {
		return 30
	}
	return min(60, max(5, (24*60+rows-1)/rows))
}

type monthMsg struct {
	key string
	evs []Event
	err error
}

type execDoneMsg struct{ err error }

func monthKey(t time.Time) string { return t.Format("2006-01") }
func dayKey(t time.Time) string   { return t.Format("2006-01-02") }

func today() time.Time { return midnight(time.Now()) }

func newModel(view viewKind, start time.Time) model {
	ti := textinput.New()
	ti.Prompt = "+ "
	ti.Placeholder = "Lunch with Ana 12:30 for 90m at Sushiro /work"
	ti.CharLimit = 300
	cfg := loadConfig()
	m := model{
		cfg: cfg, view: view, cur: start, sel: -1,
		cache: map[string][]Event{}, loaded: map[string]bool{}, loading: map[string]bool{},
		input: ti, addCal: cfg.defaultCal, store: newStore(cfg),
	}
	return m
}

func (m model) Init() tea.Cmd {
	if m.qa != nil { // `qkal add` starts on the add screen
		return tea.Batch(m.ensureLoaded(), m.qa.Init())
	}
	return m.ensureLoaded()
}

func loadMonthCmd(st *store, key string) tea.Cmd {
	return func() tea.Msg {
		first, _ := time.ParseInLocation("2006-01", key, time.Local)
		last := first.AddDate(0, 1, -1)
		return monthMsg{key, st.between(first, last), nil}
	}
}

// visibleRange is the span of dates the current view shows.
func (m model) visibleRange() (time.Time, time.Time) {
	switch m.view {
	case viewDay:
		return m.cur, m.cur
	case viewWeek:
		s := m.weekStart(m.cur)
		return s, s.AddDate(0, 0, 6)
	case viewAgenda:
		return m.cur.AddDate(0, 0, -agendaBack), m.cur.AddDate(0, 0, agendaAhead)
	default:
		first := time.Date(m.cur.Year(), m.cur.Month(), 1, 0, 0, 0, 0, time.Local)
		s := m.weekStart(first)
		last := first.AddDate(0, 1, -1)
		e := m.weekStart(last).AddDate(0, 0, 6)
		return s, e
	}
}

func (m model) weekStart(d time.Time) time.Time {
	off := (int(d.Weekday()) - int(m.cfg.firstDay) + 7) % 7
	return d.AddDate(0, 0, -off)
}

func (m *model) ensureLoaded() tea.Cmd {
	s, e := m.visibleRange()
	var cmds []tea.Cmd
	for d := time.Date(s.Year(), s.Month(), 1, 0, 0, 0, 0, time.Local); !d.After(e); d = d.AddDate(0, 1, 0) {
		k := monthKey(d)
		if !m.loaded[k] && !m.loading[k] {
			m.loading[k] = true
			cmds = append(cmds, loadMonthCmd(m.store, k))
		}
	}
	return tea.Batch(cmds...)
}

func (m *model) reloadAll() tea.Cmd {
	m.store.invalidate()
	m.loaded = map[string]bool{}
	m.loading = map[string]bool{}
	return m.ensureLoaded()
}

func (m *model) applyMonth(msg monthMsg) {
	delete(m.loading, msg.key)
	if msg.err != nil {
		m.err = msg.err.Error()
		return
	}
	m.loaded[msg.key] = true
	first, _ := time.ParseInLocation("2006-01", msg.key, time.Local)
	next := first.AddDate(0, 1, 0)
	for d := first; d.Before(next); d = d.AddDate(0, 0, 1) {
		delete(m.cache, dayKey(d))
	}
	for _, e := range msg.evs {
		for _, d := range e.days() {
			if d.Before(first) || !d.Before(next) {
				continue
			}
			k := dayKey(d)
			m.cache[k] = append(m.cache[k], e)
		}
	}
	for d := first; d.Before(next); d = d.AddDate(0, 0, 1) {
		sortEvents(m.cache[dayKey(d)])
	}
	m.clampSel()
}

func (m model) dayEvents(d time.Time) []Event { return m.cache[dayKey(d)] }

func (m *model) clampSel() {
	n := len(m.dayEvents(m.cur))
	if n == 0 {
		m.sel = -1
	} else if m.sel >= n {
		m.sel = n - 1
	}
}

// moveTo changes the cursor date and picks a sensible selected event.
func (m *model) moveTo(d time.Time) tea.Cmd {
	m.cur = midnight(d)
	m.sel = -1
	evs := m.dayEvents(m.cur)
	if len(evs) > 0 {
		m.sel = 0
		now := time.Now()
		if m.cur.Equal(today()) { // first event not yet over
			for i, e := range evs {
				if !e.AllDay && e.End.After(now) {
					m.sel = i
					break
				}
			}
		}
	}
	m.scrollToSel()
	return m.ensureLoaded()
}

func (m model) timelineRows() int {
	switch m.view {
	case viewDay:
		return max(4, m.bodyH()-m.allDayRows(m.cur, m.cur)-1)
	case viewWeek:
		s := m.weekStart(m.cur)
		return max(4, m.bodyH()-m.allDayRows(s, s.AddDate(0, 0, 6))-2)
	}
	return 0
}

func (m *model) scrollToSel() {
	rows := m.timelineRows()
	if rows == 0 {
		return
	}
	evs := m.dayEvents(m.cur)
	if m.sel < 0 || m.sel >= len(evs) || evs[m.sel].AllDay {
		return
	}
	e := evs[m.sel]
	startSlot := 0
	if midnight(e.Start).Equal(m.cur) {
		startSlot = (e.Start.Hour()*60 + e.Start.Minute()) / m.slot()
	}
	if startSlot < m.scroll {
		m.scroll = max(0, startSlot-1)
	} else if startSlot >= m.scroll+rows-1 {
		m.scroll = startSlot - rows + 3
	}
	m.clampScroll()
}

func (m *model) clampScroll() {
	maxScroll := max(0, (24*60+m.slot()-1)/m.slot()-m.timelineRows())
	m.scroll = min(max(m.scroll, 0), maxScroll)
}

func (m *model) takeCount() int {
	n, err := strconv.Atoi(m.count)
	m.count = ""
	if err != nil || n < 1 {
		return 1
	}
	return min(n, 999)
}

func (m *model) shiftPeriod(n int) tea.Cmd {
	switch m.view {
	case viewDay:
		return m.moveTo(m.cur.AddDate(0, 0, n))
	case viewWeek, viewAgenda:
		return m.moveTo(m.cur.AddDate(0, 0, 7*n))
	default:
		first := time.Date(m.cur.Year(), m.cur.Month()+time.Month(n), 1, 0, 0, 0, 0, time.Local)
		day := min(m.cur.Day(), first.AddDate(0, 1, -1).Day())
		return m.moveTo(first.AddDate(0, 0, day-1))
	}
}

func (m *model) periodBounds() (time.Time, time.Time) {
	switch m.view {
	case viewDay:
		return m.cur, m.cur
	case viewWeek, viewAgenda:
		s := m.weekStart(m.cur)
		return s, s.AddDate(0, 0, 6)
	default:
		f := time.Date(m.cur.Year(), m.cur.Month(), 1, 0, 0, 0, 0, time.Local)
		return f, f.AddDate(0, 1, -1)
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.mode == modeQuick && m.qa != nil {
		switch mm := msg.(type) {
		case monthMsg: // keep the calendar loading underneath
			m.applyMonth(mm)
			return m, nil
		case syncDoneMsg:
			return m, m.syncDone(mm)
		}
		return m.updateQuick(msg)
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		first := m.w == 0
		m.w, m.h = msg.Width, msg.Height
		if first { // start a couple of hours before now (when the day doesn't fit)
			m.scroll = max(0, (time.Now().Hour()-2)*60/m.slot())
		}
		m.input.Width = max(10, m.w-4)
		m.clampScroll()
		return m, nil
	case monthMsg:
		wasEmpty := m.sel < 0
		m.applyMonth(msg)
		if wasEmpty && m.sel < 0 {
			m.selectDefault()
		}
		m.applyFocus()
		return m, nil
	case writeDoneMsg:
		if msg.err != nil {
			m.status, m.err = "", msg.err.Error()
			if msg.reopen { // keep the typed line so nothing is lost
				m.mode = modeAdd
				if m.editing != nil {
					m.input.Prompt = "✎ "
				}
				return m, m.input.Focus()
			}
			return m, nil
		}
		m.status = msg.what
		if msg.reopen {
			m.editing = nil
			m.input.SetValue("")
		}
		cmd := m.reloadAll()
		return m, tea.Batch(cmd, m.moveTo(msg.day), m.syncAfterWrite())
	case syncDoneMsg:
		return m, m.syncDone(msg)
	case searchAIMsg:
		if m.srch != nil {
			current := strings.TrimSpace(m.srch.input.Value()) == msg.text
			if msg.err != nil {
				if current {
					m.srch.aiState = msg.err.Error()
				}
				return m, nil
			}
			m.srch.aiCache[msg.text] = msg.res
			if current {
				m.srch.applySearchAI(msg.res)
			}
		}
		return m, nil
	case searchSemanticMsg:
		if m.srch != nil {
			current := strings.TrimSpace(m.srch.input.Value()) == msg.text
			if msg.err != nil {
				if current {
					m.srch.aiState = msg.err.Error()
				}
				return m, nil
			}
			m.srch.semanticCache[msg.text] = msg.titles
			if current {
				m.srch.applySemanticMatch(msg.titles)
			}
		}
		return m, nil
	case execDoneMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
		}
		return m, m.reloadAll()
	case tea.KeyMsg:
		m.err = ""
		switch m.mode {
		case modeAdd:
			return m.updateAdd(msg)
		case modeConfirm:
			return m.updateConfirm(msg)
		case modeSearch:
			return m.updateSearch(msg)
		case modeDetail, modeHelp:
			switch msg.String() {
			case "ctrl+c":
				return m, tea.Quit
			case "e", "D", "x":
				if m.mode == modeDetail {
					m.mode = modeNormal
					return m.updateNormal(msg)
				}
			}
			m.mode = modeNormal
			return m, nil
		}
		// fast typing can arrive as one multi-rune key ("3l"); replay each rune
		if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && !msg.Paste {
			var cmds []tea.Cmd
			var next tea.Model = m
			for _, r := range msg.Runes {
				var cmd tea.Cmd
				next, cmd = next.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
				cmds = append(cmds, cmd)
			}
			return next, tea.Batch(cmds...)
		}
		return m.updateNormal(msg)
	}
	if m.mode == modeSearch && m.srch != nil {
		var cmd tea.Cmd
		m.srch.input, cmd = m.srch.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *model) selectDefault() {
	evs := m.dayEvents(m.cur)
	if len(evs) == 0 {
		return
	}
	cur := m.cur
	m.moveTo(cur)
}

func (m model) updateNormal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	m.status = ""

	if m.pending == "g" {
		m.pending = ""
		if k == "g" {
			m.count = ""
			s, _ := m.periodBounds()
			return m, m.moveTo(s)
		}
	}
	if len(k) == 1 && k[0] >= '0' && k[0] <= '9' && !(k == "0" && m.count == "") {
		m.count += k
		return m, nil
	}

	switch k {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.count = ""
		return m, nil
	case "?":
		m.mode = modeHelp
		return m, nil

	case "h", "left":
		return m, m.moveTo(m.cur.AddDate(0, 0, -m.takeCount()))
	case "l", "right":
		return m, m.moveTo(m.cur.AddDate(0, 0, m.takeCount()))
	case "J":
		if m.view == viewMonth { // month: J/K page months, like H/L
			return m, m.shiftPeriod(m.takeCount())
		}
		return m, m.moveTo(m.cur.AddDate(0, 0, 7*m.takeCount()))
	case "K":
		if m.view == viewMonth {
			return m, m.shiftPeriod(-m.takeCount())
		}
		return m, m.moveTo(m.cur.AddDate(0, 0, -7*m.takeCount()))
	case "j", "down", "ctrl+n":
		return m, m.stepSel(m.takeCount())
	case "k", "up", "ctrl+p":
		return m, m.stepSel(-m.takeCount())
	case "L", "]", "pgdown":
		return m, m.shiftPeriod(m.takeCount())
	case "H", "[", "pgup":
		return m, m.shiftPeriod(-m.takeCount())
	case "t", ".":
		m.count = ""
		return m, m.moveTo(today())
	case "g":
		m.pending = "g"
		return m, nil
	case "G":
		m.count = ""
		_, e := m.periodBounds()
		return m, m.moveTo(e)
	case "0", "^":
		return m, m.moveTo(m.weekStart(m.cur))
	case "$":
		return m, m.moveTo(m.weekStart(m.cur).AddDate(0, 0, 6))

	case "ctrl+e":
		m.scroll += m.takeCount()
		m.clampScroll()
	case "ctrl+y":
		m.scroll -= m.takeCount()
		m.clampScroll()
	case "ctrl+d":
		m.scroll += m.timelineRows() / 2
		m.clampScroll()
	case "ctrl+u":
		m.scroll -= m.timelineRows() / 2
		m.clampScroll()

	case "d", "1":
		return m, m.setView(viewDay)
	case "w", "2":
		return m, m.setView(viewWeek)
	case "m", "3":
		return m, m.setView(viewMonth)
	case "a", "s", "4":
		return m, m.setView(viewAgenda)
	case "tab":
		return m, m.setView((m.view + 1) % 4)
	case "shift+tab":
		return m, m.setView((m.view + 3) % 4)

	case "enter":
		switch {
		case m.sel >= 0:
			m.mode = modeDetail
		case m.view == viewMonth:
			return m, m.setView(viewDay)
		}
	case "ctrl+o": // back to the add/edit draft parked by ctrl+o
		if m.parked != nil {
			m.qa, m.parked, m.qaVerb = m.parked, nil, m.parkVerb
			m.qa.SetSize(m.w, m.h)
			m.mode = modeQuick
			return m, nil
		}
		return m.openQuick(quickadd.Options{}, "added")
	case "n", "A": // new event on the quickadd screen, on the cursor day
		return m.openQuick(quickadd.Options{}, "added")
	case "o", "i": // inline quick add on the cursor day (quickcal syntax)
		m.mode = modeAdd
		m.editing = nil
		m.input.Prompt = "+ "
		m.input.SetValue("")
		return m, m.input.Focus()
	case "e":
		return m.startEdit()
	case "y": // yank (copy) the selected event
		e, ok := m.selected()
		if !ok {
			m.err = "no event selected"
			return m, nil
		}
		m.yanked = &e
		m.status = "yanked: " + e.Title + " · p pastes on the cursor day, Y duplicates via the add screen"
		return m, nil
	case "p": // paste the yanked event onto the cursor day, same time
		if m.yanked == nil {
			m.err = "nothing yanked (y copies the selected event)"
			return m, nil
		}
		ev := copyTo(*m.yanked, m.cur, m.cfg)
		m.status = "pasting…"
		return m, writeCmd("pasted: "+ev.Title+" · "+m.cur.Format("Mon Jan 2"), m.cur, false, func() error { return m.createICS(ev) })
	case "Y": // duplicate via the add screen, pre-filled, to change date or details first
		e, ok := m.selected()
		if !ok {
			m.err = "no event selected"
			return m, nil
		}
		e.Rule = "" // a copy of one occurrence, not the series
		return m.openQuick(quickadd.Options{Initial: quickText(e), Default: e.Cal}, "added")
	case "D", "x":
		if _, ok := m.selected(); !ok {
			m.err = "no event selected"
			return m, nil
		}
		m.mode = modeConfirm
	case "/":
		return m.openSearch()
	case "r", "ctrl+l":
		m.status = "reloading…"
		return m, m.reloadAll()
	case "S": // sync now (vdirsyncer), then reload
		cmd := m.startSync(true)
		if cmd != nil || m.syncing {
			m.status = "syncing…"
		}
		return m, cmd
	}
	m.count = ""
	return m, nil
}

func (m *model) setView(v viewKind) tea.Cmd {
	m.view = v
	m.count = ""
	m.clampScroll()
	m.scrollToSel()
	return m.ensureLoaded()
}

// stepSel moves the selection n events forward (or back), continuing into
// the next (previous) day that has events, so j/k walk every event in turn.
// Day view never leaves its day.
func (m *model) stepSel(n int) tea.Cmd {
	dir := 1
	if n < 0 {
		dir, n = -1, -n
	}
	var cmd tea.Cmd
	for ; n > 0; n-- {
		evs := m.dayEvents(m.cur)
		if m.sel < 0 && len(evs) > 0 {
			m.sel = 0
			if dir < 0 {
				m.sel = len(evs) - 1
			}
			continue
		}
		if next := m.sel + dir; len(evs) > 0 && m.sel >= 0 && next >= 0 && next < len(evs) {
			m.sel = next
			continue
		}
		if m.view == viewMonth { // spatial: off the cell's bottom/top -> cell below/above
			m.cur = m.cur.AddDate(0, 0, 7*dir)
			m.sel = -1
			if evs := m.dayEvents(m.cur); len(evs) > 0 {
				m.sel = 0
				if dir < 0 {
					m.sel = len(evs) - 1
				}
			}
			cmd = m.ensureLoaded()
			continue
		}
		if m.view == viewDay { // day view stays on its day: scroll the timeline instead
			m.scroll += dir * 2 * n
			m.clampScroll()
			return nil
		}
		d, ok := m.nextEventDay(dir)
		if !ok {
			m.status = "no more events loaded"
			break
		}
		m.cur = d
		m.sel = 0
		if dir < 0 {
			m.sel = len(m.dayEvents(d)) - 1
		}
		cmd = m.ensureLoaded()
	}
	m.scrollToSel()
	return cmd
}

// nextEventDay finds the nearest day after (dir=1) or before (dir=-1) the
// cursor that has events, searching only months already loaded.
func (m *model) nextEventDay(dir int) (time.Time, bool) {
	for d := m.cur.AddDate(0, 0, dir); ; d = d.AddDate(0, 0, dir) {
		if !m.loaded[monthKey(d)] {
			return time.Time{}, false
		}
		if len(m.dayEvents(d)) > 0 {
			return d, true
		}
	}
}

// ------------------------------------------------------------- quick add

// addNow is the reference time for quickcal's parser: the real clock when
// the cursor is on today, else midnight of the cursor date, so "3pm" lands
// on the selected day and "tomorrow" means the day after it.
func (m model) addNow() time.Time {
	if m.cur.Equal(today()) {
		return time.Now()
	}
	return m.cur
}

func (m model) parsed() *parse.Event {
	v := strings.TrimSpace(m.input.Value())
	if v == "" {
		return nil
	}
	def := m.addCal
	if m.editing != nil {
		def = m.editing.Cal
	}
	return parse.Parse(v, m.cfg.cals, def, m.addNow())
}

func (m model) updateAdd(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "ctrl+c":
		m.mode = modeNormal
		m.input.Blur()
		if m.editing != nil {
			m.editing = nil
			m.input.SetValue("")
			m.input.Prompt = "+ "
		}
		return m, nil
	case "ctrl+t":
		if len(m.cfg.cals) > 0 {
			i := 0
			for j, c := range m.cfg.cals {
				if c == m.addCal {
					i = j + 1
				}
			}
			m.addCal = m.cfg.cals[i%len(m.cfg.cals)]
		}
		return m, nil
	case "enter":
		return m.submitLine()
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

// conflicts returns loaded timed events overlapping ev.
func (m model) conflicts(ev *parse.Event) []Event {
	s, ok := ev.Start()
	if !ok {
		return nil
	}
	e := ev.End()
	seen := map[string]bool{}
	var out []Event
	for d := midnight(s); d.Before(e); d = d.AddDate(0, 0, 1) {
		for _, k := range m.dayEvents(d) {
			if m.editing != nil && k.UID == m.editing.UID {
				continue // the event being edited
			}
			if k.Overlaps(s, e) && !seen[k.key()] {
				seen[k.key()] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// ------------------------------------------------------------------ main

func main() {
	if len(os.Args) > 1 && os.Args[1] == "config" {
		runConfig(os.Args[2:])
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "events" {
		runEvents(os.Args[2:])
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "add" {
		fixPath()
		detectTheme()
		runAdd(os.Args[2:])
		return
	}
	viewFlag := flag.String("view", "day", "initial view: day, week, month or agenda")
	dateFlag := flag.String("date", "", "initial date (YYYY-MM-DD), default today")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: qkal [-view day|week|month|agenda] [-date YYYY-MM-DD]\n       qkal add [--fit | --text TEXT | -n TEXT | -x TEXT]   quick add (see qkal add -h)\n       qkal events [--from DATE] [--to DATE] [--json]   events by day\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	fixPath()

	v := viewDay
	switch strings.ToLower(*viewFlag) {
	case "w", "week":
		v = viewWeek
	case "m", "month":
		v = viewMonth
	case "a", "s", "agenda", "list", "schedule":
		v = viewAgenda
	}
	start := today()
	if *dateFlag != "" {
		d, err := time.ParseInLocation("2006-01-02", *dateFlag, time.Local)
		if err != nil {
			fmt.Fprintln(os.Stderr, "qkal: bad -date:", err)
			os.Exit(2)
		}
		start = d
	}
	if len(loadConfig().cals) == 0 {
		fmt.Fprintln(os.Stderr, "qkal: no calendars in", khalConfigPath())
		os.Exit(1)
	}

	detectTheme()
	m := newModel(v, start)
	m.cur = start
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	waitSyncs()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
