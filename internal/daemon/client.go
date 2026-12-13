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
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/grassclaw/muster/internal/adopt"
	"github.com/grassclaw/muster/internal/config"
	"github.com/grassclaw/muster/internal/protocol"
)

// Client communicates with a running muster daemon over its Unix socket.
type Client struct {
	sockPath string
	conn     net.Conn
	scanner  *bufio.Scanner
	mu       sync.Mutex
	seq      uint64
}

// Dial connects to an existing daemon Unix socket.
func Dial(sockPath string) (*Client, error) {
	if sockPath == "" {
		sockPath = config.SocketPath()
	}
	conn, err := net.DialTimeout("unix", sockPath, 2*time.Second)
	if err != nil {
		return nil, err
	}
	return NewClientConn(sockPath, conn), nil
}

// NewClientConn wraps an established net.Conn in a daemon Client.
func NewClientConn(sockPath string, conn net.Conn) *Client {
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	return &Client{
		sockPath: sockPath,
		conn:     conn,
		scanner:  sc,
	}
}

// EnsureDaemon ensures a compatible daemon is listening on sockPath, upgrading
// an idle stale daemon or spawning a new one detached if needed.
func EnsureDaemon(sockPath, cfgDir string) (*Client, error) {
	if sockPath == "" {
		sockPath = config.SocketPath()
	}
	if c, err := Dial(sockPath); err == nil {
		ver, perr := c.PingVersion()
		if perr == nil && ver >= protocol.ProtocolVersion {
			return c, nil
		}
		if perr == nil && ver < protocol.ProtocolVersion {
			snap, serr := c.Snapshot("", 0)
			if serr == nil && countLiveSessions(snap.Sessions) > 0 {
				return c, nil
			}
			_ = c.Shutdown()
			_ = c.Close()
			waitSocketGone(sockPath, 2*time.Second)
		} else {
			_ = c.Close()
		}
	} else if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
		return nil, err
	}

	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("resolve executable: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		return nil, err
	}
	args := []string{"daemon", "--socket", sockPath}
	if cfgDir != "" {
		args = append(args, "--config-dir", cfgDir)
	}
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err == nil {
		cmd.Stdin = devNull
		cmd.Stdout = devNull
		cmd.Stderr = devNull
		defer func() { _ = devNull.Close() }()
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start daemon: %w", err)
	}
	_ = cmd.Process.Release()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if c, err := Dial(sockPath); err == nil {
			if ver, err := c.PingVersion(); err == nil && ver >= protocol.ProtocolVersion {
				return c, nil
			}
			_ = c.Close()
		}
		time.Sleep(25 * time.Millisecond)
	}
	return nil, errors.New("timed out waiting for daemon startup")
}

// StopSocket stops the daemon listening at sockPath. When onlyIfIdle is true,
// a daemon with active sessions is left running and activeSessions > 0 is returned.
func StopSocket(sockPath string, onlyIfIdle bool) (stopped bool, activeSessions int, err error) {
	if sockPath == "" {
		sockPath = config.SocketPath()
	}
	c, derr := Dial(sockPath)
	if derr != nil {
		return false, 0, nil
	}
	defer func() { _ = c.Close() }()

	if onlyIfIdle {
		if snap, serr := c.Snapshot("", 0); serr == nil {
			if live := countLiveSessions(snap.Sessions); live > 0 {
				return false, live, nil
			}
		}
	}
	if err := c.Shutdown(); err != nil {
		return false, 0, err
	}
	_ = c.Close()
	waitSocketGone(sockPath, 2*time.Second)
	return true, 0, nil
}

func countLiveSessions(sessions []protocol.SessionSummary) int {
	n := 0
	for _, s := range sessions {
		if s.Status != protocol.StatusExited {
			n++
		}
	}
	return n
}

func waitSocketGone(sockPath string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		c, err := Dial(sockPath)
		if err != nil {
			return true
		}
		_ = c.Close()
		time.Sleep(25 * time.Millisecond)
	}
	return false
}

// Close closes the underlying RPC socket connection.
func (c *Client) Close() error {
	return c.conn.Close()
}

