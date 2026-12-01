package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var (
	accent   = lipgloss.AdaptiveColor{Light: "#0b66c3", Dark: "#5fafff"}
	dimC     = lipgloss.AdaptiveColor{Light: "#9a9a9a", Dark: "#5c5c5c"}
	nowC     = lipgloss.Color("#ff5f5f")
	stTitle  = lipgloss.NewStyle().Bold(true)
	stAccent = lipgloss.NewStyle().Foreground(accent).Bold(true)
	stDim    = lipgloss.NewStyle().Foreground(dimC)
	// today: a small filled pill on the date only; cursor day: bold (its cell
	// or column gets the lighter selBG background instead of a colour)
	stPill   = lipgloss.NewStyle().Background(accent).Foreground(lipgloss.AdaptiveColor{Light: "#ffffff", Dark: "#000000"}).Bold(true)
	stCurDay = lipgloss.NewStyle().Bold(true)
	// selected event: one fixed, loud colour so it never blends with calendar colours
	stEvTitle = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#1c1c1c", Dark: "#e4e4e4"})
	stDim2    = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#6c6c6c", Dark: "#9e9e9e"})
	stSel     = lipgloss.NewStyle().Background(lipgloss.Color("#ffd75f")).Foreground(lipgloss.Color("#000000")).Bold(true)
	stToday   = lipgloss.NewStyle().Foreground(accent).Bold(true).Underline(true)
	stNow     = lipgloss.NewStyle().Foreground(nowC)
	stErr     = lipgloss.NewStyle().Foreground(nowC).Bold(true)
	stTab     = lipgloss.NewStyle()
	stTabOn   = lipgloss.NewStyle().Reverse(true).Bold(true)
	stBox     = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 1)
)

const reset = "\x1b[0m"

