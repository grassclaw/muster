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
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/grassclaw/muster/internal/adopt"
	"github.com/grassclaw/muster/internal/config"
	"github.com/grassclaw/muster/internal/daemon"
	"github.com/grassclaw/muster/internal/harness"
	"github.com/grassclaw/muster/internal/organizer"
	"github.com/grassclaw/muster/internal/protocol"
	"github.com/grassclaw/muster/internal/pty"
	"github.com/grassclaw/muster/internal/teammates"
	"github.com/grassclaw/muster/internal/vt"
)

// ViewMode identifies which pane or overlay currently owns keyboard input.
type ViewMode uint8

const (
	ModeTerminal ViewMode = iota
	ModeSidebar
	ModeScrollback
	ModeTeammates
	ModeOrganizer
	ModeModalProject
	ModeModalSpawn
	ModeModalRename
	ModeModalNewTeammate
	ModeModalNewSkill
	ModeModalAssignSkill
	ModeImport
	ModePalette
	ModeHelp
)

// Backend abstracts daemon operations so the TUI works interactively and in tests.
type Backend interface {
	Snapshot(focusID string, scrollOffset int) (protocol.Response, error)
	ProjectAdd(name, rootDir, harnessName string) (protocol.Response, error)
	ProjectRemove(idOrName string) (protocol.Response, error)
	ProjectToggle(idOrName string, collapsed, toggle bool) (protocol.Response, error)
	SessionSpawn(req protocol.Request) (protocol.SessionSummary, error)
	SessionKill(sessionID string) error
	SessionRestart(sessionID string, rows, cols int) (protocol.SessionSummary, error)
	SessionUpdate(sessionID, label, projectID string) (protocol.SessionSummary, error)
	SessionInput(sessionID string, data []byte) error
	SessionResize(sessionID string, rows, cols int) error
	SessionDiscover(liveOnly bool, query string) ([]adopt.Candidate, error)
	SessionImport(req protocol.Request) (protocol.Response, error)
	SetSidebarWidth(width int) (int, error)
	SetTheme(theme string) (string, error)
}

// DaemonBackend adapts *daemon.Client to Backend.
type DaemonBackend struct {
	Client *daemon.Client
}

func (b *DaemonBackend) Snapshot(focusID string, scrollOffset int) (protocol.Response, error) {
	return b.Client.Snapshot(focusID, scrollOffset)
}
func (b *DaemonBackend) ProjectAdd(name, rootDir, harnessName string) (protocol.Response, error) {
	return b.Client.ProjectAdd(name, rootDir, harnessName)
}
func (b *DaemonBackend) ProjectRemove(idOrName string) (protocol.Response, error) {
	return b.Client.ProjectRemove(idOrName)
}
func (b *DaemonBackend) ProjectToggle(idOrName string, collapsed, toggle bool) (protocol.Response, error) {
	return b.Client.ProjectToggle(idOrName, collapsed, toggle)
}
func (b *DaemonBackend) SessionSpawn(req protocol.Request) (protocol.SessionSummary, error) {
	return b.Client.SessionSpawn(req)
}
func (b *DaemonBackend) SessionKill(sessionID string) error {
	return b.Client.SessionKill(sessionID)
}
func (b *DaemonBackend) SessionRestart(sessionID string, rows, cols int) (protocol.SessionSummary, error) {
	return b.Client.SessionRestart(sessionID, rows, cols)
}
func (b *DaemonBackend) SessionUpdate(sessionID, label, projectID string) (protocol.SessionSummary, error) {
	return b.Client.SessionUpdate(sessionID, label, projectID)
}
func (b *DaemonBackend) SessionInput(sessionID string, data []byte) error {
	return b.Client.SessionInput(sessionID, data)
}
func (b *DaemonBackend) SessionResize(sessionID string, rows, cols int) error {
	return b.Client.SessionResize(sessionID, rows, cols)
}
func (b *DaemonBackend) SessionDiscover(liveOnly bool, query string) ([]adopt.Candidate, error) {
	return b.Client.SessionDiscover(liveOnly, query)
}
func (b *DaemonBackend) SessionImport(req protocol.Request) (protocol.Response, error) {
	return b.Client.SessionImport(req)
}
func (b *DaemonBackend) SetSidebarWidth(width int) (int, error) {
	return b.Client.SetSidebarWidth(width)
}
func (b *DaemonBackend) SetTheme(theme string) (string, error) {
	return b.Client.SetTheme(theme)
}

type sidebarRowKind uint8

const (
	rowProject sidebarRowKind = iota
	rowSession
	rowShortcutPalette
	rowShortcutImport
	rowShortcutTeammates
	rowShortcutOrganizer
	rowShortcutTheme
)

type sidebarRow struct {
	kind      sidebarRowKind
	projectID string
	sessionID string
	y         int
}

type formField struct {
	label   string
	value   string
	choices []string // non-empty means cycle-only selector
}

// App holds the full TUI client state and event handlers.
type App struct {
	backend   Backend
	sub       *daemon.Subscription
	homeDir   string
	configDir string

	rows             int
	cols             int
	sidebarWidth     int
	sidebarCollapsed bool
	themeName        string
	theme            Theme
	animTick         int
	prefixKey        byte
	prefixArmed      bool
	mode             ViewMode

	projects       []config.Project
	sessions       []protocol.SessionSummary
	activeProject  string
	focusSessionID string
	frame          *vt.Frame
	scrollOffset   int

	teammateList []teammates.Teammate
	inventory    *organizer.Inventory
	harnesses    []harness.Spec

	sidebarRows   []sidebarRow
	sidebarCursor int

	tmCursor        int
	orgTab          int // 0=Skills, 1=MCP, 2=Hooks
	orgScope        string
	orgCursor       int
	assignSkillSlug string
	assignCursor    int

	paletteQuery  string
	paletteCursor int

	importCandidates []adopt.Candidate
	importCursor     int
	importSelected   map[string]bool
	importMode       string
	importTab        int // 0=All, 1=Live, 2=Past, 3=In Muster
	importQuery      string
	importSearching  bool
	importErr        string

	transcriptSessionID string
	transcriptWidth     int
	transcriptModTime   time.Time
	transcriptLines     []adopt.TranscriptLine

	formFields   []formField
	formFocus    int
	formErr      string
	statusBanner string

	mouseEnabled    bool
	selActive       bool
	selDragging     bool
	selStartX       int
	selStartY       int
	selEndX         int
	selEndY         int
	inPaste         bool
	pasteBuf        bytes.Buffer
	pendingControl  [][]byte
	renameSessionID string
	resizingSidebar bool
	dragSessionID   string
	dragStartY      int
	dragTargetProj  string
	dragMoved       bool
}

// NewApp initializes an App backed by backend.
func NewApp(backend Backend, homeDir, configDir string) *App {
	if homeDir == "" {
		homeDir, _ = os.UserHomeDir()
	}
	if configDir == "" {
		configDir = config.ConfigDir()
	}
	reg, err := harness.LoadRegistry(configDir)
	var harnesses []harness.Spec
	if err == nil {
		harnesses = reg.List()
	}
	app := &App{
		backend:        backend,
		homeDir:        homeDir,
		configDir:      configDir,
		rows:           36,
		cols:           120,
		sidebarWidth:   config.DefaultSidebarWidth,
		themeName:      "obsidian",
		theme:          ThemeByName("obsidian"),
		prefixKey:      config.DefaultPrefixKey,
		mode:           ModeTerminal,
		orgScope:       "all",
		importMode:     adopt.ModeBanner,
		importSelected: map[string]bool{},
		harnesses:      harnesses,
		mouseEnabled:   true,
	}
	return app
}

// SetSize updates the TUI viewport dimensions.
func (a *App) SetSize(rows, cols int) {
	if rows < 10 {
		rows = 10
	}
	if cols < 40 {
		cols = 40
	}
	a.rows = rows
	a.cols = cols
}

// RefreshState loads the latest projects, sessions, teammates, and organizer inventory.
func (a *App) RefreshState() error {
	if a.backend != nil {
		resp, err := a.backend.Snapshot(a.focusSessionID, a.scrollOffset)
		if err != nil {
			return err
		}
		if resp.SidebarWidth >= 16 {
			a.sidebarWidth = resp.SidebarWidth
		}
		if resp.Theme != "" {
			a.SetThemeName(resp.Theme)
		}
		a.applyState(resp.Projects, resp.Sessions, resp.ActiveProject)
		if resp.Frame != nil {
			a.frame = resp.Frame
		} else if a.focusSessionID != "" {
			if fresp, ferr := a.backend.Snapshot(a.focusSessionID, a.scrollOffset); ferr == nil && fresp.Frame != nil {
				a.frame = fresp.Frame
			}
		}
	}
	a.RefreshCatalogs()
	return nil
}

// RefreshCatalogs rescans teammates and the .claude/ organizer from disk.
func (a *App) RefreshCatalogs() {
	projDir := a.activeProjectDir()
	if tms, err := teammates.Discover(a.homeDir, projDir); err == nil {
		a.teammateList = tms
		if a.tmCursor >= len(a.teammateList) {
			a.tmCursor = maxInt(0, len(a.teammateList)-1)
		}
	}
	if inv, err := organizer.Discover(a.homeDir, projDir); err == nil {
		a.inventory = inv
	}
}

func (a *App) applyState(projects []config.Project, sessions []protocol.SessionSummary, active string) {
	a.projects = projects
	a.sessions = sessions
	if active != "" {
		a.activeProject = active
	} else if a.activeProject == "" && len(a.projects) > 0 {
		a.activeProject = a.projects[0].ID
	}

	if a.focusSessionID != "" {
		found := false
		for _, s := range a.sessions {
			if s.ID == a.focusSessionID {
				found = true
				break
			}
		}
		if !found {
			a.focusSessionID = ""
			a.frame = nil
		}
	}
	if a.focusSessionID == "" && len(a.sessions) > 0 {
		a.focusSessionID = a.sessions[0].ID
	}
	a.rebuildSidebarRows()
}

// TerminalRect returns the (x, y, w, h) coordinates of the inner terminal cell grid.
func (a *App) TerminalRect() (x, y, w, h int) {
	sw := 0
	if !a.sidebarCollapsed && a.cols >= 60 {
		sw = a.sidebarWidth
		if sw > a.cols/2 {
			sw = a.cols / 2
		}
	}
	x = sw
	if sw > 0 {
		x++ // 1-column divider
	}
	y = 2 // top header bar + hairline divider
	w = a.cols - x
	if w < 10 {
		w = 10
	}
	h = a.rows - 3 // 2-row header + bottom status bar
	if h < 4 {
		h = 4
	}
	return x, y, w, h
}

