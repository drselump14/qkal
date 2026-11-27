package quickadd

// --fit for the standalone pop-up (`qkal add --fit`): size the kitty OS
// window to the UI and, with yabai, centre it on its display.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// FitMode enables window fitting (standalone only).
var FitMode bool

const (
	fitCols = 84
	fitRows = 34
)

func inKitty() bool { return os.Getenv("KITTY_WINDOW_ID") != "" }

func fitWindow() tea.Cmd {
	if !FitMode || !inKitty() {
		return nil
	}
	return func() tea.Msg {
		_ = exec.Command("kitten", "@", "resize-os-window", "--self", "--unit=cells",
			"--width", fmt.Sprint(fitCols), "--height", fmt.Sprint(fitRows)).Run()
		centerOS()
		return nil
	}
}

// centerOS moves our kitty OS window to the middle of its display via yabai
// (kitty can resize but not move windows). Does nothing without yabai.
func centerOS() {
	if _, err := exec.LookPath("yabai"); err != nil {
		return
	}
	out, err := exec.Command("kitten", "@", "ls", "--self").Output()
	if err != nil {
		return
	}
	var osWins []struct {
		PlatformWindowID int `json:"platform_window_id"`
	}
	if json.Unmarshal(out, &osWins) != nil || len(osWins) == 0 || osWins[0].PlatformWindowID == 0 {
		return
	}
	id := fmt.Sprint(osWins[0].PlatformWindowID)
	type frame struct{ X, Y, W, H float64 }
	var win struct {
		Frame   frame `json:"frame"`
		Display int   `json:"display"`
	}
	var disp struct {
		Frame frame `json:"frame"`
	}
	time.Sleep(150 * time.Millisecond) // let the resize land before reading the frame
	if out, err = exec.Command("yabai", "-m", "query", "--windows", "--window", id).Output(); err != nil ||
		json.Unmarshal(out, &win) != nil {
		return
	}
	if out, err = exec.Command("yabai", "-m", "query", "--displays", "--display", fmt.Sprint(win.Display)).Output(); err != nil ||
		json.Unmarshal(out, &disp) != nil {
		return
	}
	x := disp.Frame.X + (disp.Frame.W-win.Frame.W)/2
	y := disp.Frame.Y + (disp.Frame.H-win.Frame.H)/2
	_ = exec.Command("yabai", "-m", "window", id, "--move", fmt.Sprintf("abs:%d:%d", int(x), int(y))).Run()
}
