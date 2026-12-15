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

package tui

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/grassclaw/muster/internal/adopt"
	"github.com/grassclaw/muster/internal/config"
	"github.com/grassclaw/muster/internal/organizer"
	"github.com/grassclaw/muster/internal/protocol"
	"github.com/grassclaw/muster/internal/teammates"
	"github.com/grassclaw/muster/internal/vt"
)

type fakeBackend struct {
	projects     []config.Project
	sessions     []protocol.SessionSummary
	frames       map[string]*vt.Frame
	inputs       map[string][][]byte
	candidates   []adopt.Candidate
	imports      []protocol.Request
	sidebarWidth int
	theme        string
}

func (f *fakeBackend) Snapshot(focusID string, scroll int) (protocol.Response, error) {
	return protocol.Response{
		OK:            true,
		Projects:      f.projects,
		Sessions:      f.sessions,
		ActiveProject: "alpha",
		SidebarWidth:  f.sidebarWidth,
		Theme:         f.theme,
		Frame:         f.frames[focusID],
	}, nil
}
func (f *fakeBackend) ProjectAdd(name, rootDir, harnessName string) (protocol.Response, error) {
	return protocol.Response{OK: true, Projects: f.projects}, nil
}
func (f *fakeBackend) ProjectRemove(id string) (protocol.Response, error) {
	return protocol.Response{OK: true, Projects: f.projects}, nil
}
func (f *fakeBackend) ProjectToggle(id string, collapsed, toggle bool) (protocol.Response, error) {
	for i := range f.projects {
		if f.projects[i].ID == id {
			if toggle {
				f.projects[i].Collapsed = !f.projects[i].Collapsed
			} else {
				f.projects[i].Collapsed = collapsed
			}
		}
	}
	return protocol.Response{OK: true, Projects: f.projects}, nil
}
func (f *fakeBackend) SessionSpawn(req protocol.Request) (protocol.SessionSummary, error) {
	s := protocol.SessionSummary{ID: "s-9", ProjectID: req.ProjectID, Label: req.Label, Harness: req.Harness, Status: protocol.StatusIdle}
	f.sessions = append(f.sessions, s)
	return s, nil
}
func (f *fakeBackend) SessionKill(id string) error { return nil }
func (f *fakeBackend) SessionRestart(id string, r, c int) (protocol.SessionSummary, error) {
	return protocol.SessionSummary{ID: id}, nil
}
func (f *fakeBackend) SessionUpdate(id, label, projectID string) (protocol.SessionSummary, error) {
	for i := range f.sessions {
		if f.sessions[i].ID == id {
			if label != "" {
				f.sessions[i].Label = label
			}
			if projectID != "" {
				f.sessions[i].ProjectID = projectID
			}
			return f.sessions[i], nil
		}
	}
	return protocol.SessionSummary{}, fmt.Errorf("session %q not found", id)
}
func (f *fakeBackend) SetSidebarWidth(w int) (int, error) {
	f.sidebarWidth = w
	return w, nil
}
func (f *fakeBackend) SetTheme(theme string) (string, error) {
	f.theme = theme
	return theme, nil
}
func (f *fakeBackend) SessionInput(id string, data []byte) error {
	f.inputs[id] = append(f.inputs[id], append([]byte(nil), data...))
	return nil
}
func (f *fakeBackend) SessionResize(id string, r, c int) error { return nil }
func (f *fakeBackend) SessionDiscover(liveOnly bool, query string) ([]adopt.Candidate, error) {
	var out []adopt.Candidate
	for _, c := range f.candidates {
		if liveOnly && !c.Live {
			continue
		}
		if adopt.MatchesQuery(c, query) {
			out = append(out, c)
		}
	}
	return out, nil
}
func (f *fakeBackend) SessionImport(req protocol.Request) (protocol.Response, error) {
	f.imports = append(f.imports, req)
	s := protocol.SessionSummary{
		ID:              "s-imported",
		ProjectID:       nonEmptyStr(req.ProjectID, "imported-proj"),
		Label:           "resume-uuid",
		Harness:         "claude",
		Status:          protocol.StatusIdle,
		ClaudeSessionID: req.ResumeID,
		UpdatedAt:       time.Now(),
	}
	f.sessions = append(f.sessions, s)
	return protocol.Response{
		OK:       true,
		Projects: f.projects,
		Sessions: f.sessions,
		Session:  &s,
		Handoff: &adopt.HandoffResult{
			OldPIDStopped: req.AdoptPID > 0,
			TTYNotified:   req.AdoptPID > 0,
			TabClosed:     req.AdoptMode == adopt.ModeClose,
		},
	}, nil
}

