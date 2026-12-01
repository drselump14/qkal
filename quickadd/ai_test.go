package quickadd

import (
	"testing"
	"time"

	"github.com/drselump14/qkal/parse"
)

func TestNeedsAI(t *testing.T) {
	now := time.Date(2026, 11, 23, 8, 42, 0, 0, time.Local)
	cases := map[string]bool{
		"Lunch with Ana at Sushiro tomorrow 12:30 /work": false, // regex handles it
		"Dentist next fri 3pm remind 30m":                false,
		"Report due friday":                              false,
		"明日15時 歯医者":                                      false, // Japanese keywords
		"Rapat besok jam 3 sore":                         false, // Indonesian keywords
		"歯医者の予約":                                         true,  // Japanese, no date word known
		"Rapat nanti":                                    true,  // Indonesian word the keywords lack
		"Coffee 1530":                                    true,  // leftover number
		"Gym tomorrow 7pm :: 明日のメモ":                      false, // description is never sent
		"standup /personal-school":                       false,
	}
	for in, want := range cases {
		ev := parse.Parse(in, []string{"work", "personal-school"}, "personal", now)
		if got := needsAI(in, ev); got != want {
			t.Errorf("needsAI(%q) = %v, want %v (title %q)", in, got, want, ev.Title)
		}
	}
	if got := aiInput("会議 明日 /work :: secret notes"); got != "会議 明日" {
		t.Errorf("aiInput leaked: %q", got)
	}
}

func TestApplyAI(t *testing.T) {
	now := time.Date(2026, 11, 23, 8, 42, 0, 0, time.Local)
	base := parse.Parse("明日15時 歯医者 /work remind 30m :: card", []string{"work"}, "personal", now)
	r, err := extractJSON("```json\n" + `{"title":"歯医者","date":"2026-11-24","end_date":null,"start":"15:00","end":null,"location":null}` + "\n```")
	if err != nil {
		t.Fatal(err)
	}
	ev, err := applyAI(base, r)
	if err != nil {
		t.Fatal(err)
	}
	got := ev.KhalArgs()[2:]
	want := []string{"-a", "work", "-m", "30m", "2026-11-24", "15:00", "2026-11-24", "16:00", "歯医者", "::", "card"}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %q\nwant %q", got, want)
		}
	}
	if _, err := applyAI(base, &aiResult{Title: "x", Date: "tomorrow"}); err == nil {
		t.Error("bad date should error")
	}
}

// Typing never sends anything: a likely miss only shows the ctrl+a hint.
func TestAIManualOnly(t *testing.T) {
	now := time.Date(2026, 11, 23, 8, 42, 0, 0, time.Local)
	in := "歯医者の予約 X社"
	m := &Model{aiOn: true, aiCache: map[string]*aiResult{}}
	m.input.SetValue(in)
	m.ev = parse.Parse(in, nil, "personal", now)
	if cmd := m.maybeAI(false); cmd != nil || m.aiState != "hint" {
		t.Fatalf("auto: cmd=%v state=%q, want no cmd and a hint", cmd != nil, m.aiState)
	}
	if cmd := m.maybeAI(true); cmd == nil || m.aiState != "asking" {
		t.Fatalf("ctrl+a: cmd=%v state=%q, want a call", cmd != nil, m.aiState)
	}
}
