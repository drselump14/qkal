package main

// Own create/edit/delete: qkal writes .ics files straight into the khal
// calendars' vdir folders (paths from khal's config). khal re-indexes
// changed files on its next run, vdirsyncer syncs them like any other edit.

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/drselump14/quickcal/parse"
	"github.com/emersion/go-ical"
)

func (m model) calDirFor(cal string) (calDir, error) {
	d, ok := m.cfg.info[cal]
	if !ok || d.path == "" {
		return d, fmt.Errorf("no path for calendar %q in khal config", cal)
	}
	if d.readonly {
		return d, fmt.Errorf("calendar %q is read-only", cal)
	}
	return d, nil
}

// findICS returns the file in dir holding UID uid.
func findICS(dir, uid string) (string, error) {
	if p := filepath.Join(dir, uid+".ics"); fileHasUID(p, uid) {
		return p, nil
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, e := range ents {
		if p := filepath.Join(dir, e.Name()); strings.HasSuffix(e.Name(), ".ics") && fileHasUID(p, uid) {
			return p, nil
		}
	}
	return "", fmt.Errorf("no .ics with UID %s in %s", uid, dir)
}

func fileHasUID(p, uid string) bool {
	b, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	// unfold continuation lines so a long UID still matches
	b = bytes.ReplaceAll(bytes.ReplaceAll(b, []byte("\r\n "), nil), []byte("\n "), nil)
	for _, l := range bytes.Split(b, []byte("\n")) {
		if v, ok := bytes.CutPrefix(bytes.TrimRight(l, "\r"), []byte("UID:")); ok && string(v) == uid {
			return true
		}
	}
	return false
}

func readICS(p string) (*ical.Calendar, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ical.NewDecoder(f).Decode()
}

// writeICS encodes first, then replaces the file atomically, so a failed
// encode never touches the original.
func writeICS(p string, cal *ical.Calendar) error {
	var buf bytes.Buffer
	if err := ical.NewEncoder(&buf).Encode(cal); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(p), "."+filepath.Base(p)+".qkal-tmp")
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func newUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	h := hex.EncodeToString(b)
	return strings.ToUpper(h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:])
}

// ------------------------------------------------------------ timezone

// localZone returns the IANA zone (Asia/Tokyo), or UTC when unknown.
func localZone() *time.Location {
	name := strings.TrimPrefix(os.Getenv("TZ"), ":")
	if name == "" {
		if l, err := os.Readlink("/etc/localtime"); err == nil {
			if _, after, ok := strings.Cut(l, "zoneinfo/"); ok {
				name = after
			}
		}
	}
	if name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return time.UTC
}

func offsetStr(sec int) string {
	sign := "+"
	if sec < 0 {
		sign, sec = "-", -sec
	}
	return fmt.Sprintf("%s%02d%02d", sign, sec/3600, sec%3600/60)
}

// vtimezone builds a VTIMEZONE for loc from its transitions around year.
func vtimezone(loc *time.Location, year int) *ical.Component {
	tz := ical.NewComponent(ical.CompTimezone)
	tz.Props.SetText(ical.PropTimezoneID, loc.String())
	jan := time.Date(year, 1, 1, 0, 0, 0, 0, loc)
	_, offJan := jan.Zone()
	_, offJul := time.Date(year, 7, 1, 0, 0, 0, 0, loc).Zone()
	add := func(kind string, at time.Time, from, to int, rule string) {
		c := ical.NewComponent(kind)
		name, _ := at.Zone()
		c.Props.SetText(ical.PropTimezoneOffsetFrom, offsetStr(from))
		c.Props.SetText(ical.PropTimezoneOffsetTo, offsetStr(to))
		c.Props.SetText(ical.PropTimezoneName, name)
		dt := ical.NewProp(ical.PropDateTimeStart)
		dt.Value = at.Format("20060102T150405")
		c.Props.Set(dt)
		if rule != "" {
			r := ical.NewProp(ical.PropRecurrenceRule)
			r.Value = rule
			c.Props.Set(r)
		}
		tz.Children = append(tz.Children, c)
	}
	if offJan == offJul {
		add(ical.CompTimezoneStandard, time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC), offJan, offJan, "")
		return tz
	}
	days := []string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}
	prev := offJan
	for t := jan; t.Year() == year; t = t.Add(time.Hour) {
		_, off := t.Zone()
		if off == prev {
			continue
		}
		local := t.Add(-time.Hour).In(time.FixedZone("", prev)).Add(time.Hour) // wall clock in the old offset
		n := (local.Day()-1)/7 + 1
		if local.AddDate(0, 0, 7).Month() != local.Month() {
			n = -1
		}
		rule := fmt.Sprintf("FREQ=YEARLY;BYMONTH=%d;BYDAY=%d%s", int(local.Month()), n, days[local.Weekday()])
		kind := ical.CompTimezoneStandard
		if off > prev {
			kind = ical.CompTimezoneDaylight
		}
		add(kind, time.Date(1970, local.Month(), local.Day(), local.Hour(), local.Minute(), 0, 0, time.UTC), prev, off, rule)
		prev = off
	}
	return tz
}