func TestParseInputKeysAndSGRMouse(t *testing.T) {
	raw := []byte("\x02!\x1b[<0;12;5M\x1b[<64;40;10M")
	events, consumed := ParseInput(raw, true)
	if consumed != len(raw) || len(events) != 4 {
		t.Fatalf("events=%d consumed=%d want 4/%d", len(events), consumed, len(raw))
	}
	if events[0].Key != KeyCtrl || events[0].Ctrl != 0x02 {
		t.Fatalf("expected Ctrl-B, got %+v", events[0])
	}
	if events[1].Key != KeyRune || events[1].Rune != '!' {
		t.Fatalf("expected '!', got %+v", events[1])
	}
	if !events[2].IsMouse || events[2].MouseAct != MousePress || events[2].MouseX != 11 || events[2].MouseY != 4 {
		t.Fatalf("unexpected mouse press: %+v", events[2])
	}
	if !events[3].IsMouse || events[3].MouseAct != MouseWheelUp {
		t.Fatalf("unexpected wheel event: %+v", events[3])
	}

	seq := []byte("\x00\x1b[98;5u\x1b[27;5;98~\x1b[105;1u\x1b[105;2u")
	ev2, cons2 := ParseInput(seq, true)
	if cons2 != len(seq) || len(ev2) != 5 {
		t.Fatalf("csiu events=%d cons=%d want 5/%d", len(ev2), cons2, len(seq))
	}
	if ev2[0].Key != KeyCtrl || ev2[0].Ctrl != 0x00 {
		t.Fatalf("expected Ctrl-Space (0x00), got %+v", ev2[0])
	}
	if ev2[1].Key != KeyCtrl || ev2[1].Ctrl != 0x02 {
		t.Fatalf("expected CSI-u Ctrl-B, got %+v", ev2[1])
	}
	if ev2[2].Key != KeyCtrl || ev2[2].Ctrl != 0x02 {
		t.Fatalf("expected modifyOtherKeys Ctrl-B, got %+v", ev2[2])
	}
	if ev2[3].Key != KeyRune || ev2[3].Rune != 'i' {
		t.Fatalf("expected CSI-u 'i', got %+v", ev2[3])
	}
	if ev2[4].Key != KeyRune || ev2[4].Rune != 'I' {
		t.Fatalf("expected CSI-u Shift+'I', got %+v", ev2[4])
	}
}

func TestCanvasFlushMinimizesUnchangedDiff(t *testing.T) {
	c := NewCanvas(5, 20)
	c.DrawText(0, 0, 20, "hello", ThemeByName("obsidian").Sidebar)
	var first, second bytes.Buffer
	if err := c.Flush(&first); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(first.String(), "hello") {
		t.Fatalf("first flush missing text: %q", first.String())
	}
	if err := c.Flush(&second); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(second.String(), "hello") {
		t.Fatalf("second unchanged flush unexpectedly redrew text: %q", second.String())
	}
}

func TestAppBlockedJumpAndOrganizerSkillToggle(t *testing.T) {
	home := t.TempDir()
	projDir := filepath.Join(t.TempDir(), "alpha")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := organizer.CreateSkill(home, projDir, "project", "api-lint", "Lint API"); err != nil {
		t.Fatal(err)
	}
	if _, err := teammates.Save(home, projDir, teammates.Teammate{
		Name:        "reviewer",
		Scope:       "project",
		Harness:     "claude",
		Description: "Reviews PRs",
	}); err != nil {
		t.Fatal(err)
	}

	scr := vt.NewScreen(20, 80)
	_, _ = scr.Write([]byte("ALLOW BASH?"))
	f2 := scr.Snapshot(0)

	fb := &fakeBackend{
		projects: []config.Project{
			{ID: "alpha", Name: "alpha", RootDir: projDir, DefaultHarness: "claude"},
			{ID: "beta", Name: "beta", RootDir: projDir, DefaultHarness: "codex"},
		},
		sessions: []protocol.SessionSummary{
			{ID: "s-1", ProjectID: "alpha", Label: "build", Harness: "claude", Status: protocol.StatusWorking, UpdatedAt: time.Now()},
			{ID: "s-2", ProjectID: "beta", Label: "reviewer", Harness: "claude", Status: protocol.StatusBlocked, StatusDetail: "permission: Bash", UpdatedAt: time.Now()},
		},
		frames: map[string]*vt.Frame{
			"s-2": &f2,
		},
		inputs: map[string][][]byte{},
	}

	app := NewApp(fb, home, t.TempDir())
	if err := app.RefreshState(); err != nil {
		t.Fatal(err)
	}

	// Ctrl-B ! jumps directly to blocked session s-2.
	app.HandleInput(InputEvent{Key: KeyCtrl, Ctrl: 0x02})
	app.HandleInput(InputEvent{Key: KeyRune, Rune: '!'})
	if app.focusSessionID != "s-2" {
		t.Fatalf("focusSessionID = %q, want s-2", app.focusSessionID)
	}

	rendered := app.RenderToString(110, 30, false)
	for _, want := range []string{"alpha (1)", "beta (1)", "reviewer", "◈ TEAMMATES (1)", "ORGANIZER [o]", "ALLOW BASH?", "!1", "●1", "! NEEDS RESPONSE"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered TUI missing %q:\n%s", want, rendered)
		}
	}

	// Open Organizer via Ctrl-B o and toggle api-lint off via Space.
	app.HandleInput(InputEvent{Key: KeyCtrl, Ctrl: 0x02})
	app.HandleInput(InputEvent{Key: KeyRune, Rune: 'o'})
	if app.mode != ModeOrganizer {
		t.Fatalf("mode = %v, want ModeOrganizer", app.mode)
	}
	orgScreen := app.RenderToString(110, 30, false)
	if !strings.Contains(orgScreen, "api-lint") {
		t.Fatalf("organizer modal missing api-lint:\n%s", orgScreen)
	}
	app.HandleInput(InputEvent{Key: KeyRune, Rune: ' '})
	if _, err := os.Stat(filepath.Join(projDir, ".claude", "skills-disabled", "api-lint", "SKILL.md")); err != nil {
		t.Fatalf("expected api-lint moved to skills-disabled/: %v", err)
	}
}

