package parse

// Quoted text is literal: "Friday drinks" tomorrow 7pm keeps "Friday" in
// the title instead of reading it as the date. Straight quotes, curly
// quotes and 「」 all work. Before parsing, each quoted part becomes one
// private-use rune that no rule matches; the title and location get the
// inner text back, the description its original text.

import (
	"regexp"
	"strings"
	"time"
)

var reQuoted = regexp.MustCompile(`"([^"]*)"|“([^”]*)”|「([^」]*)」`)

const quoteBase = 0xE000 // private use area

type literal struct{ whole, inner string }

func protectQuotes(s string) (string, []literal) {
	var lits []literal
	out := reQuoted.ReplaceAllStringFunc(s, func(m string) string {
		if len(lits) >= 0x100 {
			return m
		}
		sub := reQuoted.FindStringSubmatch(m)
		lits = append(lits, literal{whole: m, inner: sub[1] + sub[2] + sub[3]})
		return " " + string(rune(quoteBase+len(lits)-1)) + " "
	})
	return out, lits
}

// restoreQuotes puts quoted parts back: their inner text, or with whole
// the text as typed (for the description).
func restoreQuotes(s string, lits []literal, whole bool) string {
	for i, l := range lits {
		r := string(rune(quoteBase + i))
		v := l.inner
		if whole {
			v = l.whole
			s = strings.ReplaceAll(s, " "+r+" ", v) // undo protectQuotes' padding
		}
		s = strings.ReplaceAll(s, r, v)
	}
	return s
}

// Quote returns s as it should appear as the title in quick-add text
// (qkal's edit text: "<title> <date> <time> …") so that Parse reads it back
// unchanged: s itself when nothing in it is syntax (dates, times, repeats,
// calendars, keywords, "::"), else s quoted.
func Quote(s string) string {
	s = strings.TrimSpace(s)
	ok := func(text string) bool {
		ev := Parse(text, nil, "", quoteNow)
		return ev.Title == s && ev.Location == "" && ev.Description == ""
	}
	if s == "" || ok(s) && ok(s+" "+quoteTimed) && ok(s+" "+quoteAllDay) {
		return s
	}
	return quoted(s)
}

// QuotePlace is Quote for the location, written after "@" at the end.
func QuotePlace(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	for _, when := range []string{quoteTimed, quoteAllDay} {
		if ev := Parse("x "+when+" @ "+s, nil, "", quoteNow); ev.Location != s || ev.Title != "x" {
			return quoted(s)
		}
	}
	return s
}

var quoteNow = time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local)

// the two shapes of edit text: timed and all-day (where a stray "2p" is a time)
const (
	quoteTimed  = "2026-01-01 10:00-11:00"
	quoteAllDay = "2026-01-01"
)

func quoted(s string) string {
	switch {
	case !strings.Contains(s, `"`):
		return `"` + s + `"`
	case !strings.ContainsAny(s, "「」"):
		return "「" + s + "」"
	}
	return s // has both kinds of quotes: best effort
}
