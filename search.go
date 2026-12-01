package main

// Search (`/`): a fuzzy list over events from searchBacks[back] years before
// to searchAhead after today, all local; ctrl+b widens the past. Enter jumps to the event's day and
// selects it. Every occurrence of a repeating event is listed; `/` again
// reopens the last search where it was left.

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

const searchAhead = 2 // years

// searchBacks are the past ranges ctrl+b steps through (years; the last one
// stands for everything); the first is the default.
var searchBacks = []int{2, 5, 10, 50}

type search struct {
	input  textinput.Model
	all    []Event // every occurrence in the search window
	shown  []Event
	cursor int
	offset int
	back   int // index into searchBacks
	st     *store
	q      query // the parsed input
}

func newSearch() *search {
	ti := textinput.New()
	ti.Prompt = "/ "
	ti.Placeholder = "titles, people, places, notes, dates (\"with tanaka last month\")…"
	ti.CharLimit = 200
	return &search{input: ti}
}

// openSearch shows the search screen; the event list is rebuilt each time so
// edits since the last search show up.
func (m model) openSearch() (model, tea.Cmd) {
	if m.srch == nil {
		m.srch = newSearch()
	}
	s := m.srch
	s.load(m.store)
	s.input.Width = max(10, min(60, m.w-40))
	s.refilter()
	m.mode = modeSearch
	return m, s.input.Focus()
}

// load reads every occurrence in the current window.
func (s *search) load(st *store) {
	s.st = st
	td := today()
	s.all = st.between(td.AddDate(-searchBacks[s.back], 0, 0), td.AddDate(searchAhead, 0, 0))
	sortByDate(s.all)
}

func (s *search) backLabel() string {
	if s.back == len(searchBacks)-1 {
		return "all past"
	}
	return fmt.Sprintf("past %dy", searchBacks[s.back])
}

// refilter parses the input (see query.go): a date phrase narrows the events
// to its range, read straight from the store so it may lie outside the
// default window; with only a date phrase, every event in the range is listed.
func (s *search) refilter() {
	var first time.Weekday = time.Monday
	if s.st != nil {
		first = s.st.cfg.firstDay
	}
	s.q = parseQuery(s.input.Value(), today(), first)
	evs := s.all
	if s.q.ranged() && s.st != nil {
		evs = s.st.between(s.q.lo, s.q.hi)
	}
	if s.q.ranged() && len(s.q.words) == 0 {
		s.shown = evs
		sortByDate(s.shown)
	} else {
		s.shown = rankLocal(evs, strings.Join(s.q.words, " "), time.Now())
	}
	if s.cursor >= len(s.shown) {
		s.cursor = max(0, len(s.shown)-1)
	}
}

func searchKey(s string) string { return strings.ToLower(normKana(s)) }

// onlineText lets "online", "zoom", "video call" and "オンライン" find call links.
func onlineText(kind string) string {
	if kind == "" {
		return ""
	}
	return kind + " online video call オンライン"
}

// field weights (percent): a title hit counts most
var searchFields = []struct {
	get    func(Event) string
	weight int
	subseq bool // also allow fzf-style subsequence matches (short fields only)
}{
	{func(e Event) string { return e.Title }, 100, true},
	{func(e Event) string { return e.Location }, 50, false},
	{func(e Event) string { return e.People }, 90, false},
	{func(e Event) string { return onlineText(e.Online) }, 60, false},
	{func(e Event) string { return e.Cal }, 40, true},
	{func(e Event) string { return e.Description }, 30, false},
}

// rankLocal returns the matches in date order. Every query word has to match
// some field, exactly or fuzzily (see matchWord); when some events match every
// word well (a typo at worst), loose matches (letters in order, short-word
// hits deep in the notes) are left out. An empty query lists upcoming events.
func rankLocal(all []Event, q string, now time.Time) []Event {
	words := strings.Fields(searchKey(q))
	var out []Event
	if len(words) == 0 {
		for _, e := range all {
			if !e.End.Before(now) {
				out = append(out, e)
			}
		}
		return out
	}
	var strong, weak []Event
	keys := make([]string, len(searchFields))
	for _, e := range all {
		for i, f := range searchFields {
			keys[i] = searchKey(f.get(e))
		}
		worst := 1 << 30
		for _, w := range words {
			best := 0
			for i, f := range searchFields {
				best = max(best, matchWord(w, keys[i], f.subseq)*f.weight/100)
			}
			worst = min(worst, best)
			if best == 0 {
				break
			}
		}
		switch {
		case worst >= strongMatch:
			strong = append(strong, e)
		case worst > 0:
			weak = append(weak, e)
		}
	}
	if len(strong) > 0 {
		out = strong
	} else {
		out = weak
	}
	sortByDate(out)
	return out
}