// Call executes one synchronous NDJSON RPC request.
func (c *Client) Call(req protocol.Request) (protocol.Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.seq++
	req.ID = fmt.Sprintf("r-%d", c.seq)
	line, err := json.Marshal(req)
	if err != nil {
		return protocol.Response{}, err
	}
	line = append(line, '\n')
	if _, err := c.conn.Write(line); err != nil {
		return protocol.Response{}, err
	}
	if !c.scanner.Scan() {
		if err := c.scanner.Err(); err != nil {
			return protocol.Response{}, err
		}
		return protocol.Response{}, errors.New("daemon closed connection")
	}
	var resp protocol.Response
	if err := json.Unmarshal(c.scanner.Bytes(), &resp); err != nil {
		return protocol.Response{}, err
	}
	if !resp.OK {
		return resp, errors.New(resp.Error)
	}
	return resp, nil
}

// PingVersion verifies daemon liveness and returns its reported protocol version.
func (c *Client) PingVersion() (int, error) {
	resp, err := c.Call(protocol.Request{Op: protocol.OpPing})
	if err != nil {
		return 0, err
	}
	return resp.ProtocolVersion, nil
}

// Ping verifies daemon liveness.
func (c *Client) Ping() error {
	_, err := c.PingVersion()
	return err
}

// Snapshot returns all projects, sessions, and optionally a focused frame.
func (c *Client) Snapshot(sessionID string, scrollOffset int) (protocol.Response, error) {
	return c.Call(protocol.Request{
		Op:           protocol.OpSnapshot,
		SessionID:    sessionID,
		ScrollOffset: scrollOffset,
	})
}

// ProjectAdd creates and persists a project section.
func (c *Client) ProjectAdd(name, rootDir, harnessName string) (protocol.Response, error) {
	return c.Call(protocol.Request{
		Op:      protocol.OpProjectAdd,
		Name:    name,
		RootDir: rootDir,
		Harness: harnessName,
	})
}

// ProjectRemove deletes a project section.
func (c *Client) ProjectRemove(idOrName string) (protocol.Response, error) {
	return c.Call(protocol.Request{
		Op:        protocol.OpProjectRm,
		ProjectID: idOrName,
	})
}

// ProjectToggle toggles or sets the collapsed state of a project section.
func (c *Client) ProjectToggle(idOrName string, collapsed, toggle bool) (protocol.Response, error) {
	return c.Call(protocol.Request{
		Op:        protocol.OpProjectToggle,
		ProjectID: idOrName,
		Collapsed: collapsed,
		Toggle:    toggle,
	})
}

// SessionSpawn spawns a new PTY session.
func (c *Client) SessionSpawn(req protocol.Request) (protocol.SessionSummary, error) {
	req.Op = protocol.OpSessionSpawn
	resp, err := c.Call(req)
	if err != nil {
		return protocol.SessionSummary{}, err
	}
	if resp.Session == nil {
		return protocol.SessionSummary{}, errors.New("daemon returned empty session")
	}
	return *resp.Session, nil
}

// SessionKill terminates a session cleanly.
func (c *Client) SessionKill(sessionID string) error {
	_, err := c.Call(protocol.Request{Op: protocol.OpSessionKill, SessionID: sessionID})
	return err
}

// SessionRestart respawns an existing session slot.
func (c *Client) SessionRestart(sessionID string, rows, cols int) (protocol.SessionSummary, error) {
	resp, err := c.Call(protocol.Request{
		Op:        protocol.OpSessionRestart,
		SessionID: sessionID,
		Rows:      rows,
		Cols:      cols,
	})
	if err != nil {
		return protocol.SessionSummary{}, err
	}
	if resp.Session == nil {
		return protocol.SessionSummary{}, errors.New("daemon returned empty session")
	}
	return *resp.Session, nil
}

// SessionInput writes raw bytes to a session PTY.
func (c *Client) SessionInput(sessionID string, data []byte) error {
	_, err := c.Call(protocol.Request{
		Op:        protocol.OpSessionInput,
		SessionID: sessionID,
		InputB64:  base64.StdEncoding.EncodeToString(data),
	})
	return err
}

// SessionResize resizes a session PTY and VT screen.
func (c *Client) SessionResize(sessionID string, rows, cols int) error {
	_, err := c.Call(protocol.Request{
		Op:        protocol.OpSessionResize,
		SessionID: sessionID,
		Rows:      rows,
		Cols:      cols,
	})
	return err
}

// SessionCapture fetches plain text from a session screen.
func (c *Client) SessionCapture(sessionID string, includeScrollback bool, maxLines int) (string, error) {
	resp, err := c.Call(protocol.Request{
		Op:                protocol.OpSessionCapture,
		SessionID:         sessionID,
		IncludeScrollback: includeScrollback,
		MaxLines:          maxLines,
	})
	if err != nil {
		return "", err
	}
	return resp.Capture, nil
}

