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

// Package daemon runs the persistent Unix-socket server supervising PTY
// sessions, hook-driven status transitions, and subscriber frame streaming.
package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/grassclaw/muster/internal/adopt"
	"github.com/grassclaw/muster/internal/harness"
	"github.com/grassclaw/muster/internal/protocol"
	"github.com/grassclaw/muster/internal/pty"
	"github.com/grassclaw/muster/internal/vt"
)

// Session supervises one live PTY child process and its VT screen state.
type Session struct {
	id        string
	projectID string
	label     string
	teammate  string
	harness   string
	cwd       string
	req       harness.LaunchRequest

	screen *vt.Screen

	mu                  sync.Mutex
	status              string
	statusDetail        string
	hookControlled      bool
	hookSetAt           time.Time
	lastOutputAt        time.Time
	title               string
	pid                 int
	exitCode            int
	startedAt           time.Time
	updatedAt           time.Time
	claudeSessionID     string
	command             []string
	blockedPatterns     []string
	pty                 *pty.PTY
	cmd                 *exec.Cmd
	replyCh             chan []byte
	doneCh              chan struct{}
	exited              bool
	transcriptPath      string
	lastTranscriptMod   time.Time
	lastCustomTitle     string
	baseSessionFileName string
	lastSessionFileMod  time.Time
	sessionFileInit     bool
	onChange            func()
}

func newSession(id string, req harness.LaunchRequest, label string, rows, cols int, onChange func()) *Session {
	if rows <= 0 {
		rows = 24
	}
	if cols <= 0 {
		cols = 80
	}
	now := time.Now().UTC()
	s := &Session{
		id:              id,
		projectID:       req.ProjectID,
		label:           label,
		teammate:        req.TeammateName,
		harness:         req.Harness,
		cwd:             req.CWD,
		req:             req,
		screen:          vt.NewScreen(rows, cols),
		status:          protocol.StatusIdle,
		startedAt:       now,
		updatedAt:       now,
		claudeSessionID: req.ResumeID,
		onChange:        onChange,
	}
	s.screen.SetCallbacks(s.enqueueReply, s.onOSCNotify)
	return s
}

func (s *Session) start(reg *harness.Registry, rows, cols int) error {
	cmd, spec, err := reg.BuildCommand(s.req)
	if err != nil {
		return err
	}
	p, err := pty.Start(cmd, uint16(rows), uint16(cols))
	if err != nil {
		return err
	}

	replyCh := make(chan []byte, 32)
	doneCh := make(chan struct{})

	s.mu.Lock()
	s.harness = spec.Name
	s.blockedPatterns = append([]string(nil), spec.BlockedPatterns...)
	s.command = append([]string(nil), cmd.Args...)
	s.cmd = cmd
	s.pty = p
	s.pid = cmd.Process.Pid
	s.exited = false
	s.exitCode = 0
	s.status = protocol.StatusIdle
	s.statusDetail = ""
	s.hookControlled = false
	s.startedAt = time.Now().UTC()
	s.updatedAt = s.startedAt
	s.replyCh = replyCh
	s.doneCh = doneCh
	s.mu.Unlock()

	go s.replyLoop(p, replyCh, doneCh)
	go s.readAndWaitLoop(p, cmd, doneCh)
	return nil
}

func (s *Session) enqueueReply(b []byte) {
	s.mu.Lock()
	ch := s.replyCh
	done := s.doneCh
	exited := s.exited
	s.mu.Unlock()
	if exited || ch == nil || done == nil {
		return
	}
	cp := append([]byte(nil), b...)
	select {
	case ch <- cp:
	case <-done:
	default:
	}
}

func (s *Session) replyLoop(p *pty.PTY, ch <-chan []byte, done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		case data := <-ch:
			_, _ = p.Write(data)
		}
	}
}

