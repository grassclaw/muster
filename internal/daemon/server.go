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

package daemon

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/grassclaw/muster/internal/adopt"
	"github.com/grassclaw/muster/internal/config"
	"github.com/grassclaw/muster/internal/harness"
	"github.com/grassclaw/muster/internal/protocol"
	"github.com/grassclaw/muster/internal/teammates"
	"github.com/grassclaw/muster/internal/vt"
)

const idleThreshold = 3 * time.Second

// ErrDaemonRunning is returned when another daemon already owns the target Unix socket.
var ErrDaemonRunning = errors.New("daemon already running on socket")

type subscriber struct {
	id           uint64
	conn         net.Conn
	mu           sync.Mutex
	focusID      string
	scrollOffset int
	lastFrameGen uint64
	lastScroll   int
	lastFocus    string
	writeMu      sync.Mutex
}

// Server supervises active sessions, workspace config, and Unix socket clients.
type Server struct {
	sockPath  string
	configDir string
	homeDir   string

	store    *config.Store
	registry *harness.Registry
	listener net.Listener

	mu          sync.RWMutex
	cfg         *config.WorkspaceConfig
	sessions    map[string]*Session
	sessionSeq  uint64
	subscribers map[uint64]*subscriber
	subSeq      uint64
	stateDirty  atomic.Bool
	closed      atomic.Bool

	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

// NewServer initializes a daemon Server bound to sockPath without accepting yet.
func NewServer(sockPath, configDir, homeDir string) (*Server, error) {
	if sockPath == "" {
		sockPath = config.SocketPath()
	}

	sockDir := filepath.Dir(sockPath)
	if err := os.MkdirAll(sockDir, 0o700); err != nil {
		return nil, fmt.Errorf("create socket dir: %w", err)
	}

	// Probe existing socket before removing stale file.
	if _, err := os.Stat(sockPath); err == nil {
		conn, derr := net.DialTimeout("unix", sockPath, 300*time.Millisecond)
		if derr == nil {
			_ = conn.Close()
			return nil, ErrDaemonRunning
		}
		if errors.Is(derr, syscall.EPERM) || errors.Is(derr, syscall.EACCES) {
			return nil, derr
		}
		_ = os.Remove(sockPath)
	}

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", sockPath, err)
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("chmod socket: %w", err)
	}

	srv, err := NewServerWithListener(ln, sockPath, configDir, homeDir)
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	return srv, nil
}

// NewServerWithListener initializes a daemon Server using an existing net.Listener.
func NewServerWithListener(ln net.Listener, sockPath, configDir, homeDir string) (*Server, error) {
	if configDir == "" {
		configDir = config.ConfigDir()
	}
	if homeDir == "" {
		homeDir, _ = os.UserHomeDir()
	}

	store := config.NewStore(configDir)
	cfg, err := store.Load()
	if err != nil {
		return nil, err
	}
	reg, err := harness.LoadRegistry(configDir)
	if err != nil {
		return nil, err
	}

	return &Server{
		sockPath:    sockPath,
		configDir:   configDir,
		homeDir:     homeDir,
		store:       store,
		registry:    reg,
		listener:    ln,
		cfg:         cfg,
		sessions:    make(map[string]*Session),
		subscribers: make(map[uint64]*subscriber),
		stopCh:      make(chan struct{}),
	}, nil
}

// Serve runs the accept, idle-check, and subscriber push loops until Close is called.
func (s *Server) Serve() error {
	s.wg.Add(2)
	go s.pushLoop()
	go s.idleLoop()

	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if s.closed.Load() || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		s.wg.Add(1)
		go s.handleConn(conn)
	}
}