func ensureVTimezone(cal *ical.Calendar, loc *time.Location, year int) {
	if loc == time.UTC {
		return
	}
	for _, c := range cal.Children {
		if c.Name == ical.CompTimezone && c.Props.Get(ical.PropTimezoneID) != nil &&
			c.Props.Get(ical.PropTimezoneID).Value == loc.String() {
			return
		}
	}
	cal.Children = append([]*ical.Component{vtimezone(loc, year)}, cal.Children...)
}

// ------------------------------------------------------------ props

func wall(t time.Time, loc *time.Location) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc)
}

func setTime(c *ical.Component, name string, t time.Time, allDay bool, loc *time.Location) {
	p := ical.NewProp(name)
	if allDay {
		p.SetDate(t)
	} else {
		p.SetDateTime(wall(t, loc))
	}
	c.Props.Set(p)
}

func setOrDel(c *ical.Component, name, v string) {
	if v == "" {
		c.Props.Del(name)
		return
	}
	c.Props.SetText(name, v)
}

func touch(c *ical.Component) {
	now := time.Now().UTC()
	c.Props.SetDateTime(ical.PropDateTimeStamp, now)
	c.Props.SetDateTime(ical.PropLastModified, now)
	seq := 0
	if p := c.Props.Get(ical.PropSequence); p != nil {
		seq, _ = p.Int()
	}
	s := ical.NewProp(ical.PropSequence)
	s.Value = fmt.Sprint(seq + 1)
	c.Props.Set(s)
}

var freqs = map[string]string{"daily": "DAILY", "weekly": "WEEKLY", "monthly": "MONTHLY", "yearly": "YEARLY"}

func setRepeat(c *ical.Component, ev *parse.Event) error {
	f, ok := freqs[ev.Repeat]
	if !ok {
		return fmt.Errorf("unsupported repeat %q", ev.Repeat)
	}
	r := ical.NewProp(ical.PropRecurrenceRule)
	r.Value = "FREQ=" + f
	if !ev.Until.IsZero() {
		r.Value += ";UNTIL=" + ev.Until.AddDate(0, 0, 1).Add(-time.Second).UTC().Format("20060102T150405Z")
	}
	c.Props.Set(r)
	return nil
}

// setAlarm replaces the event's alarms with one display alarm; quickcal
// alarms look like "15m", "2h", "1d".
func setAlarm(c *ical.Component, alarm, title string) error {
	if len(alarm) < 2 {
		return fmt.Errorf("bad alarm %q", alarm)
	}
	n, unit := alarm[:len(alarm)-1], alarm[len(alarm)-1:]
	trig := map[string]string{"m": "-PT" + n + "M", "h": "-PT" + n + "H", "d": "-P" + n + "D"}[unit]
	if trig == "" {
		return fmt.Errorf("bad alarm %q", alarm)
	}
	var kids []*ical.Component
	for _, k := range c.Children {
		if k.Name != ical.CompAlarm {
			kids = append(kids, k)
		}
	}
	a := ical.NewComponent(ical.CompAlarm)
	a.Props.SetText(ical.PropAction, "DISPLAY")
	a.Props.SetText(ical.PropDescription, title)
	t := ical.NewProp(ical.PropTrigger)
	t.Value = trig
	a.Props.Set(t)
	c.Children = append(kids, a)
	return nil
}

