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
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/grassclaw/muster/internal/protocol"
)

type pipeAddr string

func (a pipeAddr) Network() string { return "pipe" }
func (a pipeAddr) String() string  { return string(a) }

type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{
		conns:  make(chan net.Conn, 8),
		closed: make(chan struct{}),
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr("pipe") }

func (l *pipeListener) Dial() (net.Conn, error) {
	serverConn, clientConn := net.Pipe()
	select {
	case l.conns <- serverConn:
		return clientConn, nil
	case <-l.closed:
		_ = serverConn.Close()
		_ = clientConn.Close()
		return nil, net.ErrClosed
	}
}

func TestDaemonSessionHooksPersistenceAndKill(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	homeDir := filepath.Join(tmp, "home")
	projDir := filepath.Join(tmp, "proj-alpha")
	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	pl := newPipeListener()
	srv, err := NewServerWithListener(pl, "", cfgDir, homeDir)
	if err != nil {
		t.Fatalf("NewServerWithListener: %v", err)
	}
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve()
	}()
	defer func() {
		_ = srv.Close()
		<-serveErr
	}()

	conn1, err := pl.Dial()
	if err != nil {
		t.Fatalf("Dial pipe: %v", err)
	}
	c := NewClientConn("", conn1)
	if err := c.Ping(); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	ver, err := c.PingVersion()
	if err != nil || ver != protocol.ProtocolVersion {
		t.Fatalf("PingVersion = (%d, %v), want (%d, nil)", ver, err, protocol.ProtocolVersion)
	}
	if _, err := c.ProjectAdd("alpha", projDir, "claude"); err != nil {
		t.Fatalf("ProjectAdd: %v", err)
	}

	sess, err := c.SessionSpawn(protocol.Request{
		ProjectID: "alpha",
		Label:     "worker",
		Harness:   "shell",
		Command:   []string{"/bin/sh", "-c", "echo READY; read line; echo \"DONE:$line\"; sleep 5"},
		Rows:      24,
		Cols:      80,
	})
	if err != nil {
		t.Fatalf("SessionSpawn: %v", err)
	}

	waitCapture(t, c, sess.ID, "READY")

	// Hook transitions: PreToolUse -> working, PermissionRequest -> blocked, Stop -> done.
	if err := c.HookEvent(sess.ID, "PreToolUse", json.RawMessage(`{"tool_name":"Bash"}`)); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, c, sess.ID, protocol.StatusWorking, "Bash")

	if err := c.HookEvent(sess.ID, "PostToolUse", json.RawMessage(`{"tool_name":"Read"}`)); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, c, sess.ID, protocol.StatusWorking, "Read")

	if err := c.HookEvent(sess.ID, "PermissionRequest", json.RawMessage(`{"tool_name":"Write"}`)); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, c, sess.ID, protocol.StatusBlocked, "permission: Write")

	// Disconnect client and reconnect to verify session persistence.
	_ = c.Close()
	conn2, err := pl.Dial()
	if err != nil {
		t.Fatalf("reconnect Dial pipe: %v", err)
	}
	c2 := NewClientConn("", conn2)
	defer func() { _ = c2.Close() }()

	assertStatus(t, c2, sess.ID, protocol.StatusBlocked, "permission: Write")

	if err := c2.SessionInput(sess.ID, []byte("go-ahead\r")); err != nil {
		t.Fatal(err)
	}
	waitCapture(t, c2, sess.ID, "DONE:go-ahead")

	if err := c2.HookEvent(sess.ID, "Stop", nil); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, c2, sess.ID, protocol.StatusDone, "ready")

	// Rename session and move it to another project section; verify sidebar width persists.
	if _, err := c2.ProjectAdd("beta", projDir, "claude"); err != nil {
		t.Fatalf("ProjectAdd beta: %v", err)
	}
	updated, err := c2.SessionUpdate(sess.ID, "renamed-worker", "beta")
	if err != nil {
		t.Fatalf("SessionUpdate: %v", err)
	}
	if updated.Label != "renamed-worker" || updated.ProjectID != "beta" {
		t.Fatalf("unexpected updated session: %+v", updated)
	}
	if w, err := c2.SetSidebarWidth(36); err != nil || w != 36 {
		t.Fatalf("SetSidebarWidth = (%d, %v), want (36, nil)", w, err)
	}
	snapUpd, err := c2.Snapshot("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if snapUpd.SidebarWidth != 36 || len(snapUpd.Sessions) != 1 || snapUpd.Sessions[0].Label != "renamed-worker" || snapUpd.Sessions[0].ProjectID != "beta" {
		t.Fatalf("unexpected snapshot after update: width=%d sessions=%+v", snapUpd.SidebarWidth, snapUpd.Sessions)
	}

	if err := c2.SessionKill(sess.ID); err != nil {
		t.Fatalf("SessionKill: %v", err)
	}
	snap, err := c2.Snapshot("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Sessions) != 0 {
		t.Fatalf("expected 0 sessions after kill, got %d", len(snap.Sessions))
	}
}