func TestAppSearchImportAndTeammateSymbol(t *testing.T) {
	home := t.TempDir()
	projDir := filepath.Join(t.TempDir(), "alpha")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	fb := &fakeBackend{
		projects: []config.Project{
			{ID: "alpha", Name: "alpha", RootDir: projDir, DefaultHarness: "claude"},
		},
		sessions: []protocol.SessionSummary{
			{ID: "s-1", ProjectID: "alpha", Label: "sec-review", Teammate: "security-auditor", Harness: "claude", Status: protocol.StatusDone, UpdatedAt: time.Now()},
		},
		frames: map[string]*vt.Frame{},
		inputs: map[string][][]byte{},
		candidates: []adopt.Candidate{
			{
				ID:                   "live:777",
				Live:                 true,
				PID:                  777,
				TTY:                  "/dev/ttys009",
				HostApp:              "Ghostty",
				CWD:                  projDir,
				SessionID:            "uuid-live-777",
				Summary:              "Refactor auth middleware",
				Confidence:           adopt.ConfidenceExact,
				MatchedProjectID:     "alpha",
				SuggestedProjectName: "alpha",
			},
			{
				ID:                   "recent:uuid-old-222",
				Live:                 false,
				CWD:                  projDir,
				SessionID:            "uuid-old-222",
				Summary:              "Old migration notes",
				Confidence:           adopt.ConfidenceExact,
				MatchedProjectID:     "alpha",
				SuggestedProjectName: "alpha",
			},
		},
	}

	app := NewApp(fb, home, t.TempDir())
	if err := app.RefreshState(); err != nil {
		t.Fatal(err)
	}

	// Verify teammate symbol ◈ renders in both sidebar and pane header.
	base := app.RenderToString(115, 32, false)
	if !strings.Contains(base, "◈ sec-review") || !strings.Contains(base, "✓ COMPLETED") {
		t.Fatalf("expected teammate symbol and completed status pill in:\n%s", base)
	}

	// Press Ctrl-B / to open searchable import overlay and filter for "auth".
	app.HandleInput(InputEvent{Key: KeyCtrl, Ctrl: 0x02})
	app.HandleInput(InputEvent{Key: KeyRune, Rune: '/'})
	if app.mode != ModeImport || !app.importSearching {
		t.Fatalf("expected ModeImport with search active, got mode=%v searching=%v", app.mode, app.importSearching)
	}
	for _, r := range "auth" {
		app.HandleInput(InputEvent{Key: KeyRune, Rune: r})
	}
	modal := app.RenderToString(115, 32, false)
	if !strings.Contains(modal, "[LIVE]") || !strings.Contains(modal, "Refactor auth middleware") {
		t.Fatalf("expected filtered live session in import modal:\n%s", modal)
	}

	// Exit search focus, cycle handoff mode banner -> close, and press Enter to import.
	app.HandleInput(InputEvent{Key: KeyEnter})
	app.HandleInput(InputEvent{Key: KeyRune, Rune: 'm'})
	if app.importMode != adopt.ModeClose {
		t.Fatalf("importMode = %q, want close", app.importMode)
	}
	app.HandleInput(InputEvent{Key: KeyEnter})

	if len(fb.imports) != 1 || fb.imports[0].AdoptPID != 777 || fb.imports[0].AdoptMode != adopt.ModeClose {
		t.Fatalf("unexpected import requests: %+v", fb.imports)
	}
	if app.focusSessionID != "s-imported" || app.mode != ModeTerminal {
		t.Fatalf("expected focus on s-imported in ModeTerminal, got focus=%q mode=%v", app.focusSessionID, app.mode)
	}
}