// fit truncates (ANSI/wide-char aware) and pads s to exactly w cells.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.TruncateWc(s, w, "…")
	if pad := w - ansi.StringWidthWc(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

func (m model) bodyH() int { return max(3, m.h-4) }

func (m model) View() string {
	if m.w == 0 {
		return ""
	}
	if m.mode == modeQuick && m.qa != nil {
		return m.qa.View()
	}
	header := m.header()
	var body string
	switch m.view {
	case viewDay:
		body = m.dayView()
	case viewWeek:
		body = m.weekView()
	case viewAgenda:
		body = m.agendaView()
	default:
		body = m.monthView()
	}
	switch m.mode {
	case modeDetail:
		body = lipgloss.Place(m.w, m.bodyH(), lipgloss.Center, lipgloss.Center, m.detailBox())
	case modeHelp:
		body = lipgloss.Place(m.w, m.bodyH(), lipgloss.Center, lipgloss.Center, helpBox())
	case modeSearch:
		body = m.searchView()
	}
	lines := strings.Split(body, "\n")
	for len(lines) < m.bodyH() {
		lines = append(lines, "")
	}
	lines = lines[:m.bodyH()]
	return header + "\n" + strings.Join(lines, "\n") + "\n" + m.footer()
}

// ------------------------------------------------------------- chrome

func (m model) header() string {
	var title string
	switch m.view {
	case viewDay:
		title = m.cur.Format("Monday, January 2 2006")
	case viewWeek:
		s := m.weekStart(m.cur)
		e := s.AddDate(0, 0, 6)
		_, wk := m.cur.ISOWeek()
		if s.Month() == e.Month() {
			title = fmt.Sprintf("%s %d – %d, %d", s.Format("January"), s.Day(), e.Day(), e.Year())
		} else {
			title = fmt.Sprintf("%s – %s", s.Format("Jan 2"), e.Format("Jan 2, 2006"))
		}
		title += stDim.Render(fmt.Sprintf("  W%d", wk))
	case viewAgenda:
		title = "Agenda" + stDim.Render("  around "+m.cur.Format("Mon Jan 2, 2006"))
	default:
		title = m.cur.Format("January 2006")
	}
	left := stAccent.Render(" qkal ") + " " + stTitle.Render(title)
	if len(m.loading) > 0 {
		left += stDim.Render("  loading…")
	}
	if m.syncing {
		left += stDim.Render("  syncing…")
	}
	var tabs []string
	for i, n := range viewNames {
		st := stTab
		if viewKind(i) == m.view {
			st = stTabOn
		}
		// underline the shortcut letter: d, w, m, a
		tabs = append(tabs, st.Render(" ")+st.Underline(true).Render(n[:1])+st.Render(n[1:]+" "))
	}
	right := strings.Join(tabs, "") + " "
	gap := max(1, m.w-ansi.StringWidthWc(left)-ansi.StringWidthWc(right))
	return fit(left+strings.Repeat(" ", gap)+right, m.w) + "\n" + stDim.Render(strings.Repeat("─", m.w))
}

func (m model) footer() string {
	if m.mode == modeAdd {
		return m.addPreview() + "\n" + m.input.View()
	}
	rule := stDim.Render(strings.Repeat("─", m.w))
	var line string
	switch {
	case m.mode == modeConfirm:
		line = stErr.Render(m.confirmText())
	case m.mode == modeSearch:
		line = stDim.Render(" type to filter (fuzzy, typos ok) · ↑↓ ctrl+n/p move · ctrl+d/u page · ctrl+b search further back · ⏎ jump · esc clear/close")
	case m.err != "":
		line = stErr.Render(" " + m.err)
	case m.status != "":
		line = " " + m.status
	default:
		line = stDim.Render(" hjkl move · H/L period · t today · d/w/m/a view · n new · e edit · D delete · / search · ⏎ open · ? help · q quit")
	}
	if m.count != "" || m.pending != "" {
		line += stAccent.Render("  " + m.count + m.pending)
	}
	return rule + "\n" + fit(line, m.w)
}

func (m model) addPreview() string {
	ev := m.parsed()
	ctx := stDim.Render(fmt.Sprintf(" on %s · /%s (ctrl+t) · esc cancel", m.cur.Format("Mon Jan 2"), m.addCal))
	verb := "→ "
	if m.editing != nil {
		ctx = stDim.Render(" editing “" + m.editing.Title + "” · enter save · esc cancel")
		verb = "✎ "
	}
	if ev == nil {
		if m.err != "" {
			return fit(stErr.Render(" "+m.err)+ctx, m.w)
		}
		return fit(stDim.Render(" type an event, quickcal style:")+ctx, m.w)
	}
	var when string
	if s, ok := ev.Start(); ok {
		e := ev.End()
		when = s.Format("Mon Jan 2 15:04") + "–" + e.Format("15:04")
		if midnight(e) != midnight(s) {
			when = s.Format("Mon Jan 2 15:04") + " – " + e.Format("Mon Jan 2 15:04")
		}
	} else {
		when = ev.StartDate.Format("Mon Jan 2") + " (all day)"
		if !ev.EndDate.IsZero() && !ev.EndDate.Equal(ev.StartDate) {
			when = ev.StartDate.Format("Mon Jan 2") + " – " + ev.EndDate.Format("Mon Jan 2") + " (all day)"
		}
	}
	title := ev.Title
	if title == "" {
		title = "Untitled"
	}
	parts := []string{stAccent.Render(verb + when), stTitle.Render(title), "/" + ev.Calendar}
	if ev.Location != "" {
		parts = append(parts, "@ "+ev.Location)
	}
	if ev.Repeat != "" {
		parts = append(parts, "⟳ "+ev.Repeat)
	}
	if ev.Alarm != "" {
		parts = append(parts, "⏰ "+ev.Alarm)
	}
	line := " " + strings.Join(parts, stDim.Render(" · "))
	if c := m.conflicts(ev); len(c) > 0 {
		names := make([]string, len(c))
		for i, k := range c {
			names[i] = k.Start.Format("15:04") + " " + k.Title
		}
		line += stErr.Render("  ⚠ " + strings.Join(names, ", "))
	}
	for _, n := range ev.Notes {
		line += stDim.Render("  (" + n + ")")
	}
	if m.err != "" {
		line = stErr.Render(" "+m.err+" ") + line
	}
	return fit(line, m.w)
}

// ------------------------------------------------------------- events

// dot is the event's calendar colour as a vivid bullet.
// dateMark styles a date label: pill for today, accent underline for the
// cursor day; ok=false for any other day.
func dateMark(d, cur, td time.Time, label string) (string, bool) {
	switch {
	case d.Equal(td):
		return stPill.Render(" " + label + " "), true
	case d.Equal(cur):
		return stCurDay.Render(label), true
	}
	return label, false
}

func dot(e Event) string { return colorsFor(e.Color).bar + "●" + reset }

// evLine is the list style used in month cells and agenda lists: coloured
// dot, time in grey, title in the normal text colour.
func evLine(e Event, when, title string) string {
	if when == "" {
		return dot(e) + " " + stEvTitle.Render(title)
	}
	return dot(e) + " " + stDim2.Render(when) + " " + stEvTitle.Render(title)
}

func colored(e Event, s string) string {
	return colorsFor(e.Color).text + s + reset
}

// chip renders an event block: colour bar + tinted background; the selected
// one gets the fixed light-blue highlight instead.
func chip(e Event, s string, w int, selected bool) string {
	if w <= 0 {
		return ""
	}
	if selected {
		return stSel.Render(fit(ansi.Strip(s), w))
	}
	ec := colorsFor(e.Color)
	body := fit(ansi.Strip(strings.TrimPrefix(s, " ")), w-1)
	// like the month view: a leading time in grey, the title in bright text
	when, title := "", body
	if len(body) >= 6 && body[2] == ':' && body[5] == ' ' {
		when, title = body[:6], body[6:]
	} else if strings.HasPrefix(body, "… ") {
		when, title = "… ", strings.TrimPrefix(body, "… ")
	}
	return ec.tint + ec.bar + "▎" + ec.tint + seqFG(chipTime()) + when + seqFG(chipTitle()) + title + reset
}

// marker leads an event's title: ▶ when selected, else a space.
func marker(selected bool) string {
	if selected {
		return "▶"
	}
	return " "
}

func evLabel(e Event, day time.Time) string {
	if e.AllDay {
		return e.Title
	}
	if midnight(e.Start).Before(day) {
		return "… " + e.Title
	}
	return e.Start.Format("15:04") + " " + e.Title
}

func span(e Event) string {
	if e.AllDay {
		if e.End.After(e.Start) {
			return e.Start.Format("Mon Jan 2") + " – " + e.End.Format("Mon Jan 2") + " · all day"
		}
		return e.Start.Format("Mon Jan 2") + " · all day"
	}
	if midnight(e.Start).Equal(midnight(e.End)) || e.End.Equal(midnight(e.Start).AddDate(0, 0, 1)) {
		return e.Start.Format("Mon Jan 2 · 15:04") + "–" + e.End.Format("15:04")
	}
	return e.Start.Format("Mon Jan 2 15:04") + " – " + e.End.Format("Mon Jan 2 15:04")
}

// ------------------------------------------------------------- month

func (m model) monthView() string {
	s, e := m.visibleRange()
	weeks := int(e.Sub(s).Hours()/24+1) / 7
	gridH := m.bodyH() - 1
	cellH := max(2, (gridH-(weeks-1))/weeks)
	sepRows := cellH >= 3 && weeks*cellH+(weeks-1) <= gridH
	if !sepRows {
		cellH = max(2, gridH/weeks)
	}
	cw := m.w / 7
	lastW := m.w - cw*6

	var out []string
	var hdr strings.Builder
	for i := 0; i < 7; i++ {
		w := cw
		if i == 6 {
			w = lastW
		}
		hdr.WriteString(stDim.Render(fit(" "+s.AddDate(0, 0, i).Format("Mon"), w)))
	}
	out = append(out, hdr.String())

	td := today()
	for wk := 0; wk < weeks; wk++ {
		rows := make([]strings.Builder, cellH)
		for i := 0; i < 7; i++ {
			d := s.AddDate(0, 0, wk*7+i)
			w := cw
			if i == 6 {
				w = lastW
			}
			cell := m.monthCell(d, w-1, cellH, td)
			if d.Equal(m.cur) {
				for r := range cell {
					cell[r] = withSelBG(cell[r])
				}
			}
			for r := 0; r < cellH; r++ {
				rows[r].WriteString(cell[r])
				if i < 6 {
					rows[r].WriteString(stDim.Render("│"))
				} else {
					rows[r].WriteString(" ")
				}
			}
		}
		for r := range rows {
			out = append(out, rows[r].String())
		}
		if sepRows && wk < weeks-1 {
			out = append(out, stDim.Render(strings.Repeat("─", m.w)))
		}
	}
	return strings.Join(out, "\n")
}

func (m model) monthCell(d time.Time, w, h int, td time.Time) []string {
	lines := make([]string, h)
	num := fmt.Sprintf(" %d", d.Day())
	if d.Day() == 1 {
		num = " " + d.Format("Jan 2")
	}
	inMonth := d.Month() == m.cur.Month()
	if mk, ok := dateMark(d, m.cur, td, strings.TrimPrefix(num, " ")); ok {
		lines[0] = fit(mk, w)
	} else if !inMonth {
		lines[0] = stDim.Render(fit(num, w))
	} else {
		lines[0] = fit(num, w)
	}
	evs := m.dayEvents(d)
	room := h - 1
	// scroll the cell so the selected event is never hidden under "+N more"
	off := 0
	if d.Equal(m.cur) && len(evs) > room && m.sel >= room-1 {
		off = min(m.sel-(room-2), len(evs)-room)
	}
	shown := evs[off:]
	for i := 0; i < room; i++ {
		switch {
		case i < len(shown) && (i < room-1 || len(shown) <= room):
			e := shown[i]
			sel := d.Equal(m.cur) && i+off == m.sel
			if e.AllDay {
				lines[i+1] = chip(e, marker(sel)+e.Title, w, sel)
			} else {
				label, when := evLabel(e, d), e.Start.Format("15:04")
				if midnight(e.Start).Before(d) {
					when = "…"
				}
				if w < 14 { // too narrow for a time prefix
					label, when = e.Title, ""
				}
				if sel {
					lines[i+1] = stSel.Render(fit("▶"+ansi.Strip(label), w))
				} else {
					lines[i+1] = fit(evLine(e, when, e.Title), w)
				}
			}
		case i == room-1 && len(shown) > room:
			lines[i+1] = stDim.Render(fit(fmt.Sprintf("  +%d more", len(shown)-room+1), w))
		default:
			lines[i+1] = strings.Repeat(" ", w)
		}
		if !inMonth && lines[i+1] != "" {
			lines[i+1] = ansiDim(lines[i+1])
		}
	}
	return lines
}

func ansiDim(s string) string {
	return "\x1b[2m" + strings.ReplaceAll(s, reset, reset+"\x1b[2m") + reset
}

// ------------------------------------------------------------- timeline

const gutter = 6

func (m model) allDayRows(s, e time.Time) int {
	n := 0
	for d := s; !d.After(e); d = d.AddDate(0, 0, 1) {
		c := 0
		for _, ev := range m.dayEvents(d) {
			if ev.AllDay {
				c++
			}
		}
		n = max(n, c)
	}
	return min(n, 3)
}

// allDayLines renders up to rows all-day chips for one day column.
func (m model) allDayLines(d time.Time, w, rows int) []string {
	var all []int
	evs := m.dayEvents(d)
	for i, e := range evs {
		if e.AllDay {
			all = append(all, i)
		}
	}
	out := make([]string, rows)
	for r := 0; r < rows; r++ {
		switch {
		case r < len(all) && (r < rows-1 || len(all) <= rows):
			i := all[r]
			sel := d.Equal(m.cur) && i == m.sel
			out[r] = chip(evs[i], marker(sel)+evs[i].Title, w, sel)
		case r == rows-1 && len(all) > rows:
			out[r] = stDim.Render(fit(fmt.Sprintf(" +%d more", len(all)-rows+1), w))
		default:
			out[r] = strings.Repeat(" ", w)
		}
	}
	return out
}

type placed struct {
	idx        int // index into dayEvents
	ev         Event
	s, e       int // minutes since midnight, clipped to the day
	lane, nLan int
}

// layout assigns overlapping timed events to side-by-side lanes.
func layout(evs []Event, day time.Time, slot int) []placed {
	var ps []placed
	next := day.AddDate(0, 0, 1)
	for i, e := range evs {
		if e.AllDay {
			continue
		}
		s, en := e.Start, e.End
		if s.Before(day) {
			s = day
		}
		if en.After(next) {
			en = next
		}
		sm := int(s.Sub(day).Minutes())
		em := max(int(en.Sub(day).Minutes()), sm+slot) // show zero-length events
		ps = append(ps, placed{idx: i, ev: e, s: sm, e: em})
	}
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].s < ps[j].s })
	// cluster overlapping events, then assign lanes within each cluster
	for i := 0; i < len(ps); {
		j, end := i, ps[i].e
		var laneEnd []int
		for ; j < len(ps) && ps[j].s < end; j++ {
			end = max(end, ps[j].e)
			lane := -1
			for l, le := range laneEnd {
				if le <= ps[j].s {
					lane = l
					break
				}
			}
			if lane < 0 {
				lane = len(laneEnd)
				laneEnd = append(laneEnd, 0)
			}
			laneEnd[lane] = ps[j].e
			ps[j].lane = lane
		}
		for k := i; k < j; k++ {
			ps[k].nLan = len(laneEnd)
		}
		i = j
	}
	return ps
}

