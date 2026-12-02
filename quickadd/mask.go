package quickadd

// Allowlist masking for the AI parser: only date/time words, small
// date-shaped numbers, Japanese hiragana (grammar) and filler words are sent
// as typed; every other word becomes a placeholder X1, X2… and is put back
// locally in the reply. Names, places, topics, emails, phone numbers and URLs
// never leave the machine, including ones no detector would know about.
//
//	"makan malam sama Budi jumat jam 7 malam di Sushiro"
//	-> "X1 X2 sama X3 jumat jam 7 malam di X4"
//	"明日15時 田中さんと歯医者" -> "明日15時 X1さんとX2"

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// latin words kept as typed (lowercase): English and Indonesian date, time
// and grammar words
var keepWords = toSet(`
today tonight tomorrow tmr tmrw tomorow yesterday day days week weeks weekend month months year years
next this last every daily weekly monthly yearly annually after before since between past within ago
mon monday tue tues tuesday wed weds wednesday thu thur thurs thursday fri friday sat saturday sun sunday
jan january feb february mar march apr april may jun june jul july aug august sep sept september
oct october nov november dec december
am pm a p noon midnight morning afternoon evening night all all-day allday
from to until till through thru at on in for by of the an and with w/ & remind me alert alarm
min mins minute minutes h hr hrs hour hours m d
hari ini besok lusa kemarin minggu depan lalu bulan tahun senin selasa rabu kamis jumat jum'at sabtu
jam pukul pagi siang sore malam sampai hingga s/d dari di ke sama dengan dan untuk tanggal tgl
setiap tiap nanti lagi menit sejam seharian`)

// Japanese date/time words, matched longest first inside a kanji run
var keepJa = []string{
	"明後日", "一昨日", "再来週", "再来月", "月曜日", "火曜日", "水曜日", "木曜日", "金曜日", "土曜日", "日曜日",
	"週間後", "ヶ月後", "か月後", "カ月後",
	"今日", "明日", "昨日", "今週", "来週", "先週", "今月", "来月", "先月", "今年", "来年", "去年", "昨年",
	"毎日", "毎週", "毎月", "毎年", "月曜", "火曜", "水曜", "木曜", "金曜", "土曜", "日曜",
	"午前", "午後", "正午", "夕方", "今夜", "今晩", "終日", "週末", "平日", "日後", "週後", "日間", "時間", "時半", "分間",
	"朝", "昼", "夜", "晩", "半", "毎",
}

// single kanji that are date/time units only right after a number ("15時")
const jaUnits = "年月日時分週"

var reDateShape = regexp.MustCompile(`^(?:` + strings.Join([]string{
	`\d{1,2}(?::\d{2})?(?:am|pm|a|p|h|hrs?|m|mins?|d)?`, // 7pm 15:30 30m 2h
	`\d{3,4}`,                              // 1530, 2026
	`\d{1,4}[/.-]\d{1,2}(?:[/.-]\d{1,4})?`, // 12/24 2026-12-24 19.30
	`\d{1,2}(?:st|nd|rd|th)`,
}, "|") + `)$`)

var (
	rePlaceholder = regexp.MustCompile(`X(\d+)`)
	reClock       = regexp.MustCompile(`^\d{1,2}(?::\d{2})?(?:am|pm|a|p)?$`)
)

func toSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

type masker struct {
	words []string       // placeholder n is words[n-1]
	index map[string]int // word -> n, so a repeated word reuses its placeholder
}

func (mk *masker) hide(w string) string {
	n, ok := mk.index[w]
	if !ok {
		mk.words = append(mk.words, w)
		n = len(mk.words)
		mk.index[w] = n
	}
	return "X" + strconv.Itoa(n)
}

// restore puts the hidden words back into a reply field.
func (mk *masker) restore(s string) string {
	return rePlaceholder.ReplaceAllStringFunc(s, func(p string) string {
		n, _ := strconv.Atoi(p[1:])
		if n >= 1 && n <= len(mk.words) {
			return mk.words[n-1]
		}
		return p
	})
}