func (a *App) activeProjectDir() string {
	for _, p := range a.projects {
		if p.ID == a.activeProject {
			return p.RootDir
		}
	}
	if len(a.projects) > 0 {
		return a.projects[0].RootDir
	}
	return ""
}

func (a *App) focusedSession() *protocol.SessionSummary {
	for i := range a.sessions {
		if a.sessions[i].ID == a.focusSessionID {
			return &a.sessions[i]
		}
	}
	return nil
}

func (a *App) focusSession(id string) {
	if id == "" || id == a.focusSessionID {
		return
	}
	a.focusSessionID = id
	a.scrollOffset = 0
	a.frame = nil
	a.transcriptSessionID = ""
	a.transcriptLines = nil
	for _, s := range a.sessions {
		if s.ID == id {
			a.activeProject = s.ProjectID
			break
		}
	}
	if a.sub != nil {
		_ = a.sub.SetFocus(id, 0)
	}
	_, _, w, h := a.TerminalRect()
	if a.backend != nil {
		_ = a.backend.SessionResize(id, h, w)
		if resp, err := a.backend.Snapshot(id, 0); err == nil && resp.Frame != nil {
			a.frame = resp.Frame
		}
	}
	a.RefreshCatalogs()
}

func (a *App) jumpNextBlocked() {
	var blocked []string
	for _, s := range a.sessions {
		if s.Status == protocol.StatusBlocked {
			blocked = append(blocked, s.ID)
		}
	}
	if len(blocked) == 0 {
		a.statusBanner = "No blocked sessions needing attention"
		return
	}
	nextID := blocked[0]
	for i, id := range blocked {
		if id == a.focusSessionID && i+1 < len(blocked) {
			nextID = blocked[i+1]
			break
		}
	}
	a.focusSession(nextID)
	a.mode = ModeTerminal
	a.statusBanner = fmt.Sprintf("Jumped to blocked session %s", nextID)
}

func (a *App) sidebarFooterStart() int {
	bottomStart := a.rows - 10
	if bottomStart < 4 {
		bottomStart = 4
	}
	return bottomStart
}

func (a *App) rebuildSidebarRows() {
	var rows []sidebarRow
	bottomStart := a.sidebarFooterStart()
	y := 3 // rows 0..1 sidebar header & telemetry + row 2 hairline separator
	for _, p := range a.projects {
		if y >= bottomStart-1 {
			break
		}
		rows = append(rows, sidebarRow{kind: rowProject, projectID: p.ID, y: y})
		y++
		if !p.Collapsed {
			for _, s := range a.sessions {
				if y >= bottomStart-1 {
					break
				}
				if s.ProjectID == p.ID {
					rows = append(rows, sidebarRow{kind: rowSession, projectID: p.ID, sessionID: s.ID, y: y})
					y++
				}
			}
		}
	}
	// Ungrouped sessions (if any).
	for _, s := range a.sessions {
		if y >= bottomStart-1 {
			break
		}
		hasProj := false
		for _, p := range a.projects {
			if p.ID == s.ProjectID {
				hasProj = true
				break
			}
		}
		if !hasProj {
			rows = append(rows, sidebarRow{kind: rowSession, projectID: s.ProjectID, sessionID: s.ID, y: y})
			y++
		}
	}

	// Reserve bottom Action Dock shortcuts in sidebar.
	rows = append(rows,
		sidebarRow{kind: rowShortcutPalette, y: bottomStart},
		sidebarRow{kind: rowShortcutImport, y: bottomStart + 1},
		sidebarRow{kind: rowShortcutTeammates, y: bottomStart + 2},
		sidebarRow{kind: rowShortcutOrganizer, y: bottomStart + 5},
	)
	if bottomStart+8 < a.rows-1 {
		rows = append(rows, sidebarRow{kind: rowShortcutTheme, y: bottomStart + 8})
	}
	a.sidebarRows = rows
	if a.sidebarCursor >= len(a.sidebarRows) {
		a.sidebarCursor = maxInt(0, len(a.sidebarRows)-1)
	}
}

// HandleInput processes one decoded keyboard or mouse event.
func (a *App) HandleInput(ev InputEvent) (quit bool, resizeNeeded bool) {
	if ev.IsMouse {
		return a.handleMouse(ev), false
	}

	if ev.Key == KeyPasteStart {
		a.inPaste = true
		a.pasteBuf.Reset()
		return false, false
	}
	if ev.Key == KeyPasteEnd {
		a.inPaste = false
		txt := a.pasteBuf.String()
		a.pasteBuf.Reset()
		a.selActive = false
		a.pasteText(txt)
		return false, false
	}
	if a.inPaste {
		switch {
		case ev.Key == KeyEnter:
			a.pasteBuf.WriteByte('\n')
		case ev.Key == KeyTab:
			a.pasteBuf.WriteByte('\t')
		case len(ev.Raw) > 0:
			a.pasteBuf.Write(ev.Raw)
		case ev.Rune != 0:
			a.pasteBuf.WriteRune(ev.Rune)
		}
		return false, false
	}
	if ev.Key == KeyPaste {
		a.selActive = false
		a.pasteText(ev.Paste)
		return false, false
	}

	a.selActive = false

	if a.prefixArmed {
		a.prefixArmed = false
		return a.handlePrefixKey(ev)
	}

	switch a.mode {
	case ModeTerminal:
		if isPrefixTrigger(ev, a.prefixKey) {
			a.prefixArmed = true
			return false, false
		}
		if a.focusSessionID == "" {
			if ev.Key == KeyCtrl && ev.Ctrl == 0x03 {
				return true, false
			}
			if ev.Key == KeyRune {
				if quit, resize, handled := a.handleDirectCommand(ev.Rune); handled {
					return quit, resize
				}
			}
		} else {
			if ev.Key == KeyShiftPgUp {
				a.scrollBy(10)
				return false, false
			}
			if ev.Key == KeyShiftPgDn {
				a.scrollBy(-10)
				return false, false
			}
		}
		a.sendKeyToFocused(ev)
	case ModeSidebar:
		if isPrefixTrigger(ev, a.prefixKey) {
			a.prefixArmed = true
			return false, false
		}
		return a.handleSidebarKey(ev)
	case ModeScrollback:
		if isPrefixTrigger(ev, a.prefixKey) {
			a.prefixArmed = true
			return false, false
		}
		a.handleScrollbackKey(ev)
	case ModeTeammates:
		a.handleTeammatesKey(ev)
	case ModeOrganizer:
		a.handleOrganizerKey(ev)
	case ModeModalProject, ModeModalSpawn, ModeModalRename, ModeModalNewTeammate, ModeModalNewSkill:
		a.handleModalKey(ev)
	case ModeModalAssignSkill:
		a.handleAssignSkillKey(ev)
	case ModeImport:
		a.handleImportKey(ev)
	case ModePalette:
		return a.handlePaletteKey(ev)
	case ModeHelp:
		if ev.Key == KeyEsc || ev.Key == KeyEnter || (ev.Key == KeyRune && (ev.Rune == 'q' || ev.Rune == '?')) {
			a.mode = ModeTerminal
		}
	}
	return false, false
}

func isPrefixTrigger(ev InputEvent, prefixKey byte) bool {
	return ev.Key == KeyCtrl && (ev.Ctrl == prefixKey || ev.Ctrl == 0x00)
}

func (a *App) handlePrefixKey(ev InputEvent) (bool, bool) {
	if ev.Key == KeyCtrl && ev.Ctrl == a.prefixKey {
		a.sendRawToFocused([]byte{a.prefixKey})
		return false, false
	}
	var cmdRune rune
	switch ev.Key {
	case KeyRune:
		cmdRune = unicode.ToLower(ev.Rune)
	case KeyTab:
		cmdRune = 'i'
	case KeyCtrl:
		if ev.Ctrl >= 1 && ev.Ctrl <= 26 {
			cmdRune = rune('a' + ev.Ctrl - 1)
		}
	default:
		return false, false
	}
	if quit, resize, handled := a.handleDirectCommand(cmdRune); handled {
		return quit, resize
	}
	switch cmdRune {
	case 'z':
		a.sidebarCollapsed = !a.sidebarCollapsed
		a.resizeFocusedSession()
		return false, true
	case '>':
		a.adjustSidebarWidth(4)
		return false, true
	case '<':
		a.adjustSidebarWidth(-4)
		return false, true
	case '[':
		if a.focusSessionID != "" {
			a.mode = ModeScrollback
		}
	case 'm':
		a.mouseEnabled = !a.mouseEnabled
		if a.mouseEnabled {
			a.pendingControl = append(a.pendingControl, []byte("\x1b[?1002h\x1b[?1006h"))
			a.statusBanner = "Mouse ON — drag in pane to highlight & copy, wheel to scroll"
		} else {
			a.selActive = false
			a.selDragging = false
			a.pendingControl = append(a.pendingControl, []byte("\x1b[?1002l\x1b[?1000l\x1b[?1006l"))
			a.statusBanner = "Mouse OFF — native terminal select/Cmd-C enabled (Ctrl-B m to restore)"
		}
	case 'y':
		if a.selActive {
			if txt := a.extractSelectedPaneText(); txt != "" {
				a.copyText(txt)
			}
		} else {
			_, _, tw, th := a.TerminalRect()
			if tw > 0 && th > 0 {
				if txt := strings.TrimRight(a.extractPaneRange(0, 0, tw-1, th-1), "\n"); txt != "" {
					a.copyText(txt)
				}
			}
		}
	case 'v':
		if txt, err := clipboardRead(); err == nil && txt != "" {
			a.pasteText(txt)
		} else {
			a.statusBanner = "Clipboard empty or unavailable"
		}
	}
	return false, false
}

// DrainPendingControl returns and clears terminal control sequences queued by the app (e.g. OSC 52, mouse mode).
func (a *App) DrainPendingControl() [][]byte {
	if len(a.pendingControl) == 0 {
		return nil
	}
	out := a.pendingControl
	a.pendingControl = nil
	return out
}

func (a *App) copyText(text string) {
	if text == "" {
		return
	}
	err := clipboardWrite(text)
	a.pendingControl = append(a.pendingControl, osc52Sequence(text))
	if err != nil {
		a.statusBanner = fmt.Sprintf("Copied %d chars via OSC52 (%v)", len([]rune(text)), err)
	} else {
		a.statusBanner = fmt.Sprintf("Copied %d chars to clipboard", len([]rune(text)))
	}
}