// timelineCol renders rows lines of one day's timed events, w cells wide.
func (m model) timelineCol(d time.Time, w, rows int, detail bool) []string {
	sl := m.slot()
	ps := layout(m.dayEvents(d), d, sl)
	now := time.Now()
	nowSlot := -1
	if d.Equal(today()) {
		nowSlot = (now.Hour()*60 + now.Minute()) / sl
	}
	out := make([]string, rows)
	for r := 0; r < rows; r++ {
		slot := m.scroll + r
		t0, t1 := slot*sl, (slot+1)*sl
		if t0 >= 24*60 { // past midnight: nothing to draw
			out[r] = strings.Repeat(" ", w)
			continue
		}
		var b strings.Builder
		col := 0
		// lanes: find the widest lane count active in this row
		var hits []placed
		for _, p := range ps {
			if p.s < t1 && p.e > t0 {
				hits = append(hits, p)
			}
		}
		if len(hits) == 0 {
			fill := " "
			if slot == nowSlot {
				fill = "━"
				out[r] = stNow.Render(strings.Repeat(fill, w))
				continue
			}
			if hourRow(slot, sl) {
				out[r] = stDim.Render(strings.Repeat("┈", w))
			} else {
				out[r] = strings.Repeat(" ", w)
			}
			continue
		}
		n := hits[0].nLan
		lw := max(1, w/n)
		for lane := 0; lane < n; lane++ {
			cw := lw
			if lane == n-1 {
				cw = w - col
			}
			if cw <= 0 {
				break
			}
			var hit *placed
			for i := range hits {
				if hits[i].lane == lane {
					hit = &hits[i]
				}
			}
			if hit == nil {
				if slot == nowSlot {
					b.WriteString(stNow.Render(strings.Repeat("━", cw)))
				} else {
					b.WriteString(strings.Repeat(" ", cw))
				}
				col += cw
				continue
			}
			first := max(hit.s/sl, m.scroll)
			sel := d.Equal(m.cur) && hit.idx == m.sel
			var text string
			switch slot - first {
			case 0:
				text = marker(sel) + hit.ev.Title
				if !detail && cw >= 14 || detail && hit.e-hit.s <= sl {
					text = marker(sel) + evLabel(hit.ev, d)
				}
			case 1:
				if detail {
					text = " " + hit.ev.Start.Format("15:04") + "–" + hit.ev.End.Format("15:04")
					if hit.ev.Location != "" {
						text += " @ " + hit.ev.Location
					}
				}
			}
			// leave a 1-cell gap between lanes so neighbours stay distinct
			gap := 0
			if lane < n-1 && cw > 2 {
				gap = 1
			}
			b.WriteString(chip(hit.ev, text, cw-gap, sel))
			b.WriteString(strings.Repeat(" ", gap))
			col += cw
		}
		out[r] = b.String()
	}
	return out
}