// span returns a parsed event's start, end (exclusive for all-day) and kind.
func pspan(ev *parse.Event) (s, e time.Time, allDay bool) {
	if st, ok := ev.Start(); ok {
		return st, ev.End(), false
	}
	end := ev.StartDate
	if !ev.EndDate.IsZero() {
		end = ev.EndDate
	}
	return ev.StartDate, end.AddDate(0, 0, 1), true
}

// ------------------------------------------------------------ create

func (m model) createICS(ev *parse.Event) error {
	d, err := m.calDirFor(ev.Calendar)
	if err != nil {
		return err
	}
	loc := localZone()
	s, e, allDay := pspan(ev)
	uid := newUID()
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropProductID, "-//qkal//EN")
	cal.Props.SetText(ical.PropVersion, "2.0")
	if !allDay {
		ensureVTimezone(cal, loc, s.Year())
	}
	c := ical.NewComponent(ical.CompEvent)
	c.Props.SetText(ical.PropUID, uid)
	c.Props.SetDateTime(ical.PropCreated, time.Now().UTC())
	touch(c)
	c.Props.Del(ical.PropSequence)
	title := ev.Title
	if title == "" {
		title = "Untitled"
	}
	c.Props.SetText(ical.PropSummary, title)
	setTime(c, ical.PropDateTimeStart, s, allDay, loc)
	setTime(c, ical.PropDateTimeEnd, e, allDay, loc)
	setOrDel(c, ical.PropLocation, ev.Location)
	setOrDel(c, ical.PropDescription, noteLines(ev.Description))
	if ev.Repeat != "" {
		if err := setRepeat(c, ev); err != nil {
			return err
		}
	}
	if ev.Alarm != "" {
		if err := setAlarm(c, ev.Alarm, title); err != nil {
			return err
		}
	}
	cal.Children = append(cal.Children, c)
	p := filepath.Join(d.path, uid+".ics")
	if _, err := os.Stat(p); err == nil {
		return fmt.Errorf("%s already exists", p)
	}
	return writeICS(p, cal)
}

// ------------------------------------------------------------ edit

type icsDoc struct {
	path   string
	cal    *ical.Calendar
	master *ical.Component
	others []*ical.Component // RECURRENCE-ID overrides
}

func (m model) openEvent(e Event) (*icsDoc, error) {
	d, err := m.calDirFor(e.Cal)
	if err != nil {
		return nil, err
	}
	p, err := findICS(d.path, e.UID)
	if err != nil {
		return nil, err
	}
	cal, err := readICS(p)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(p), err)
	}
	doc := &icsDoc{path: p, cal: cal}
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent || c.Props.Get(ical.PropUID) == nil || c.Props.Get(ical.PropUID).Value != e.UID {
			continue
		}
		if c.Props.Get(ical.PropRecurrenceID) != nil {
			doc.others = append(doc.others, c)
		} else {
			doc.master = c
		}
	}
	if doc.master == nil {
		return nil, fmt.Errorf("%s has no master VEVENT for %s", filepath.Base(p), e.UID)
	}
	return doc, nil
}

// propLoc is the zone a DTSTART-like prop is written in.
func propLoc(p *ical.Prop) *time.Location {
	if p == nil {
		return localZone()
	}
	if tzid := p.Params.Get(ical.PropTimezoneID); tzid != "" {
		if loc, err := time.LoadLocation(tzid); err == nil {
			return loc
		}
	}
	if strings.HasSuffix(p.Value, "Z") {
		return time.UTC
	}
	return localZone()
}