// Close shuts down the listener, kills active sessions, and removes the socket.
func (s *Server) Close() error {
	s.stopOnce.Do(func() {
		s.closed.Store(true)
		close(s.stopCh)
		_ = s.listener.Close()

		s.mu.Lock()
		sessions := make([]*Session, 0, len(s.sessions))
		for _, sess := range s.sessions {
			sessions = append(sessions, sess)
		}
		subs := make([]*subscriber, 0, len(s.subscribers))
		for _, sub := range s.subscribers {
			subs = append(subs, sub)
		}
		s.subscribers = make(map[uint64]*subscriber)
		s.mu.Unlock()

		for _, sub := range subs {
			_ = sub.conn.Close()
		}
		for _, sess := range sessions {
			_ = sess.kill()
		}
		if s.sockPath != "" {
			_ = os.Remove(s.sockPath)
		}
	})
	s.wg.Wait()
	return nil
}

func (s *Server) handleConn(conn net.Conn) {
	defer s.wg.Done()
	defer func() { _ = conn.Close() }()

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(conn)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req protocol.Request
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(protocol.Response{OK: false, Error: "invalid request JSON"})
			continue
		}
		if req.Op == protocol.OpSubscribe {
			s.serveSubscriber(conn, scanner, req)
			return
		}
		resp := s.dispatch(req)
		if err := enc.Encode(resp); err != nil {
			return
		}
		if req.Op == protocol.OpShutdown && resp.OK {
			go func() { _ = s.Close() }()
			return
		}
	}
}

func (s *Server) serveSubscriber(conn net.Conn, scanner *bufio.Scanner, initReq protocol.Request) {
	s.mu.Lock()
	s.subSeq++
	sub := &subscriber{
		id:           s.subSeq,
		conn:         conn,
		focusID:      initReq.SessionID,
		scrollOffset: initReq.ScrollOffset,
		lastScroll:   -1,
	}
	s.subscribers[sub.id] = sub
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.subscribers, sub.id)
		s.mu.Unlock()
	}()

	// Send initial full state + focused frame immediately.
	s.sendStateToSubscriber(sub)
	s.sendFrameToSubscriber(sub, true)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req protocol.Request
		if err := json.Unmarshal(line, &req); err != nil {
			continue
		}
		switch req.Op {
		case protocol.OpSetFocus:
			sub.mu.Lock()
			sub.focusID = req.SessionID
			sub.scrollOffset = req.ScrollOffset
			sub.mu.Unlock()
			s.sendFrameToSubscriber(sub, true)
		case protocol.OpSessionResize:
			s.mu.RLock()
			sess := s.sessions[req.SessionID]
			s.mu.RUnlock()
			if sess != nil {
				_ = sess.resize(req.Rows, req.Cols)
				s.sendFrameToSubscriber(sub, true)
			}
		}
	}
}

