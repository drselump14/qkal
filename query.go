package main

// Query understanding for `/` search. A date phrase (English, Indonesian or
// Japanese) becomes a date range, filler words drop out, and the rest goes
// to rankLocal:
//
//	"dentist last month"   -> words [dentist], range = last month
//	"先週の会議"            -> words [会議], range = last week
//	"rapat minggu depan"   -> words [rapat], range = next week
//	"with tanaka march"    -> words [tanaka], range = March this year
//
// Only the first date phrase counts; the range is shown next to the result
// count so a wrong guess is easy to spot.

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

type query struct {
	words  []string
	lo, hi time.Time // inclusive dates; zero lo = no range
	label  string    // the range for display ("Nov 2026", "this week")
}

func (q query) ranged() bool { return !q.lo.IsZero() }

type unit int

const (
	uDay unit = iota
	uWeek
	uMonth
	uYear
)

// relative phrases: (unit, offset from the current one)
var relPhrases = []struct {
	words []string
	u     unit
	off   int
	label string
}{
	{[]string{"today", "hari ini", "今日", "きょう"}, uDay, 0, "today"},
	{[]string{"tomorrow", "tmrw", "besok", "明日", "あした"}, uDay, 1, "tomorrow"},
	{[]string{"yesterday", "kemarin", "昨日", "きのう"}, uDay, -1, "yesterday"},
	{[]string{"this week", "minggu ini", "今週"}, uWeek, 0, "this week"},
	{[]string{"next week", "minggu depan", "来週"}, uWeek, 1, "next week"},
	{[]string{"last week", "minggu lalu", "先週"}, uWeek, -1, "last week"},
	{[]string{"this month", "bulan ini", "今月"}, uMonth, 0, ""},
	{[]string{"next month", "bulan depan", "来月"}, uMonth, 1, ""},
	{[]string{"last month", "bulan lalu", "先月"}, uMonth, -1, ""},
	{[]string{"this year", "tahun ini", "今年"}, uYear, 0, ""},
	{[]string{"next year", "tahun depan", "来年"}, uYear, 1, ""},
	{[]string{"last year", "tahun lalu", "去年", "昨年"}, uYear, -1, ""},
}

// month names (English, Indonesian). "may"/"mei" are also names and words,
// so they count only with a year; so do the short forms.
var monthNames = map[string]time.Month{
	"january": 1, "januari": 1, "february": 2, "februari": 2, "march": 3, "maret": 3,
	"april": 4, "june": 6, "juni": 6, "july": 7, "juli": 7, "august": 8, "agustus": 8,
	"september": 9, "october": 10, "oktober": 10, "november": 11, "december": 12, "desember": 12,
}
var monthNeedsYear = map[string]time.Month{
	"may": 5, "mei": 5, "jan": 1, "feb": 2, "mar": 3, "apr": 4, "jun": 6, "jul": 7,
	"aug": 8, "agu": 8, "sep": 9, "sept": 9, "oct": 10, "okt": 10, "nov": 11, "dec": 12, "des": 12,
}

var (
	reQISODay   = regexp.MustCompile(`\b(\d{4})-(\d{1,2})-(\d{1,2})\b`)
	reQISOMonth = regexp.MustCompile(`\b(\d{4})-(\d{1,2})\b`)
	reQJaMonth  = regexp.MustCompile(`(?:(\d{4})年)?(\d{1,2})月`)
	reQJaYear   = regexp.MustCompile(`(\d{4})年`)
	reQMonth    = regexp.MustCompile(`\b([a-z]+)(?:\s+(\d{4}))?\b`)
	reQYear     = regexp.MustCompile(`\b(20\d\d)\b`)
)

// filler words that would otherwise have to match some field
var stopWords = map[string]bool{
	"with": true, "about": true, "on": true, "in": true, "at": true, "the": true, "a": true,
	"an": true, "for": true, "of": true, "my": true, "and": true,
	"dengan": true, "sama": true, "di": true, "tentang": true, "yang": true, "dan": true,
}

const jaParticles = "のとにでをはが"

