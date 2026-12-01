package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Event is one occurrence of a calendar event.
type Event struct {
	Start, End  time.Time // all-day: midnight dates, End inclusive
	AllDay      bool
	Cal         string
	Color       string // "#rrggbb" of the calendar (or the event's own COLOR)
	Title       string
	Location    string
	Description string
	UID         string
	Repeat      bool
	Rule        string // raw RRULE of the series, "" for single events
	Alarm       string // first reminder, quickcal form ("10m")
	People      string // attendees/organizer as searchable text, own account left out
	Online      string // "zoom", "meet", "teams", "online" or ""
}

func (e Event) key() string {
	return e.Cal + "|" + e.UID + "|" + e.Start.String()
}

// Overlaps reports whether a timed event overlaps [s, en).
func (e Event) Overlaps(s, en time.Time) bool {
	return !e.AllDay && e.Start.Before(en) && s.Before(e.End)
}

// fixPath adds common install dirs so quickcal is found when launched from
// GUI launchers with a minimal PATH.
func fixPath() {
	home, _ := os.UserHomeDir()
	extra := []string{"/opt/homebrew/bin", "/usr/local/bin", filepath.Join(home, ".local", "bin"), filepath.Join(home, "go", "bin")}
	os.Setenv("PATH", os.Getenv("PATH")+":"+strings.Join(extra, ":"))
}

// calInfo is one [[calendar]] from the config.
type calInfo struct {
	name     string
	path     string
	readonly bool
	color    string // "#rrggbb"
}

type calDir = calInfo

type khalConfig struct {
	cals       []string
	info       map[string]calInfo
	defaultCal string
	firstDay   time.Weekday

	syncCmd     *string // sync_command; nil: vdirsyncer if installed (syncer.go)
	syncOnWrite bool    // sync_on_write: sync after each add/edit/delete
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// configDir is ~/.config (or $XDG_CONFIG_HOME).
func configDir() string {
	if base := os.Getenv("XDG_CONFIG_HOME"); base != "" {
		return base
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config")
}

// tomlConfigPath is qkal's own config file.
func tomlConfigPath() string { return filepath.Join(configDir(), "qkal", "config.toml") }

// khalConfigPath is the config qkal reads: $QKAL_CONFIG, else
// ~/.config/qkal/config.toml, else khal's own ~/.config/khal/config (only
// the file; the khal program is not needed).
func khalConfigPath() string {
	if p := os.Getenv("QKAL_CONFIG"); p != "" {
		return p
	}
	if p := tomlConfigPath(); fileExists(p) {
		return p
	}
	return filepath.Join(configDir(), "khal", "config")
}

// loadConfig reads qkal's TOML config or, failing that, khal's config.
func loadConfig() khalConfig {
	p := khalConfigPath()
	var (
		c      khalConfig
		colors map[string]string
		err    error
	)
	if strings.HasSuffix(p, ".toml") {
		c, colors, err = loadTOML(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, "qkal:", err)
			os.Exit(2)
		}
	} else {
		c, colors = loadKhal(p)
	}
	return finishConfig(c, colors)
}

// loadKhal reads khal's INI-style config.
func loadKhal(path string) (khalConfig, map[string]string) {
	c := khalConfig{firstDay: time.Monday, info: map[string]calInfo{}, syncOnWrite: true}
	colors := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return c, colors
	}
	defer f.Close()
	home, _ := os.UserHomeDir()
	section, name := "", ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		switch {
		case l == "" || strings.HasPrefix(l, "#"):
			continue
		case strings.HasPrefix(l, "[[") && strings.HasSuffix(l, "]]"):
			name = strings.TrimSpace(l[2 : len(l)-2])
			if section == "calendars" {
				c.cals = append(c.cals, name)
				c.info[name] = calInfo{name: name}
			}
			continue
		case strings.HasPrefix(l, "["):
			section, name = strings.Trim(l, "[] "), ""
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		if i := strings.Index(v, " #"); i >= 0 { // inline comment
			v = v[:i]
		}
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)
		switch {
		case section == "calendars" && name != "":
			ci := c.info[name]
			switch k {
			case "path":
				ci.path = expandPath(v, home)
			case "readonly":
				ci.readonly = strings.EqualFold(v, "true")
			case "color":
				colors[name] = v
			}
			c.info[name] = ci
		case section == "default" && k == "default_calendar":
			c.defaultCal = v
		case section == "locale" && k == "firstweekday": // 0 = Monday
			n, _ := strconv.Atoi(v)
			c.firstDay = time.Weekday((n + 1) % 7)
		}
	}
	return c, colors
}