func (a *App) pasteText(text string) {
	if text == "" {
		return
	}
	switch a.mode {
	case ModeTerminal:
		if a.focusSessionID == "" {
			return
		}
		if a.scrollOffset > 0 {
			a.scrollBy(-a.scrollOffset)
		}
		if a.frame != nil && a.frame.BracketedPaste {
			a.sendRawToFocused([]byte("\x1b[200~" + text + "\x1b[201~"))
		} else {
			a.sendRawToFocused([]byte(text))
		}
	case ModeModalProject, ModeModalSpawn, ModeModalRename, ModeModalNewTeammate, ModeModalNewSkill:
		if a.formFocus >= 0 && a.formFocus < len(a.formFields) && len(a.formFields[a.formFocus].choices) == 0 {
			clean := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", " "), "\n", " ")
			a.formFields[a.formFocus].value += clean
		}
	case ModeImport:
		if a.importSearching {
			clean := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", " "), "\n", " ")
			a.importQuery += clean
			a.importCursor = 0
		}
	case ModePalette:
		clean := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", " "), "\n", " ")
		a.paletteQuery += clean
		a.paletteCursor = 0
	}
}

func (a *App) handleDirectCommand(r rune) (bool, bool, bool) {
	switch unicode.ToLower(r) {
	case '!':
		a.jumpNextBlocked()
		return false, false, true
	case 's':
		if a.mode == ModeSidebar {
			a.mode = ModeTerminal
		} else {
			a.sidebarCollapsed = false
			a.mode = ModeSidebar
		}
		return false, false, true
	case 'p':
		a.openProjectModal()
		return false, false, true
	case 'n':
		a.openSpawnModal()
		return false, false, true
	case 't':
		a.RefreshCatalogs()
		a.mode = ModeTeammates
		return false, false, true
	case 'o':
		a.RefreshCatalogs()
		a.mode = ModeOrganizer
		return false, false, true
	case 'i':
		a.openImportModal(false)
		return false, false, true
	case '/':
		a.openImportModal(true)
		return false, false, true
	case 'r':
		if sess := a.focusedSession(); sess != nil {
			_, _, w, h := a.TerminalRect()
			if updated, err := a.backend.SessionRestart(sess.ID, h, w); err == nil {
				a.statusBanner = "Respawned " + updated.Label
				_ = a.RefreshState()
			} else {
				a.statusBanner = "Respawn error: " + err.Error()
			}
		}
		return false, false, true
	case 'x':
		if a.focusSessionID != "" {
			id := a.focusSessionID
			if err := a.backend.SessionKill(id); err == nil {
				a.statusBanner = "Killed session " + id
				_ = a.RefreshState()
			} else {
				a.statusBanner = "Kill error: " + err.Error()
			}
		}
		return false, false, true
	case 'd', 'q':
		return true, false, true
	case ',':
		a.openRenameModal(a.selectedOrFocusedSessionID())
		return false, false, true
	case 'k':
		a.openPalette()
		return false, false, true
	case 'c':
		a.cycleTheme()
		return false, false, true
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		a.jumpToSessionIndex(int(r - '0'))
		return false, false, true
	case '?':
		if a.mode == ModeHelp {
			a.mode = ModeTerminal
		} else {
			a.mode = ModeHelp
		}
		return false, false, true
	}
	return false, false, false
}

func (a *App) handleMouse(ev InputEvent) bool {
	if ev.MouseAct == MouseWheelUp || ev.MouseAct == MouseWheelDown {
		a.selActive = false
	}

	tx, ty, tw, th := a.TerminalRect()
	sw := 0
	if !a.sidebarCollapsed && a.cols >= 60 {
		sw = tx - 1
	}

	if a.resizingSidebar {
		switch ev.MouseAct {
		case MouseDrag:
			maxW := minInt(64, maxInt(16, a.cols-24))
			w := clampInt(ev.MouseX, 16, maxW)
			if w != a.sidebarWidth {
				a.sidebarWidth = w
				a.resizeFocusedSession()
			}
			return false
		case MouseRelease:
			a.resizingSidebar = false
			a.resizeFocusedSession()
			if a.backend != nil {
				if persisted, err := a.backend.SetSidebarWidth(a.sidebarWidth); err == nil && persisted >= 16 {
					a.sidebarWidth = persisted
				}
			}
			a.statusBanner = fmt.Sprintf("Sidebar width: %d cols", a.sidebarWidth)
			return false
		}
	}

	if a.dragSessionID != "" {
		switch ev.MouseAct {
		case MouseDrag:
			if ev.MouseY != a.dragStartY {
				a.dragMoved = true
			}
			for _, row := range a.sidebarRows {
				if row.y == ev.MouseY && (row.kind == rowProject || row.kind == rowSession) {
					a.dragTargetProj = row.projectID
					break
				}
			}
			return false
		case MouseRelease:
			sid, moved, target := a.dragSessionID, a.dragMoved, a.dragTargetProj
			a.dragSessionID = ""
			a.dragStartY = 0
			a.dragTargetProj = ""
			a.dragMoved = false

			curProj := ""
			for _, s := range a.sessions {
				if s.ID == sid {
					curProj = s.ProjectID
					break
				}
			}
			if moved && target != "" && target != curProj && a.backend != nil {
				updated, err := a.backend.SessionUpdate(sid, "", target)
				if err == nil {
					_ = a.RefreshState()
					a.focusSession(sid)
					a.mode = ModeTerminal
					a.statusBanner = fmt.Sprintf("Moved %s -> %s", updated.Label, updated.ProjectID)
				} else {
					a.statusBanner = "Move error: " + err.Error()
				}
			} else {
				a.focusSession(sid)
				a.mode = ModeTerminal
			}
			return false
		}
	}

	if sw > 0 && ev.MouseAct == MousePress && (ev.MouseButton&3) == 0 && ev.MouseX == sw && ev.MouseY < a.rows-1 {
		a.resizingSidebar = true
		return false
	}

	if !a.selDragging && sw > 0 && ev.MouseX < sw && ev.MouseAct == MousePress && ev.MouseButton == 0 {
		for idx, row := range a.sidebarRows {
			if row.y == ev.MouseY {
				a.sidebarCursor = idx
				if row.kind == rowSession {
					a.dragSessionID = row.sessionID
					a.dragStartY = ev.MouseY
					a.dragTargetProj = row.projectID
					a.dragMoved = false
					return false
				}
				a.activateSidebarRow(row)
				return false
			}
		}
		bottomStart := a.sidebarFooterStart()
		if ev.MouseY >= bottomStart+8 && ev.MouseY < a.rows-1 {
			a.cycleTheme()
			return false
		}
		if ev.MouseY >= bottomStart+5 {
			a.RefreshCatalogs()
			a.mode = ModeOrganizer
			return false
		}
		if ev.MouseY >= bottomStart+2 {
			a.RefreshCatalogs()
			a.mode = ModeTeammates
			return false
		}
		if ev.MouseY >= bottomStart+1 {
			a.openImportModal(false)
			return false
		}
		if ev.MouseY >= bottomStart {
			a.openPalette()
			return false
		}
		return false
	}

	if !a.selDragging && a.mode == ModeTerminal && a.scrollOffset == 0 && a.focusSessionID != "" && a.frame != nil && a.frame.MouseMode != 0 &&
		ev.MouseX >= tx && ev.MouseX < tx+tw && ev.MouseY >= ty && ev.MouseY < ty+th {
		a.sendMouseToFocused(ev, tx, ty)
		return false
	}

	if ev.MouseAct == MouseWheelUp && a.focusSessionID != "" {
		a.scrollBy(3)
		return false
	}
	if ev.MouseAct == MouseWheelDown && a.focusSessionID != "" {
		a.scrollBy(-3)
		return false
	}

	if a.focusSessionID != "" && (a.mode == ModeTerminal || a.mode == ModeScrollback) {
		switch ev.MouseAct {
		case MousePress:
			if (ev.MouseButton&3) == 0 && ev.MouseX >= tx && ev.MouseX < tx+tw && ev.MouseY >= ty && ev.MouseY < ty+th {
				a.selDragging = true
				a.selActive = false
				a.selStartX = ev.MouseX - tx
				a.selStartY = ev.MouseY - ty
				a.selEndX = a.selStartX
				a.selEndY = a.selStartY
				return false
			}
		case MouseDrag:
			if a.selDragging && tw > 0 && th > 0 {
				px := clampInt(ev.MouseX-tx, 0, tw-1)
				py := clampInt(ev.MouseY-ty, 0, th-1)
				a.selEndX = px
				a.selEndY = py
				a.selActive = px != a.selStartX || py != a.selStartY
				return false
			}
		case MouseRelease:
			if a.selDragging {
				a.selDragging = false
				if a.selActive {
					if txt := a.extractSelectedPaneText(); txt != "" {
						a.copyText(txt)
					}
				}
				return false
			}
		}
	}

	if ev.MouseAct == MousePress && ev.MouseX >= a.sidebarWidth && a.mode == ModeSidebar {
		a.mode = ModeTerminal
	}
	return false
}

func (a *App) normalizedSelection(tw, th int) (sx, sy, ex, ey int) {
	if tw <= 0 || th <= 0 {
		return 0, 0, -1, -1
	}
	sx = clampInt(a.selStartX, 0, tw-1)
	sy = clampInt(a.selStartY, 0, th-1)
	ex = clampInt(a.selEndX, 0, tw-1)
	ey = clampInt(a.selEndY, 0, th-1)
	if sy > ey || (sy == ey && sx > ex) {
		sx, ex = ex, sx
		sy, ey = ey, sy
	}
	return sx, sy, ex, ey
}

func (a *App) visiblePaneLines(tw, th int) [][]rune {
	if tw <= 0 || th <= 0 {
		return nil
	}
	lines := make([][]rune, th)
	for r := 0; r < th; r++ {
		row := make([]rune, tw)
		for col := range row {
			row[col] = ' '
		}
		lines[r] = row
	}

	liveSB := 0
	if a.frame != nil {
		liveSB = a.frame.ScrollbackLen
	}
	extra := a.extraHistoryLines()
	if a.scrollOffset > liveSB && len(extra) > 0 {
		extraScroll := a.scrollOffset - liveSB
		start := len(extra) - extraScroll
		for r := 0; r < th; r++ {
			vIdx := start + r
			if vIdx >= 0 && vIdx < len(extra) {
				col := 0
				for _, ch := range extra[vIdx].Text {
					if col >= tw {
						break
					}
					lines[r][col] = ch
					col++
				}
				continue
			}
			fr := vIdx - len(extra)
			if a.frame != nil && fr >= 0 && fr < len(a.frame.Cells) {
				copyFrameCellsToRunes(lines[r], a.frame.Cells[fr])
			}
		}
		return lines
	}

	if a.frame != nil {
		maxR := th
		if len(a.frame.Cells) < maxR {
			maxR = len(a.frame.Cells)
		}
		for r := 0; r < maxR; r++ {
			copyFrameCellsToRunes(lines[r], a.frame.Cells[r])
		}
	}
	return lines
}