// updateICS applies the fields that differ between the quickcal text the
// edit started from (orig) and what the user ended with (ev). e is the
// occurrence that was selected.
func (m model) updateICS(e Event, orig, ev *parse.Event) error {
	doc, err := m.openEvent(e)
	if err != nil {
		return err
	}
	c := doc.master
	recurring := c.Props.Get(ical.PropRecurrenceRule) != nil || c.Props.Get(ical.PropRecurrenceDates) != nil

	if ev.Title != orig.Title {
		c.Props.SetText(ical.PropSummary, ev.Title)
	}
	if ev.Location != orig.Location {
		setOrDel(c, ical.PropLocation, ev.Location)
	}
	if ev.Description != orig.Description {
		setOrDel(c, ical.PropDescription, noteLines(ev.Description))
	}
	if ev.Repeat != orig.Repeat || !ev.Until.Equal(orig.Until) {
		if ev.Repeat == "" {
			c.Props.Del(ical.PropRecurrenceRule)
		} else if err := setRepeat(c, ev); err != nil {
			return err
		}
	}
	if ev.Alarm != orig.Alarm && ev.Alarm != "" {
		if err := setAlarm(c, ev.Alarm, ev.Title); err != nil {
			return err
		}
	}

	os0, oe0, oAll := pspan(orig)
	ns, ne, nAll := pspan(ev)
	if !os0.Equal(ns) || !oe0.Equal(ne) || oAll != nAll {
		start := c.Props.Get(ical.PropDateTimeStart)
		loc := propLoc(start)
		if recurring {
			if len(doc.others) > 0 {
				return errors.New("this series has individually changed occurrences; change its times in your calendar app")
			}
			if oAll != nAll {
				return errors.New("can't switch a repeating event between all-day and timed")
			}
			// move the whole series by the same shift as this occurrence
			ms, err := start.DateTime(loc)
			if err != nil {
				return err
			}
			shift := wall(ns, time.UTC).Sub(wall(os0, time.UTC))
			newStart := wall(ms, time.UTC).Add(shift)
			setTime(c, ical.PropDateTimeStart, newStart, nAll, loc)
			setTime(c, ical.PropDateTimeEnd, newStart.Add(ne.Sub(ns)), nAll, loc)
			for i, x := range c.Props[ical.PropExceptionDates] {
				if t, err := x.DateTime(propLoc(&x)); err == nil {
					p := ical.NewProp(ical.PropExceptionDates)
					if nAll {
						p.SetDate(wall(t, time.UTC).Add(shift))
					} else {
						p.SetDateTime(wall(wall(t, time.UTC).Add(shift), propLoc(&x)))
					}
					c.Props[ical.PropExceptionDates][i] = *p
				}
			}
		} else {
			setTime(c, ical.PropDateTimeStart, ns, nAll, loc)
			setTime(c, ical.PropDateTimeEnd, ne, nAll, loc)
		}
		c.Props.Del(ical.PropDuration)
		if !nAll {
			ensureVTimezone(doc.cal, loc, ns.Year())
		}
	}
	touch(c)

	if ev.Calendar != e.Cal { // move to another calendar
		d, err := m.calDirFor(ev.Calendar)
		if err != nil {
			return err
		}
		np := filepath.Join(d.path, filepath.Base(doc.path))
		if _, err := os.Stat(np); err == nil {
			return fmt.Errorf("%s already exists", np)
		}
		if err := writeICS(np, doc.cal); err != nil {
			return err
		}
		return os.Remove(doc.path)
	}
	return writeICS(doc.path, doc.cal)
}

// ------------------------------------------------------------ delete

func (m model) deleteICS(e Event, onlyThis bool) error {
	doc, err := m.openEvent(e)
	if err != nil {
		return err
	}
	if !onlyThis {
		return os.Remove(doc.path)
	}
	start := doc.master.Props.Get(ical.PropDateTimeStart)
	loc := propLoc(start)
	allDay := start != nil && len(start.Value) == 8
	// if this occurrence is an override, exclude its original slot and drop it
	inst := e.Start
	var kids []*ical.Component
	for _, c := range doc.cal.Children {
		if c.Name == ical.CompEvent && c.Props.Get(ical.PropRecurrenceID) != nil {
			if t, err := c.Props.DateTime(ical.PropDateTimeStart, localZone()); err == nil && t.Equal(e.Start) {
				if rid, err := c.Props.DateTime(ical.PropRecurrenceID, propLoc(c.Props.Get(ical.PropRecurrenceID))); err == nil {
					inst = rid
				}
				continue
			}
		}
		kids = append(kids, c)
	}
	doc.cal.Children = kids
	ex := ical.NewProp(ical.PropExceptionDates)
	if allDay {
		ex.SetDate(inst)
	} else {
		ex.SetDateTime(inst.In(loc))
	}
	doc.master.Props.Add(ex)
	touch(doc.master)
	return writeICS(doc.path, doc.cal)
}
