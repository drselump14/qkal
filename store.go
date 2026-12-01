package main

// store: qkal's own reader. It parses every .ics in the configured calendar
// folders (cached by mtime/size, so a rescan only re-reads changed files)
// and expands recurrences itself: RRULE, RDATE, EXDATE, RECURRENCE-ID
// overrides and cancelled instances.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"
	"golang.org/x/text/unicode/norm"
	"golang.org/x/text/width"
)

type occurrence struct {
	start, end time.Time // end exclusive (all-day: next midnight)
	allDay     bool
	title      string
	loc, desc  string
	color      string   // "#rrggbb", from the event's own COLOR property
	alarm      string   // first reminder in quickcal form ("10m", "1h", "1d")
	rule       string   // raw RRULE of the series ("" for single events)
	people     []person // attendees and organizer
	online     string   // "zoom", "meet", "teams" or "online" when a call link is found
	cancelled  bool
}

type person struct{ name, email string }

type series struct {
	uid       string
	base      occurrence
	set       *rrule.Set // nil: single event
	overrides []override // RECURRENCE-ID instances of this series
}

type override struct {
	recur time.Time
	occ   occurrence
}

type icsFile struct {
	mod    time.Time
	size   int64
	series []*series
}

type store struct {
	mu    sync.Mutex
	cfg   khalConfig
	files map[string]*icsFile // path -> parsed
	cal   map[string]string   // path -> calendar name
	stale bool
}

func newStore(cfg khalConfig) *store {
	return &store{cfg: cfg, files: map[string]*icsFile{}, cal: map[string]string{}, stale: true}
}

func (s *store) invalidate() {
	s.mu.Lock()
	s.stale = true
	s.mu.Unlock()
}

// refresh rescans the calendar folders; call with s.mu held.
func (s *store) refresh() {
	seen := map[string]bool{}
	for _, name := range s.cfg.cals {
		dir := s.cfg.info[name].path
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".ics") || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := filepath.Join(dir, e.Name())
			seen[p] = true
			info, err := e.Info()
			if err != nil {
				continue
			}
			if f := s.files[p]; f != nil && f.mod.Equal(info.ModTime()) && f.size == info.Size() {
				continue
			}
			s.files[p] = &icsFile{mod: info.ModTime(), size: info.Size(), series: parseFile(p)}
			s.cal[p] = name
		}
	}
	for p := range s.files {
		if !seen[p] {
			delete(s.files, p)
			delete(s.cal, p)
		}
	}
	s.stale = false
}

// between returns every occurrence overlapping the dates [from, to] (inclusive).
func (s *store) between(from, to time.Time) []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stale {
		s.refresh()
	}
	lo, hi := midnight(from), midnight(to).AddDate(0, 0, 1)
	var out []Event
	for p, f := range s.files {
		cal := s.cal[p]
		color := s.cfg.info[cal].color
		self := strings.ToLower(filepath.Base(s.cfg.info[cal].path)) // vdirsyncer names the folder after the account
		for _, sr := range f.series {
			for _, o := range sr.expand(lo, hi) {
				col := color
				if o.color != "" {
					col = o.color
				}
				e := Event{Start: o.start, End: o.end, AllDay: o.allDay, Cal: cal, Color: col,
					Title: o.title, Location: o.loc, Description: o.desc, UID: sr.uid, Repeat: sr.set != nil,
					Alarm: o.alarm, Rule: sr.base.rule, People: peopleText(o.people, self), Online: o.online}
				if e.AllDay {
					e.End = e.End.AddDate(0, 0, -1) // inclusive, as the views expect
					if e.End.Before(e.Start) {
						e.End = e.Start
					}
				}
				out = append(out, e)
			}
		}
	}
	return out
}

func (o occurrence) overlaps(lo, hi time.Time) bool {
	if o.start.Equal(o.end) {
		return !o.start.Before(lo) && o.start.Before(hi)
	}
	return o.start.Before(hi) && o.end.After(lo)
}

func (sr *series) expand(lo, hi time.Time) []occurrence {
	if sr.set == nil {
		if !sr.base.cancelled && sr.base.overlaps(lo, hi) {
			return []occurrence{sr.base}
		}
		return nil
	}
	dur := sr.base.end.Sub(sr.base.start)
	var out []occurrence
	for _, t := range sr.set.Between(lo.Add(-dur-time.Second), hi, true) {
		replaced := false
		for _, ov := range sr.overrides {
			if ov.recur.Equal(t) {
				replaced = true
				break
			}
		}
		if replaced {
			continue
		}
		o := sr.base
		o.start = t
		if o.allDay {
			o.start = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
			o.end = o.start.AddDate(0, 0, int(dur.Hours()/24+0.5))
		} else {
			o.start = t.In(time.Local)
			o.end = o.start.Add(dur)
		}
		if o.overlaps(lo, hi) {
			out = append(out, o)
		}
	}
	for _, ov := range sr.overrides {
		if !ov.occ.cancelled && ov.occ.overlaps(lo, hi) {
			out = append(out, ov.occ)
		}
	}
	return out
}