func copyFrameCellsToRunes(dst []rune, src []vt.Cell) {
	limit := len(dst)
	if len(src) < limit {
		limit = len(src)
	}
	for col := 0; col < limit; col++ {
		if src[col].Width == 0 {
			continue
		}
		if src[col].Rune != 0 {
			dst[col] = src[col].Rune
		}
	}
}

func (a *App) extractSelectedPaneText() string {
	_, _, tw, th := a.TerminalRect()
	if tw <= 0 || th <= 0 || !a.selActive {
		return ""
	}
	sx, sy, ex, ey := a.normalizedSelection(tw, th)
	return a.extractPaneRange(sx, sy, ex, ey)
}

func (a *App) extractPaneRange(sx, sy, ex, ey int) string {
	_, _, tw, th := a.TerminalRect()
	lines := a.visiblePaneLines(tw, th)
	if len(lines) == 0 {
		return ""
	}
	var out []string
	for r := sy; r <= ey && r < len(lines); r++ {
		if r < 0 {
			continue
		}
		row := lines[r]
		cStart := 0
		if r == sy {
			cStart = clampInt(sx, 0, len(row))
		}
		cEnd := len(row) - 1
		if r == ey {
			cEnd = clampInt(ex, -1, len(row)-1)
		}
		if cStart > cEnd || cStart >= len(row) {
			out = append(out, "")
			continue
		}
		segment := string(row[cStart : cEnd+1])
		out = append(out, strings.TrimRight(segment, " "))
	}
	return strings.Join(out, "\n")
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (a *App) handleSidebarKey(ev InputEvent) (bool, bool) {
	switch ev.Key {
	case KeyTab, KeyEsc:
		a.mode = ModeTerminal
	case KeyUp:
		if a.sidebarCursor > 0 {
			a.sidebarCursor--
		}
	case KeyDown:
		if a.sidebarCursor+1 < len(a.sidebarRows) {
			a.sidebarCursor++
		}
	case KeyEnter:
		if a.sidebarCursor >= 0 && a.sidebarCursor < len(a.sidebarRows) {
			a.activateSidebarRow(a.sidebarRows[a.sidebarCursor])
		}
	case KeyRune:
		switch ev.Rune {
		case 'k', 'K':
			if a.sidebarCursor > 0 {
				a.sidebarCursor--
			}
		case 'j', 'J':
			if a.sidebarCursor+1 < len(a.sidebarRows) {
				a.sidebarCursor++
			}
		case ' ':
			if a.sidebarCursor >= 0 && a.sidebarCursor < len(a.sidebarRows) {
				a.activateSidebarRow(a.sidebarRows[a.sidebarCursor])
			}
		case 'z', 'Z':
			a.sidebarCollapsed = !a.sidebarCollapsed
			a.resizeFocusedSession()
			return false, true
		case 'e', 'E':
			a.openRenameModal(a.selectedOrFocusedSessionID())
		case ':':
			a.openPalette()
		case '>':
			a.adjustSidebarWidth(4)
			return false, true
		case '<':
			a.adjustSidebarWidth(-4)
			return false, true
		default:
			if quit, resize, handled := a.handleDirectCommand(ev.Rune); handled {
				return quit, resize
			}
		}
	}
	return false, false
}

func (a *App) activateSidebarRow(row sidebarRow) {
	switch row.kind {
	case rowProject:
		a.activeProject = row.projectID
		if a.backend != nil {
			if resp, err := a.backend.ProjectToggle(row.projectID, false, true); err == nil {
				a.projects = resp.Projects
				a.rebuildSidebarRows()
			}
		}
		a.RefreshCatalogs()
	case rowSession:
		a.focusSession(row.sessionID)
		a.mode = ModeTerminal
	case rowShortcutPalette:
		a.openPalette()
	case rowShortcutImport:
		a.openImportModal(false)
	case rowShortcutTeammates:
		a.RefreshCatalogs()
		a.mode = ModeTeammates
	case rowShortcutOrganizer:
		a.RefreshCatalogs()
		a.mode = ModeOrganizer
	case rowShortcutTheme:
		a.cycleTheme()
	}
}

func (a *App) handleScrollbackKey(ev InputEvent) {
	switch ev.Key {
	case KeyEsc:
		a.scrollBy(-a.scrollOffset)
		a.mode = ModeTerminal
	case KeyUp:
		a.scrollBy(1)
	case KeyDown:
		a.scrollBy(-1)
	case KeyPgUp:
		a.scrollBy(10)
	case KeyPgDn:
		a.scrollBy(-10)
	case KeyRune:
		switch ev.Rune {
		case 'q':
			a.scrollBy(-a.scrollOffset)
			a.mode = ModeTerminal
		case 'k':
			a.scrollBy(1)
		case 'j':
			a.scrollBy(-1)
		case 'g':
			a.ensureTranscriptLoaded()
			a.scrollBy(a.totalScrollbackLen() - a.scrollOffset)
		case 'G':
			a.scrollBy(-a.scrollOffset)
		}
	}
}

func (a *App) extraHistoryLines() []adopt.TranscriptLine {
	if a.frame != nil && a.frame.TranscriptSeeded {
		return nil
	}
	return a.transcriptLines
}

func (a *App) totalScrollbackLen() int {
	liveSB := 0
	if a.frame != nil {
		liveSB = a.frame.ScrollbackLen
	}
	return liveSB + len(a.extraHistoryLines())
}

func (a *App) ensureTranscriptLoaded() {
	if a.frame != nil && a.frame.TranscriptSeeded {
		return
	}
	sess := a.focusedSession()
	if sess == nil || sess.ClaudeSessionID == "" {
		a.transcriptSessionID = ""
		a.transcriptLines = nil
		return
	}
	_, _, tw, _ := a.TerminalRect()
	if tw < 20 {
		tw = 80
	}
	path := adopt.FindTranscriptPath(a.homeDir, sess.CWD, sess.ClaudeSessionID)
	if path == "" {
		a.transcriptSessionID = ""
		a.transcriptLines = nil
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	mod := info.ModTime().UTC()
	if a.transcriptSessionID == sess.ClaudeSessionID && a.transcriptWidth == tw && a.transcriptModTime.Equal(mod) {
		return
	}
	lines, err := adopt.LoadTranscriptLines(path, tw, 2000)
	if err != nil {
		return
	}
	a.transcriptSessionID = sess.ClaudeSessionID
	a.transcriptWidth = tw
	a.transcriptModTime = mod
	a.transcriptLines = lines
}

func (a *App) scrollBy(delta int) {
	a.ensureTranscriptLoaded()
	next := a.scrollOffset + delta
	if next < 0 {
		next = 0
	}
	if maxSB := a.totalScrollbackLen(); next > maxSB {
		next = maxSB
	}
	a.scrollOffset = next
	liveSB := 0
	if a.frame != nil {
		liveSB = a.frame.ScrollbackLen
	}
	daemonScroll := next
	if daemonScroll > liveSB {
		daemonScroll = liveSB
	}
	if a.sub != nil {
		_ = a.sub.SetFocus(a.focusSessionID, daemonScroll)
	}
	if a.backend != nil && a.focusSessionID != "" {
		if resp, err := a.backend.Snapshot(a.focusSessionID, daemonScroll); err == nil && resp.Frame != nil {
			a.frame = resp.Frame
		}
	}
}

func (a *App) sendMouseToFocused(ev InputEvent, tx, ty int) {
	if a.focusSessionID == "" || a.backend == nil || a.frame == nil {
		return
	}
	x := ev.MouseX - tx + 1
	y := ev.MouseY - ty + 1
	if x < 1 {
		x = 1
	}
	if y < 1 {
		y = 1
	}
	if a.frame.SGRMouse {
		suffix := byte('M')
		if ev.MouseAct == MouseRelease {
			suffix = 'm'
		}
		a.sendRawToFocused([]byte(fmt.Sprintf("\x1b[<%d;%d;%d%c", ev.MouseButton, x, y, suffix)))
		return
	}
	if ev.MouseAct == MouseRelease {
		return
	}
	if x > 223 {
		x = 223
	}
	if y > 223 {
		y = 223
	}
	cb := ev.MouseButton + 32
	if cb > 255 {
		cb = 255
	}
	a.sendRawToFocused([]byte{0x1b, '[', 'M', byte(cb), byte(x + 32), byte(y + 32)})
}

func (a *App) handleTeammatesKey(ev InputEvent) {
	switch ev.Key {
	case KeyEsc:
		a.mode = ModeTerminal
	case KeyUp:
		if a.tmCursor > 0 {
			a.tmCursor--
		}
	case KeyDown:
		if a.tmCursor+1 < len(a.teammateList) {
			a.tmCursor++
		}
	case KeyEnter:
		if a.tmCursor >= 0 && a.tmCursor < len(a.teammateList) {
			tm := a.teammateList[a.tmCursor]
			projID := a.activeProject
			if projID == "" && len(a.projects) > 0 {
				projID = a.projects[0].ID
			}
			if projID == "" {
				a.statusBanner = "Create a project section first (Ctrl-B p)"
				return
			}
			_, _, w, h := a.TerminalRect()
			sess, err := a.backend.SessionSpawn(protocol.Request{
				ProjectID: projID,
				Teammate:  tm.Name,
				Harness:   tm.Harness,
				Label:     tm.Name,
				Rows:      h,
				Cols:      w,
			})
			if err != nil {
				a.statusBanner = "Spawn teammate failed: " + err.Error()
				return
			}
			_ = a.RefreshState()
			a.focusSession(sess.ID)
			a.mode = ModeTerminal
			a.statusBanner = "Launched teammate " + tm.Name
		}
	case KeyRune:
		switch ev.Rune {
		case 'q':
			a.mode = ModeTerminal
		case 'k':
			if a.tmCursor > 0 {
				a.tmCursor--
			}
		case 'j':
			if a.tmCursor+1 < len(a.teammateList) {
				a.tmCursor++
			}
		case 'c':
			a.openNewTeammateModal()
		case 'd':
			if a.tmCursor >= 0 && a.tmCursor < len(a.teammateList) {
				tm := a.teammateList[a.tmCursor]
				if err := teammates.Delete(tm.FilePath); err != nil {
					a.statusBanner = "Delete failed: " + err.Error()
				} else {
					a.statusBanner = "Deleted teammate " + tm.Name
					a.RefreshCatalogs()
				}
			}
		}
	}
}

func (a *App) filteredSkills() []organizer.SkillItem {
	if a.inventory == nil {
		return nil
	}
	var out []organizer.SkillItem
	for _, s := range a.inventory.Skills {
		if a.orgScope == "all" || s.Scope == a.orgScope {
			out = append(out, s)
		}
	}
	return out
}

func (a *App) filteredMCPs() []organizer.MCPItem {
	if a.inventory == nil {
		return nil
	}
	var out []organizer.MCPItem
	for _, m := range a.inventory.MCPServers {
		if a.orgScope == "all" || m.Scope == a.orgScope {
			out = append(out, m)
		}
	}
	return out
}

func (a *App) handleOrganizerKey(ev InputEvent) {
	switch ev.Key {
	case KeyEsc:
		a.mode = ModeTerminal
	case KeyTab:
		a.orgTab = (a.orgTab + 1) % 3
		a.orgCursor = 0
	case KeyUp:
		if a.orgCursor > 0 {
			a.orgCursor--
		}
	case KeyDown:
		maxLen := a.organizerRowCount()
		if a.orgCursor+1 < maxLen {
			a.orgCursor++
		}
	case KeyEnter:
		a.toggleSelectedOrganizerItem()
	case KeyRune:
		switch ev.Rune {
		case 'q':
			a.mode = ModeTerminal
		case '1':
			a.orgTab = 0
			a.orgCursor = 0
		case '2':
			a.orgTab = 1
			a.orgCursor = 0
		case '3':
			a.orgTab = 2
			a.orgCursor = 0
		case 'k':
			if a.orgCursor > 0 {
				a.orgCursor--
			}
		case 'j':
			if a.orgCursor+1 < a.organizerRowCount() {
				a.orgCursor++
			}
		case 'g':
			switch a.orgScope {
			case "all":
				a.orgScope = "project"
			case "project":
				a.orgScope = "global"
			default:
				a.orgScope = "all"
			}
			a.orgCursor = 0
		case ' ':
			a.toggleSelectedOrganizerItem()
		case 'c':
			if a.orgTab == 0 {
				a.openNewSkillModal()
			}
		case 'a':
			if a.orgTab == 0 {
				skills := a.filteredSkills()
				if a.orgCursor >= 0 && a.orgCursor < len(skills) && len(a.teammateList) > 0 {
					a.assignSkillSlug = skills[a.orgCursor].Slug
					a.assignCursor = 0
					a.mode = ModeModalAssignSkill
				}
			}
		case 'h':
			a.toggleGlobalHooks()
		case 'R':
			a.RefreshCatalogs()
			a.statusBanner = "Rescanned ~/.claude and project .claude/"
		}
	}
}

func (a *App) organizerRowCount() int {
	switch a.orgTab {
	case 0:
		return len(a.filteredSkills())
	case 1:
		return len(a.filteredMCPs())
	case 2:
		if a.inventory != nil {
			return len(a.inventory.Hooks)
		}
	}
	return 0
}

func (a *App) toggleSelectedOrganizerItem() {
	switch a.orgTab {
	case 0:
		skills := a.filteredSkills()
		if a.orgCursor < 0 || a.orgCursor >= len(skills) {
			return
		}
		updated, err := organizer.ToggleSkill(skills[a.orgCursor])
		if err != nil {
			a.statusBanner = "Toggle skill failed: " + err.Error()
			return
		}
		state := "disabled"
		if updated.Enabled {
			state = "enabled"
		}
		a.statusBanner = fmt.Sprintf("Skill %s %s", updated.Slug, state)
		a.RefreshCatalogs()
	case 1:
		mcps := a.filteredMCPs()
		if a.orgCursor < 0 || a.orgCursor >= len(mcps) {
			return
		}
		projDir := a.activeProjectDir()
		if projDir == "" {
			a.statusBanner = "Select a project section to toggle MCP tools"
			return
		}
		m := mcps[a.orgCursor]
		if err := organizer.ToggleMCP(projDir, m.Name, !m.Enabled); err != nil {
			a.statusBanner = "Toggle MCP failed: " + err.Error()
			return
		}
		a.statusBanner = fmt.Sprintf("Toggled MCP %s", m.Name)
		a.RefreshCatalogs()
	case 2:
		a.toggleGlobalHooks()
	}
}

func (a *App) toggleGlobalHooks() {
	if a.homeDir == "" {
		return
	}
	settingsPath := filepath.Join(a.homeDir, ".claude", "settings.json")
	if a.inventory != nil && a.inventory.MusterHooksGlobal {
		if err := organizer.UninstallHooks(settingsPath); err != nil {
			a.statusBanner = "Uninstall hooks failed: " + err.Error()
		} else {
			a.statusBanner = "Removed muster hooks from ~/.claude/settings.json"
		}
	} else {
		bin := "muster"
		if exe, err := os.Executable(); err == nil && exe != "" {
			bin = exe
		}
		if err := organizer.InstallHooks(settingsPath, bin); err != nil {
			a.statusBanner = "Install hooks failed: " + err.Error()
		} else {
			a.statusBanner = "Installed muster hooks in ~/.claude/settings.json"
		}
	}
	a.RefreshCatalogs()
}

func (a *App) handleAssignSkillKey(ev InputEvent) {
	switch ev.Key {
	case KeyEsc:
		a.mode = ModeOrganizer
	case KeyUp:
		if a.assignCursor > 0 {
			a.assignCursor--
		}
	case KeyDown:
		if a.assignCursor+1 < len(a.teammateList) {
			a.assignCursor++
		}
	case KeyEnter:
		if a.assignCursor >= 0 && a.assignCursor < len(a.teammateList) {
			tm := a.teammateList[a.assignCursor]
			has := slices.Contains(tm.Skills, a.assignSkillSlug)
			if err := organizer.AssignSkillToTeammate(tm.FilePath, a.assignSkillSlug, !has); err != nil {
				a.statusBanner = "Assign skill failed: " + err.Error()
			} else if has {
				a.statusBanner = fmt.Sprintf("Removed %s from %s", a.assignSkillSlug, tm.Name)
			} else {
				a.statusBanner = fmt.Sprintf("Assigned %s to %s", a.assignSkillSlug, tm.Name)
			}
			a.RefreshCatalogs()
		}
		a.mode = ModeOrganizer
	case KeyRune:
		switch ev.Rune {
		case 'q':
			a.mode = ModeOrganizer
		case 'k':
			if a.assignCursor > 0 {
				a.assignCursor--
			}
		case 'j':
			if a.assignCursor+1 < len(a.teammateList) {
				a.assignCursor++
			}
		}
	}
}

func (a *App) openProjectModal() {
	cwd, _ := os.Getwd()
	a.formFields = []formField{
		{label: "Name", value: ""},
		{label: "Directory", value: cwd},
		{label: "Harness", value: "claude", choices: a.harnessNames()},
	}
	a.formFocus = 0
	a.formErr = ""
	a.mode = ModeModalProject
}

func (a *App) openSpawnModal() {
	projNames := make([]string, 0, len(a.projects))
	for _, p := range a.projects {
		projNames = append(projNames, p.ID)
	}
	defaultProj := a.activeProject
	if defaultProj == "" && len(projNames) > 0 {
		defaultProj = projNames[0]
	}

	tmChoices := []string{"(none)"}
	for _, tm := range a.teammateList {
		tmChoices = append(tmChoices, tm.Name)
	}

	a.formFields = []formField{
		{label: "Project", value: defaultProj, choices: projNames},
		{label: "Teammate", value: "(none)", choices: tmChoices},
		{label: "Harness", value: "claude", choices: a.harnessNames()},
		{label: "Label", value: ""},
	}
	a.formFocus = 0
	a.formErr = ""
	a.mode = ModeModalSpawn
}

func (a *App) selectedOrFocusedSessionID() string {
	if a.mode == ModeSidebar && a.sidebarCursor >= 0 && a.sidebarCursor < len(a.sidebarRows) {
		row := a.sidebarRows[a.sidebarCursor]
		if row.kind == rowSession && row.sessionID != "" {
			return row.sessionID
		}
	}
	return a.focusSessionID
}

func (a *App) openRenameModal(sessionID string) {
	if sessionID == "" {
		a.statusBanner = "No session selected to rename"
		return
	}
	var target *protocol.SessionSummary
	for i := range a.sessions {
		if a.sessions[i].ID == sessionID {
			target = &a.sessions[i]
			break
		}
	}
	if target == nil {
		a.statusBanner = "No session selected to rename"
		return
	}
	projChoices := make([]string, 0, len(a.projects)+1)
	seenProj := false
	for _, p := range a.projects {
		projChoices = append(projChoices, p.ID)
		if p.ID == target.ProjectID {
			seenProj = true
		}
	}
	if target.ProjectID != "" && !seenProj {
		projChoices = append(projChoices, target.ProjectID)
	}
	a.renameSessionID = target.ID
	a.formFields = []formField{
		{label: "Label", value: target.Label},
		{label: "Project", value: target.ProjectID, choices: projChoices},
	}
	a.formFocus = 0
	a.formErr = ""
	a.mode = ModeModalRename
}

func (a *App) adjustSidebarWidth(delta int) {
	a.sidebarCollapsed = false
	maxW := minInt(64, maxInt(16, a.cols-24))
	next := clampInt(a.sidebarWidth+delta, 16, maxW)
	if next == a.sidebarWidth {
		return
	}
	a.sidebarWidth = next
	a.resizeFocusedSession()
	if a.backend != nil {
		if persisted, err := a.backend.SetSidebarWidth(next); err == nil && persisted >= 16 {
			a.sidebarWidth = persisted
		}
	}
	a.statusBanner = fmt.Sprintf("Sidebar width: %d cols", a.sidebarWidth)
}

func (a *App) openNewTeammateModal() {
	scope := "project"
	if a.activeProjectDir() == "" {
		scope = "global"
	}
	a.formFields = []formField{
		{label: "Name", value: ""},
		{label: "Scope", value: scope, choices: []string{"project", "global"}},
		{label: "Harness", value: "claude", choices: a.harnessNames()},
		{label: "Model", value: "sonnet"},
		{label: "Description", value: ""},
		{label: "Prompt", value: ""},
	}
	a.formFocus = 0
	a.formErr = ""
	a.mode = ModeModalNewTeammate
}

func (a *App) openNewSkillModal() {
	scope := "project"
	if a.activeProjectDir() == "" {
		scope = "global"
	}
	a.formFields = []formField{
		{label: "Name", value: ""},
		{label: "Scope", value: scope, choices: []string{"project", "global"}},
		{label: "Description", value: ""},
	}
	a.formFocus = 0
	a.formErr = ""
	a.mode = ModeModalNewSkill
}

func (a *App) harnessNames() []string {
	if len(a.harnesses) == 0 {
		return []string{"claude", "codex", "shell"}
	}
	names := make([]string, len(a.harnesses))
	for i, h := range a.harnesses {
		names[i] = h.Name
	}
	return names
}

func (a *App) handleModalKey(ev InputEvent) {
	if ev.Key == KeyCtrl && ev.Ctrl == 0x13 {
		a.submitModal()
		return
	}
	switch ev.Key {
	case KeyEsc:
		if a.mode == ModeModalNewTeammate {
			a.mode = ModeTeammates
		} else if a.mode == ModeModalNewSkill {
			a.mode = ModeOrganizer
		} else {
			a.mode = ModeTerminal
		}
		return
	case KeyTab, KeyDown:
		if len(a.formFields) > 0 {
			a.formFocus = (a.formFocus + 1) % len(a.formFields)
		}
		return
	case KeyShiftTab, KeyUp:
		if len(a.formFields) > 0 {
			a.formFocus = (a.formFocus - 1 + len(a.formFields)) % len(a.formFields)
		}
		return
	case KeyLeft, KeyRight:
		f := &a.formFields[a.formFocus]
		if len(f.choices) > 0 {
			idx := slices.Index(f.choices, f.value)
			if idx < 0 {
				idx = 0
			}
			if ev.Key == KeyRight {
				idx = (idx + 1) % len(f.choices)
			} else {
				idx = (idx - 1 + len(f.choices)) % len(f.choices)
			}
			f.value = f.choices[idx]
		}
		return
	case KeyBackspace:
		f := &a.formFields[a.formFocus]
		if len(f.choices) == 0 && len(f.value) > 0 {
			runes := []rune(f.value)
			f.value = string(runes[:len(runes)-1])
		}
		return
	case KeyEnter:
		if a.formFocus+1 < len(a.formFields) && len(a.formFields[a.formFocus].choices) == 0 && a.formFields[a.formFocus].value == "" {
			a.formFocus++
			return
		}
		a.submitModal()
		return
	case KeyRune:
		f := &a.formFields[a.formFocus]
		if len(f.choices) > 0 {
			if ev.Rune == ' ' {
				idx := (slices.Index(f.choices, f.value) + 1) % len(f.choices)
				f.value = f.choices[idx]
			}
			return
		}
		f.value += string(ev.Rune)
	}
}

func (a *App) submitModal() {
	switch a.mode {
	case ModeModalProject:
		resp, err := a.backend.ProjectAdd(a.formFields[0].value, a.formFields[1].value, a.formFields[2].value)
		if err != nil {
			a.formErr = err.Error()
			return
		}
		a.applyState(resp.Projects, a.sessions, resp.ActiveProject)
		a.RefreshCatalogs()
		a.mode = ModeTerminal
		a.statusBanner = "Added project " + a.formFields[0].value
	case ModeModalSpawn:
		projID := a.formFields[0].value
		if projID == "" {
			a.formErr = "create a project first (Ctrl-B p)"
			return
		}
		tm := a.formFields[1].value
		if tm == "(none)" {
			tm = ""
		}
		_, _, w, h := a.TerminalRect()
		sess, err := a.backend.SessionSpawn(protocol.Request{
			ProjectID: projID,
			Teammate:  tm,
			Harness:   a.formFields[2].value,
			Label:     a.formFields[3].value,
			Rows:      h,
			Cols:      w,
		})
		if err != nil {
			a.formErr = err.Error()
			return
		}
		_ = a.RefreshState()
		a.focusSession(sess.ID)
		a.mode = ModeTerminal
		a.statusBanner = "Started session " + sess.Label
	case ModeModalRename:
		newLabel := strings.TrimSpace(a.formFields[0].value)
		newProj := a.formFields[1].value
		if newLabel == "" {
			a.formErr = "label cannot be empty"
			return
		}
		if a.backend == nil {
			return
		}
		updated, err := a.backend.SessionUpdate(a.renameSessionID, newLabel, newProj)
		if err != nil {
			a.formErr = err.Error()
			return
		}
		if updated.ProjectID != "" {
			a.activeProject = updated.ProjectID
		}
		_ = a.RefreshState()
		a.mode = ModeTerminal
		a.statusBanner = fmt.Sprintf("Updated session -> %s/%s", updated.ProjectID, updated.Label)
	case ModeModalNewTeammate:
		_, err := teammates.Save(a.homeDir, a.activeProjectDir(), teammates.Teammate{
			Name:        a.formFields[0].value,
			Scope:       a.formFields[1].value,
			Harness:     a.formFields[2].value,
			Model:       a.formFields[3].value,
			Description: a.formFields[4].value,
			PromptBody:  a.formFields[5].value,
		})
		if err != nil {
			a.formErr = err.Error()
			return
		}
		a.RefreshCatalogs()
		a.mode = ModeTeammates
		a.statusBanner = "Saved teammate " + a.formFields[0].value
	case ModeModalNewSkill:
		_, err := organizer.CreateSkill(a.homeDir, a.activeProjectDir(), a.formFields[1].value, a.formFields[0].value, a.formFields[2].value)
		if err != nil {
			a.formErr = err.Error()
			return
		}
		a.RefreshCatalogs()
		a.mode = ModeOrganizer
		a.statusBanner = "Created skill " + a.formFields[0].value
	}
}

func (a *App) sendKeyToFocused(ev InputEvent) {
	if a.focusSessionID == "" || a.backend == nil {
		return
	}
	if a.scrollOffset > 0 {
		a.scrollBy(-a.scrollOffset)
	}
	appCursor := a.frame != nil && a.frame.AppCursorKeys
	var out []byte
	switch ev.Key {
	case KeyEnter:
		out = []byte{'\r'}
	case KeyTab:
		out = []byte{'\t'}
	case KeyBackspace:
		out = []byte{0x7f}
	case KeyEsc:
		out = []byte{0x1b}
	case KeyUp:
		if appCursor {
			out = []byte("\x1bOA")
		} else {
			out = []byte("\x1b[A")
		}
	case KeyDown:
		if appCursor {
			out = []byte("\x1bOB")
		} else {
			out = []byte("\x1b[B")
		}
	case KeyRight:
		if appCursor {
			out = []byte("\x1bOC")
		} else {
			out = []byte("\x1b[C")
		}
	case KeyLeft:
		if appCursor {
			out = []byte("\x1bOD")
		} else {
			out = []byte("\x1b[D")
		}
	default:
		out = ev.Raw
	}
	if len(out) > 0 {
		_ = a.backend.SessionInput(a.focusSessionID, out)
	}
}

func (a *App) sendRawToFocused(b []byte) {
	if a.focusSessionID != "" && a.backend != nil {
		_ = a.backend.SessionInput(a.focusSessionID, b)
	}
}

func (a *App) resizeFocusedSession() {
	if a.focusSessionID == "" || a.backend == nil {
		return
	}
	_, _, w, h := a.TerminalRect()
	_ = a.backend.SessionResize(a.focusSessionID, h, w)
}

// Run attaches to the daemon at sockPath and runs the interactive terminal UI until quit/signal.
func Run(ctx context.Context, sockPath, configDir string) error {
	client, err := daemon.EnsureDaemon(sockPath, configDir)
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()

	homeDir, _ := os.UserHomeDir()
	app := NewApp(&DaemonBackend{Client: client}, homeDir, configDir)

	rows, cols, err := pty.GetSize(os.Stdin.Fd())
	if err == nil && rows > 0 && cols > 0 {
		app.SetSize(rows, cols)
	}
	if err := app.RefreshState(); err != nil {
		return err
	}

	sub, evCh, err := daemon.Subscribe(sockPath, app.focusSessionID, 0)
	if err != nil {
		return err
	}
	app.sub = sub
	defer func() { _ = sub.Close() }()

	rawState, err := pty.MakeRaw(os.Stdin.Fd())
	if err != nil {
		return err
	}
	// Enter alt screen, hide cursor until flush, enable button-event SGR mouse & bracketed paste.
	_, _ = os.Stdout.WriteString("\x1b[?1049h\x1b[?1002h\x1b[?1006h\x1b[?2004h\x1b[?25l")
	defer func() {
		_, _ = os.Stdout.WriteString("\x1b[?2004l\x1b[?1006l\x1b[?1002l\x1b[?1000l\x1b[?1049l\x1b[?25h\x1b[0m")
		_ = pty.Restore(os.Stdin.Fd(), rawState)
	}()

	sigWinch := make(chan os.Signal, 4)
	signal.Notify(sigWinch, syscall.SIGWINCH)
	defer signal.Stop(sigWinch)

	sigTerm := make(chan os.Signal, 2)
	signal.Notify(sigTerm, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigTerm)

	stdinCh := make(chan []byte, 16)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, rerr := os.Stdin.Read(buf)
			if n > 0 {
				cp := append([]byte(nil), buf[:n]...)
				stdinCh <- cp
			}
			if rerr != nil {
				close(stdinCh)
				return
			}
		}
	}()

	app.resizeFocusedSession()
	canvas := NewCanvas(app.rows, app.cols)
	canvas.SetTrueColor(SupportsTrueColor())
	app.Render(canvas)
	_ = canvas.Flush(os.Stdout)

	var pending []byte
	flushTimer := time.NewTimer(25 * time.Millisecond)
	flushTimer.Stop()
	defer flushTimer.Stop()

	animTicker := time.NewTicker(120 * time.Millisecond)
	defer animTicker.Stop()

	flushControl := func() {
		for _, seq := range app.DrainPendingControl() {
			_, _ = os.Stdout.Write(seq)
		}
	}

	redraw := func() {
		flushControl()
		canvas.Resize(app.rows, app.cols)
		app.Render(canvas)
		_ = canvas.Flush(os.Stdout)
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-sigTerm:
			return nil
		case <-sigWinch:
			if r, c, gerr := pty.GetSize(os.Stdin.Fd()); gerr == nil && r > 0 && c > 0 {
				app.SetSize(r, c)
				app.rebuildSidebarRows()
				app.resizeFocusedSession()
				redraw()
			}
		case ev, ok := <-evCh:
			if !ok {
				return nil
			}
			switch ev.Type {
			case "state":
				app.applyState(ev.Projects, ev.Sessions, ev.ActiveProject)
			case "frame":
				if ev.SessionID == app.focusSessionID && ev.Frame != nil {
					app.frame = ev.Frame
				}
			}
			redraw()
		case chunk, ok := <-stdinCh:
			if !ok {
				return nil
			}
			pending = append(pending, chunk...)
			events, consumed := ParseInput(pending, false)
			pending = append([]byte(nil), pending[consumed:]...)
			for _, ie := range events {
				quit, resized := app.HandleInput(ie)
				if resized {
					app.resizeFocusedSession()
				}
				if quit {
					return nil
				}
			}
			if len(pending) > 0 {
				waitDur := 25 * time.Millisecond
				if bytes.HasPrefix(pending, []byte("\x1b[200~")) {
					waitDur = 250 * time.Millisecond
				}
				flushTimer.Reset(waitDur)
			} else {
				flushTimer.Stop()
			}
			redraw()
		case <-flushTimer.C:
			if len(pending) > 0 {
				events, consumed := ParseInput(pending, true)
				pending = append([]byte(nil), pending[consumed:]...)
				for _, ie := range events {
					quit, resized := app.HandleInput(ie)
					if resized {
						app.resizeFocusedSession()
					}
					if quit {
						return nil
					}
				}
				redraw()
			}
		case <-animTicker.C:
			if app.hasWorkingSession() {
				app.animTick++
				redraw()
			}
		}
	}
}