func TestAppDirectKeysOnEmptyScreenAndSidebar(t *testing.T) {
	home := t.TempDir()
	fb := &fakeBackend{
		frames: map[string]*vt.Frame{},
		inputs: map[string][][]byte{},
	}
	app := NewApp(fb, home, t.TempDir())
	if err := app.RefreshState(); err != nil {
		t.Fatal(err)
	}

	welcome := app.RenderToString(110, 30, false)
	for _, want := range []string{"i / Ctrl-B i", "IMPORT / SEARCH [i]"} {
		if !strings.Contains(welcome, want) {
			t.Fatalf("welcome screen missing %q:\n%s", want, welcome)
		}
	}

	// Bare 'i' works directly on empty welcome screen.
	app.HandleInput(InputEvent{Key: KeyRune, Rune: 'i'})
	if app.mode != ModeImport {
		t.Fatalf("after bare 'i' on welcome screen mode=%v, want ModeImport", app.mode)
	}
	app.HandleInput(InputEvent{Key: KeyEsc})
	if app.mode != ModeTerminal {
		t.Fatalf("after Esc mode=%v, want ModeTerminal", app.mode)
	}

	// Bare 'p' opens project modal on welcome screen.
	app.HandleInput(InputEvent{Key: KeyRune, Rune: 'p'})
	if app.mode != ModeModalProject {
		t.Fatalf("after bare 'p' mode=%v, want ModeModalProject", app.mode)
	}
	app.HandleInput(InputEvent{Key: KeyEsc})

	// Bare 's' enters sidebar, where uppercase 'I' opens import modal.
	app.HandleInput(InputEvent{Key: KeyRune, Rune: 's'})
	if app.mode != ModeSidebar {
		t.Fatalf("after bare 's' mode=%v, want ModeSidebar", app.mode)
	}
	app.HandleInput(InputEvent{Key: KeyRune, Rune: 'I'})
	if app.mode != ModeImport {
		t.Fatalf("after 'I' in sidebar mode=%v, want ModeImport", app.mode)
	}
	app.HandleInput(InputEvent{Key: KeyEsc})

	// Ctrl-Space s (alternate prefix) opens sidebar; CSI-u Ctrl-B + I opens import.
	evs, _ := ParseInput([]byte("\x00s"), true)
	for _, ev := range evs {
		app.HandleInput(ev)
	}
	if app.mode != ModeSidebar {
		t.Fatalf("after Ctrl-Space s mode=%v, want ModeSidebar", app.mode)
	}
	evs2, _ := ParseInput([]byte("\x1b[98;5u\x1b[105;2u"), true)
	for _, ev := range evs2 {
		app.HandleInput(ev)
	}
	if app.mode != ModeImport {
		t.Fatalf("after CSI-u Ctrl-B + I mode=%v, want ModeImport", app.mode)
	}
}

