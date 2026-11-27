package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/drselump14/quickcal/parse"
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
	b.WriteString(e.Title)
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
		b.WriteString(" @ " + e.Location)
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
	if cmd, ok := m.editInQuickcal(e); ok {
		return m, cmd
	}
	if os.Getenv("QKAL_EDIT") != "inline" {
		m.status = "no quickcal with --edit found (update quickcal); editing inline"
	}
	m.editing = &e
	m.editFrom = quickText(e)
	m.mode = modeAdd
	m.input.Prompt = "✎ "
	m.input.SetValue(m.editFrom)
	m.input.CursorEnd()
	return m, m.input.Focus()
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

// ------------------------------------------------------------ quickcal

// editInQuickcal opens the event in quickcal's own TUI (its editor mode:
// --edit TEXT --edit-out FILE). quickcal writes the parsed result as JSON
// and saves nothing itself; qkal then applies only the fields that changed.
// ok=false (use the inline line) when quickcal is missing or QKAL_EDIT=inline.
func (m model) editInQuickcal(e Event) (tea.Cmd, bool) {
	if os.Getenv("QKAL_EDIT") == "inline" {
		return nil, false
	}
	qc := editQuickcal()
	if qc == "" {
		return nil, false
	}
	f, err := os.CreateTemp("", "qkal-edit-*.json")
	if err != nil {
		return nil, false
	}
	out := f.Name()
	f.Close()
	os.Remove(out) // quickcal creates it only when you save: absent = cancelled
	from := quickText(e)
	cmd := exec.Command(qc, "--edit", from, "--edit-out", out)
	return tea.ExecProcess(cmd, func(runErr error) tea.Msg {
		defer os.Remove(out)
		b, err := os.ReadFile(out)
		if err != nil {
			if runErr != nil {
				return writeDoneMsg{err: fmt.Errorf("quickcal: %w", runErr)}
			}
			return writeDoneMsg{what: "edit cancelled", day: m.cur}
		}
		var ev parse.Event
		if err := json.Unmarshal(b, &ev); err != nil {
			return writeDoneMsg{err: fmt.Errorf("quickcal result: %w", err)}
		}
		orig := parse.Parse(from, m.cfg.cals, e.Cal, m.addNow())
		if sameEvent(orig, &ev) {
			return writeDoneMsg{what: "no changes", day: m.cur}
		}
		title := e.Title
		if ev.Title != orig.Title {
			title = ev.Title
		}
		return writeDoneMsg{what: "saved: " + title, day: ev.StartDate, err: m.updateICS(e, orig, &ev)}
	}), true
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

var (
	quickcalOnce sync.Once
	quickcalPath string
)

// editQuickcal finds a quickcal that has the editor mode (--edit in its
// --help): an older build earlier in PATH would ignore --edit and open empty.
func editQuickcal() string {
	quickcalOnce.Do(func() {
		home, _ := os.UserHomeDir()
		dirs := filepath.SplitList(os.Getenv("PATH"))
		dirs = append(dirs, "/usr/local/bin", "/opt/homebrew/bin", filepath.Join(home, "go", "bin"), filepath.Join(home, ".local", "bin"))
		seen := map[string]bool{}
		for _, d := range dirs {
			p := filepath.Join(d, "quickcal")
			if seen[p] {
				continue
			}
			seen[p] = true
			if st, err := os.Stat(p); err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			out, _ := exec.CommandContext(ctx, p, "--help").CombinedOutput()
			cancel()
			if strings.Contains(string(out), "--edit") {
				quickcalPath = p
				return
			}
		}
	})
	return quickcalPath
}