// hourRow reports whether timeline row slot (sl minutes each) contains the
// start of an hour.
func hourRow(slot, sl int) bool {
	t0 := slot * sl
	h := (t0 + 59) / 60 * 60
	return h < t0+sl && h < 24*60
}

func (m model) gutterLine(slot int) string {
	if sl := m.slot(); hourRow(slot, sl) {
		return stDim.Render(fmt.Sprintf("%02d:00 ", (slot*sl+59)/60))
	}
	return strings.Repeat(" ", gutter)
}

func (m model) weekView() string {
	s := m.weekStart(m.cur)
	e := s.AddDate(0, 0, 6)
	cw := (m.w - gutter) / 7
	lastW := m.w - gutter - cw*6
	colW := func(i int) int {
		if i == 6 {
			return lastW
		}
		return cw
	}
	td := today()
	var out []string

	var hdr strings.Builder
	hdr.WriteString(strings.Repeat(" ", gutter))
	for i := 0; i < 7; i++ {
		d := s.AddDate(0, 0, i)
		w := colW(i) - 1
		mk, _ := dateMark(d, m.cur, td, d.Format("2"))
		h := fit(" "+d.Format("Mon")+" "+mk, w)
		if d.Equal(m.cur) {
			h = withSelBG(h)
		}
		hdr.WriteString(h)
		hdr.WriteString(" ")
	}
	out = append(out, hdr.String())

	adRows := m.allDayRows(s, e)
	if adRows > 0 {
		cols := make([][]string, 7)
		for i := 0; i < 7; i++ {
			cols[i] = m.allDayLines(s.AddDate(0, 0, i), colW(i)-1, adRows)
			if s.AddDate(0, 0, i).Equal(m.cur) {
				for r := range cols[i] {
					cols[i][r] = withSelBG(cols[i][r])
				}
			}
		}
		for r := 0; r < adRows; r++ {
			var b strings.Builder
			if r == 0 {
				b.WriteString(stDim.Render("all-d "))
			} else {
				b.WriteString(strings.Repeat(" ", gutter))
			}
			for i := 0; i < 7; i++ {
				b.WriteString(cols[i][r] + " ")
			}
			out = append(out, b.String())
		}
	}
	out = append(out, strings.Repeat(" ", gutter)+stDim.Render(strings.Repeat("─", m.w-gutter)))

	rows := m.timelineRows()
	cols := make([][]string, 7)
	for i := 0; i < 7; i++ {
		cols[i] = m.timelineCol(s.AddDate(0, 0, i), colW(i)-1, rows, false)
		if s.AddDate(0, 0, i).Equal(m.cur) {
			for r := range cols[i] {
				cols[i][r] = withSelBG(cols[i][r])
			}
		}
	}
	for r := 0; r < rows; r++ {
		var b strings.Builder
		b.WriteString(m.gutterLine(m.scroll + r))
		for i := 0; i < 7; i++ {
			sep := stDim.Render("│")
			if i == 6 {
				sep = " "
			}
			b.WriteString(cols[i][r] + sep)
		}
		out = append(out, b.String())
	}
	return strings.Join(out, "\n")
}