func (s *Server) dispatch(req protocol.Request) protocol.Response {
	resp := protocol.Response{ID: req.ID, OK: true}

	switch req.Op {
	case protocol.OpPing:
		resp.ProtocolVersion = protocol.ProtocolVersion
		return resp

	case protocol.OpSnapshot:
		projects, sessions, active := s.snapshotState()
		s.mu.RLock()
		resp.SidebarWidth = s.cfg.SidebarWidth
		resp.Theme = s.cfg.Theme
		s.mu.RUnlock()
		resp.Projects = projects
		resp.Sessions = sessions
		resp.ActiveProject = active
		if req.SessionID != "" {
			s.mu.RLock()
			sess := s.sessions[req.SessionID]
			s.mu.RUnlock()
			if sess != nil {
				f := sess.snapshotFrame(req.ScrollOffset)
				resp.Frame = &f
			}
		}
		return resp

	case protocol.OpProjectAdd:
		s.mu.Lock()
		_, err := config.AddProject(s.cfg, req.Name, req.RootDir, req.Harness)
		if err == nil {
			err = s.store.Save(s.cfg)
		}
		projects := append([]config.Project(nil), s.cfg.Projects...)
		active := s.cfg.ActiveProject
		s.mu.Unlock()
		if err != nil {
			return errResp(req.ID, err)
		}
		resp.Projects = projects
		resp.ActiveProject = active
		s.markStateDirty()
		return resp

	case protocol.OpProjectRm:
		s.mu.Lock()
		ok := config.RemoveProject(s.cfg, req.ProjectID)
		var err error
		if ok {
			err = s.store.Save(s.cfg)
		}
		projects := append([]config.Project(nil), s.cfg.Projects...)
		active := s.cfg.ActiveProject
		s.mu.Unlock()
		if !ok {
			return errResp(req.ID, fmt.Errorf("project %q not found", req.ProjectID))
		}
		if err != nil {
			return errResp(req.ID, err)
		}
		resp.Projects = projects
		resp.ActiveProject = active
		s.markStateDirty()
		return resp

	case protocol.OpProjectToggle:
		s.mu.Lock()
		collapsed, err := config.SetCollapsed(s.cfg, req.ProjectID, req.Collapsed, req.Toggle)
		if err == nil {
			err = s.store.Save(s.cfg)
		}
		projects := append([]config.Project(nil), s.cfg.Projects...)
		s.mu.Unlock()
		if err != nil {
			return errResp(req.ID, err)
		}
		resp.Collapsed = collapsed
		resp.Projects = projects
		s.markStateDirty()
		return resp

	case protocol.OpSessionSpawn:
		sum, err := s.spawnSession(req)
		if err != nil {
			return errResp(req.ID, err)
		}
		resp.Session = &sum
		s.markStateDirty()
		return resp

	case protocol.OpSessionKill:
		s.mu.Lock()
		sess, ok := s.sessions[req.SessionID]
		if ok {
			delete(s.sessions, req.SessionID)
		}
		s.mu.Unlock()
		if !ok {
			return errResp(req.ID, fmt.Errorf("session %q not found", req.SessionID))
		}
		_ = sess.kill()
		s.markStateDirty()
		return resp

	case protocol.OpSessionRestart:
		s.mu.RLock()
		sess, ok := s.sessions[req.SessionID]
		s.mu.RUnlock()
		if !ok {
			return errResp(req.ID, fmt.Errorf("session %q not found", req.SessionID))
		}
		_ = sess.kill()
		rows, cols := req.Rows, req.Cols
		if rows <= 0 || cols <= 0 {
			f := sess.snapshotFrame(0)
			rows, cols = f.Rows, f.Cols
		}
		if err := sess.start(s.registry, rows, cols); err != nil {
			return errResp(req.ID, err)
		}
		sum := sess.summary()
		resp.Session = &sum
		s.markStateDirty()
		return resp

	case protocol.OpSessionInput:
		data, err := base64.StdEncoding.DecodeString(req.InputB64)
		if err != nil {
			return errResp(req.ID, fmt.Errorf("decode input: %w", err))
		}
		s.mu.RLock()
		sess, ok := s.sessions[req.SessionID]
		s.mu.RUnlock()
		if !ok {
			return errResp(req.ID, fmt.Errorf("session %q not found", req.SessionID))
		}
		if err := sess.writeInput(data); err != nil {
			return errResp(req.ID, err)
		}
		return resp

	case protocol.OpSessionResize:
		s.mu.RLock()
		sess, ok := s.sessions[req.SessionID]
		s.mu.RUnlock()
		if !ok {
			return errResp(req.ID, fmt.Errorf("session %q not found", req.SessionID))
		}
		if err := sess.resize(req.Rows, req.Cols); err != nil {
			return errResp(req.ID, err)
		}
		return resp

	case protocol.OpSessionCapture:
		s.mu.RLock()
		sess, ok := s.sessions[req.SessionID]
		s.mu.RUnlock()
		if !ok {
			return errResp(req.ID, fmt.Errorf("session %q not found", req.SessionID))
		}
		resp.Capture = sess.captureText(req.IncludeScrollback, req.MaxLines)
		return resp

	case protocol.OpHookEvent:
		s.mu.RLock()
		sess, ok := s.sessions[req.SessionID]
		s.mu.RUnlock()
		if ok {
			sess.ApplyHook(req.Event, req.Payload)
		}
		return resp

	case protocol.OpSessionDiscover:
		managedPIDs, managedClaudeIDs := s.managedIdentities()
		s.mu.RLock()
		projects := append([]config.Project(nil), s.cfg.Projects...)
		s.mu.RUnlock()
		cands, err := adopt.Discover(adopt.DiscoverOptions{
			HomeDir:          s.homeDir,
			ConfigDir:        s.configDir,
			Projects:         projects,
			ManagedPIDs:      managedPIDs,
			ManagedClaudeIDs: managedClaudeIDs,
			LiveOnly:         req.LiveOnly,
			Query:            req.Query,
		})
		if err != nil {
			return errResp(req.ID, err)
		}
		resp.Candidates = cands
		return resp

	case protocol.OpSessionImport:
		imResp, err := s.importSession(req)
		if err != nil {
			return errResp(req.ID, err)
		}
		imResp.ID = req.ID
		return imResp

	case protocol.OpSessionUpdate:
		s.mu.RLock()
		sess, ok := s.sessions[req.SessionID]
		s.mu.RUnlock()
		if !ok {
			return errResp(req.ID, fmt.Errorf("session %q not found", req.SessionID))
		}
		label := strings.TrimSpace(req.Label)
		projReq := strings.TrimSpace(req.ProjectID)
		if label == "" && projReq == "" {
			return errResp(req.ID, errors.New("specify label or project_id"))
		}
		targetProjID := ""
		if projReq != "" {
			s.mu.RLock()
			proj := config.FindProject(s.cfg, projReq)
			s.mu.RUnlock()
			if proj == nil {
				return errResp(req.ID, fmt.Errorf("project %q not found", projReq))
			}
			targetProjID = proj.ID
		}
		sum := sess.update(label, targetProjID)
		if sum.ClaudeSessionID != "" {
			s.mu.Lock()
			config.SetSessionPref(s.cfg, sum.ClaudeSessionID, sum.Label, sum.ProjectID)
			_ = s.store.Save(s.cfg)
			s.mu.Unlock()
		}
		s.markStateDirty()
		resp.Session = &sum
		return resp

	case protocol.OpWorkspaceUpdate:
		s.mu.Lock()
		if req.SidebarWidth > 0 {
			w := req.SidebarWidth
			if w < 16 {
				w = 16
			} else if w > 64 {
				w = 64
			}
			s.cfg.SidebarWidth = w
		}
		if theme := strings.ToLower(strings.TrimSpace(req.Theme)); theme != "" {
			s.cfg.Theme = theme
		}
		err := s.store.Save(s.cfg)
		w := s.cfg.SidebarWidth
		theme := s.cfg.Theme
		s.mu.Unlock()
		if err != nil {
			return errResp(req.ID, err)
		}
		resp.SidebarWidth = w
		resp.Theme = theme
		s.markStateDirty()
		return resp

	case protocol.OpShutdown:
		return resp

	default:
		return errResp(req.ID, fmt.Errorf("unknown op %q", req.Op))
	}
}