type searchEntryKind uint8

const (
	entryMuster searchEntryKind = iota
	entryLive
	entryPast
)

type searchEntry struct {
	kind   searchEntryKind
	muster protocol.SessionSummary
	cand   adopt.Candidate
}

func (a *App) openImportModal(searching bool) {
	a.importSearching = searching
	a.importTab = 0
	a.importQuery = ""
	a.importCursor = 0
	if a.importSelected == nil {
		a.importSelected = map[string]bool{}
	}
	if a.importMode == "" {
		a.importMode = adopt.ModeBanner
	}
	a.mode = ModeImport
	a.refreshImportCandidates()
}

func (a *App) refreshImportCandidates() {
	if a.backend == nil {
		return
	}
	a.importErr = ""
	cands, err := a.backend.SessionDiscover(false, "")
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "unknown op") {
			msg += " (stale daemon — run 'muster daemon restart')"
		}
		a.importErr = msg
		a.statusBanner = "Discover error: " + msg
		return
	}
	a.importCandidates = cands
	entries := a.unifiedSearchEntries()
	if a.importCursor >= len(entries) {
		a.importCursor = maxInt(0, len(entries)-1)
	}
}

func (a *App) unifiedSearchEntries() []searchEntry {
	var out []searchEntry
	if a.importTab == 0 || a.importTab == 3 {
		for _, s := range a.sessions {
			if matchesSessionQuery(s, a.importQuery) {
				out = append(out, searchEntry{kind: entryMuster, muster: s})
			}
		}
	}
	for _, c := range a.importCandidates {
		if c.Live && (a.importTab == 0 || a.importTab == 1) {
			if adopt.MatchesQuery(c, a.importQuery) {
				out = append(out, searchEntry{kind: entryLive, cand: c})
			}
		} else if !c.Live && (a.importTab == 0 || a.importTab == 2) {
			if adopt.MatchesQuery(c, a.importQuery) {
				out = append(out, searchEntry{kind: entryPast, cand: c})
			}
		}
	}
	return out
}

