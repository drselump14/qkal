package parse

// Keywords: date/time words in other languages, rewritten into the English
// phrases the parser already knows before parsing. Built-in Japanese and
// Indonesian defaults; config.toml adds or overrides entries:
//
//	[keywords]
//	"pekan depan"   = "next week"
//	"jam {h} subuh" = "{h}am"
//
// {name} matches a number and is copied into the replacement. Longer
// patterns win ("minggu depan" before "minggu"); latin patterns match whole
// words only, case-insensitively; Japanese ones match anywhere. An empty
// replacement disables a built-in entry.

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
)

type keyword struct {
	pat  string
	re   *regexp.Regexp
	repl string // with $1… for the {name} captures
}

var (
	kwMu    sync.RWMutex
	kwRules []keyword
)

var reKwVar = regexp.MustCompile(`\{(\w+)\}`)

// defaultKeywords is the built-in table (see the package comment).
func defaultKeywords() map[string]string {
	k := map[string]string{
		// Indonesian
		"hari ini": "today", "besok": "tomorrow", "lusa": "in 2 days",
		"minggu depan": "next week", "bulan depan": "next month",
		"{n} hari lagi": "in {n} days", "{n} minggu lagi": "in {n} weeks", "{n} bulan lagi": "in {n} months",
		"jam {h} pagi": "{h}am", "jam {h} siang": "{h}pm", "jam {h} sore": "{h}pm", "jam {h} malam": "{h}pm",
		"jam {h}.{m}": "{h}:{m}", "jam {h}:{m}": "{h}:{m}", "pukul {h}.{m}": "{h}:{m}", "pukul {h}:{m}": "{h}:{m}",
		"jam {h}": "at {h}", "pukul {h}": "at {h}",
		"jam {a} sampai jam {b}": "from {a} to {b}", "jam {a} sampai {b}": "from {a} to {b}", "jam {a}-{b}": "from {a} to {b}",
		"setiap hari": "every day", "tiap hari": "every day", "setiap minggu": "every week",
		"setiap bulan": "every month", "setiap tahun": "every year", "seharian": "all day",
		// Japanese
		"今日": "today", "明日": "tomorrow", "あした": "tomorrow", "明後日": "in 2 days", "あさって": "in 2 days",
		"来週": "next week", "来月": "next month",
		"{n}日後": "in {n} days", "{n}週間後": "in {n} weeks", "{n}ヶ月後": "in {n} months", "{n}か月後": "in {n} months",
		"{y}年{m}月{d}日": "{y}-{m}-{d}", "{m}月{d}日": "{m}/{d}",
		"午前{h}時半": "{h}:30am", "午後{h}時半": "{h}:30pm", "午前{h}時": "{h}am", "午後{h}時": "{h}pm",
		"{h}時{m}分": "{h}:{m}", "{h}時半": "{h}:30", "{h}時": "at {h}",
		"{a}時から{b}時": "from {a} to {b}", "{a}時〜{b}時": "from {a} to {b}", "{a}時-{b}時": "from {a} to {b}",
		"{h}:{m}から": "from {h}:{m} to", "{h}:{m}〜": "from {h}:{m} to",
		"{d}日": "the {d}th", "{n}日間": "for {n}d", "{n}時間": "for {n}h",
		"{n}分前": "remind {n}m", "{n}時間前": "remind {n}h",
		"毎日": "every day", "毎月": "every month", "毎年": "every year", "終日": "all day",
	}
	ja := map[string]string{"月": "monday", "火": "tuesday", "水": "wednesday", "木": "thursday",
		"金": "friday", "土": "saturday", "日": "sunday"}
	for j, en := range ja {
		for _, suf := range []string{"曜日", "曜"} {
			k[j+suf] = en
			k["毎週"+j+suf] = "every " + en
			k["来週"+j+suf] = "next week " + en
		}
	}
	id := map[string]string{"senin": "monday", "selasa": "tuesday", "rabu": "wednesday", "kamis": "thursday",
		"jumat": "friday", "jum'at": "friday", "sabtu": "saturday", "minggu": "sunday"}
	for w, en := range id {
		k[w] = en
		k[w+" depan"] = "next " + en
		k[w+" minggu depan"] = "next week " + en
		k["setiap "+w] = "every " + en
		k["tiap "+w] = "every " + en
	}
	return k
}

func init() {
	if err := SetKeywords(nil); err != nil {
		panic(err)
	}
}