func (s *Server) spawnSession(req protocol.Request) (protocol.SessionSummary, error) {
	s.mu.Lock()
	proj := config.FindProject(s.cfg, req.ProjectID)
	if proj == nil && req.RootDir == "" {
		s.mu.Unlock()
		return protocol.SessionSummary{}, fmt.Errorf("project %q not found", req.ProjectID)
	}
	projectID := req.ProjectID
	cwd := req.RootDir
	defaultHarness := "claude"
	if proj != nil {
		projectID = proj.ID
		if cwd == "" {
			cwd = proj.RootDir
		}
		if proj.DefaultHarness != "" {
			defaultHarness = proj.DefaultHarness
		}
		s.cfg.ActiveProject = proj.ID
	}
	s.sessionSeq++
	sessID := fmt.Sprintf("s-%d", s.sessionSeq)
	s.mu.Unlock()

	harnessName := req.Harness
	if harnessName == "" {
		harnessName = defaultHarness
	}

	var model string
	var allowedTools []string
	var sysPrompt string
	if req.Teammate != "" {
		if tm, ok, err := teammates.Find(s.homeDir, cwd, req.Teammate); err == nil && ok {
			if req.Harness == "" && tm.Harness != "" {
				harnessName = tm.Harness
			}
			model = tm.Model
			allowedTools = tm.Tools
			if harnessName != "claude" && tm.PromptBody != "" {
				sysPrompt = tm.PromptBody
			}
		}
	}
	if req.Model != "" {
		model = req.Model
	}

	var resumeTrPath string
	var resumeCustomTitle string
	label := strings.TrimSpace(req.Label)
	if req.ResumeID != "" {
		s.mu.RLock()
		pref, _ := config.GetSessionPref(s.cfg, req.ResumeID)
		s.mu.RUnlock()
		resumeTrPath = adopt.FindTranscriptPath(s.homeDir, cwd, req.ResumeID)
		resumeCustomTitle = adopt.ReadCustomTitle(resumeTrPath)
		if label == "" {
			if pref.Label != "" {
				label = pref.Label
			} else if resumeCustomTitle != "" {
				label = resumeCustomTitle
			}
		}
	}
	if label == "" {
		if req.Teammate != "" {
			label = req.Teammate
		} else {
			label = harnessName + "-" + sessID
		}
	}

	rows, cols := req.Rows, req.Cols
	if rows <= 0 {
		rows = 24
	}
	if cols <= 0 {
		cols = 80
	}

	var settingsFile string
	if harnessName == "claude" && len(req.Command) == 0 {
		musterBin := "muster"
		if exe, err := os.Executable(); err == nil && exe != "" {
			musterBin = exe
		}
		if sf, serr := harness.EnsureRuntimeHooksFile(s.configDir, musterBin); serr == nil {
			settingsFile = sf
		}
	}

	launchReq := harness.LaunchRequest{
		Harness:         harnessName,
		CWD:             cwd,
		SessionID:       sessID,
		SocketPath:      s.sockPath,
		ProjectID:       projectID,
		TeammateName:    req.Teammate,
		Model:           model,
		SystemPrompt:    sysPrompt,
		AllowedTools:    allowedTools,
		SettingsFile:    settingsFile,
		ResumeID:        req.ResumeID,
		InitialPrompt:   req.Prompt,
		CommandOverride: req.Command,
	}

	sess := newSession(sessID, launchReq, label, rows, cols, s.markStateDirty)
	if req.ResumeID != "" {
		if resumeTrPath == "" {
			resumeTrPath = adopt.FindTranscriptPath(s.homeDir, cwd, req.ResumeID)
		}
		if resumeTrPath != "" {
			sess.mu.Lock()
			sess.transcriptPath = resumeTrPath
			if resumeCustomTitle != "" {
				sess.lastCustomTitle = resumeCustomTitle
			}
			if info, serr := os.Stat(resumeTrPath); serr == nil {
				sess.lastTranscriptMod = info.ModTime().UTC()
			}
			sess.mu.Unlock()
			if trLines, lerr := adopt.LoadTranscriptLines(resumeTrPath, cols, 2000); lerr == nil && len(trLines) > 0 {
				styled := make([]vt.StyledLine, 0, len(trLines))
				for _, ln := range trLines {
					var st vt.Style
					switch ln.Kind {
					case adopt.LineUser:
						st = vt.Style{
							Attr: vt.AttrBold,
							FG:   vt.Color{Kind: vt.ColorRGB, R: 105, G: 210, B: 255},
						}
					case adopt.LineTool:
						st = vt.Style{
							Attr: vt.AttrDim,
							FG:   vt.Color{Kind: vt.ColorRGB, R: 145, G: 155, B: 175},
						}
					case adopt.LineSep:
						st = vt.Style{
							Attr: vt.AttrDim,
							FG:   vt.Color{Kind: vt.ColorRGB, R: 95, G: 120, B: 150},
						}
					}
					styled = append(styled, vt.StyledLine{Text: ln.Text, Style: st})
				}
				sess.screen.SeedScrollback(styled)
			}
		}
		if req.Label != "" || req.ProjectID != "" {
			s.mu.Lock()
			config.SetSessionPref(s.cfg, req.ResumeID, label, projectID)
			_ = s.store.Save(s.cfg)
			s.mu.Unlock()
		}
	}
	if err := sess.start(s.registry, rows, cols); err != nil {
		return protocol.SessionSummary{}, err
	}

	s.mu.Lock()
	s.sessions[sessID] = sess
	s.mu.Unlock()
	return sess.summary(), nil
}