func matchesSessionQuery(s protocol.SessionSummary, query string) bool {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(tokens) == 0 {
		return true
	}
	statusAliases := s.Status
	switch s.Status {
	case protocol.StatusWorking:
		statusAliases += " busy working"
	case protocol.StatusBlocked:
		statusAliases += " blocked needs response permission"
	case protocol.StatusDone:
		statusAliases += " done completed ready"
	}
	hay := strings.ToLower(strings.Join([]string{
		s.ID,
		s.ProjectID,
		s.Label,
		s.Teammate,
		s.Harness,
		s.CWD,
		s.Title,
		s.StatusDetail,
		s.ClaudeSessionID,
		statusAliases,
		strconv.Itoa(s.PID),
		"muster active",
	}, " "))
	for _, tok := range tokens {
		if !strings.Contains(hay, tok) {
			return false
		}
	}
	return true
}

func (a *App) handleImportKey(ev InputEvent) {
	entries := a.unifiedSearchEntries()
	if a.importCursor >= len(entries) {
		a.importCursor = maxInt(0, len(entries)-1)
	}

	if a.importSearching {
		switch ev.Key {
		case KeyEsc:
			if a.importQuery != "" {
				a.importQuery = ""
				a.importCursor = 0
			} else {
				a.importSearching = false
			}
		case KeyEnter:
			a.importSearching = false
		case KeyBackspace:
			if len(a.importQuery) > 0 {
				runes := []rune(a.importQuery)
				a.importQuery = string(runes[:len(runes)-1])
				a.importCursor = 0
			}
		case KeyUp:
			if a.importCursor > 0 {
				a.importCursor--
			}
		case KeyDown:
			if a.importCursor+1 < len(entries) {
				a.importCursor++
			}
		case KeyTab:
			a.importTab = (a.importTab + 1) % 4
			a.importCursor = 0
		case KeyRune:
			a.importQuery += string(ev.Rune)
			a.importCursor = 0
		}
		return
	}

	switch ev.Key {
	case KeyEsc:
		a.mode = ModeTerminal
	case KeyTab:
		a.importTab = (a.importTab + 1) % 4
		a.importCursor = 0
	case KeyUp:
		if a.importCursor > 0 {
			a.importCursor--
		}
	case KeyDown:
		if a.importCursor+1 < len(entries) {
			a.importCursor++
		}
	case KeyEnter:
		a.executeImportSelection(entries)
	case KeyRune:
		switch ev.Rune {
		case 'q':
			a.mode = ModeTerminal
		case '/':
			a.importSearching = true
		case '1':
			a.importTab = 0
			a.importCursor = 0
		case '2':
			a.importTab = 1
			a.importCursor = 0
		case '3':
			a.importTab = 2
			a.importCursor = 0
		case '4':
			a.importTab = 3
			a.importCursor = 0
		case 'k':
			if a.importCursor > 0 {
				a.importCursor--
			}
		case 'j':
			if a.importCursor+1 < len(entries) {
				a.importCursor++
			}
		case ' ':
			if a.importCursor >= 0 && a.importCursor < len(entries) {
				ent := entries[a.importCursor]
				if ent.kind != entryMuster {
					a.importSelected[ent.cand.ID] = !a.importSelected[ent.cand.ID]
				}
			}
		case 'a':
			allLiveSelected := true
			liveCount := 0
			for _, ent := range entries {
				if ent.kind == entryLive {
					liveCount++
					if !a.importSelected[ent.cand.ID] {
						allLiveSelected = false
					}
				}
			}
			if liveCount > 0 {
				for _, ent := range entries {
					if ent.kind == entryLive {
						a.importSelected[ent.cand.ID] = !allLiveSelected
					}
				}
			}
		case 'm':
			switch a.importMode {
			case adopt.ModeBanner:
				a.importMode = adopt.ModeClose
			case adopt.ModeClose:
				a.importMode = adopt.ModeCopy
			default:
				a.importMode = adopt.ModeBanner
			}
		case 'R':
			a.refreshImportCandidates()
			a.statusBanner = "Rescanned active and past Claude sessions"
		}
	}
}