// ------------------------------------------------------------ parsing

func parseFile(p string) []*series {
	cal, err := readICS(p)
	if err != nil {
		return nil
	}
	zones := vtimezoneZones(cal)
	byUID := map[string]*series{}
	var order []*series
	var orphans []*ical.Component
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent || c.Props.Get(ical.PropRecurrenceID) != nil {
			continue
		}
		sr := parseMaster(c, zones)
		if sr == nil {
			continue
		}
		byUID[sr.uid] = sr
		order = append(order, sr)
	}
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent || c.Props.Get(ical.PropRecurrenceID) == nil {
			continue
		}
		uid := textProp(c, ical.PropUID)
		sr := byUID[uid]
		if sr == nil {
			orphans = append(orphans, c)
			continue
		}
		occ, ok := parseOcc(c, zones, sr.base)
		if !ok {
			continue
		}
		rid, _, ok := propTime(c.Props.Get(ical.PropRecurrenceID), zones, startLoc(sr.base))
		if !ok {
			continue
		}
		sr.overrides = append(sr.overrides, override{recur: rid, occ: occ})
	}
	for _, c := range orphans { // an instance without its series: show it as a single event
		if occ, ok := parseOcc(c, zones, occurrence{}); ok {
			order = append(order, &series{uid: textProp(c, ical.PropUID), base: occ})
		}
	}
	return order
}

func startLoc(o occurrence) *time.Location {
	if o.start.IsZero() {
		return time.Local
	}
	return o.start.Location()
}

func textProp(c *ical.Component, name string) string {
	v, err := c.Props.Text(name)
	if err != nil {
		if p := c.Props.Get(name); p != nil {
			return p.Value
		}
	}
	return v
}

// parseOcc reads a VEVENT's own times and text; missing text falls back to def.
func parseOcc(c *ical.Component, zones map[string]*time.Location, def occurrence) (occurrence, bool) {
	o := def
	st, allDay, ok := propTime(c.Props.Get(ical.PropDateTimeStart), zones, time.Local)
	if !ok {
		return o, false
	}
	o.start, o.allDay = st, allDay
	if en, _, ok := propTime(c.Props.Get(ical.PropDateTimeEnd), zones, st.Location()); ok {
		o.end = en
	} else if p := c.Props.Get(ical.PropDuration); p != nil {
		if d, err := p.Duration(); err == nil {
			o.end = st.Add(d)
		}
	} else if allDay {
		o.end = st.AddDate(0, 0, 1)
	} else {
		o.end = st
	}
	if o.end.Before(o.start) {
		o.end = o.start
	}
	if !allDay {
		o.start, o.end = o.start.In(time.Local), o.end.In(time.Local)
	}
	if c.Props.Get(ical.PropSummary) != nil {
		o.title = oneLine(textProp(c, ical.PropSummary))
	}
	if c.Props.Get(ical.PropLocation) != nil {
		o.loc = oneLine(textProp(c, ical.PropLocation))
	}
	if c.Props.Get(ical.PropDescription) != nil {
		o.desc = normKana(strings.TrimSpace(textProp(c, ical.PropDescription)))
	}
	if ps := parsePeople(c); len(ps) > 0 {
		o.people = ps
	}
	if k := onlineKind(c, o); k != "" {
		o.online = k
	}
	o.cancelled = strings.EqualFold(textProp(c, ical.PropStatus), "CANCELLED")
	if a := firstAlarm(c); a != "" {
		o.alarm = a
	}
	if c.Props.Get(ical.PropColor) != nil {
		o.color = colorHex(textProp(c, ical.PropColor))
	}
	return o, true
}