func (s *Server) snapshotState() ([]config.Project, []protocol.SessionSummary, string) {
	s.mu.RLock()
	projects := append([]config.Project(nil), s.cfg.Projects...)
	active := s.cfg.ActiveProject
	sessList := make([]*Session, 0, len(s.sessions))
	for _, sess := range s.sessions {
		sessList = append(sessList, sess)
	}
	s.mu.RUnlock()

	summaries := make([]protocol.SessionSummary, 0, len(sessList))
	for _, sess := range sessList {
		summaries = append(summaries, sess.summary())
	}
	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].StartedAt.Equal(summaries[j].StartedAt) {
			return summaries[i].ID < summaries[j].ID
		}
		return summaries[i].StartedAt.Before(summaries[j].StartedAt)
	})
	return projects, summaries, active
}

func (s *Server) markStateDirty() {
	s.stateDirty.Store(true)
}

func (s *Server) pushLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			stateChanged := s.stateDirty.Swap(false)
			s.mu.RLock()
			subs := make([]*subscriber, 0, len(s.subscribers))
			for _, sub := range s.subscribers {
				subs = append(subs, sub)
			}
			s.mu.RUnlock()

			for _, sub := range subs {
				if stateChanged {
					s.sendStateToSubscriber(sub)
				}
				s.sendFrameToSubscriber(sub, false)
			}
		}
	}
}

