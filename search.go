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

	aiState       string                     // "", "hint", "asking", or an error (see searchai.go)
	aiCache       map[string]*searchAIResult // raw input -> aichat's date-range answer for it
	semanticCache map[string][]string        // raw input -> aichat's matching titles for it
}

func newSearch() *search {
	ti := textinput.New()
	ti.Prompt = "/ "
	ti.Placeholder = "titles, people, places, notes, dates (\"with tanaka last month\")…"
	ti.CharLimit = 200
	return &search{input: ti, aiCache: map[string]*searchAIResult{}, semanticCache: map[string][]string{}}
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
// default window; with only a date phrase, every event in the range is
// listed. A cached AI answer for this same text (ctrl+a, searchai.go) is
// reapplied too - a cache lookup only, never a new request - so leaving the
// search (enter) and reopening it (`/`) never throws the AI match away.
func (s *search) refilter() {
	var first time.Weekday = time.Monday
	if s.st != nil {
		first = s.st.cfg.firstDay
	}
	raw := strings.TrimSpace(s.input.Value())
	s.filterWith(parseQuery(s.input.Value(), today(), first))
	switch {
	case needsSearchAI(raw, s.q):
		if r, ok := s.aiCache[raw]; ok {
			s.applySearchAI(r)
		}
	case len(s.shown) == 0:
		if titles, ok := s.semanticCache[raw]; ok {
			s.applySemanticMatch(titles)
		}
	}
	s.updateSearchAIHint()
}

// filterWith is refilter's second half, shared with the aichat result
// (searchai.go's applySearchAI), which produces a query the same way.
func (s *search) filterWith(q query) {
	s.q = q
	evs := s.all
	if q.ranged() && s.st != nil {
		evs = s.st.between(q.lo, q.hi)
	}
	if q.ranged() && len(q.words) == 0 {
		s.shown = evs
		sortByDate(s.shown)
	} else {
		s.shown = rankLocal(evs, strings.Join(q.words, " "), time.Now())
	}
	if s.cursor >= len(s.shown) {
		s.cursor = max(0, len(s.shown)-1)
	}
}

// updateSearchAIHint shows (or clears) the ctrl+a hint; it never sends
// anything itself, only triggerSearchAI (ctrl+a) does. Two different jobs
// share the key: date wording query.go can't parse (masked, see
// needsSearchAI), and a plain keyword search with no local hits at all,
// where aichat is asked to match titles semantically ("dinner" -> "BBQ") -
// that one sends the real titles, unmasked (see searchai.go).
func (s *search) updateSearchAIHint() {
	raw := strings.TrimSpace(s.input.Value())
	if raw == "" || !searchAIEnabled() {
		if s.aiState == "hint" {
			s.aiState = ""
		}
		return
	}
	_, dateCached := s.aiCache[raw]
	_, semCached := s.semanticCache[raw]
	needsDate := needsSearchAI(raw, s.q)
	noHits := len(s.shown) == 0
	if (needsDate && !dateCached) || (noHits && !semCached) {
		s.aiState = "hint"
		return
	}
	if s.aiState == "hint" {
		s.aiState = ""
	}
}

// triggerSearchAI is ctrl+a: date wording goes to the date-range fallback
// (masked); a plain keyword miss goes to the semantic title-match fallback
// (unmasked titles) instead. Either reuses its cache for the same text.
func (s *search) triggerSearchAI() tea.Cmd {
	raw := strings.TrimSpace(s.input.Value())
	if raw == "" || !searchAIEnabled() {
		return nil
	}
	if needsSearchAI(raw, s.q) {
		if r, ok := s.aiCache[raw]; ok {
			s.applySearchAI(r)
			return nil
		}
		s.aiState = "asking"
		return runSearchAICmd(raw)
	}
	if titles, ok := s.semanticCache[raw]; ok {
		s.applySemanticMatch(titles)
		return nil
	}
	s.aiState = "asking"
	return runSemanticCmd(raw, uniqueTitles(s.all, semanticTitleCap))
}

// applySearchAI overlays aichat's date-range result on the current results.
func (s *search) applySearchAI(r *searchAIResult) {
	s.filterWith(s.searchAIQuery(r))
	s.aiState = "done"
}

// applySemanticMatch shows every occurrence whose title aichat judged a
// semantic match, across the whole loaded window, in date order.
func (s *search) applySemanticMatch(titles []string) {
	if len(titles) == 0 {
		s.aiState = "no match"
		return
	}
	want := map[string]bool{}
	for _, t := range titles {
		want[t] = true
	}
	var out []Event
	for _, e := range s.all {
		if want[strings.TrimSpace(e.Title)] {
			out = append(out, e)
		}
	}
	sortByDate(out)
	s.shown = out
	if s.cursor >= len(s.shown) {
		s.cursor = max(0, len(s.shown)-1)
	}
	s.aiState = "done"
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
	case "ctrl+a":
		return m, s.triggerSearchAI()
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

// searchView lays out the result list, and, past 90 columns, a right panel
// (like the day view's) with the cursor row's full details - so checking an
// event's notes or place never means leaving the search (enter still jumps
// to its day and selects it there, same as before).
func (m model) searchView() string {
	s := m.srch
	side := 0
	if m.w >= 90 {
		side = min(48, m.w*2/5)
	}
	listW := m.w - side
	left := m.searchList(s, listW)
	if side == 0 {
		return strings.Join(left, "\n")
	}
	right := m.searchDetail(s, side-2)
	var out []string
	for i := 0; i < m.bodyH(); i++ {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		out = append(out, fit(l, listW)+stDim.Render("│")+" "+fit(r, side-2))
	}
	return strings.Join(out, "\n")
}

// searchList is the header and result rows, at width w.
func (m model) searchList(s *search, w int) []string {
	count := stDim.Render(fmt.Sprintf("  %d · %s (ctrl+b wider)", len(s.shown), s.backLabel()))
	if s.q.ranged() {
		count = stDim.Render(fmt.Sprintf("  %d · ", len(s.shown))) + stAccent.Render(s.q.label)
	}
	count += stDim.Render(s.searchAIStatus())
	lines := []string{fit(" "+s.input.View()+count, w), stDim.Render(strings.Repeat("─", w))}

	rows := m.searchRows()
	if len(s.shown) == 0 {
		return append(lines, stDim.Render("   no matching events"))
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
			lines = append(lines, stSel.Render(fit(" "+date+"  "+when+" "+rep+" ● "+oneLine(e.Title)+extra, w)))
			continue
		}
		dateSt := stDim2
		if midnight(e.Start).Equal(td) {
			dateSt = stAccent
		} else if e.End.Before(time.Now()) {
			dateSt = stDim
		}
		lines = append(lines, fit(" "+dateSt.Render(date)+"  "+stDim2.Render(when)+" "+stDim.Render(rep)+" "+
			evLine(e, "", oneLine(e.Title))+stDim.Render(extra), w))
	}
	return lines
}

// searchDetail is the side panel: the cursor row's full details.
func (m model) searchDetail(s *search, w int) []string {
	if s.cursor < 0 || s.cursor >= len(s.shown) {
		return nil
	}
	out := m.detailLines(s.shown[s.cursor], w)
	return append(out, "", stDim.Render("enter: jump to its day & select it there"))
}