func parseMaster(c *ical.Component, zones map[string]*time.Location) *series {
	occ, ok := parseOcc(c, zones, occurrence{})
	if !ok {
		return nil
	}
	sr := &series{uid: textProp(c, ical.PropUID), base: occ}
	rule := c.Props.Get(ical.PropRecurrenceRule)
	if rule != nil {
		sr.base.rule = rule.Value
	}
	rdates := c.Props.Values(ical.PropRecurrenceDates)
	if rule == nil && len(rdates) == 0 {
		return sr
	}
	// the rule runs in DTSTART's own zone so wall-clock times survive DST
	dtstart, _, _ := propTime(c.Props.Get(ical.PropDateTimeStart), zones, time.Local)
	if occ.allDay {
		dtstart = time.Date(dtstart.Year(), dtstart.Month(), dtstart.Day(), 0, 0, 0, 0, time.Local)
	}
	set := &rrule.Set{}
	set.DTStart(dtstart)
	if rule != nil {
		opt, err := rrule.StrToROptionInLocation(rule.Value, dtstart.Location())
		if err != nil {
			return sr // unparseable rule: show the first occurrence only
		}
		opt.Dtstart = dtstart
		r, err := rrule.NewRRule(*opt)
		if err != nil {
			return sr
		}
		set.RRule(r)
	} else {
		set.RDate(dtstart)
	}
	for _, p := range rdates {
		for _, t := range multiTimes(&p, zones, dtstart.Location(), occ.allDay) {
			set.RDate(t)
		}
	}
	for _, p := range c.Props.Values(ical.PropExceptionDates) {
		for _, t := range multiTimes(&p, zones, dtstart.Location(), occ.allDay) {
			set.ExDate(t)
		}
	}
	sr.set = set
	return sr
}

// multiTimes parses a comma-separated EXDATE/RDATE value.
func multiTimes(p *ical.Prop, zones map[string]*time.Location, def *time.Location, allDay bool) []time.Time {
	var out []time.Time
	for _, v := range strings.Split(p.Value, ",") {
		q := *p
		q.Value = strings.TrimSpace(v)
		if strings.Contains(q.Value, "/") { // PERIOD values: take the start
			q.Value, _, _ = strings.Cut(q.Value, "/")
		}
		if t, _, ok := propTime(&q, zones, def); ok {
			if allDay {
				t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
			}
			out = append(out, t)
		}
	}
	return out
}

// propTime parses DTSTART-like values: DATE, UTC, TZID or floating (def zone).
func propTime(p *ical.Prop, zones map[string]*time.Location, def *time.Location) (time.Time, bool, bool) {
	if p == nil || p.Value == "" {
		return time.Time{}, false, false
	}
	v := p.Value
	if len(v) == 8 || strings.EqualFold(p.Params.Get(ical.ParamValue), "DATE") {
		t, err := time.ParseInLocation("20060102", v[:min(8, len(v))], time.Local)
		return t, true, err == nil
	}
	if strings.HasSuffix(v, "Z") {
		t, err := time.Parse("20060102T150405Z", v)
		return t, false, err == nil
	}
	loc := def
	if tzid := strings.Trim(p.Params.Get(ical.PropTimezoneID), `"`); tzid != "" {
		loc = zoneFor(tzid, zones, def)
	}
	t, err := time.ParseInLocation("20060102T150405", v, loc)
	return t, false, err == nil
}

var zoneCache sync.Map

func zoneFor(tzid string, zones map[string]*time.Location, def *time.Location) *time.Location {
	if l, ok := zoneCache.Load(tzid); ok {
		return l.(*time.Location)
	}
	name := strings.TrimPrefix(tzid, "/") // "/Europe/Berlin" style
	if l, err := time.LoadLocation(name); err == nil {
		zoneCache.Store(tzid, l)
		return l
	}
	if l, ok := zones[tzid]; ok { // non-IANA name: use the file's VTIMEZONE offset
		return l
	}
	return def
}

// vtimezoneZones maps each VTIMEZONE's TZID to a fixed zone at its latest
// STANDARD offset (only used for TZIDs Go doesn't know, e.g. Windows names).
func vtimezoneZones(cal *ical.Calendar) map[string]*time.Location {
	zones := map[string]*time.Location{}
	for _, c := range cal.Children {
		if c.Name != ical.CompTimezone {
			continue
		}
		id := textProp(c, ical.PropTimezoneID)
		best, off := "", 0
		for _, k := range c.Children {
			if k.Name != ical.CompTimezoneStandard {
				continue
			}
			ds := ""
			if p := k.Props.Get(ical.PropDateTimeStart); p != nil {
				ds = p.Value
			}
			if to := k.Props.Get(ical.PropTimezoneOffsetTo); to != nil && ds >= best {
				if o, ok := parseOffset(to.Value); ok {
					best, off = ds, o
				}
			}
		}
		if id != "" {
			zones[id] = time.FixedZone(id, off)
		}
	}
	return zones
}