func expandPath(v, home string) string {
	if strings.HasPrefix(v, "~/") {
		v = filepath.Join(home, v[2:])
	}
	return os.ExpandEnv(v)
}

// finishConfig resolves colours (config, else the vdir's color file) and
// the default calendar.
func finishConfig(c khalConfig, colors map[string]string) khalConfig {
	for n, ci := range c.info {
		col := colors[n]
		if col == "" { // vdirsyncer metasync stores it in the folder
			if b, err := os.ReadFile(filepath.Join(ci.path, "color")); err == nil {
				col = strings.TrimSpace(string(b))
			}
		}
		ci.color = colorHex(col)
		c.info[n] = ci
	}
	if c.defaultCal == "" && len(c.cals) > 0 {
		c.defaultCal = c.cals[0]
	}
	return c
}

// colorHex maps a khal colour (khal name, CSS3 name, 0-255, #rrggbb) to
// "#rrggbb"; named and 256-palette colours use xterm's default RGB values.
func colorHex(c string) string {
	named := map[string]string{
		"black": "#000000", "dark red": "#cd0000", "dark green": "#00cd00", "brown": "#cdcd00",
		"dark blue": "#0000ee", "dark magenta": "#cd00cd", "dark cyan": "#00cdcd", "light gray": "#e5e5e5",
		"dark gray": "#7f7f7f", "light red": "#ff0000", "light green": "#00ff00", "yellow": "#ffff00",
		"light blue": "#5c5cff", "light magenta": "#ff00ff", "light cyan": "#00ffff", "white": "#ffffff",
		"red": "#cd0000", "green": "#00cd00", "blue": "#0000ee", "magenta": "#cd00cd", "cyan": "#00cdcd", "gray": "#e5e5e5",
	}
	c = strings.ToLower(strings.TrimSpace(c))
	if h, ok := named[c]; ok {
		return h
	}
	if h, ok := cssColors[strings.ReplaceAll(c, " ", "")]; ok {
		return h
	}
	if n, err := strconv.Atoi(c); err == nil && n >= 0 && n < 256 {
		return xterm256(n)
	}
	if strings.HasPrefix(c, "#") && len(c) >= 7 {
		if _, err := strconv.ParseUint(c[1:7], 16, 32); err == nil {
			return c[:7]
		}
	}
	return ""
}

func xterm256(n int) string {
	base := []string{"#000000", "#cd0000", "#00cd00", "#cdcd00", "#0000ee", "#cd00cd", "#00cdcd", "#e5e5e5",
		"#7f7f7f", "#ff0000", "#00ff00", "#ffff00", "#5c5cff", "#ff00ff", "#00ffff", "#ffffff"}
	switch {
	case n < 16:
		return base[n]
	case n < 232:
		n -= 16
		lv := func(i int) int {
			if i == 0 {
				return 0
			}
			return 55 + 40*i
		}
		return fmt.Sprintf("#%02x%02x%02x", lv(n/36), lv(n/6%6), lv(n%6))
	default:
		g := 8 + 10*(n-232)
		return fmt.Sprintf("#%02x%02x%02x", g, g, g)
	}
}

// days returns the dates (midnight) an event occupies.
func (e Event) days() []time.Time {
	first := midnight(e.Start)
	last := midnight(e.End)
	if !e.AllDay && e.End.Equal(last) && e.End.After(e.Start) {
		last = last.AddDate(0, 0, -1) // ends exactly at midnight
	}
	var ds []time.Time
	for d := first; !d.After(last) && len(ds) < 400; d = d.AddDate(0, 0, 1) {
		ds = append(ds, d)
	}
	return ds
}

func sortEvents(evs []Event) {
	sort.SliceStable(evs, func(i, j int) bool {
		a, b := evs[i], evs[j]
		if a.AllDay != b.AllDay {
			return a.AllDay
		}
		if !a.Start.Equal(b.Start) {
			return a.Start.Before(b.Start)
		}
		return a.Title < b.Title
	})
}

func midnight(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// writable lists calendars that aren't read-only (quickadd's ctrl+t cycle).
func (c khalConfig) writable() []string {
	var out []string
	for _, n := range c.cals {
		if !c.info[n].readonly {
			out = append(out, n)
		}
	}
	return out
}