func (s *Server) idleLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	tick := 0
	for {
		select {
		case <-s.stopCh:
			return
		case now := <-ticker.C:
			tick++
			s.mu.RLock()
			sessList := make([]*Session, 0, len(s.sessions))
			for _, sess := range s.sessions {
				sessList = append(sessList, sess)
			}
			s.mu.RUnlock()

			changed := false
			type renameUpdate struct {
				claudeID string
				label    string
			}
			var renames []renameUpdate
			pollRename := tick%4 == 0
			for _, sess := range sessList {
				if sess.checkIdle(now, idleThreshold) {
					changed = true
				}
				if pollRename {
					if newLabel, claudeID, rc := sess.pollClaudeRename(s.homeDir); rc {
						changed = true
						if claudeID != "" && newLabel != "" {
							renames = append(renames, renameUpdate{claudeID: claudeID, label: newLabel})
						}
					}
				}
			}
			if len(renames) > 0 {
				s.mu.Lock()
				for _, ru := range renames {
					config.SetSessionPref(s.cfg, ru.claudeID, ru.label, "")
				}
				_ = s.store.Save(s.cfg)
				s.mu.Unlock()
			}
			if changed {
				s.markStateDirty()
			}
		}
	}
}

func (s *Server) sendStateToSubscriber(sub *subscriber) {
	projects, sessions, active := s.snapshotState()
	ev := protocol.Event{
		Type:          "state",
		Projects:      projects,
		Sessions:      sessions,
		ActiveProject: active,
	}
	s.writeEvent(sub, ev)
}

func (s *Server) sendFrameToSubscriber(sub *subscriber, force bool) {
	sub.mu.Lock()
	focusID := sub.focusID
	scroll := sub.scrollOffset
	lastGen := sub.lastFrameGen
	lastScroll := sub.lastScroll
	lastFocus := sub.lastFocus
	sub.mu.Unlock()

	if focusID == "" {
		return
	}
	s.mu.RLock()
	sess := s.sessions[focusID]
	s.mu.RUnlock()
	if sess == nil {
		return
	}

	gen := sess.screen.Gen()
	if !force && gen == lastGen && scroll == lastScroll && focusID == lastFocus {
		return
	}

	frame := sess.snapshotFrame(scroll)
	sub.mu.Lock()
	sub.lastFrameGen = frame.Gen
	sub.lastScroll = scroll
	sub.lastFocus = focusID
	sub.mu.Unlock()

	s.writeEvent(sub, protocol.Event{
		Type:      "frame",
		SessionID: focusID,
		Frame:     &frame,
	})
}