func (m model) dayView() string {
	side := 0
	if m.w >= 90 {
		side = min(48, m.w*2/5)
	}
	tw := m.w - gutter - side - 1
	var left []string
	adRows := m.allDayRows(m.cur, m.cur)
	for _, l := range m.allDayLines(m.cur, tw, adRows) {
		left = append(left, strings.Repeat(" ", gutter)+l)
	}
	left = append(left, strings.Repeat(" ", gutter)+stDim.Render(strings.Repeat("─", tw)))
	rows := m.timelineRows()
	col := m.timelineCol(m.cur, tw, rows, true)
	for r := 0; r < rows; r++ {
		left = append(left, m.gutterLine(m.scroll+r)+col[r])
	}
	if side == 0 {
		return strings.Join(left, "\n")
	}
	right := m.agenda(side - 2)
	var out []string
	for i := 0; i < m.bodyH(); i++ {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		out = append(out, fit(l, m.w-side)+stDim.Render("│")+" "+fit(r, side-2))
	}
	return strings.Join(out, "\n")
}

// agenda is the day view's side panel: the day's events plus details of the selected one.
func (m model) agenda(w int) []string {
	evs := m.dayEvents(m.cur)
	out := m.miniCal(w)
	out = append(out, "", stTitle.Render("Agenda"), "")
	if len(evs) == 0 {
		out = append(out, stDim.Render("No events. Press o to add one."))
	}
	for i, e := range evs {
		t := "all day"
		if !e.AllDay {
			t = e.Start.Format("15:04") + "–" + e.End.Format("15:04")
		}
		line := evLine(e, fmt.Sprintf("%-11s", t), e.Title)
		if i == m.sel {
			line = stSel.Render(fit("▶ "+strings.TrimPrefix(ansi.Strip(line), "● "), w))
		}
		out = append(out, fit(line, w))
	}
	if m.sel >= 0 && m.sel < len(evs) {
		out = append(out, "", stDim.Render(strings.Repeat("─", w)))
		out = append(out, m.detailLines(evs[m.sel], w)...)
	}
	return out
}