func (a *App) executeImportSelection(entries []searchEntry) {
	if len(entries) == 0 {
		return
	}
	var toImport []adopt.Candidate
	for _, ent := range entries {
		if ent.kind != entryMuster && a.importSelected[ent.cand.ID] {
			toImport = append(toImport, ent.cand)
		}
	}
	if len(toImport) == 0 && a.importCursor >= 0 && a.importCursor < len(entries) {
		cur := entries[a.importCursor]
		if cur.kind == entryMuster {
			a.focusSession(cur.muster.ID)
			a.mode = ModeTerminal
			a.statusBanner = "Switched to " + cur.muster.Label
			return
		}
		toImport = append(toImport, cur.cand)
	}
	if len(toImport) == 0 || a.backend == nil {
		return
	}

	_, _, tw, th := a.TerminalRect()
	importedCount := 0
	closedTabs := 0
	notifiedTabs := 0
	var lastSessID string
	var lastErr string

	for _, cand := range toImport {
		mode := adopt.ModeCopy
		if cand.Live {
			mode = a.importMode
		}
		resp, err := a.backend.SessionImport(protocol.Request{
			AdoptPID:  cand.PID,
			AdoptTTY:  cand.TTY,
			ResumeID:  cand.SessionID,
			RootDir:   cand.CWD,
			ProjectID: cand.MatchedProjectID,
			AdoptMode: mode,
			Rows:      th,
			Cols:      tw,
		})
		if err != nil {
			lastErr = err.Error()
			continue
		}
		importedCount++
		delete(a.importSelected, cand.ID)
		if resp.Session != nil {
			lastSessID = resp.Session.ID
		}
		if resp.Handoff != nil {
			if resp.Handoff.TabClosed {
				closedTabs++
			}
			if resp.Handoff.TTYNotified {
				notifiedTabs++
			}
		}
	}

	_ = a.RefreshState()
	if lastSessID != "" {
		a.focusSession(lastSessID)
	}
	a.mode = ModeTerminal

	if importedCount == 0 && lastErr != "" {
		a.statusBanner = "Import failed: " + lastErr
		return
	}
	msg := fmt.Sprintf("Imported %d session(s)", importedCount)
	if closedTabs > 0 {
		msg += fmt.Sprintf(" · closed %d tab(s)", closedTabs)
	} else if notifiedTabs > 0 {
		msg += fmt.Sprintf(" · notified %d tab(s)", notifiedTabs)
	}
	a.statusBanner = msg
}

// SetThemeName activates a built-in color theme by slug, defaulting to obsidian.
func (a *App) SetThemeName(name string) {
	th := ThemeByName(name)
	a.theme = th
	a.themeName = th.Name
}

func (a *App) hasWorkingSession() bool {
	for _, s := range a.sessions {
		if s.Status == protocol.StatusWorking {
			return true
		}
	}
	return false
}

func (a *App) cycleTheme() {
	next := NextThemeName(a.themeName)
	a.applyThemeChoice(next)
}

func (a *App) applyThemeChoice(name string) {
	a.SetThemeName(name)
	if a.backend != nil {
		if persisted, err := a.backend.SetTheme(a.themeName); err == nil && persisted != "" {
			a.SetThemeName(persisted)
		}
	}
	a.statusBanner = "Theme: " + a.theme.DisplayName
}