func TestAppTranscriptHistoryScrollFallbackAndMouseForward(t *testing.T) {
	home := t.TempDir()
	projDir := filepath.Join(t.TempDir(), "alpha")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	slug := adopt.EncodeProjectDir(projDir)
	trDir := filepath.Join(home, ".claude", "projects", slug)
	if err := os.MkdirAll(trDir, 0o755); err != nil {
		t.Fatal(err)
	}
	trData := strings.Join([]string{
		`{"type":"user","cwd":` + `"` + projDir + `"` + `,"sessionId":"uuid-prev-99","message":{"role":"user","content":"Explain previous deployment bug"}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"The previous deployment bug was caused by missing TLS roots."}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(trDir, "uuid-prev-99.jsonl"), []byte(trData), 0o644); err != nil {
		t.Fatal(err)
	}

	scr := vt.NewScreen(20, 80)
	_, _ = scr.Write([]byte("LATEST_REPL"))
	f := scr.Snapshot(0)

	fb := &fakeBackend{
		projects: []config.Project{
			{ID: "alpha", Name: "alpha", RootDir: projDir, DefaultHarness: "claude"},
		},
		sessions: []protocol.SessionSummary{
			{ID: "s-1", ProjectID: "alpha", Label: "alpha-1", Harness: "claude", CWD: projDir, ClaudeSessionID: "uuid-prev-99", Status: protocol.StatusDone, UpdatedAt: time.Now()},
		},
		frames: map[string]*vt.Frame{"s-1": &f},
		inputs: map[string][][]byte{},
	}

	app := NewApp(fb, home, t.TempDir())
	app.SetSize(30, 110)
	if err := app.RefreshState(); err != nil {
		t.Fatal(err)
	}

	// Scroll up on unseeded frame triggers client-side .jsonl transcript fallback.
	app.HandleInput(InputEvent{IsMouse: true, MouseAct: MouseWheelUp, MouseButton: 64, MouseX: 50, MouseY: 5})
	app.HandleInput(InputEvent{IsMouse: true, MouseAct: MouseWheelUp, MouseButton: 64, MouseX: 50, MouseY: 5})
	if app.scrollOffset <= 0 {
		t.Fatalf("expected positive scrollOffset after wheel up, got %d", app.scrollOffset)
	}
	scrolled := app.RenderToString(110, 30, false)
	for _, want := range []string{"[HISTORY -", "Explain previous deployment bug", "missing TLS roots"} {
		if !strings.Contains(scrolled, want) {
			t.Fatalf("scrolled view missing %q:\n%s", want, scrolled)
		}
	}

	// Typing snaps scrollOffset back to 0 and sends keystroke to PTY.
	app.HandleInput(InputEvent{Key: KeyRune, Rune: 'a', Raw: []byte("a")})
	if app.scrollOffset != 0 {
		t.Fatalf("expected scrollOffset reset to 0 on typing, got %d", app.scrollOffset)
	}
	if len(fb.inputs["s-1"]) == 0 || string(fb.inputs["s-1"][len(fb.inputs["s-1"])-1]) != "a" {
		t.Fatalf("expected keystroke forwarded after snap-back, got %+v", fb.inputs["s-1"])
	}

	// Enable MouseMode on frame and verify mouse wheel forwards pane-relative SGR sequence.
	app.frame.MouseMode = 1000
	app.frame.SGRMouse = true
	before := len(fb.inputs["s-1"])
	app.HandleInput(InputEvent{IsMouse: true, MouseAct: MouseWheelUp, MouseButton: 64, MouseX: 40, MouseY: 5})
	if app.scrollOffset != 0 {
		t.Fatalf("expected scrollOffset to stay 0 when MouseMode active, got %d", app.scrollOffset)
	}
	if len(fb.inputs["s-1"]) != before+1 {
		t.Fatalf("expected forwarded SGR mouse event, got inputs=%+v", fb.inputs["s-1"])
	}
	gotMouse := string(fb.inputs["s-1"][len(fb.inputs["s-1"])-1])
	if !strings.HasPrefix(gotMouse, "\x1b[<64;") || !strings.HasSuffix(gotMouse, "M") {
		t.Fatalf("unexpected forwarded mouse bytes: %q", gotMouse)
	}
}

func TestParseInputPasteX10MouseAndShiftPg(t *testing.T) {
	pasteSeq := []byte("\x1b[200~line1\nline2\x1b[201~")
	evs, cons := ParseInput(pasteSeq, true)
	if cons != len(pasteSeq) || len(evs) != 1 || evs[0].Key != KeyPaste || evs[0].Paste != "line1\nline2" {
		t.Fatalf("unexpected paste parse: cons=%d evs=%+v", cons, evs)
	}

	x10Seq := []byte{'\x1b', '[', 'M', byte(64 + 32), byte(40 + 32), byte(5 + 32), '\x1b', '[', 'M', byte(65 + 32), byte(40 + 32), byte(5 + 32)}
	evs2, cons2 := ParseInput(x10Seq, true)
	if cons2 != len(x10Seq) || len(evs2) != 2 {
		t.Fatalf("unexpected x10 wheel parse: cons=%d evs=%+v", cons2, evs2)
	}
	if !evs2[0].IsMouse || evs2[0].MouseAct != MouseWheelUp || evs2[0].MouseX != 39 || evs2[0].MouseY != 4 {
		t.Fatalf("expected x10 wheel up at (39,4), got %+v", evs2[0])
	}
	if !evs2[1].IsMouse || evs2[1].MouseAct != MouseWheelDown {
		t.Fatalf("expected x10 wheel down, got %+v", evs2[1])
	}

	dragAndPg := []byte("\x1b[<32;45;6M\x1b[5;2~\x1b[6;2~")
	evs3, cons3 := ParseInput(dragAndPg, true)
	if cons3 != len(dragAndPg) || len(evs3) != 3 {
		t.Fatalf("unexpected drag/shift-pg parse: cons=%d evs=%+v", cons3, evs3)
	}
	if !evs3[0].IsMouse || evs3[0].MouseAct != MouseDrag || evs3[0].MouseX != 44 || evs3[0].MouseY != 5 {
		t.Fatalf("expected SGR MouseDrag at (44,5), got %+v", evs3[0])
	}
	if evs3[1].Key != KeyShiftPgUp || evs3[2].Key != KeyShiftPgDn {
		t.Fatalf("expected ShiftPgUp/Dn, got %+v %+v", evs3[1], evs3[2])
	}
}

func TestAppDragSelectCopyBracketedPasteAndMouseToggle(t *testing.T) {
	origWrite, origRead := clipboardWrite, clipboardRead
	t.Cleanup(func() {
		clipboardWrite = origWrite
		clipboardRead = origRead
	})
	var copied string
	clipboardWrite = func(s string) error {
		copied = s
		return nil
	}
	clipboardRead = func() (string, error) {
		return "pasted-clip", nil
	}

	scr := vt.NewScreen(20, 80)
	_, _ = scr.Write([]byte("\x1b[?2004h"))
	for i := 1; i <= 25; i++ {
		if i == 25 {
			_, _ = scr.Write([]byte(fmt.Sprintf("L%02d", i)))
		} else {
			_, _ = scr.Write([]byte(fmt.Sprintf("L%02d\r\n", i)))
		}
	}
	f0 := scr.Snapshot(0)

	home := t.TempDir()
	projDir := filepath.Join(t.TempDir(), "alpha")
	_ = os.MkdirAll(projDir, 0o755)

	fb := &fakeBackend{
		projects: []config.Project{
			{ID: "alpha", Name: "alpha", RootDir: projDir, DefaultHarness: "claude"},
		},
		sessions: []protocol.SessionSummary{
			{ID: "s-1", ProjectID: "alpha", Label: "alpha-1", Harness: "claude", CWD: projDir, Status: protocol.StatusDone, UpdatedAt: time.Now()},
		},
		frames: map[string]*vt.Frame{"s-1": &f0},
		inputs: map[string][][]byte{},
	}
	// Verify Shift+PgUp/PgDn scroll offset changes cleanly.
	app := NewApp(fb, home, t.TempDir())
	app.SetSize(22, 110)
	if err := app.RefreshState(); err != nil {
		t.Fatal(err)
	}
	app.HandleInput(InputEvent{Key: KeyShiftPgUp})
	if app.scrollOffset != f0.ScrollbackLen || app.scrollOffset == 0 {
		t.Fatalf("after Shift+PgUp scrollOffset=%d want %d", app.scrollOffset, f0.ScrollbackLen)
	}
	app.HandleInput(InputEvent{Key: KeyShiftPgDn})
	if app.scrollOffset != 0 {
		t.Fatalf("after Shift+PgDn scrollOffset=%d want 0", app.scrollOffset)
	}

	// Verify drag selection highlights inside terminal pane and copies exact pane text on release.
	tx, ty, _, _ := app.TerminalRect()
	app.HandleInput(InputEvent{IsMouse: true, MouseAct: MousePress, MouseButton: 0, MouseX: tx, MouseY: ty})
	app.HandleInput(InputEvent{IsMouse: true, MouseAct: MouseDrag, MouseButton: 32, MouseX: tx + 2, MouseY: ty})
	if !app.selActive {
		t.Fatal("expected selActive during drag")
	}
	c := NewCanvas(22, 110)
	app.Render(c)
	if c.curr[ty][tx].Style.Attr&vt.AttrInverse == 0 {
		t.Fatal("expected AttrInverse highlight on selected cell")
	}
	app.HandleInput(InputEvent{IsMouse: true, MouseAct: MouseRelease, MouseButton: 0, MouseX: tx + 2, MouseY: ty})
	if copied != "L06" {
		t.Fatalf("copied=%q, want L06", copied)
	}
	ctrl := app.DrainPendingControl()
	if len(ctrl) == 0 || !strings.Contains(string(ctrl[0]), "\x1b]52;c;") {
		t.Fatalf("expected OSC 52 sequence, got %+v", ctrl)
	}

	// Verify bracketed paste forwards single bracketed payload, and Ctrl-B v uses clipboardRead.
	app.HandleInput(InputEvent{Key: KeyPaste, Paste: "hello\nworld"})
	gotPaste := string(fb.inputs["s-1"][len(fb.inputs["s-1"])-1])
	if gotPaste != "\x1b[200~hello\nworld\x1b[201~" {
		t.Fatalf("bracketed paste got %q", gotPaste)
	}
	app.HandleInput(InputEvent{Key: KeyCtrl, Ctrl: 0x02})
	app.HandleInput(InputEvent{Key: KeyRune, Rune: 'v'})
	gotClipPaste := string(fb.inputs["s-1"][len(fb.inputs["s-1"])-1])
	if gotClipPaste != "\x1b[200~pasted-clip\x1b[201~" {
		t.Fatalf("Ctrl-B v paste got %q", gotClipPaste)
	}

	// Verify KeyPaste works in ModeImport search bar.
	app.HandleInput(InputEvent{Key: KeyCtrl, Ctrl: 0x02})
	app.HandleInput(InputEvent{Key: KeyRune, Rune: '/'})
	app.HandleInput(InputEvent{Key: KeyPaste, Paste: "metrics"})
	if app.importQuery != "metrics" {
		t.Fatalf("importQuery = %q, want metrics", app.importQuery)
	}
	app.HandleInput(InputEvent{Key: KeyEsc})
	app.HandleInput(InputEvent{Key: KeyEsc})
	app.HandleInput(InputEvent{Key: KeyEsc})

	// Verify Ctrl-B m toggles mouse capture off and queues disable escape sequence.
	app.HandleInput(InputEvent{Key: KeyCtrl, Ctrl: 0x02})
	app.HandleInput(InputEvent{Key: KeyRune, Rune: 'm'})
	if app.mouseEnabled {
		t.Fatal("expected mouseEnabled=false after Ctrl-B m")
	}
	ctrl2 := app.DrainPendingControl()
	if len(ctrl2) == 0 || !strings.Contains(string(ctrl2[0]), "\x1b[?1002l\x1b[?1000l\x1b[?1006l") {
		t.Fatalf("expected mouse disable escape sequence, got %+v", ctrl2)
	}
}

func TestAppRenameMoveDragAndSidebarResize(t *testing.T) {
	home := t.TempDir()
	projA := filepath.Join(t.TempDir(), "alpha")
	projB := filepath.Join(t.TempDir(), "beta")
	_ = os.MkdirAll(projA, 0o755)
	_ = os.MkdirAll(projB, 0o755)

	fb := &fakeBackend{
		projects: []config.Project{
			{ID: "alpha", Name: "alpha", RootDir: projA, DefaultHarness: "claude"},
			{ID: "beta", Name: "beta", RootDir: projB, DefaultHarness: "claude"},
		},
		sessions: []protocol.SessionSummary{
			{ID: "s-1", ProjectID: "alpha", Label: "old", Harness: "claude", CWD: projA, Status: protocol.StatusDone, UpdatedAt: time.Now()},
		},
		frames: map[string]*vt.Frame{},
		inputs: map[string][][]byte{},
	}

	app := NewApp(fb, home, t.TempDir())
	app.SetSize(30, 120)
	if err := app.RefreshState(); err != nil {
		t.Fatal(err)
	}

	// 1) Ctrl-B , opens rename/move modal, edits label, cycles project -> beta, saves on Enter.
	app.HandleInput(InputEvent{Key: KeyCtrl, Ctrl: 0x02})
	app.HandleInput(InputEvent{Key: KeyRune, Rune: ','})
	if app.mode != ModeModalRename {
		t.Fatalf("mode = %v, want ModeModalRename", app.mode)
	}
	app.HandleInput(InputEvent{Key: KeyRune, Rune: '-'})
	app.HandleInput(InputEvent{Key: KeyRune, Rune: '2'})
	app.HandleInput(InputEvent{Key: KeyTab})
	app.HandleInput(InputEvent{Key: KeyRight})
	app.HandleInput(InputEvent{Key: KeyEnter})
	if app.mode != ModeTerminal || fb.sessions[0].Label != "old-2" || fb.sessions[0].ProjectID != "beta" {
		t.Fatalf("rename/move failed: mode=%v sess=%+v", app.mode, fb.sessions[0])
	}

	// 2) Drag session row back onto alpha project row in sidebar.
	var sessY, alphaY int
	for _, row := range app.sidebarRows {
		if row.kind == rowSession && row.sessionID == "s-1" {
			sessY = row.y
		}
		if row.kind == rowProject && row.projectID == "alpha" {
			alphaY = row.y
		}
	}
	app.HandleInput(InputEvent{IsMouse: true, MouseAct: MousePress, MouseButton: 0, MouseX: 4, MouseY: sessY})
	app.HandleInput(InputEvent{IsMouse: true, MouseAct: MouseDrag, MouseButton: 32, MouseX: 4, MouseY: alphaY})
	app.HandleInput(InputEvent{IsMouse: true, MouseAct: MouseRelease, MouseButton: 0, MouseX: 4, MouseY: alphaY})
	if fb.sessions[0].ProjectID != "alpha" || !strings.Contains(app.statusBanner, "Moved old-2 -> alpha") {
		t.Fatalf("drag-to-project failed: sess=%+v banner=%q", fb.sessions[0], app.statusBanner)
	}

	// 3) Drag vertical divider to resize sidebar to 36 cols, then Ctrl-B < shrinks to 32.
	sw := app.sidebarWidth
	app.HandleInput(InputEvent{IsMouse: true, MouseAct: MousePress, MouseButton: 0, MouseX: sw, MouseY: 5})
	app.HandleInput(InputEvent{IsMouse: true, MouseAct: MouseDrag, MouseButton: 32, MouseX: 36, MouseY: 5})
	app.HandleInput(InputEvent{IsMouse: true, MouseAct: MouseRelease, MouseButton: 0, MouseX: 36, MouseY: 5})
	if app.sidebarWidth != 36 || fb.sidebarWidth != 36 {
		t.Fatalf("divider resize failed: app=%d backend=%d, want 36", app.sidebarWidth, fb.sidebarWidth)
	}
	app.HandleInput(InputEvent{Key: KeyCtrl, Ctrl: 0x02})
	app.HandleInput(InputEvent{Key: KeyRune, Rune: '<'})
	if app.sidebarWidth != 32 || fb.sidebarWidth != 32 {
		t.Fatalf("Ctrl-B < shrink failed: app=%d backend=%d, want 32", app.sidebarWidth, fb.sidebarWidth)
	}
}

func TestAppThemesCommandPaletteAndQuickJump(t *testing.T) {
	home := t.TempDir()
	projA := filepath.Join(t.TempDir(), "alpha")
	projB := filepath.Join(t.TempDir(), "beta")
	_ = os.MkdirAll(projA, 0o755)
	_ = os.MkdirAll(projB, 0o755)

	fb := &fakeBackend{
		projects: []config.Project{
			{ID: "alpha", Name: "alpha", RootDir: projA, DefaultHarness: "claude"},
			{ID: "beta", Name: "beta", RootDir: projB, DefaultHarness: "claude"},
		},
		sessions: []protocol.SessionSummary{
			{ID: "s-1", ProjectID: "alpha", Label: "first", Harness: "claude", CWD: projA, Status: protocol.StatusWorking, UpdatedAt: time.Now()},
			{ID: "s-2", ProjectID: "beta", Label: "second", Harness: "claude", CWD: projB, Status: protocol.StatusDone, UpdatedAt: time.Now()},
		},
		frames: map[string]*vt.Frame{},
		inputs: map[string][][]byte{},
	}

	app := NewApp(fb, home, t.TempDir())
	app.SetSize(36, 120)
	if err := app.RefreshState(); err != nil {
		t.Fatal(err)
	}

	// 1) Ctrl-B c cycles Obsidian -> Amber -> Nord -> Paper -> Obsidian and persists.
	wantCycle := []string{"amber", "nord", "paper", "obsidian"}
	for _, want := range wantCycle {
		app.HandleInput(InputEvent{Key: KeyCtrl, Ctrl: 0x02})
		app.HandleInput(InputEvent{Key: KeyRune, Rune: 'c'})
		if app.themeName != want || fb.theme != want {
			t.Fatalf("theme cycle = (%q, backend=%q), want %q", app.themeName, fb.theme, want)
		}
	}

	// 2) Ctrl-B k opens Command Palette; filtering "nord" and Enter applies Nord theme.
	app.HandleInput(InputEvent{Key: KeyCtrl, Ctrl: 0x02})
	app.HandleInput(InputEvent{Key: KeyRune, Rune: 'k'})
	if app.mode != ModePalette {
		t.Fatalf("mode = %v, want ModePalette", app.mode)
	}
	palettePlain := app.RenderToString(120, 36, false)
	if !strings.Contains(palettePlain, "╭─ Command Palette") {
		t.Fatalf("palette missing rounded border title:\n%s", palettePlain)
	}
	for _, r := range "nord" {
		app.HandleInput(InputEvent{Key: KeyRune, Rune: r})
	}
	app.HandleInput(InputEvent{Key: KeyEnter})
	if app.mode != ModeTerminal || app.themeName != "nord" || fb.theme != "nord" {
		t.Fatalf("palette theme switch failed: mode=%v theme=%q backend=%q", app.mode, app.themeName, fb.theme)
	}

	// 3) Ctrl-B k -> "beta" -> Enter jumps to session in beta.
	app.HandleInput(InputEvent{Key: KeyCtrl, Ctrl: 0x02})
	app.HandleInput(InputEvent{Key: KeyRune, Rune: 'k'})
	for _, r := range "beta" {
		app.HandleInput(InputEvent{Key: KeyRune, Rune: r})
	}
	app.HandleInput(InputEvent{Key: KeyEnter})
	if app.focusSessionID != "s-2" || app.mode != ModeTerminal {
		t.Fatalf("palette session jump failed: focus=%q mode=%v", app.focusSessionID, app.mode)
	}

	// 4) Ctrl-B 1 jumps back to 1st session.
	app.HandleInput(InputEvent{Key: KeyCtrl, Ctrl: 0x02})
	app.HandleInput(InputEvent{Key: KeyRune, Rune: '1'})
	if app.focusSessionID != "s-1" || app.mode != ModeTerminal {
		t.Fatalf("Ctrl-B 1 failed: focus=%q mode=%v", app.focusSessionID, app.mode)
	}

	// 5) Empty welcome screen keeps direct welcome quick-start card copy and block wordmark.
	emptyApp := NewApp(&fakeBackend{}, home, t.TempDir())
	emptyPlain := emptyApp.RenderToString(120, 36, false)
	for _, want := range []string{"█▀▄▀█", "Quick Start", "i / Ctrl-B i"} {
		if !strings.Contains(emptyPlain, want) {
			t.Fatalf("empty screen missing %q:\n%s", want, emptyPlain)
		}
	}
}

func TestCanvasANSI256FallbackAndGradientText(t *testing.T) {
	c := NewCanvas(2, 24)
	th := ThemeByName("obsidian")
	c.DrawGradientText(0, 0, 24, "MUSTER", th.AccentStart, th.AccentEnd, th.CanvasBG, vt.AttrBold)
	c.SetTrueColor(false)

	var out bytes.Buffer
	if err := c.Flush(&out); err != nil {
		t.Fatal(err)
	}
	sgr := out.String()
	if strings.Contains(sgr, ";38;2;") || strings.Contains(sgr, ";48;2;") {
		t.Fatalf("256-color mode unexpectedly emitted 24-bit SGR: %q", sgr)
	}
	if !strings.Contains(sgr, ";38;5;") || !strings.Contains(sgr, ";48;5;") {
		t.Fatalf("256-color mode missing ;38;5; / ;48;5; SGR: %q", sgr)
	}

	samples := []vt.Color{
		th.CanvasBG,
		th.AccentStart,
		ThemeByName("amber").AccentStart,
		ThemeByName("paper").CanvasBG,
	}
	for _, col := range samples {
		idx := rgbToANSI256(col.R, col.G, col.B)
		if idx < 16 {
			t.Fatalf("rgbToANSI256(%+v) = %d, want >= 16", col, idx)
		}
	}
}

func TestAppExitedCardElapsedDaysAndThemeSwatchClick(t *testing.T) {
	if got := formatElapsed(time.Now().Add(-153 * time.Hour)); got != "6d" {
		t.Fatalf("formatElapsed(153h) = %q, want 6d", got)
	}

	home := t.TempDir()
	projDir := filepath.Join(t.TempDir(), "alpha")
	_ = os.MkdirAll(projDir, 0o755)
	fb := &fakeBackend{
		projects: []config.Project{{ID: "alpha", Name: "alpha", RootDir: projDir, DefaultHarness: "claude"}},
		sessions: []protocol.SessionSummary{
			{ID: "s-1", ProjectID: "alpha", Label: "done-work", Harness: "claude", CWD: projDir, Status: protocol.StatusExited, UpdatedAt: time.Now().Add(-72 * time.Hour)},
		},
		frames: map[string]*vt.Frame{},
		inputs: map[string][][]byte{},
	}

	app := NewApp(fb, home, t.TempDir())
	app.SetSize(30, 120)
	if err := app.RefreshState(); err != nil {
		t.Fatal(err)
	}

	out := app.RenderToString(120, 30, false)
	for _, want := range []string{"◈ MUSTER", "Session Exited", "respawn", "3d", "COMMAND PALETTE"} {
		if !strings.Contains(out, want) {
			t.Fatalf("rendered output missing %q:\n%s", want, out)
		}
	}

	var swatchY int
	for _, row := range app.sidebarRows {
		if row.kind == rowShortcutTheme {
			swatchY = row.y
			break
		}
	}
	if swatchY == 0 {
		t.Fatal("rowShortcutTheme missing from sidebarRows")
	}
	app.HandleInput(InputEvent{IsMouse: true, MouseAct: MousePress, MouseButton: 0, MouseX: 4, MouseY: swatchY})
	if app.themeName != "amber" || fb.theme != "amber" {
		t.Fatalf("swatch click theme = (%q, backend=%q), want amber", app.themeName, fb.theme)
	}
}