// HookEvent reports a Claude Code lifecycle hook event for a session.
func (c *Client) HookEvent(sessionID, event string, payload json.RawMessage) error {
	_, err := c.Call(protocol.Request{
		Op:        protocol.OpHookEvent,
		SessionID: sessionID,
		Event:     event,
		Payload:   payload,
	})
	return err
}

// SessionDiscover lists external live Claude Code sessions and recent resumable transcripts.
func (c *Client) SessionDiscover(liveOnly bool, query string) ([]adopt.Candidate, error) {
	resp, err := c.Call(protocol.Request{
		Op:       protocol.OpSessionDiscover,
		LiveOnly: liveOnly,
		Query:    query,
	})
	if err != nil {
		return nil, err
	}
	return resp.Candidates, nil
}

// SessionImport migrates a live or past session into muster.
func (c *Client) SessionImport(req protocol.Request) (protocol.Response, error) {
	req.Op = protocol.OpSessionImport
	return c.Call(req)
}

// SessionUpdate renames a live session and/or moves it to another project section.
func (c *Client) SessionUpdate(sessionID, label, projectID string) (protocol.SessionSummary, error) {
	resp, err := c.Call(protocol.Request{
		Op:        protocol.OpSessionUpdate,
		SessionID: sessionID,
		Label:     label,
		ProjectID: projectID,
	})
	if err != nil {
		return protocol.SessionSummary{}, err
	}
	if resp.Session == nil {
		return protocol.SessionSummary{}, errors.New("daemon returned empty session")
	}
	return *resp.Session, nil
}

// SetSidebarWidth updates and persists the configured left sidebar width in columns.
func (c *Client) SetSidebarWidth(width int) (int, error) {
	resp, err := c.Call(protocol.Request{
		Op:           protocol.OpWorkspaceUpdate,
		SidebarWidth: width,
	})
	if err != nil {
		return 0, err
	}
	return resp.SidebarWidth, nil
}

// SetTheme updates and persists the active TUI color theme name.
func (c *Client) SetTheme(theme string) (string, error) {
	resp, err := c.Call(protocol.Request{
		Op:    protocol.OpWorkspaceUpdate,
		Theme: theme,
	})
	if err != nil {
		return "", err
	}
	return resp.Theme, nil
}

// Shutdown requests clean daemon termination.
func (c *Client) Shutdown() error {
	_, err := c.Call(protocol.Request{Op: protocol.OpShutdown})
	return err
}

// Subscription streams live state and frame updates over a dedicated socket connection.
type Subscription struct {
	conn net.Conn
	mu   sync.Mutex
}

// Subscribe opens a dedicated event stream connection to the daemon.
func Subscribe(sockPath, focusSessionID string, scrollOffset int) (*Subscription, <-chan protocol.Event, error) {
	if sockPath == "" {
		sockPath = config.SocketPath()
	}
	conn, err := net.DialTimeout("unix", sockPath, 2*time.Second)
	if err != nil {
		return nil, nil, err
	}

	req := protocol.Request{
		Op:           protocol.OpSubscribe,
		SessionID:    focusSessionID,
		ScrollOffset: scrollOffset,
	}
	line, err := json.Marshal(req)
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	line = append(line, '\n')
	if _, err := conn.Write(line); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}

	sub := &Subscription{conn: conn}
	ch := make(chan protocol.Event, 64)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(conn)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			var ev protocol.Event
			if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
				continue
			}
			ch <- ev
		}
	}()

	return sub, ch, nil
}

// SetFocus updates which session and scrollback offset the server streams frames for.
func (s *Subscription) SetFocus(sessionID string, scrollOffset int) error {
	return s.send(protocol.Request{
		Op:           protocol.OpSetFocus,
		SessionID:    sessionID,
		ScrollOffset: scrollOffset,
	})
}

// Resize requests a PTY resize on the focused session via the stream connection.
func (s *Subscription) Resize(sessionID string, rows, cols int) error {
	return s.send(protocol.Request{
		Op:        protocol.OpSessionResize,
		SessionID: sessionID,
		Rows:      rows,
		Cols:      cols,
	})
}

// Close closes the subscription socket.
func (s *Subscription) Close() error {
	return s.conn.Close()
}

func (s *Subscription) send(req protocol.Request) error {
	line, err := json.Marshal(req)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	s.mu.Lock()
	_, err = s.conn.Write(line)
	s.mu.Unlock()
	return err
}