func (a *App) jumpToSessionIndex(oneBased int) {
	if oneBased <= 0 {
		return
	}
	a.rebuildSidebarRows()
	seen := 0
	for _, row := range a.sidebarRows {
		if row.kind != rowSession {
			continue
		}
		seen++
		if seen == oneBased {
			a.focusSession(row.sessionID)
			a.mode = ModeTerminal
			if sess := findSessionByID(a.sessions, row.sessionID); sess != nil {
				a.statusBanner = "Switched to " + sess.Label
			}
			return
		}
	}
	a.statusBanner = fmt.Sprintf("No session #%d in sidebar", oneBased)
}

type paletteItem struct {
	category string
	title    string
	shortcut string
	detail   string
	run      func() (quit, resize bool)
}

func (a *App) openPalette() {
	a.paletteQuery = ""
	a.paletteCursor = 0
	a.mode = ModePalette
}

func (a *App) paletteItems() []paletteItem {
	items := []paletteItem{
		{
			category: "Action",
			title:    "Capture & Import External Sessions",
			shortcut: "Ctrl-B i",
			detail:   "Live Claude tabs & recent transcripts",
			run:      func() (bool, bool) { a.openImportModal(false); return false, false },
		},
		{
			category: "Action",
			title:    "Search All Active & Past Sessions",
			shortcut: "Ctrl-B /",
			detail:   "Unified search across muster & transcripts",
			run:      func() (bool, bool) { a.openImportModal(true); return false, false },
		},
		{
			category: "Action",
			title:    "New Project Section",
			shortcut: "Ctrl-B p",
			detail:   "Add collapsible sidebar project",
			run:      func() (bool, bool) { a.openProjectModal(); return false, false },
		},
		{
			category: "Action",
			title:    "Spawn New Session",
			shortcut: "Ctrl-B n",
			detail:   "Start Claude, teammate, or command in active project",
			run:      func() (bool, bool) { a.openSpawnModal(); return false, false },
		},
		{
			category: "Action",
			title:    "Rename or Move Session",
			shortcut: "Ctrl-B ,",
			detail:   "Update label or reassign project section",
			run:      func() (bool, bool) { a.openRenameModal(a.selectedOrFocusedSessionID()); return false, false },
		},
		{
			category: "Action",
			title:    "Open Teammates Manager",
			shortcut: "Ctrl-B t",
			detail:   "◈ Profiles in .claude/agents/*.md",
			run:      func() (bool, bool) { a.RefreshCatalogs(); a.mode = ModeTeammates; return false, false },
		},
		{
			category: "Action",
			title:    "Open Tools & Skills Organizer",
			shortcut: "Ctrl-B o",
			detail:   "Skills, MCP servers, and Claude hooks",
			run:      func() (bool, bool) { a.RefreshCatalogs(); a.mode = ModeOrganizer; return false, false },
		},
		{
			category: "Action",
			title:    "Jump to Next Blocked Session",
			shortcut: "Ctrl-B !",
			detail:   "Focus session waiting on permission/input",
			run:      func() (bool, bool) { a.jumpNextBlocked(); return false, false },
		},
		{
			category: "Action",
			title:    "Toggle Sidebar Focus",
			shortcut: "Ctrl-B s",
			detail:   "Move keyboard focus between pane and sidebar",
			run: func() (bool, bool) {
				if a.mode == ModeSidebar {
					a.mode = ModeTerminal
				} else {
					a.sidebarCollapsed = false
					a.mode = ModeSidebar
				}
				return false, false
			},
		},
		{
			category: "Action",
			title:    "Collapse / Expand Sidebar",
			shortcut: "Ctrl-B z",
			detail:   "Maximize terminal viewport",
			run: func() (bool, bool) {
				a.sidebarCollapsed = !a.sidebarCollapsed
				a.resizeFocusedSession()
				return false, true
			},
		},
		{
			category: "Action",
			title:    "Widen Sidebar (+4 cols)",
			shortcut: "Ctrl-B >",
			detail:   fmt.Sprintf("Current: %d cols", a.sidebarWidth),
			run:      func() (bool, bool) { a.adjustSidebarWidth(4); return false, true },
		},
		{
			category: "Action",
			title:    "Narrow Sidebar (-4 cols)",
			shortcut: "Ctrl-B <",
			detail:   fmt.Sprintf("Current: %d cols", a.sidebarWidth),
			run:      func() (bool, bool) { a.adjustSidebarWidth(-4); return false, true },
		},
		{
			category: "Action",
			title:    "Toggle Mouse Capture",
			shortcut: "Ctrl-B m",
			detail:   "Switch between pane drag-copy and native Cmd-C",
			run: func() (bool, bool) {
				a.mouseEnabled = !a.mouseEnabled
				if a.mouseEnabled {
					a.pendingControl = append(a.pendingControl, []byte("\x1b[?1002h\x1b[?1006h"))
					a.statusBanner = "Mouse ON — drag in pane to highlight & copy, wheel to scroll"
				} else {
					a.selActive = false
					a.selDragging = false
					a.pendingControl = append(a.pendingControl, []byte("\x1b[?1002l\x1b[?1000l\x1b[?1006l"))
					a.statusBanner = "Mouse OFF — native terminal select/Cmd-C enabled (Ctrl-B m to restore)"
				}
				return false, false
			},
		},
		{
			category: "Action",
			title:    "Copy Pane Selection",
			shortcut: "Ctrl-B y",
			detail:   "Write highlighted range or full pane to clipboard",
			run: func() (bool, bool) {
				if a.selActive {
					if txt := a.extractSelectedPaneText(); txt != "" {
						a.copyText(txt)
					}
				} else {
					_, _, tw, th := a.TerminalRect()
					if tw > 0 && th > 0 {
						if txt := strings.TrimRight(a.extractPaneRange(0, 0, tw-1, th-1), "\n"); txt != "" {
							a.copyText(txt)
						}
					}
				}
				return false, false
			},
		},
		{
			category: "Action",
			title:    "Paste Clipboard into Session",
			shortcut: "Ctrl-B v",
			detail:   "Respects terminal bracketed paste (?2004h)",
			run: func() (bool, bool) {
				if txt, err := clipboardRead(); err == nil && txt != "" {
					a.pasteText(txt)
				} else {
					a.statusBanner = "Clipboard empty or unavailable"
				}
				return false, false
			},
		},
		{
			category: "Action",
			title:    "Enter Scrollback Navigation",
			shortcut: "Ctrl-B [",
			detail:   "Inspect live buffer & seeded Claude transcript history",
			run: func() (bool, bool) {
				if a.focusSessionID != "" {
					a.mode = ModeScrollback
				}
				return false, false
			},
		},
		{
			category: "Action",
			title:    "Keybindings Reference",
			shortcut: "Ctrl-B ?",
			detail:   "Show full keyboard & mouse cheat sheet",
			run:      func() (bool, bool) { a.mode = ModeHelp; return false, false },
		},
		{
			category: "Action",
			title:    "Detach TUI",
			shortcut: "Ctrl-B d",
			detail:   "Disconnect UI while daemon keeps sessions alive",
			run:      func() (bool, bool) { return true, false },
		},
	}

	for _, name := range ThemeNames {
		th := ThemeByName(name)
		slug := th.Name
		state := ""
		if slug == a.themeName {
			state = " (active)"
		}
		items = append(items, paletteItem{
			category: "Theme",
			title:    "Switch Theme: " + th.DisplayName + state,
			shortcut: "Ctrl-B c",
			detail:   "Persist color palette across workspace",
			run:      func() (bool, bool) { a.applyThemeChoice(slug); return false, false },
		})
	}

	a.rebuildSidebarRows()
	addedSessions := map[string]bool{}
	sessionIdx := 0
	appendSessionItem := func(sess protocol.SessionSummary, num int) {
		sc := ""
		if num >= 1 && num <= 9 {
			sc = fmt.Sprintf("Ctrl-B %d", num)
		}
		tm := ""
		if sess.Teammate != "" {
			tm = "◈ "
		}
		items = append(items, paletteItem{
			category: "Session",
			title:    fmt.Sprintf("Jump: %s/%s%s", sess.ProjectID, tm, sess.Label),
			shortcut: sc,
			detail:   statusPillText(sess.Status),
			run: func() (bool, bool) {
				a.focusSession(sess.ID)
				a.mode = ModeTerminal
				a.statusBanner = "Switched to " + sess.Label
				return false, false
			},
		})
	}
	for _, row := range a.sidebarRows {
		if row.kind != rowSession {
			continue
		}
		if sess := findSessionByID(a.sessions, row.sessionID); sess != nil {
			sessionIdx++
			addedSessions[sess.ID] = true
			appendSessionItem(*sess, sessionIdx)
		}
	}
	for _, s := range a.sessions {
		if !addedSessions[s.ID] {
			appendSessionItem(s, 0)
		}
	}
	return items
}

func (a *App) filteredPaletteItems() []paletteItem {
	all := a.paletteItems()
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(a.paletteQuery)))
	if len(tokens) == 0 {
		return all
	}
	var out []paletteItem
	for _, it := range all {
		hay := strings.ToLower(it.category + " " + it.title + " " + it.shortcut + " " + it.detail)
		ok := true
		for _, tok := range tokens {
			if !strings.Contains(hay, tok) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, it)
		}
	}
	return out
}

func (a *App) handlePaletteKey(ev InputEvent) (bool, bool) {
	items := a.filteredPaletteItems()
	if a.paletteCursor >= len(items) {
		a.paletteCursor = maxInt(0, len(items)-1)
	}
	switch ev.Key {
	case KeyEsc:
		if a.paletteQuery != "" {
			a.paletteQuery = ""
			a.paletteCursor = 0
		} else {
			a.mode = ModeTerminal
		}
	case KeyUp:
		if a.paletteCursor > 0 {
			a.paletteCursor--
		}
	case KeyDown:
		if a.paletteCursor+1 < len(items) {
			a.paletteCursor++
		}
	case KeyCtrl:
		switch ev.Ctrl {
		case 0x10: // Ctrl-P
			if a.paletteCursor > 0 {
				a.paletteCursor--
			}
		case 0x0e: // Ctrl-N
			if a.paletteCursor+1 < len(items) {
				a.paletteCursor++
			}
		}
	case KeyBackspace:
		if len(a.paletteQuery) > 0 {
			runes := []rune(a.paletteQuery)
			a.paletteQuery = string(runes[:len(runes)-1])
			a.paletteCursor = 0
		}
	case KeyEnter:
		if a.paletteCursor >= 0 && a.paletteCursor < len(items) {
			chosen := items[a.paletteCursor]
			a.mode = ModeTerminal
			return chosen.run()
		}
		a.mode = ModeTerminal
	case KeyRune:
		a.paletteQuery += string(ev.Rune)
		a.paletteCursor = 0
	}
	return false, false
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