func (m model) detailLines(e Event, w int) []string {
	out := []string{dot(e) + " " + stTitle.Render(e.Title), stAccent.Render(span(e))}
	kv := func(k, v string) {
		if v != "" {
			out = append(out, stDim.Render(fmt.Sprintf("%-9s", k))+v)
		}
	}
	kv("calendar", e.Cal)
	kv("location", e.Location)
	if e.Repeat {
		kv("repeats", "yes")
	}
	if e.Description != "" {
		out = append(out, "")
		wrapped := lipgloss.NewStyle().Width(w).Render(cleanDesc(e.Description))
		lines := strings.Split(wrapped, "\n")
		if len(lines) > 12 {
			lines = append(lines[:12], stDim.Render("…"))
		}
		out = append(out, lines...)
	}
	return out
}

func (m model) detailBox() string {
	evs := m.dayEvents(m.cur)
	if m.sel < 0 || m.sel >= len(evs) {
		return ""
	}
	w := min(70, m.w-6)
	lines := m.detailLines(evs[m.sel], w)
	lines = append(lines, "", stDim.Render("e edit · D delete · any key close"))
	return stBox.Render(strings.Join(lines, "\n"))
}

func helpBox() string {
	rows := [][2]string{
		{"h l ← →", "previous / next day"},
		{"j k ctrl+n/p", "next / prev event (month: cell below/above)"},
		{"J K", "next / previous week (month view: month)"},
		{"H L [ ]", "previous / next day, week or month"},
		{"gg G", "first / last day of the period"},
		{"0 $", "start / end of the week"},
		{"t .", "today"},
		{"d w m a · 1-4 · tab", "day / week / month / agenda"},
		{"ctrl+e/y ctrl+d/u", "scroll the timeline"},
		{"<count>", "prefix a motion, e.g. 3l, 2L"},
		{"⏎", "open selected event"},
		{"/", "search events (fuzzy, local)"},
		{"n A", "new event on the add screen"},
		{"ctrl+o", "toggle calendar / add screen (keeps the draft)"},
		{"o i", "one-line quick add on the cursor day"},
		{"ctrl+t (adding)", "cycle calendar"},
		{"e", "edit the selected event on the add screen"},
		{"y p", "yank the event / paste it on the cursor day (same time)"},
		{"Y", "duplicate via the add screen (change date or details first)"},
		{"D x", "delete the selected event (repeating: this one or all)"},
		{"r ctrl+l", "reload from khal"},
		{"S", "sync now (vdirsyncer); also runs after each add/edit/delete"},
		{"q", "quit"},
	}
	var b strings.Builder
	b.WriteString(stTitle.Render("qkal keys") + "\n\n")
	for _, r := range rows {
		b.WriteString(stAccent.Render(fmt.Sprintf("%-20s", r[0])) + r[1] + "\n")
	}
	b.WriteString("\n" + stDim.Render("any key to close"))
	return stBox.Render(b.String())
}