// sortByDate: by day, then all-day first, then start time.
func sortByDate(evs []Event) {
	sort.SliceStable(evs, func(i, j int) bool {
		a, b := evs[i], evs[j]
		if da, db := midnight(a.Start), midnight(b.Start); !da.Equal(db) {
			return da.Before(db)
		}
		if a.AllDay != b.AllDay {
			return a.AllDay
		}
		if !a.Start.Equal(b.Start) {
			return a.Start.Before(b.Start)
		}
		return a.Title < b.Title
	})
}

// strongMatch: an exact or typo-level title hit, or an exact
// place/calendar/notes hit; letters-in-order and notes typos are weaker
const strongMatch = 30

// firstUpcoming is the index of the first event not yet over (else the last).
func firstUpcoming(evs []Event, now time.Time) int {
	for i, e := range evs {
		if !e.End.Before(now) {
			return i
		}
	}
	return max(0, len(evs)-1)
}

// matchWord scores query word w against text (both lowercased), 0 = no match:
//
//	substring                        100 (+20 at a word start)
//	a word within 1–2 typos          70 / 60  (words of 4+ letters)
//	a word's start within the typos  55 / 45  ("dentsit" ~ "dentist…")
//	letters in order, close together 25       (fzf style: "dnr" ~ "dinner")
func matchWord(w, text string, subseq bool) int {
	if text == "" {
		return 0
	}
	if i := strings.Index(text, w); i >= 0 {
		if i == 0 || !isWordRune(lastRune(text[:i])) {
			return 120
		}
		return 100
	}
	wr := []rune(w)
	if len(wr) >= 4 {
		allow := 1
		if len(wr) >= 8 {
			allow = 2
		}
		best := 0
		for _, tok := range strings.FieldsFunc(text, func(r rune) bool { return !isWordRune(r) }) {
			tr := []rune(tok)
			if d := len(tr) - len(wr); d >= -allow && d <= allow {
				if k := editDist(wr, tr); k <= allow {
					best = max(best, 80-10*k)
				}
			}
			if len(tr) > len(wr) {
				if k := editDist(wr, tr[:len(wr)]); k <= allow {
					best = max(best, 65-10*k)
				}
			}
		}
		if best > 0 {
			return best
		}
	}
	if subseq && len(wr) >= 3 && subsequence(wr, []rune(text), 2*len(wr)+2) {
		return 25
	}
	return 0
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func lastRune(s string) rune {
	r := []rune(s)
	return r[len(r)-1]
}

// subsequence: w's runes appear in order in t within a window of maxSpan.
func subsequence(w, t []rune, maxSpan int) bool {
	for start := range t {
		if t[start] != w[0] {
			continue
		}
		j := 1
		for i := start + 1; i < len(t) && i-start < maxSpan && j < len(w); i++ {
			if t[i] == w[j] {
				j++
			}
		}
		if j == len(w) {
			return true
		}
	}
	return false
}

// editDist is the optimal string alignment distance (typos incl. swapped letters).
func editDist(a, b []rune) int {
	prev2 := make([]int, len(b)+1)
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(b)]
}

