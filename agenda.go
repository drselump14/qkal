package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Agenda view: a scrolling list of events grouped by day, centred on the
// cursor. j/k walk events across days; the window spans agendaBack days
// before and agendaAhead days after the cursor.
const (
	agendaBack  = 14
	agendaAhead = 60
)

type agendaLine struct {
	text string
	sel  bool // selected event
	cur  bool // cursor day's header
}

func (m model) agendaLines(w int) []agendaLine {
	td := today()
	var out []agendaLine
	from := m.cur.AddDate(0, 0, -agendaBack)
	to := m.cur.AddDate(0, 0, agendaAhead)
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		evs := m.dayEvents(d)
		isCur, isToday := d.Equal(m.cur), d.Equal(td)
		if len(evs) == 0 && !isCur && !isToday {
			continue
		}
		if len(out) > 0 {
			out = append(out, agendaLine{})
		}
		label := d.Format("Mon, Jan 2")
		switch rel := int(d.Sub(td).Hours() / 24); {
		case rel == 0:
			label += "  · Today"
		case rel == 1:
			label += "  · Tomorrow"
		case rel == -1:
			label += "  · Yesterday"
		}
		if d.Year() != td.Year() {
			label += d.Format("  2006")
		}
		date, rest, _ := strings.Cut(label, "  ")
		if rest != "" {
			rest = "  " + rest
		}
		head := " " + stTitle.Render(label)
		if mk, ok := dateMark(d, m.cur, td, date); ok {
			head = " " + mk + stTitle.Render(rest)
		}
		out = append(out, agendaLine{text: head, cur: isCur})
		if len(evs) == 0 {
			out = append(out, agendaLine{text: stDim.Render("   No events")})
		}
		for i, e := range evs {
			t := "all day"
			if !e.AllDay {
				t = e.Start.Format("15:04") + "–" + e.End.Format("15:04")
				if !midnight(e.Start).Equal(d) {
					t = "   …–" + e.End.Format("15:04")
				}
			}
			title := e.Title
			if e.Location != "" {
				title += stDim.Render("  @ " + e.Location)
			}
			cal := stDim.Render("  /" + e.Cal)
			if isCur && i == m.sel {
				plain := fmt.Sprintf("▶ %-11s  %s  /%s", t, ansi.Strip(title), e.Cal)
				out = append(out, agendaLine{text: " " + stSel.Render(fit(plain, w-2)), sel: true})
				continue
			}
			line := "   " + evLine(e, fmt.Sprintf("%-11s ", t), e.Title) + strings.TrimPrefix(title, e.Title) + cal
			out = append(out, agendaLine{text: fit(line, w)})
		}
	}
	return out
}

func (m model) agendaView() string {
	w := m.w
	lines := m.agendaLines(w)
	h := m.bodyH()
	// keep the selected event (or the cursor day's header) about a third down
	focus := 0
	for i, l := range lines {
		if l.sel {
			focus = i
			break
		}
		if l.cur && focus == 0 {
			focus = i
		}
	}
	start := max(0, min(focus-h/3, len(lines)-h))
	var out []string
	for i := start; i < len(lines) && len(out) < h; i++ {
		out = append(out, lines[i].text)
	}
	if len(lines) == 0 {
		out = append(out, stDim.Render(" No events loaded yet…"))
	}
	return strings.Join(out, "\n")
}
