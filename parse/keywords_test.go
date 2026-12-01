package parse

import (
	"strings"
	"testing"
	"time"
)

func TestKeywordsParse(t *testing.T) {
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.Local) // a Wednesday
	hm := func(m int) string {
		if m < 0 {
			return "-"
		}
		return time.Date(0, 1, 1, m/60, m%60, 0, 0, time.UTC).Format("15:04")
	}
	cases := []struct{ in, date, start, end, title, loc, repeat string }{
		{"明日15時 歯医者", "2026-12-03", "15:00", "-", "歯医者", "", ""},
		{"Rapat besok jam 3 sore", "2026-12-03", "15:00", "-", "Rapat", "", ""},
		{"来週月曜 10時から12時 定例会議", "2026-12-07", "10:00", "12:00", "定例会議", "", ""},
		{"来週金曜 ランチ", "2026-12-11", "-", "-", "ランチ", "", ""},
		{"makan malam sama Budi jumat jam 7 malam at Sushiro", "2026-12-04", "19:00", "-", "makan malam sama Budi", "Sushiro", ""},
		{"12月24日 クリスマスパーティー", "2026-12-24", "-", "-", "クリスマスパーティー", "", ""},
		{"lusa jam 9 pagi dokter gigi", "2026-12-04", "09:00", "-", "dokter gigi", "", ""},
		{"3日後 ジム 19時", "2026-12-05", "19:00", "-", "ジム", "", ""},
		{"jumat minggu depan jam 10.30 review", "2026-12-11", "10:30", "-", "review", "", ""},
		{"Rapat besok jam 3", "2026-12-03", "15:00", "-", "Rapat", "", ""}, // bare 1-7 is pm
		{"毎週火曜 19時 ヨガ", "2026-12-08", "19:00", "-", "ヨガ", "", "weekly"},
		{"午後3時半 打ち合わせ", "2026-12-02", "15:30", "-", "打ち合わせ", "", ""},
		{"jam 10 sampai jam 12 workshop besok", "2026-12-03", "10:00", "12:00", "workshop", "", ""},
		// quoted text is literal; ISO dates mix with keywords
		{"「月曜会」 2026-12-09 10:00-11:00", "2026-12-09", "10:00", "11:00", "月曜会", "", ""},
		{"2026-12-09 15時 歯医者", "2026-12-09", "15:00", "-", "歯医者", "", ""},
		// whole words only
		{"Lusaka trip tomorrow", "2026-12-03", "-", "-", "Lusaka trip", "", ""},
	}
	for _, c := range cases {
		ev := Parse(c.in, nil, "cal", now)
		got := []string{ev.StartDate.Format("2006-01-02"), hm(ev.StartMin), hm(ev.EndMin), ev.Title, ev.Location, ev.Repeat}
		want := []string{c.date, c.start, c.end, c.title, c.loc, c.repeat}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%q\n got %q\nwant %q", c.in, got, want)
		}
	}
}

func TestSetKeywords(t *testing.T) {
	defer SetKeywords(nil)
	if err := SetKeywords(map[string]string{
		"pekan depan":   "next week",
		"jam {h} subuh": "{h}am",
		"besok":         "", // disable a built-in
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := Translate("rapat pekan depan jam 5 subuh"); got != "rapat next week 5am" {
		t.Errorf("custom: %q", got)
	}
	if got, ok := Translate("besok"); ok || got != "besok" {
		t.Errorf("disabled built-in still translated: %q", got)
	}
	for _, bad := range []map[string]string{{"jam {h}": "{x}pm"}, {"{a} {a}": "x"}} {
		if err := SetKeywords(bad); err == nil {
			t.Errorf("%v should be rejected", bad)
		}
	}
	// a replacement containing its own pattern must not loop
	if err := SetKeywords(map[string]string{"rapat": "rapat meeting"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := Translate("rapat besok"); got != "rapat meeting tomorrow" {
		t.Errorf("self-containing: %q", got)
	}
}