func (s *Server) writeEvent(sub *subscriber, ev protocol.Event) {
	data, err := json.Marshal(ev)
	if err != nil {
		return
	}
	data = append(data, '\n')
	sub.writeMu.Lock()
	_, _ = sub.conn.Write(data)
	sub.writeMu.Unlock()
}

func errResp(id string, err error) protocol.Response {
	return protocol.Response{
		ID:    id,
		OK:    false,
		Error: err.Error(),
	}
}

func (s *Server) managedIdentities() (map[int]bool, map[string]bool) {
	pids := map[int]bool{os.Getpid(): true}
	claudeIDs := map[string]bool{}
	s.mu.RLock()
	for _, sess := range s.sessions {
		sum := sess.summary()
		if sum.PID > 0 && sum.Status != protocol.StatusExited {
			pids[sum.PID] = true
		}
		if sum.ClaudeSessionID != "" {
			claudeIDs[sum.ClaudeSessionID] = true
		}
	}
	s.mu.RUnlock()
	return pids, claudeIDs
}

func (s *Server) importSession(req protocol.Request) (protocol.Response, error) {
	managedPIDs, managedClaudeIDs := s.managedIdentities()
	s.mu.RLock()
	projects := append([]config.Project(nil), s.cfg.Projects...)
	s.mu.RUnlock()

	cands, err := adopt.Discover(adopt.DiscoverOptions{
		HomeDir:          s.homeDir,
		ConfigDir:        s.configDir,
		Projects:         projects,
		ManagedPIDs:      managedPIDs,
		ManagedClaudeIDs: managedClaudeIDs,
	})
	if err != nil {
		return protocol.Response{}, err
	}

	var matched *adopt.Candidate
	for i := range cands {
		c := &cands[i]
		if req.AdoptPID > 0 && c.Live && c.PID == req.AdoptPID {
			matched = c
			break
		}
		if req.ResumeID != "" && c.SessionID == req.ResumeID {
			matched = c
			break
		}
	}

	live := false
	pid := req.AdoptPID
	ttyPath := req.AdoptTTY
	hostApp := ""
	cwd := req.RootDir
	sessionID := req.ResumeID
	suggestedName := ""
	matchedProjID := ""

	if matched != nil {
		live = matched.Live
		if pid == 0 {
			pid = matched.PID
		}
		if ttyPath == "" {
			ttyPath = matched.TTY
		}
		hostApp = matched.HostApp
		if cwd == "" {
			cwd = matched.CWD
		}
		if sessionID == "" {
			sessionID = matched.SessionID
		}
		suggestedName = matched.SuggestedProjectName
		matchedProjID = matched.MatchedProjectID
	} else if pid > 0 {
		live = true
	}

	if live && sessionID == "" && len(req.Command) == 0 {
		return protocol.Response{}, errors.New("cannot safely migrate live session without a resumable Claude session ID (install muster hooks or specify --session)")
	}

	mode := strings.TrimSpace(req.AdoptMode)
	if mode == "" {
		if live {
			mode = adopt.ModeBanner
		} else {
			mode = adopt.ModeCopy
		}
	}

	var savedPref config.SessionPref
	var hasSavedPref bool
	if sessionID != "" {
		s.mu.RLock()
		savedPref, hasSavedPref = config.GetSessionPref(s.cfg, sessionID)
		if req.ProjectID == "" && hasSavedPref && savedPref.ProjectID != "" && config.FindProject(s.cfg, savedPref.ProjectID) != nil {
			matchedProjID = savedPref.ProjectID
		}
		s.mu.RUnlock()
	}

	// Resolve target project section, auto-creating one if none matches CWD.
	targetProjID := req.ProjectID
	projectCreated := false
	s.mu.Lock()
	if targetProjID != "" {
		if p := config.FindProject(s.cfg, targetProjID); p != nil {
			targetProjID = p.ID
			if cwd == "" {
				cwd = p.RootDir
			}
		} else if cwd != "" {
			if added, aerr := config.AddProject(s.cfg, targetProjID, cwd, "claude"); aerr == nil {
				_ = s.store.Save(s.cfg)
				targetProjID = added.ID
				projectCreated = true
			}
		}
	} else if matchedProjID != "" {
		targetProjID = matchedProjID
	} else {
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		baseName := suggestedName
		if baseName == "" {
			baseName = filepath.Base(filepath.Clean(cwd))
		}
		if baseName == "" || baseName == "/" || baseName == "." {
			baseName = "imported"
		}
		candidateName := baseName
		for suffix := 2; config.FindProject(s.cfg, candidateName) != nil; suffix++ {
			candidateName = fmt.Sprintf("%s-%d", baseName, suffix)
		}
		added, aerr := config.AddProject(s.cfg, candidateName, cwd, "claude")
		if aerr != nil {
			s.mu.Unlock()
			return protocol.Response{}, fmt.Errorf("auto-create project: %w", aerr)
		}
		if serr := s.store.Save(s.cfg); serr != nil {
			s.mu.Unlock()
			return protocol.Response{}, serr
		}
		targetProjID = added.ID
		projectCreated = true
	}
	s.mu.Unlock()

	procs, _ := adopt.ListProcesses()
	selfAncestors := adopt.AncestorPIDs(procs, os.Getpid())
	selfAncestors[os.Getpid()] = true
	if ppid := os.Getppid(); ppid > 1 {
		selfAncestors[ppid] = true
	}

	handoff := &adopt.HandoffResult{}
	if live && mode != adopt.ModeCopy && pid > 0 {
		if err := adopt.StopExternalProcess(pid, 2500*time.Millisecond, selfAncestors); err != nil {
			return protocol.Response{}, err
		}
		handoff.OldPIDStopped = true
		_ = os.Remove(filepath.Join(s.configDir, "external-sessions", fmt.Sprintf("%d.json", pid)))
	}

	label := strings.TrimSpace(req.Label)
	if label == "" && hasSavedPref && savedPref.Label != "" {
		label = savedPref.Label
	}
	if label == "" && sessionID != "" {
		if trPath := adopt.FindTranscriptPath(s.homeDir, cwd, sessionID); trPath != "" {
			if ct := adopt.ReadCustomTitle(trPath); ct != "" {
				label = ct
			}
		}
	}
	if label == "" {
		if matched != nil && matched.SessionName != "" {
			label = matched.SessionName
		} else if sessionID != "" {
			short := sessionID
			if len(short) > 8 {
				short = short[:8]
			}
			label = "resume-" + short
		} else {
			label = "imported"
		}
	}

	spawnReq := protocol.Request{
		ProjectID: targetProjID,
		RootDir:   cwd,
		Harness:   req.Harness,
		Teammate:  req.Teammate,
		Model:     req.Model,
		Label:     label,
		ResumeID:  sessionID,
		Command:   req.Command,
		Rows:      req.Rows,
		Cols:      req.Cols,
	}
	if spawnReq.Harness == "" {
		spawnReq.Harness = "claude"
	}

	sess, err := s.spawnSession(spawnReq)
	if err != nil {
		return protocol.Response{}, err
	}

	if live && mode != adopt.ModeCopy && ttyPath != "" {
		if werr := adopt.WriteMovedBanner(ttyPath, targetProjID, sess.Label, sess.ID, sessionID); werr != nil {
			handoff.Warnings = append(handoff.Warnings, fmt.Sprintf("banner write failed: %v", werr))
		} else {
			handoff.TTYNotified = true
		}
		if mode == adopt.ModeClose && pid > 0 {
			closed, method, warn := adopt.CloseOriginTab(procs, pid, ttyPath, hostApp, selfAncestors, nil)
			handoff.TabClosed = closed
			handoff.CloseMethod = method
			if warn != "" {
				handoff.Warnings = append(handoff.Warnings, warn)
			}
		}
	}

	s.markStateDirty()
	projs, _, active := s.snapshotState()
	return protocol.Response{
		OK:             true,
		Projects:       projs,
		ActiveProject:  active,
		Session:        &sess,
		Handoff:        handoff,
		ProjectCreated: projectCreated,
	}, nil
}