func parseQuery(raw string, today time.Time, firstDay time.Weekday) query {
	s := " " + searchKey(raw) + " "
	var q query
	cut := func(a, b int) { s = s[:a] + " " + s[b:] }

	// relative phrases; latin ones must stand alone, Japanese ones need not
	for _, rp := range relPhrases {
		for _, w := range rp.words {
			i := phraseIndex(s, w)
			if i < 0 {
				continue
			}
			cut(i, i+len(w))
			q.lo, q.hi = period(today, rp.u, rp.off, firstDay)
			q.label = rp.label
			if q.label == "" {
				q.label = periodLabel(q.lo, rp.u)
			}
			return finish(q, s)
		}
	}
	atoi := func(x string) int { n, _ := strconv.Atoi(x); return n }
	loc := today.Location()
	month := func(y int, m time.Month) (time.Time, time.Time) {
		lo := time.Date(y, m, 1, 0, 0, 0, 0, loc)
		return lo, lo.AddDate(0, 1, -1)
	}
	if m := reQISODay.FindStringSubmatchIndex(s); m != nil {
		d, ok := mkDay(atoi(s[m[2]:m[3]]), time.Month(atoi(s[m[4]:m[5]])), atoi(s[m[6]:m[7]]), loc)
		if ok {
			cut(m[0], m[1])
			q.lo, q.hi, q.label = d, d, d.Format("Mon Jan 2 2006")
			return finish(q, s)
		}
	}
	if m := reQISOMonth.FindStringSubmatchIndex(s); m != nil {
		if mo := atoi(s[m[4]:m[5]]); mo >= 1 && mo <= 12 {
			y := atoi(s[m[2]:m[3]])
			cut(m[0], m[1])
			q.lo, q.hi = month(y, time.Month(mo))
			q.label = periodLabel(q.lo, uMonth)
			return finish(q, s)
		}
	}
	if m := reQJaMonth.FindStringSubmatchIndex(s); m != nil {
		if mo := atoi(s[m[4]:m[5]]); mo >= 1 && mo <= 12 {
			y := today.Year()
			if m[2] >= 0 {
				y = atoi(s[m[2]:m[3]])
			}
			cut(m[0], m[1])
			q.lo, q.hi = month(y, time.Month(mo))
			q.label = periodLabel(q.lo, uMonth)
			return finish(q, s)
		}
	}
	for _, m := range reQMonth.FindAllStringSubmatchIndex(s, -1) {
		name, year := s[m[2]:m[3]], ""
		if m[4] >= 0 {
			year = s[m[4]:m[5]]
		}
		mo, ok := monthNames[name]
		if !ok && year != "" {
			mo, ok = monthNeedsYear[name]
		}
		if !ok {
			continue
		}
		y := today.Year()
		if year != "" {
			y = atoi(year)
		}
		cut(m[0], m[1])
		q.lo, q.hi = month(y, mo)
		q.label = periodLabel(q.lo, uMonth)
		return finish(q, s)
	}
	if m := reQJaYear.FindStringSubmatchIndex(s); m != nil {
		y := atoi(s[m[2]:m[3]])
		cut(m[0], m[1])
		q.lo = time.Date(y, 1, 1, 0, 0, 0, 0, loc)
		q.hi, q.label = q.lo.AddDate(1, 0, -1), q.lo.Format("2006")
		return finish(q, s)
	}
	if m := reQYear.FindStringSubmatchIndex(s); m != nil {
		y := atoi(s[m[2]:m[3]])
		cut(m[0], m[1])
		q.lo = time.Date(y, 1, 1, 0, 0, 0, 0, loc)
		q.hi, q.label = q.lo.AddDate(1, 0, -1), q.lo.Format("2006")
		return finish(q, s)
	}
	return finish(q, s)
}

// phraseIndex finds w in s (padded with spaces): latin phrases only as whole
// words, Japanese ones anywhere.
func phraseIndex(s, w string) int {
	if w[0] >= 0x80 {
		return strings.Index(s, w)
	}
	if i := strings.Index(s, " "+w+" "); i >= 0 {
		return i + 1
	}
	return -1
}

// finish splits what is left into words, dropping filler and the Japanese
// particles left at the edges ("の会議" -> "会議").
func finish(q query, s string) query {
	for _, w := range strings.Fields(s) {
		if stopWords[w] {
			continue
		}
		if t := strings.Trim(w, jaParticles); t != "" {
			w = t
		} else {
			continue
		}
		q.words = append(q.words, w)
	}
	return q
}

func period(today time.Time, u unit, off int, firstDay time.Weekday) (time.Time, time.Time) {
	switch u {
	case uWeek:
		start := today.AddDate(0, 0, -((int(today.Weekday())-int(firstDay)+7)%7)+7*off)
		return start, start.AddDate(0, 0, 6)
	case uMonth:
		lo := time.Date(today.Year(), today.Month()+time.Month(off), 1, 0, 0, 0, 0, today.Location())
		return lo, lo.AddDate(0, 1, -1)
	case uYear:
		lo := time.Date(today.Year()+off, 1, 1, 0, 0, 0, 0, today.Location())
		return lo, lo.AddDate(1, 0, -1)
	}
	d := today.AddDate(0, 0, off)
	return d, d
}

func periodLabel(lo time.Time, u unit) string {
	if u == uYear {
		return lo.Format("2006")
	}
	return lo.Format("Jan 2006")
}

func mkDay(y int, m time.Month, d int, loc *time.Location) (time.Time, bool) {
	t := time.Date(y, m, d, 0, 0, 0, 0, loc)
	return t, t.Day() == d && t.Month() == m
}