func parseOffset(s string) (int, bool) {
	if len(s) < 5 {
		return 0, false
	}
	sign := 1
	if s[0] == '-' {
		sign = -1
	}
	var h, m int
	for i, ch := range s[1:5] {
		if ch < '0' || ch > '9' {
			return 0, false
		}
		if i < 2 {
			h = h*10 + int(ch-'0')
		} else {
			m = m*10 + int(ch-'0')
		}
	}
	return sign * (h*3600 + m*60), true
}

// oneLine collapses newlines/tabs/runs of spaces: titles and locations are
// drawn on a single row.
func oneLine(s string) string { return normKana(strings.Join(strings.Fields(s), " ")) }

// normKana turns half-width katakana (ｸﾞﾘｰﾝ) into full-width (グリーン).
// Terminals draw the half-width voiced marks ﾞﾟ as their own cell while
// width libraries count them as zero, which pushed such lines one cell too
// wide; full-width kana measure the same everywhere. Other text is untouched.
func normKana(s string) string {
	if !strings.ContainsFunc(s, isHalfKana) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if isHalfKana(r) {
			b.WriteString(width.Widen.String(string(r)))
		} else {
			b.WriteRune(r)
		}
	}
	return norm.NFC.String(b.String())
}

func isHalfKana(r rune) bool { return r >= 0xFF61 && r <= 0xFF9F }

// firstAlarm returns the first VALARM's relative trigger in quickcal form.
// parsePeople reads ORGANIZER and ATTENDEE (room resources left out).
func parsePeople(c *ical.Component) []person {
	var out []person
	seen := map[string]bool{}
	add := func(p ical.Prop) {
		if strings.EqualFold(p.Params.Get(ical.ParamCalendarUserType), "RESOURCE") ||
			strings.EqualFold(p.Params.Get(ical.ParamCalendarUserType), "ROOM") {
			return
		}
		email := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(p.Value, "mailto:"), "MAILTO:"))
		name := oneLine(p.Params.Get(ical.ParamCommonName))
		if name == email {
			name = ""
		}
		key := email + "|" + name
		if (email == "" && name == "") || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, person{name: name, email: email})
	}
	if p := c.Props.Get(ical.PropOrganizer); p != nil {
		add(*p)
	}
	for _, p := range c.Props.Values(ical.PropAttendee) {
		add(p)
	}
	return out
}

// peopleText is the searchable form: names plus email user parts
// ("taro.tanaka@x" -> "taro tanaka"), leaving out the calendar's own account.
func peopleText(ps []person, self string) string {
	var parts []string
	for _, p := range ps {
		if p.email != "" && p.email == self {
			continue
		}
		if p.name != "" {
			parts = append(parts, p.name)
		}
		if user, _, ok := strings.Cut(p.email, "@"); ok && !strings.HasSuffix(p.email, "calendar.google.com") {
			parts = append(parts, strings.NewReplacer(".", " ", "_", " ", "-", " ").Replace(user))
		}
	}
	return strings.Join(parts, ", ")
}

var reOnline = regexp.MustCompile(`(?i)zoom\.us/|meet\.google\.com/|teams\.microsoft\.com/|teams\.live\.com/|webex\.com/`)

// onlineKind names the video service an event links to, searched in the
// location, notes, URL and Google's conference properties.
func onlineKind(c *ical.Component, o occurrence) string {
	hay := o.loc + " " + o.desc
	for _, name := range []string{ical.PropURL, ical.PropConference, "X-GOOGLE-CONFERENCE"} {
		for _, p := range c.Props.Values(name) {
			hay += " " + p.Value
		}
	}
	m := strings.ToLower(reOnline.FindString(hay))
	switch {
	case m == "":
		return ""
	case strings.HasPrefix(m, "zoom"):
		return "zoom"
	case strings.HasPrefix(m, "meet"):
		return "meet"
	case strings.HasPrefix(m, "teams"):
		return "teams"
	}
	return "online"
}

func firstAlarm(c *ical.Component) string {
	for _, k := range c.Children {
		if k.Name != ical.CompAlarm {
			continue
		}
		p := k.Props.Get(ical.PropTrigger)
		if p == nil || strings.EqualFold(p.Params.Get(ical.ParamValue), "DATE-TIME") {
			continue
		}
		d, err := p.Duration()
		if err != nil {
			continue
		}
		mins := int(-d.Minutes())
		switch {
		case mins <= 0:
			continue
		case mins%1440 == 0:
			return fmt.Sprintf("%dd", mins/1440)
		case mins%60 == 0:
			return fmt.Sprintf("%dh", mins/60)
		default:
			return fmt.Sprintf("%dm", mins)
		}
	}
	return ""
}