// miniCal is a month calendar of the cursor's month, w cells wide. Like
// khal, a day with events takes its calendar's colour (two calendars: one per
// digit); the cursor day is reversed and today is bold + underlined.
func (m model) miniCal(w int) []string {
	first := time.Date(m.cur.Year(), m.cur.Month(), 1, 0, 0, 0, 0, time.Local)
	start := m.weekStart(first)
	td := today()
	cw := max(3, w/7)
	cell := func(s string) string { return strings.Repeat(" ", max(0, cw-ansi.StringWidthWc(s)-1)) + s + " " }
	out := []string{stTitle.Render(centre(first.Format("January 2006"), cw*7))}
	var hdr strings.Builder
	for i := 0; i < 7; i++ {
		hdr.WriteString(cell(start.AddDate(0, 0, i).Format("Mon")[:2]))
	}
	out = append(out, stDim.Render(hdr.String()))
	for wk := start; wk.Month() == first.Month() || wk.Before(first); wk = wk.AddDate(0, 0, 7) {
		var row strings.Builder
		for i := 0; i < 7; i++ {
			d := wk.AddDate(0, 0, i)
			if d.Month() != first.Month() {
				row.WriteString(strings.Repeat(" ", cw))
				continue
			}
			num := fmt.Sprintf("%2d", d.Day())
			// selected day: yellow pill; today: blue pill. A pill is " n " in
			// the cell's last cells, so its digits line up with the others.
			trim := strings.TrimSpace(num)
			switch {
			case d.Equal(m.cur):
				row.WriteString(strings.Repeat(" ", cw-len(trim)-2) + stSel.Render(" "+trim+" "))
			case d.Equal(td):
				row.WriteString(strings.Repeat(" ", cw-len(trim)-2) + stPill.Render(" "+trim+" "))
			default:
				row.WriteString(strings.Repeat(" ", cw-3) + m.dayNum(d, num) + " ")
			}
		}
		out = append(out, row.String())
	}
	return out
}