// SetKeywords installs the built-in keywords plus extra (from config);
// an extra entry with the same pattern replaces the built-in one.
func SetKeywords(extra map[string]string) error {
	all := defaultKeywords()
	for p, r := range extra {
		all[p] = r
	}
	var rules []keyword
	for p, r := range all {
		if strings.TrimSpace(p) == "" || r == "" {
			continue
		}
		k, err := compileKeyword(p, r)
		if err != nil {
			return err
		}
		rules = append(rules, k)
	}
	// longest pattern first, then alphabetical so the order is stable
	sort.Slice(rules, func(i, j int) bool {
		li, lj := len([]rune(rules[i].pat)), len([]rune(rules[j].pat))
		if li != lj {
			return li > lj
		}
		return rules[i].pat < rules[j].pat
	})
	kwMu.Lock()
	kwRules = rules
	kwMu.Unlock()
	return nil
}

func compileKeyword(pat, repl string) (keyword, error) {
	p := strings.ToLower(strings.TrimSpace(pat))
	vars := map[string]int{}
	var re strings.Builder
	last := 0
	for _, m := range reKwVar.FindAllStringSubmatchIndex(p, -1) {
		re.WriteString(spaced(regexp.QuoteMeta(p[last:m[0]])))
		name := p[m[2]:m[3]]
		if _, dup := vars[name]; dup {
			return keyword{}, fmt.Errorf("keyword %q: {%s} used twice", pat, name)
		}
		vars[name] = len(vars) + 1
		re.WriteString(`(\d{1,4})`)
		last = m[1]
	}
	re.WriteString(spaced(regexp.QuoteMeta(p[last:])))
	// edges: a latin word must stand alone, a number must not run on into
	// more digits; Japanese needs neither
	expr := "(" + re.String() + ")" // group 1: the phrase; {name}s are 2…
	switch first := p[0]; {
	case first == '{':
		expr = `(?:^|[^\pN])` + expr
	case isLatin(first):
		expr = `(?:^|[^\pL\pN'])` + expr
	}
	switch last := p[len(p)-1]; {
	case last == '}':
		expr += `(?:[^\pN]|$)`
	case isLatin(last):
		expr += `(?:[^\pL\pN']|$)`
	}
	unknown := ""
	out := reKwVar.ReplaceAllStringFunc(strings.ReplaceAll(repl, "$", "$$"), func(v string) string {
		if n, ok := vars[v[1:len(v)-1]]; ok {
			return fmt.Sprintf("${%d}", n+1)
		}
		unknown = v
		return v
	})
	if unknown != "" {
		return keyword{}, fmt.Errorf("keyword %q: %s in %q is not in the pattern", pat, unknown, repl)
	}
	r, err := regexp.Compile(`(?i)` + expr)
	if err != nil {
		return keyword{}, fmt.Errorf("keyword %q: %v", pat, err)
	}
	return keyword{pat: p, re: r, repl: out}, nil
}

// spaced lets one space in a pattern match any run of spaces.
func spaced(quoted string) string { return strings.ReplaceAll(quoted, ` `, `\s+`) }

func isLatin(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '\'' || b == '/' || b == '.' || b == '-'
}

var reISODate = regexp.MustCompile(`\b\d{4}-\d{1,2}-\d{1,2}\b`)

// Translate rewrites keyword phrases into English ones, each padded with
// spaces. It leaves text that already has an ISO date alone: that is how
// qkal writes an existing event out for editing, and a title like
// "月曜会" must not turn into a date. ok reports whether anything changed.
func Translate(s string) (string, bool) {
	if reISODate.MatchString(s) {
		return s, false
	}
	kwMu.RLock()
	rules := kwRules
	kwMu.RUnlock()
	changed := false
	for _, k := range rules {
		// one left-to-right pass per rule; replacements are not rescanned by
		// the same rule, so "x" = "x y" can't loop
		var out strings.Builder
		pos := 0
		for pos <= len(s) {
			idx := k.re.FindStringSubmatchIndex(s[pos:])
			if idx == nil {
				break
			}
			a, b := pos+idx[2], pos+idx[3] // group 1, without the boundary characters
			for i := range idx {
				if idx[i] >= 0 {
					idx[i] += pos
				}
			}
			out.WriteString(s[pos:a])
			out.WriteString(" " + string(k.re.ExpandString(nil, k.repl, s, idx)) + " ")
			pos = b
			changed = true
		}
		if pos > 0 {
			out.WriteString(s[pos:])
			s = out.String()
		}
	}
	return reSpaces.ReplaceAllString(strings.TrimSpace(s), " "), changed
}