func (m model) updateSearch(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := m.srch
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		if s.input.Value() != "" {
			s.input.SetValue("")
			s.refilter()
			s.cursor, s.offset = 0, 0
		} else {
			m.mode = modeNormal
			s.input.Blur()
		}
		return m, nil
	case "ctrl+b": // widen the past range, wrapping back to the default
		s.back = (s.back + 1) % len(searchBacks)
		s.load(m.store)
		s.refilter()
		s.cursor = firstUpcoming(s.shown, time.Now())
		s.offset = max(0, s.cursor-3)
		return m, nil
	case "enter":
		if len(s.shown) == 0 {
			return m, nil
		}
		e := s.shown[s.cursor]
		m.mode = modeNormal
		s.input.Blur()
		m.status = fmt.Sprintf("%d/%d · %s · / back to the results", s.cursor+1, len(s.shown), e.Title)
		return m, m.jumpTo(e)
	case "up", "ctrl+p", "ctrl+k":
		s.move(-1)
		return m, nil
	case "down", "ctrl+n", "ctrl+j":
		s.move(1)
		return m, nil
	case "pgup", "ctrl+u":
		s.move(-m.searchRows())
		return m, nil
	case "pgdown", "ctrl+d":
		s.move(m.searchRows())
		return m, nil
	}
	before := s.input.Value()
	var cmd tea.Cmd
	s.input, cmd = s.input.Update(msg)
	if s.input.Value() != before {
		s.refilter()
		s.cursor = firstUpcoming(s.shown, time.Now())
		s.offset = max(0, s.cursor-3) // a little past context above
	}
	return m, cmd
}

func (s *search) move(d int) {
	if len(s.shown) > 0 {
		s.cursor = min(max(0, s.cursor+d), len(s.shown)-1)
	}
}

// jumpTo moves the cursor to e's day and selects e once its month is loaded.
func (m *model) jumpTo(e Event) tea.Cmd {
	m.focus = &e
	cmd := m.moveTo(e.Start)
	m.applyFocus()
	return cmd
}

// applyFocus selects the pending search hit when it is on the cursor day.
func (m *model) applyFocus() {
	if m.focus == nil {
		return
	}
	for i, e := range m.dayEvents(m.cur) {
		if e.UID == m.focus.UID && e.Cal == m.focus.Cal && e.Start.Equal(m.focus.Start) {
			m.sel = i
			m.focus = nil
			m.scrollToSel()
			return
		}
	}
	if m.loaded[monthKey(m.cur)] { // loaded but gone (deleted meanwhile)
		m.focus = nil
	}
}

// ------------------------------------------------------------- view

func (m model) searchRows() int { return max(1, m.bodyH()-2) }

func (m model) searchView() string {
	s := m.srch
	count := stDim.Render(fmt.Sprintf("  %d · %s (ctrl+b wider)", len(s.shown), s.backLabel()))
	if s.q.ranged() {
		count = stDim.Render(fmt.Sprintf("  %d · ", len(s.shown))) + stAccent.Render(s.q.label)
	}
	lines := []string{fit(" "+s.input.View()+count, m.w), stDim.Render(strings.Repeat("─", m.w))}

	rows := m.searchRows()
	if len(s.shown) == 0 {
		return strings.Join(append(lines, stDim.Render("   no matching events")), "\n")
	}
	// keep the cursor visible
	if s.cursor < s.offset {
		s.offset = s.cursor
	}
	if s.cursor >= s.offset+rows {
		s.offset = s.cursor - rows + 1
	}
	td, year := today(), today().Year()
	for i := s.offset; i < len(s.shown) && i < s.offset+rows; i++ {
		e := s.shown[i]
		date := e.Start.Format("Mon Jan _2")
		if e.Start.Year() != year {
			date = e.Start.Format("Mon Jan _2 2006")
		} else {
			date += "     "
		}
		when := "all day    "
		if !e.AllDay {
			when = e.Start.Format("15:04") + "-" + e.End.Format("15:04")
		}
		rep := " "
		if e.Repeat {
			rep = "↻"
		}
		extra := ""
		if e.Location != "" {
			extra += "  @ " + oneLine(e.Location)
		}
		if e.Online != "" {
			extra += "  ⧉ " + e.Online
		}
		extra += "  /" + e.Cal
		if i == s.cursor {
			lines = append(lines, stSel.Render(fit(" "+date+"  "+when+" "+rep+" ● "+oneLine(e.Title)+extra, m.w)))
			continue
		}
		dateSt := stDim2
		if midnight(e.Start).Equal(td) {
			dateSt = stAccent
		} else if e.End.Before(time.Now()) {
			dateSt = stDim
		}
		lines = append(lines, fit(" "+dateSt.Render(date)+"  "+stDim2.Render(when)+" "+stDim.Render(rep)+" "+
			evLine(e, "", oneLine(e.Title))+stDim.Render(extra), m.w))
	}
	return strings.Join(lines, "\n")
}