// dayNum colours a day number by the calendars of its events.
func (m model) dayNum(d time.Time, num string) string {
	var cols []string
	seen := map[string]bool{}
	for _, e := range m.dayEvents(d) {
		if !seen[e.Cal] {
			seen[e.Cal] = true
			cols = append(cols, e.Color)
		}
	}
	switch {
	case len(cols) == 0 && (d.Weekday() == time.Saturday || d.Weekday() == time.Sunday):
		return stDim.Render(num)
	case len(cols) == 0:
		return num
	case len(cols) == 1 || cols[0] == cols[1] || num[0] == ' ': // one digit: no room to split
		return colorsFor(cols[0]).text + "\x1b[1m" + num + reset
	default:
		return colorsFor(cols[0]).text + "\x1b[1m" + num[:1] + colorsFor(cols[1]).text + num[1:] + reset
	}
}

func centre(s string, w int) string {
	pad := max(0, (w-ansi.StringWidthWc(s))/2)
	return strings.Repeat(" ", pad) + s
}

// cleanDesc drops decoration lines such as Google/Zoom's "-::~:~::~:~::-"
// separators and squeezes repeated blank lines.
func cleanDesc(d string) string {
	var out []string
	for _, l := range strings.Split(d, "\n") {
		t := strings.TrimSpace(l)
		if t != "" && strings.Trim(t, "-:~=_*· ") == "" {
			continue
		}
		if t == "" && (len(out) == 0 || out[len(out)-1] == "") {
			continue
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