func TestDaemonImportAutoCreatesProjectAndSetsResumeID(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	homeDir := filepath.Join(tmp, "home")
	projGamma := filepath.Join(tmp, "gamma-api")
	if err := os.MkdirAll(projGamma, 0o755); err != nil {
		t.Fatal(err)
	}

	// Create a synthetic past Claude transcript for projGamma.
	trDir := filepath.Join(homeDir, ".claude", "projects", "gamma")
	if err := os.MkdirAll(trDir, 0o755); err != nil {
		t.Fatal(err)
	}
	trLine := `{"type":"user","cwd":` + `"` + projGamma + `"` + `,"gitBranch":"main","sessionId":"uuid-gamma-42","message":{"role":"user","content":"Add metrics endpoint"}}` + "\n"
	if err := os.WriteFile(filepath.Join(trDir, "uuid-gamma-42.jsonl"), []byte(trLine), 0o644); err != nil {
		t.Fatal(err)
	}

	pl := newPipeListener()
	srv, err := NewServerWithListener(pl, "", cfgDir, homeDir)
	if err != nil {
		t.Fatal(err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve() }()
	defer func() {
		_ = srv.Close()
		<-serveErr
	}()

	conn, err := pl.Dial()
	if err != nil {
		t.Fatal(err)
	}
	c := NewClientConn("", conn)
	defer func() { _ = c.Close() }()

	cands, err := c.SessionDiscover(false, "metrics")
	if err != nil {
		t.Fatalf("SessionDiscover: %v", err)
	}
	if len(cands) != 1 || cands[0].SessionID != "uuid-gamma-42" {
		t.Fatalf("unexpected candidates: %+v", cands)
	}

	imResp, err := c.SessionImport(protocol.Request{
		ResumeID: "uuid-gamma-42",
		Command:  []string{"/bin/sh", "-c", "echo GAMMA_RESUMED; sleep 5"},
		Rows:     24,
		Cols:     80,
	})
	if err != nil {
		t.Fatalf("SessionImport: %v", err)
	}
	if !imResp.ProjectCreated || imResp.Session == nil {
		t.Fatalf("expected auto-created project and session, got %+v", imResp)
	}
	if imResp.Session.ProjectID != "gamma-api" || imResp.Session.ClaudeSessionID != "uuid-gamma-42" {
		t.Fatalf("unexpected imported session: %+v", imResp.Session)
	}
	waitCapture(t, c, imResp.Session.ID, "GAMMA_RESUMED")

	snap0, err := c.Snapshot(imResp.Session.ID, 0)
	if err != nil || snap0.Frame == nil {
		t.Fatalf("Snapshot(0): %v", err)
	}
	if !snap0.Frame.TranscriptSeeded || snap0.Frame.ScrollbackLen <= 0 {
		t.Fatalf("expected seeded transcript scrollback on resumed session, got seeded=%v len=%d", snap0.Frame.TranscriptSeeded, snap0.Frame.ScrollbackLen)
	}
	snapSB, err := c.Snapshot(imResp.Session.ID, snap0.Frame.ScrollbackLen)
	if err != nil || snapSB.Frame == nil {
		t.Fatalf("Snapshot(sb): %v", err)
	}
	var sbText strings.Builder
	for _, row := range snapSB.Frame.Cells {
		for _, cell := range row {
			if cell.Width != 0 && cell.Rune != 0 {
				sbText.WriteRune(cell.Rune)
			}
		}
		sbText.WriteByte('\n')
	}
	if !strings.Contains(sbText.String(), "Add metrics endpoint") {
		t.Fatalf("seeded scrollback missing prompt text:\n%s", sbText.String())
	}

	// Simulate Claude Code `/rename` appending custom-title to transcript and verify pollClaudeRename picks it up.
	trPath := filepath.Join(trDir, "uuid-gamma-42.jsonl")
	now := time.Now()
	if err := os.WriteFile(trPath, []byte(trLine+`{"type":"custom-title","customTitle":"metrics-v2","sessionId":"uuid-gamma-42"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(trPath, now.Add(2*time.Second), now.Add(2*time.Second))
	srv.mu.RLock()
	ds := srv.sessions[imResp.Session.ID]
	srv.mu.RUnlock()
	if newLbl, cid, changed := ds.pollClaudeRename(homeDir); !changed || newLbl != "metrics-v2" || cid != "uuid-gamma-42" {
		t.Fatalf("pollClaudeRename = (%q, %q, %v), want (metrics-v2, uuid-gamma-42, true)", newLbl, cid, changed)
	}

	_ = c.SessionKill(imResp.Session.ID)
}

func TestDaemonUnixSocketSmoke(t *testing.T) {
	tmp := t.TempDir()
	sockDir, err := os.MkdirTemp("", "ms-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "m.sock")

	srv, err := NewServer(sock, filepath.Join(tmp, "cfg"), filepath.Join(tmp, "home"))
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve()
	}()
	defer func() {
		_ = srv.Close()
		<-serveErr
	}()

	c, err := Dial(sock)
	if err != nil {
		if errors.Is(err, syscall.EPERM) {
			t.Skip("AF_UNIX connect denied by host sandbox (EPERM); verified via hack/acceptance/m0.sh")
		}
		t.Fatalf("Dial unix: %v", err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Ping(); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	ver, err := c.PingVersion()
	if err != nil || ver != protocol.ProtocolVersion {
		t.Fatalf("PingVersion = (%d, %v), want (%d, nil)", ver, err, protocol.ProtocolVersion)
	}
}

func TestDaemonPingProtocolVersionAndShutdown(t *testing.T) {
	tmp := t.TempDir()
	pl := newPipeListener()
	srv, err := NewServerWithListener(pl, "", filepath.Join(tmp, "cfg"), filepath.Join(tmp, "home"))
	if err != nil {
		t.Fatalf("NewServerWithListener: %v", err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve() }()

	conn, err := pl.Dial()
	if err != nil {
		t.Fatalf("Dial pipe: %v", err)
	}
	c := NewClientConn("", conn)
	defer func() { _ = c.Close() }()

	ver, err := c.PingVersion()
	if err != nil || ver != protocol.ProtocolVersion {
		t.Fatalf("PingVersion = (%d, %v), want (%d, nil)", ver, err, protocol.ProtocolVersion)
	}
	if err := c.Shutdown(); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := <-serveErr; err != nil {
		t.Fatalf("Serve returned error after Shutdown: %v", err)
	}
}

func TestDaemonWorkspaceThemeWithoutClobberingSidebar(t *testing.T) {
	tmp := t.TempDir()
	pl := newPipeListener()
	srv, err := NewServerWithListener(pl, "", filepath.Join(tmp, "cfg"), filepath.Join(tmp, "home"))
	if err != nil {
		t.Fatalf("NewServerWithListener: %v", err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve() }()

	conn, err := pl.Dial()
	if err != nil {
		t.Fatalf("Dial pipe: %v", err)
	}
	c := NewClientConn("", conn)
	defer func() { _ = c.Close() }()

	w, err := c.SetSidebarWidth(34)
	if err != nil || w != 34 {
		t.Fatalf("SetSidebarWidth(34) = (%d, %v), want (34, nil)", w, err)
	}
	theme, err := c.SetTheme("nord")
	if err != nil || theme != "nord" {
		t.Fatalf("SetTheme(nord) = (%q, %v), want (nord, nil)", theme, err)
	}
	snap, err := c.Snapshot("", 0)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.SidebarWidth != 34 || snap.Theme != "nord" {
		t.Fatalf("Snapshot workspace prefs = (width=%d, theme=%q), want (34, nord)", snap.SidebarWidth, snap.Theme)
	}
	if err := c.Shutdown(); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := <-serveErr; err != nil {
		t.Fatalf("Serve returned error: %v", err)
	}
}

func TestCountLiveSessionsIgnoresExited(t *testing.T) {
	exitedOnly := []protocol.SessionSummary{
		{ID: "s-1", Status: protocol.StatusExited},
		{ID: "s-2", Status: protocol.StatusExited},
	}
	if got := countLiveSessions(exitedOnly); got != 0 {
		t.Fatalf("countLiveSessions(exitedOnly) = %d, want 0", got)
	}
	mixed := []protocol.SessionSummary{
		{ID: "s-1", Status: protocol.StatusExited},
		{ID: "s-2", Status: protocol.StatusWorking},
		{ID: "s-3", Status: protocol.StatusDone},
	}
	if got := countLiveSessions(mixed); got != 2 {
		t.Fatalf("countLiveSessions(mixed) = %d, want 2", got)
	}
}

func waitCapture(t *testing.T, c *Client, sessID, substr string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		txt, err := c.SessionCapture(sessID, false, 0)
		if err == nil && strings.Contains(txt, substr) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	txt, _ := c.SessionCapture(sessID, false, 0)
	t.Fatalf("timed out waiting for %q in capture; got %q", substr, txt)
}

func assertStatus(t *testing.T, c *Client, sessID, wantStatus, wantDetail string) {
	t.Helper()
	snap, err := c.Snapshot("", 0)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for _, s := range snap.Sessions {
		if s.ID == sessID {
			if s.Status != wantStatus || s.StatusDetail != wantDetail {
				t.Fatalf("session status = (%q, %q), want (%q, %q)", s.Status, s.StatusDetail, wantStatus, wantDetail)
			}
			return
		}
	}
	t.Fatalf("session %q missing from snapshot", sessID)
}
