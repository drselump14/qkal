package main

// Event colours, Fantastical style: a soft tint of the calendar colour
// blended into the terminal background, a solid colour bar on the left, and
// text lightened (dark themes) or darkened (light themes) until readable,
// so even a deep blue like #0e00ca stays legible.

import (
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/lucasb-eyer/go-colorful"
	"github.com/muesli/termenv"
)

var (
	termBG    = mustHex("#282828")
	darkTheme = true
	palette   sync.Map // hex -> evColors
)

// detectTheme asks the terminal for its background colour (OSC 11); call
// before the TUI starts.
func detectTheme() {
	out := termenv.NewOutput(os.Stdout)
	darkTheme = out.HasDarkBackground()
	if c := out.BackgroundColor(); c != nil {
		if rgb, ok := c.(termenv.RGBColor); ok {
			if col, err := colorful.Hex(string(rgb)); err == nil {
				termBG = col
				return
			}
		}
	}
	if !darkTheme {
		termBG = mustHex("#ffffff")
	}
}

func mustHex(h string) colorful.Color {
	c, _ := colorful.Hex(h)
	return c
}

type evColors struct {
	text string // readable foreground for plain text in the calendar colour
	bar  string // vivid fg for the left bar
	tint string // bg + fg for a tinted block
}

func seqFG(c colorful.Color) string {
	r, g, b := c.Clamped().RGB255()
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", r, g, b)
}

func seqBG(c colorful.Color) string {
	r, g, b := c.Clamped().RGB255()
	return fmt.Sprintf("\x1b[48;2;%d;%d;%dm", r, g, b)
}

// withL returns c at OkLCH lightness l, same hue, chroma reduced only as
// far as needed to stay displayable (so a deep blue lightens to a lighter
// blue rather than drifting to lavender).
func withL(c colorful.Color, l float64) colorful.Color {
	_, ch, h := c.OkLch()
	for ; ch > 0; ch -= 0.005 {
		if x := colorful.OkLch(l, ch, h); x.IsValid() {
			return x
		}
	}
	return colorful.OkLch(l, 0, h)
}

// atLeast / atMost clamp c's OkLCH lightness.
func atLeast(c colorful.Color, l float64) colorful.Color {
	if cl, _, _ := c.OkLch(); cl >= l {
		return c
	}
	return withL(c, l)
}

func atMost(c colorful.Color, l float64) colorful.Color {
	if cl, _, _ := c.OkLch(); cl <= l {
		return c
	}
	return withL(c, l)
}

func colorsFor(hex string) evColors {
	if hex == "" {
		hex = "#8a8a8a"
	}
	if v, ok := palette.Load(hex); ok {
		return v.(evColors)
	}
	c := mustHex(hex)
	var ec evColors
	if darkTheme {
		text := atLeast(c, 0.78)
		bar := atLeast(c, 0.66)
		bg := termBG.BlendOkLab(withL(c, 0.55), 0.35)
		ec = evColors{text: seqFG(text), bar: seqFG(bar), tint: seqBG(bg) + seqFG(atLeast(c, 0.92))}
	} else {
		text := atMost(c, 0.45)
		bar := atMost(c, 0.55)
		bg := termBG.BlendOkLab(withL(c, 0.80), 0.45)
		ec = evColors{text: seqFG(text), bar: seqFG(bar), tint: seqBG(bg) + seqFG(atMost(c, 0.32))}
	}
	palette.Store(hex, ec)
	return ec
}

// chipTime / chipTitle: neutral text colours on tinted blocks.
func chipTime() colorful.Color {
	if darkTheme {
		return mustHex("#b0b0b0")
	}
	return mustHex("#5a5a5a")
}

func chipTitle() colorful.Color {
	if darkTheme {
		return mustHex("#f0f0f0")
	}
	return mustHex("#1c1c1c")
}

// selBG: a slightly lighter (dark theme) / darker (light theme) background
// for the cursor day's cell or column.
func selBGSeq() string {
	if darkTheme {
		return seqBG(termBG.BlendOkLab(mustHex("#ffffff"), 0.12))
	}
	return seqBG(termBG.BlendOkLab(mustHex("#000000"), 0.06))
}

// withSelBG paints s on selBG, re-applying it after every reset inside s.
func withSelBG(s string) string {
	bg := selBGSeq()
	r := strings.NewReplacer("\x1b[0m", "\x1b[0m"+bg, "\x1b[m", "\x1b[m"+bg, "\x1b[49m", bg)
	return bg + r.Replace(s) + "\x1b[0m"
}
