/*
Copyright 2026 The muster Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package adopt

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Handoff modes when migrating a live external session into muster.
const (
	ModeBanner = "banner"
	ModeClose  = "close"
	ModeCopy   = "copy"
)

// HandoffResult summarizes actions taken on the original external session and tab.
type HandoffResult struct {
	OldPIDStopped bool     `json:"old_pid_stopped,omitempty"`
	TTYNotified   bool     `json:"tty_notified,omitempty"`
	TabClosed     bool     `json:"tab_closed,omitempty"`
	CloseMethod   string   `json:"close_method,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
}

// StopExternalProcess sends SIGINT then SIGTERM to pid so an external Claude Code
// session flushes its transcript cleanly before muster resumes it.
func StopExternalProcess(pid int, waitTimeout time.Duration, selfAncestors map[int]bool) error {
	if pid <= 1 {
		return errors.New("refusing to stop invalid pid")
	}
	if pid == os.Getpid() || selfAncestors[pid] {
		return fmt.Errorf("refusing to stop muster's own process or ancestor (pid %d)", pid)
	}
	if !pidAlive(pid) {
		return nil
	}
	if waitTimeout <= 0 {
		waitTimeout = 2 * time.Second
	}

	if err := syscall.Kill(pid, syscall.SIGINT); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("SIGINT pid %d: %w", pid, err)
	}
	if waitForExit(pid, waitTimeout/2) {
		return nil
	}

	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("SIGTERM pid %d: %w", pid, err)
	}
	if waitForExit(pid, waitTimeout/2) {
		return nil
	}
	return fmt.Errorf("external process %d did not exit within %s", pid, waitTimeout)
}

// FormatBanner builds the terminal notification and OSC tab title written to the old TTY.
func FormatBanner(projectID, sessionLabel, musterSessionID, claudeSessionID string) string {
	var b strings.Builder
	b.WriteString("\x1b]0;Moved to muster\x07\r\n")
	b.WriteString("\x1b[36m┌──────────────────────────────────────────────────────────┐\x1b[0m\r\n")
	b.WriteString("\x1b[36m│\x1b[0m \x1b[1;32m→ I've moved to muster\x1b[0m                                   \x1b[36m│\x1b[0m\r\n")
	b.WriteString(fmt.Sprintf("\x1b[36m│\x1b[0m   Project: %-45s \x1b[36m│\x1b[0m\r\n", padTruncate(projectID, 45)))
	b.WriteString(fmt.Sprintf("\x1b[36m│\x1b[0m   Session: %-45s \x1b[36m│\x1b[0m\r\n", padTruncate(fmt.Sprintf("%s (%s)", sessionLabel, musterSessionID), 45)))
	if claudeSessionID != "" {
		b.WriteString(fmt.Sprintf("\x1b[36m│\x1b[0m   Resume:  %-45s \x1b[36m│\x1b[0m\r\n", padTruncate(claudeSessionID, 45)))
	}
	b.WriteString("\x1b[36m│\x1b[0m   Attach anytime: \x1b[1mmuster attach\x1b[0m                          \x1b[36m│\x1b[0m\r\n")
	b.WriteString("\x1b[36m└──────────────────────────────────────────────────────────┘\x1b[0m\r\n")
	return b.String()
}

// WriteMovedBanner writes the handoff banner directly to ttyPath with a bounded timeout.
func WriteMovedBanner(ttyPath, projectID, sessionLabel, musterSessionID, claudeSessionID string) error {
	if ttyPath == "" {
		return errors.New("empty tty path")
	}
	banner := FormatBanner(projectID, sessionLabel, musterSessionID, claudeSessionID)
	errCh := make(chan error, 1)
	go func() {
		f, err := os.OpenFile(ttyPath, os.O_WRONLY|syscall.O_NOCTTY, 0)
		if err != nil {
			errCh <- err
			return
		}
		_, werr := f.WriteString(banner)
		_ = f.Close()
		errCh <- werr
	}()

	select {
	case err := <-errCh:
		return err
	case <-time.After(500 * time.Millisecond):
		return fmt.Errorf("timed out writing handoff banner to %s", ttyPath)
	}
}

// CloseOriginTab closes the original terminal tab safely once the migrated process has exited.
func CloseOriginTab(
	procs map[int]ProcInfo,
	oldPID int,
	ttyPath, hostApp string,
	selfAncestors map[int]bool,
	procLister func() (map[int]ProcInfo, error),
) (closed bool, method string, warning string) {
	if ttyPath == "" {
		return false, "", "cannot close origin tab: no controlling tty"
	}
	if procLister == nil {
		procLister = ListProcesses
	}

	// 1. tmux pane match.
	if hostApp == "tmux" || isTmuxAvailable() {
		if paneID, ok := findTmuxPaneByTTY(ttyPath); ok {
			if err := exec.Command("tmux", "kill-pane", "-t", paneID).Run(); err == nil {
				return true, "tmux-kill-pane", ""
			}
		}
	}

	// 2. macOS AppleScript for terminals with TTY-addressable tab/session objects.
	if runtime.GOOS == "darwin" {
		switch hostApp {
		case "iTerm2":
			if closeITerm2Tab(ttyPath) {
				return true, "iterm2-applescript", ""
			}
		case "Terminal":
			if closeTerminalAppTab(ttyPath) {
				return true, "terminal-applescript", ""
			}
		}
	}

	// 3. Universal safe fallback: SIGHUP idle parent shell if it has no remaining children
	// and is not an ancestor of muster itself.
	oldProc, ok := procs[oldPID]
	if !ok || oldProc.PPID <= 1 {
		return false, "", "could not resolve parent tab shell to close safely"
	}
	shellPID := oldProc.PPID
	if selfAncestors[shellPID] {
		return false, "", "refusing to close origin tab: matches muster's own terminal"
	}

	freshProcs, err := procLister()
	if err != nil {
		return false, "", fmt.Sprintf("could not verify shell children before close: %v", err)
	}
	shellProc, ok := freshProcs[shellPID]
	if !ok {
		return true, "shell-already-exited", ""
	}
	if !isInteractiveShell(shellProc.Comm) {
		return false, "", fmt.Sprintf("origin parent %q (pid %d) is not an interactive shell; kept tab open with banner", shellProc.Comm, shellPID)
	}
	if shellProc.TTY != "" && shellProc.TTY != ttyPath {
		return false, "", fmt.Sprintf("shell tty mismatch (%s vs %s); kept tab open", shellProc.TTY, ttyPath)
	}
	for pid, p := range freshProcs {
		if pid != shellPID && p.PPID == shellPID {
			return false, "", fmt.Sprintf("origin shell pid %d still has active child pid %d; kept tab open with banner", shellPID, pid)
		}
	}

	if err := syscall.Kill(shellPID, syscall.SIGHUP); err != nil && !errors.Is(err, syscall.ESRCH) {
		return false, "", fmt.Sprintf("SIGHUP shell pid %d: %v", shellPID, err)
	}
	if waitForExit(shellPID, 300*time.Millisecond) {
		return true, "shell-sighup", ""
	}
	// Some shells (or zsh NO_HUP / inherited SIG_IGN) ignore SIGHUP; since we already
	// verified the shell is idle with zero children, follow up with SIGTERM.
	if err := syscall.Kill(shellPID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return false, "", fmt.Sprintf("SIGTERM shell pid %d: %v", shellPID, err)
	}
	if waitForExit(shellPID, 500*time.Millisecond) {
		return true, "shell-sigterm", ""
	}
	return false, "", fmt.Sprintf("sent SIGHUP/SIGTERM to shell pid %d, but tab remained open", shellPID)
}

func waitForExit(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !pidAlive(pid) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return !pidAlive(pid)
}

func isInteractiveShell(comm string) bool {
	c := strings.TrimPrefix(strings.ToLower(filepath.Base(comm)), "-")
	switch c {
	case "sh", "bash", "zsh", "fish", "nu", "tcsh", "csh", "ksh", "dash":
		return true
	default:
		return false
	}
}

func isTmuxAvailable() bool {
	_, err := exec.LookPath("tmux")
	return err == nil
}

func findTmuxPaneByTTY(ttyPath string) (string, bool) {
	out, err := exec.Command("tmux", "list-panes", "-a", "-F", "#{pane_tty} #{pane_id}").Output()
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == ttyPath {
			return fields[1], true
		}
	}
	return "", false
}

func closeITerm2Tab(ttyPath string) bool {
	script := fmt.Sprintf(`tell application "iTerm2"
	repeat with w in windows
		repeat with t in tabs of w
			repeat with s in sessions of t
				if (tty of s) is %q then
					tell s to close
					return "closed"
				end if
			end repeat
		end repeat
	end repeat
end tell`, ttyPath)
	out, err := exec.Command("osascript", "-e", script).Output()
	return err == nil && strings.Contains(string(out), "closed")
}

func closeTerminalAppTab(ttyPath string) bool {
	script := fmt.Sprintf(`tell application "Terminal"
	repeat with w in windows
		repeat with t in tabs of w
			try
				if (tty of t) is %q then
					close t
					return "closed"
				end if
			end try
		end repeat
	end repeat
end tell`, ttyPath)
	out, err := exec.Command("osascript", "-e", script).Output()
	return err == nil && strings.Contains(string(out), "closed")
}

func padTruncate(s string, width int) string {
	if len(s) > width {
		if width <= 3 {
			return s[:width]
		}
		return s[:width-3] + "..."
	}
	return s
}