type runeClass int

const (
	cSpace runeClass = iota
	cLatin           // letters, digits and the symbols inside words, emails, URLs, times
	cHan
	cHira
	cKata
	cOther
)

func classOf(r rune) runeClass {
	switch {
	case unicode.IsSpace(r):
		return cSpace
	case r == 'ヶ' || r == '々' || unicode.Is(unicode.Han, r):
		return cHan
	case unicode.Is(unicode.Hiragana, r):
		return cHira
	case r == 'ー' || unicode.Is(unicode.Katakana, r):
		return cKata
	case r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("@._+-/:'&%#~=?", r)),
		unicode.Is(unicode.Latin, r):
		return cLatin
	case unicode.IsDigit(r):
		return cLatin
	}
	return cOther
}

// MaskText and Masker let other packages (the ScaleDown search fallback,
// scaledown.go) reuse this same allowlist masking.
func MaskText(text string) (string, *Masker) {
	s, mk := maskText(text)
	return s, (*Masker)(mk)
}

type Masker masker

func (mk *Masker) Restore(s string) string { return (*masker)(mk).restore(s) }

// maskText returns the text to send and the masker that undoes it.
func maskText(text string) (string, *masker) {
	mk := &masker{index: map[string]int{}}
	var b strings.Builder
	prevDigit := false // last kept chunk ended in a digit ("15" before "時")
	rs := []rune(text)
	for i := 0; i < len(rs); {
		c := classOf(rs[i])
		j := i + 1
		for j < len(rs) && classOf(rs[j]) == c {
			j++
		}
		chunk := string(rs[i:j])
		switch c {
		case cSpace, cHira:
			b.WriteString(chunk)
		case cLatin:
			b.WriteString(maskLatin(chunk, mk))
		case cHan:
			b.WriteString(maskHan(chunk, prevDigit, mk))
		case cKata:
			b.WriteString(mk.hide(chunk))
		default: // punctuation and symbols: kept unless it is something else
			if unicode.IsPunct(rs[i]) || unicode.IsSymbol(rs[i]) {
				b.WriteString(chunk)
			} else {
				b.WriteString(mk.hide(chunk))
			}
		}
		prevDigit = c == cLatin && unicode.IsDigit(rs[j-1])
		i = j
	}
	return b.String(), mk
}

func maskLatin(chunk string, mk *masker) string {
	core := strings.TrimRight(chunk, ".,'")
	tail := chunk[len(core):]
	if core == "" {
		return chunk
	}
	if l := strings.ToLower(core); keepWords[l] || reDateShape.MatchString(l) {
		return chunk
	}
	// "3pm-5pm", "10-12": a range of two clock times; anything longer
	// ("090-1234-5678") is hidden whole
	if a, z, ok := strings.Cut(strings.ToLower(core), "-"); ok && reClock.MatchString(a) && reClock.MatchString(z) {
		return chunk
	}
	return mk.hide(core) + tail
}

// maskHan keeps the date words inside a kanji run and hides the rest:
// "来週月曜" stays, "明日歯医者" -> "明日X1".
func maskHan(run string, afterDigit bool, mk *masker) string {
	rs := []rune(run)
	var b, hidden strings.Builder
	flush := func() {
		if hidden.Len() > 0 {
			b.WriteString(mk.hide(hidden.String()))
			hidden.Reset()
		}
	}
	for i := 0; i < len(rs); {
		n := 0
		for _, w := range keepJa {
			if wr := []rune(w); len(wr) <= len(rs)-i && string(rs[i:i+len(wr)]) == w {
				n = len(wr)
				break
			}
		}
		if n == 0 && i == 0 && afterDigit && strings.ContainsRune(jaUnits, rs[i]) {
			n = 1
		}
		if n == 0 {
			hidden.WriteRune(rs[i])
			i++
			continue
		}
		flush()
		b.WriteString(string(rs[i : i+n]))
		i += n
	}
	flush()
	return b.String()
}
