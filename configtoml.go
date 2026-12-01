package main

// qkal's own config, ~/.config/qkal/config.toml:
//
//	default_calendar = "work"
//	first_weekday    = "monday"
//
//	[[calendars]]
//	name     = "work"
//	path     = "~/.calendars/work/me@example.com"
//	color    = "#90dbe1"   # khal name, CSS name, 0-255 or #rrggbb
//
//	[[calendars]]
//	name     = "holidays"
//	path     = "~/.calendars/holidays"
//	color    = "#ef0014"
//	readonly = true
//
//	sync_command  = "vdirsyncer sync"   # default: vdirsyncer if installed; "" = off
//	sync_on_write = true                # sync after each add/edit/delete
//
//	[keywords]                          # extra date/time words for quick add
//	"pekan depan"   = "next week"       # -> an English phrase qkal knows
//	"jam {h} subuh" = "{h}am"           # {name} = a number, copied over
//	"lusa"          = ""                # "" turns a built-in one off
//
// Built-in Japanese and Indonesian keywords: parse/keywords.go.
//
// `qkal config init` writes one from khal's config.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/drselump14/qkal/parse"
)

type tomlConfig struct {
	DefaultCalendar string            `toml:"default_calendar"`
	FirstWeekday    string            `toml:"first_weekday"`
	SyncCommand     *string           `toml:"sync_command,omitempty"`
	SyncOnWrite     *bool             `toml:"sync_on_write,omitempty"`
	Calendars       []tomlCalendar    `toml:"calendars"`
	Keywords        map[string]string `toml:"keywords,omitempty"`
}

type tomlCalendar struct {
	Name     string `toml:"name"`
	Path     string `toml:"path"`
	Color    string `toml:"color,omitempty"`
	Readonly bool   `toml:"readonly,omitempty"`
}

var weekdayNames = map[string]time.Weekday{
	"sunday": time.Sunday, "monday": time.Monday, "tuesday": time.Tuesday, "wednesday": time.Wednesday,
	"thursday": time.Thursday, "friday": time.Friday, "saturday": time.Saturday,
}

func loadTOML(path string) (khalConfig, map[string]string, error) {
	c := khalConfig{firstDay: time.Monday, info: map[string]calInfo{}, syncOnWrite: true}
	colors := map[string]string{}
	var t tomlConfig
	md, err := toml.DecodeFile(path, &t)
	if err != nil {
		return c, colors, fmt.Errorf("%s: %w", path, err)
	}
	if un := md.Undecoded(); len(un) > 0 {
		return c, colors, fmt.Errorf("%s: unknown key %q", path, un[0].String())
	}
	home, _ := os.UserHomeDir()
	for i, cal := range t.Calendars {
		if cal.Name == "" || cal.Path == "" {
			return c, colors, fmt.Errorf("%s: calendar #%d needs name and path", path, i+1)
		}
		if _, dup := c.info[cal.Name]; dup {
			return c, colors, fmt.Errorf("%s: calendar %q listed twice", path, cal.Name)
		}
		c.cals = append(c.cals, cal.Name)
		c.info[cal.Name] = calInfo{name: cal.Name, path: expandPath(cal.Path, home), readonly: cal.Readonly}
		colors[cal.Name] = cal.Color
	}
	if err := parse.SetKeywords(t.Keywords); err != nil {
		return c, colors, fmt.Errorf("%s: %w", path, err)
	}
	c.defaultCal = t.DefaultCalendar
	c.syncCmd = t.SyncCommand
	if t.SyncOnWrite != nil {
		c.syncOnWrite = *t.SyncOnWrite
	}
	if t.FirstWeekday != "" {
		d, ok := weekdayNames[strings.ToLower(t.FirstWeekday)]
		if !ok {
			return c, colors, fmt.Errorf("%s: first_weekday %q: use a day name like \"monday\"", path, t.FirstWeekday)
		}
		c.firstDay = d
	}
	return c, colors, nil
}

// runConfig: `qkal config` prints the config in use; `qkal config init`
// writes config.toml from the current config (khal's, the first time).
func runConfig(args []string) {
	p := khalConfigPath()
	if len(args) == 0 {
		fmt.Println(p)
		return
	}
	if args[0] != "init" {
		fmt.Fprintln(os.Stderr, "usage: qkal config [init]")
		os.Exit(2)
	}
	out := tomlConfigPath()
	if fileExists(out) {
		fmt.Fprintln(os.Stderr, "qkal:", out, "already exists")
		os.Exit(1)
	}
	src := p
	var c khalConfig
	var colors map[string]string
	if strings.HasSuffix(src, ".toml") {
		var err error
		if c, colors, err = loadTOML(src); err != nil {
			fmt.Fprintln(os.Stderr, "qkal:", err)
			os.Exit(1)
		}
	} else {
		c, colors = loadKhal(src)
	}
	b, err := encodeTOML(c, colors, src)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(out), 0o755)
	}
	if err == nil {
		err = os.WriteFile(out, b, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "qkal:", err)
		os.Exit(1)
	}
	fmt.Println("wrote", out, "from", src)
}

func encodeTOML(c khalConfig, colors map[string]string, from string) ([]byte, error) {
	home, _ := os.UserHomeDir()
	t := tomlConfig{DefaultCalendar: c.defaultCal, FirstWeekday: strings.ToLower(c.firstDay.String()), SyncCommand: c.syncCmd}
	if !c.syncOnWrite {
		t.SyncOnWrite = &c.syncOnWrite
	}
	for _, n := range c.cals {
		ci := c.info[n]
		path := ci.path
		if rel, ok := strings.CutPrefix(path, home+"/"); ok {
			path = "~/" + rel
		}
		t.Calendars = append(t.Calendars, tomlCalendar{Name: n, Path: path, Color: colors[n], Readonly: ci.readonly})
	}
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# qkal config (generated from %s)\n# color: khal name (\"light green\"), CSS name (\"tomato\"), 0-255, or \"#rrggbb\"\n\n", from)
	if err := toml.NewEncoder(&buf).Encode(t); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