func (s *Session) readAndWaitLoop(p *pty.PTY, cmd *exec.Cmd, doneCh chan struct{}) {
	buf := make([]byte, 4096)
	for {
		n, err := p.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			_, _ = s.screen.Write(chunk)
			snap := s.screen.Snapshot(0)

			s.mu.Lock()
			now := time.Now().UTC()
			s.lastOutputAt = now
			s.updatedAt = now
			if snap.Title != "" {
				s.title = snap.Title
			}
			// Keep hook-driven blocked state sticky; allow sustained output well
			// after Stop to mark heuristic working again, and detect blocked prompt patterns.
			if !s.hookControlled && matchesBlockedPattern(string(chunk), s.blockedPatterns) {
				s.status = protocol.StatusBlocked
				s.statusDetail = "needs response"
			} else if s.status == protocol.StatusIdle {
				s.status = protocol.StatusWorking
				s.hookControlled = false
			} else if s.status == protocol.StatusDone && now.Sub(s.hookSetAt) > 500*time.Millisecond && len(chunk) > 16 {
				s.status = protocol.StatusWorking
				s.statusDetail = ""
				s.hookControlled = false
			}
			s.mu.Unlock()
			s.notifyChange()
		}
		if err != nil {
			break
		}
	}

	waitErr := cmd.Wait()
	code := 0
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			code = 1
		}
	}

	_ = p.Close()

	s.mu.Lock()
	s.exited = true
	s.exitCode = code
	s.status = protocol.StatusExited
	s.statusDetail = ""
	s.updatedAt = time.Now().UTC()
	close(doneCh)
	s.mu.Unlock()

	s.notifyChange()
}

func (s *Session) onOSCNotify(msg string) {
	s.mu.Lock()
	if !s.exited {
		s.status = protocol.StatusBlocked
		s.statusDetail = truncateText(msg, 64)
		s.hookControlled = true
		s.hookSetAt = time.Now().UTC()
		s.updatedAt = s.hookSetAt
	}
	s.mu.Unlock()
	s.notifyChange()
}

// ApplyHook processes a Claude Code lifecycle hook event for this session.
func (s *Session) ApplyHook(event string, payload json.RawMessage) {
	var data struct {
		ToolName         string `json:"tool_name"`
		NotificationType string `json:"notification_type"`
		Message          string `json:"message"`
		SessionID        string `json:"session_id"`
	}
	if len(payload) > 0 {
		_ = json.Unmarshal(payload, &data)
	}

	s.mu.Lock()
	if s.exited {
		s.mu.Unlock()
		return
	}
	now := time.Now().UTC()
	if data.SessionID != "" {
		s.claudeSessionID = data.SessionID
	}

	switch event {
	case "SessionStart":
		s.status = protocol.StatusIdle
		s.statusDetail = "started"
		s.hookControlled = true
	case "UserPromptSubmit":
		s.status = protocol.StatusWorking
		s.statusDetail = "prompt"
		s.hookControlled = true
	case "PreToolUse", "PostToolUse":
		s.status = protocol.StatusWorking
		if data.ToolName != "" {
			s.statusDetail = data.ToolName
		} else {
			s.statusDetail = "tool"
		}
		s.hookControlled = true
	case "PermissionRequest":
		s.status = protocol.StatusBlocked
		if data.ToolName != "" {
			s.statusDetail = "permission: " + data.ToolName
		} else {
			s.statusDetail = "permission"
		}
		s.hookControlled = true
	case "Notification":
		switch data.NotificationType {
		case "permission_prompt", "elicitation_dialog":
			s.status = protocol.StatusBlocked
			s.statusDetail = nonEmpty(truncateText(data.Message, 48), data.NotificationType)
			s.hookControlled = true
		case "idle_prompt":
			s.status = protocol.StatusIdle
			s.statusDetail = ""
			s.hookControlled = true
		default:
			if data.Message != "" {
				s.statusDetail = truncateText(data.Message, 48)
			}
		}
	case "Stop":
		s.status = protocol.StatusDone
		s.statusDetail = "ready"
		s.hookControlled = true
	case "SessionEnd":
		s.status = protocol.StatusIdle
		s.statusDetail = "ended"
		s.hookControlled = true
	}

	s.hookSetAt = now
	s.updatedAt = now
	s.mu.Unlock()
	s.notifyChange()
}

func (s *Session) checkIdle(now time.Time, threshold time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exited || s.status != protocol.StatusWorking || s.hookControlled {
		return false
	}
	if !s.lastOutputAt.IsZero() && now.Sub(s.lastOutputAt) >= threshold {
		s.status = protocol.StatusIdle
		s.statusDetail = ""
		s.updatedAt = now
		return true
	}
	return false
}

func (s *Session) writeInput(b []byte) error {
	s.mu.Lock()
	p := s.pty
	exited := s.exited
	wasBlocked := s.status == protocol.StatusBlocked
	if wasBlocked {
		s.status = protocol.StatusWorking
		s.statusDetail = ""
		s.hookControlled = false
		s.updatedAt = time.Now().UTC()
	}
	s.mu.Unlock()

	if exited || p == nil {
		return errors.New("session has exited")
	}
	if wasBlocked {
		s.notifyChange()
	}
	_, err := p.Write(b)
	return err
}

