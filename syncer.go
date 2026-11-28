package main

// Pushing changes: after qkal writes an .ics file it runs the sync command
// (vdirsyncer by default) in the background so the change reaches the
// server right away instead of on vdirsyncer's next scheduled run. `S`
// runs it by hand. Config:
//
//	sync_command  = "vdirsyncer sync"   # "" turns syncing off
//	sync_on_write = true                # false: only S syncs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const syncTimeout = 2 * time.Minute

// syncRuns tracks running sync commands so main can wait for them on quit
// (a write made just before quitting still gets pushed).
var syncRuns sync.WaitGroup

type syncDoneMsg struct{ err error }

// syncCommand is the shell command to run: the configured one, else
// `vdirsyncer sync` when vdirsyncer is installed, else "" (no syncing).
func (c khalConfig) syncCommand() string {
	if c.syncCmd != nil {
		return strings.TrimSpace(*c.syncCmd)
	}
	if _, err := exec.LookPath("vdirsyncer"); err == nil {
		return "vdirsyncer -v ERROR sync"
	}
	return ""
}

// runSync runs the sync command and returns its error, with the last line
// of its output when it fails.
func runSync(command string) error {
	ctx, cancel := context.WithTimeout(context.Background(), syncTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sh", "-c", command).CombinedOutput()
	if err == nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("sync timed out after %s", syncTimeout)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return fmt.Errorf("sync failed: %s", last)
	}
	return fmt.Errorf("sync failed: %w", err)
}

func syncCmd(command string) tea.Cmd {
	syncRuns.Add(1)
	return func() tea.Msg {
		defer syncRuns.Done()
		return syncDoneMsg{runSync(command)}
	}
}

// startSync runs the sync command, or queues one more run if it is already
// running (so a write made mid-sync is pushed too). manual: from `S`, which
// reports when syncing is off.
func (m *model) startSync(manual bool) tea.Cmd {
	command := m.cfg.syncCommand()
	if command == "" {
		if manual {
			m.err = "no sync command (set sync_command in " + tomlConfigPath() + ")"
		}
		return nil
	}
	if m.syncing {
		m.syncAgain = true
		return nil
	}
	m.syncing = true
	return syncCmd(command)
}

// syncAfterWrite pushes a change qkal just wrote, when sync_on_write is on.
func (m *model) syncAfterWrite() tea.Cmd {
	if !m.cfg.syncOnWrite {
		return nil
	}
	return m.startSync(false)
}

// syncDone handles a finished sync: report, reload what it pulled in, and
// run again if a write came in meanwhile.
func (m *model) syncDone(msg syncDoneMsg) tea.Cmd {
	m.syncing = false
	if msg.err != nil {
		m.err = msg.err.Error()
	} else if m.mode != modeQuick {
		done := "synced " + time.Now().Format("15:04:05")
		if m.status != "" && m.status != "syncing…" && !strings.HasPrefix(m.status, "synced") {
			done = m.status + " · " + done // keep "added: …"
		}
		m.status = done
	}
	cmds := []tea.Cmd{m.reloadAll()}
	if m.syncAgain {
		m.syncAgain = false
		cmds = append(cmds, m.startSync(false))
	}
	return tea.Batch(cmds...)
}

// waitSyncs blocks until running syncs finish, telling the user why.
func waitSyncs() {
	done := make(chan struct{})
	go func() { syncRuns.Wait(); close(done) }()
	select {
	case <-done:
		return
	case <-time.After(200 * time.Millisecond):
		fmt.Fprintln(os.Stderr, "qkal: finishing sync…")
	}
	<-done
}