func (s *Session) resize(rows, cols int) error {
	if rows <= 0 || cols <= 0 {
		return nil
	}
	s.screen.Resize(rows, cols)
	s.mu.Lock()
	p := s.pty
	exited := s.exited
	s.mu.Unlock()
	if exited || p == nil {
		return nil
	}
	return p.SetSize(uint16(rows), uint16(cols))
}

func (s *Session) kill() error {
	s.mu.Lock()
	pid := s.pid
	exited := s.exited
	doneCh := s.doneCh
	p := s.pty
	s.mu.Unlock()

	if exited {
		return nil
	}
	if pid > 0 {
		_ = pty.KillGroup(pid)
	}
	if p != nil {
		_ = p.Close()
	}
	if doneCh != nil {
		select {
		case <-doneCh:
		case <-time.After(2 * time.Second):
		}
	}
	return nil
}

func (s *Session) summary() protocol.SessionSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return protocol.SessionSummary{
		ID:              s.id,
		ProjectID:       s.projectID,
		Label:           s.label,
		Teammate:        s.teammate,
		Harness:         s.harness,
		CWD:             s.cwd,
		Status:          s.status,
		StatusDetail:    s.statusDetail,
		Title:           s.title,
		PID:             s.pid,
		ExitCode:        s.exitCode,
		StartedAt:       s.startedAt,
		UpdatedAt:       s.updatedAt,
		ClaudeSessionID: s.claudeSessionID,
		Command:         append([]string(nil), s.command...),
	}
}

func (s *Session) update(label, projectID string) protocol.SessionSummary {
	s.mu.Lock()
	if label != "" {
		s.label = label
	}
	if projectID != "" {
		s.projectID = projectID
	}
	s.updatedAt = time.Now().UTC()
	s.mu.Unlock()
	s.notifyChange()
	return s.summary()
}

func (s *Session) pollClaudeRename(homeDir string) (string, string, bool) {
	if homeDir == "" {
		return "", "", false
	}
	s.mu.Lock()
	pid := s.pid
	exited := s.exited
	claudeID := s.claudeSessionID
	cwd := s.cwd
	trPath := s.transcriptPath
	lastTrMod := s.lastTranscriptMod
	lastSFMod := s.lastSessionFileMod
	s.mu.Unlock()

	if exited || (claudeID == "" && pid <= 0) {
		return "", "", false
	}

	var newTrPath string
	var newTrMod time.Time
	var ct string
	if claudeID != "" {
		if trPath == "" {
			trPath = adopt.FindTranscriptPath(homeDir, cwd, claudeID)
		}
		newTrPath = trPath
		if trPath != "" {
			if info, err := os.Stat(trPath); err == nil {
				mod := info.ModTime().UTC()
				if !mod.Equal(lastTrMod) {
					newTrMod = mod
					ct = adopt.ReadCustomTitle(trPath)
				}
			}
		}
	}

	var sfName string
	var sfMod time.Time
	if pid > 0 {
		sfName, sfMod = adopt.ReadClaudeSessionName(homeDir, pid)
	}

	s.mu.Lock()
	if newTrPath != "" {
		s.transcriptPath = newTrPath
	}
	if !newTrMod.IsZero() {
		s.lastTranscriptMod = newTrMod
	}
	if !sfMod.IsZero() && !sfMod.Equal(lastSFMod) {
		s.lastSessionFileMod = sfMod
	}
	var changed bool
	var newLabel string
	if ct != "" && ct != s.lastCustomTitle {
		s.lastCustomTitle = ct
		s.label = ct
		s.updatedAt = time.Now().UTC()
		changed = true
		newLabel = ct
	} else if sfName != "" {
		if !s.sessionFileInit {
			s.baseSessionFileName = sfName
			s.sessionFileInit = true
		} else if sfName != s.baseSessionFileName {
			s.baseSessionFileName = sfName
			s.label = sfName
			s.updatedAt = time.Now().UTC()
			changed = true
			newLabel = sfName
		}
	}
	s.mu.Unlock()
	if changed {
		s.notifyChange()
	}
	return newLabel, claudeID, changed
}

func (s *Session) snapshotFrame(scrollOffset int) vt.Frame {
	return s.screen.Snapshot(scrollOffset)
}

func (s *Session) captureText(includeScrollback bool, maxLines int) string {
	return s.screen.PlainText(includeScrollback, maxLines)
}

func (s *Session) notifyChange() {
	if s.onChange != nil {
		s.onChange()
	}
}

func truncateText(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func matchesBlockedPattern(chunk string, patterns []string) bool {
	if len(patterns) == 0 || chunk == "" {
		return false
	}
	for _, pat := range patterns {
		if pat != "" && strings.Contains(chunk, pat) {
			return true
		}
	}
	return false
}
