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
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grassclaw/muster/internal/config"
	"github.com/grassclaw/muster/internal/pty"
)

func TestScanTranscriptsAndDiscoverCorrelation(t *testing.T) {
	home := t.TempDir()
	cfgDir := t.TempDir()
	projAlpha := filepath.Join(t.TempDir(), "alpha-service")
	projBeta := filepath.Join(t.TempDir(), "beta-cli")
	if err := os.MkdirAll(projAlpha, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(projBeta, 0o755); err != nil {
		t.Fatal(err)
	}

	alphaSlug := EncodeProjectDir(projAlpha)
	alphaTrDir := filepath.Join(home, ".claude", "projects", alphaSlug)
	if err := os.MkdirAll(alphaTrDir, 0o755); err != nil {
		t.Fatal(err)
	}
	trAlpha := `{"type":"user","cwd":` + strconv.Quote(projAlpha) + `,"gitBranch":"feat/oauth","sessionId":"uuid-alpha-1","message":{"role":"user","content":"Implement OAuth refresh"}}` + "\n"
	if err := os.WriteFile(filepath.Join(alphaTrDir, "uuid-alpha-1.jsonl"), []byte(trAlpha), 0o644); err != nil {
		t.Fatal(err)
	}

	betaSlug := EncodeProjectDir(projBeta)
	betaTrDir := filepath.Join(home, ".claude", "projects", betaSlug)
	if err := os.MkdirAll(betaTrDir, 0o755); err != nil {
		t.Fatal(err)
	}
	trBeta := `{"type":"user","cwd":` + strconv.Quote(projBeta) + `,"gitBranch":"main","sessionId":"uuid-beta-1","message":{"role":"user","content":"Fix CLI flags"}}` + "\n"
	if err := os.WriteFile(filepath.Join(betaTrDir, "uuid-beta-1.jsonl"), []byte(trBeta), 0o644); err != nil {
		t.Fatal(err)
	}

	// Managed muster session PID 400 and live external PID 500 (--resume) and PID 600 (CWD match).
	procs := map[int]ProcInfo{
		1:   {PID: 1, PPID: 0, Comm: "launchd"},
		300: {PID: 300, PPID: 1, TTY: "/dev/ttys001", Comm: "Ghostty", Args: "Ghostty"},
		400: {PID: 400, PPID: 300, TTY: "/dev/ttys002", Comm: "claude", Args: "claude", CWD: projAlpha},
		500: {PID: 500, PPID: 300, TTY: "/dev/ttys003", Comm: "claude", Args: "claude --resume uuid-alpha-1", CWD: projAlpha},
		600: {PID: 600, PPID: 300, TTY: "/dev/ttys004", Comm: "claude", Args: "claude", CWD: projBeta},
	}

	cands, err := Discover(DiscoverOptions{
		HomeDir:   home,
		ConfigDir: cfgDir,
		Projects: []config.Project{
			{ID: "alpha", Name: "alpha", RootDir: projAlpha, DefaultHarness: "claude"},
		},
		ManagedPIDs:      map[int]bool{400: true},
		ManagedClaudeIDs: map[string]bool{},
		ProcessLister:    func() (map[int]ProcInfo, error) { return procs, nil },
		CWDResolver:      func(pid int) string { return procs[pid].CWD },
	})
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(cands) != 2 {
		t.Fatalf("expected 2 live external candidates (excluding managed 400), got %d: %+v", len(cands), cands)
	}

	byPID := map[int]Candidate{}
	for _, c := range cands {
		byPID[c.PID] = c
	}
	if byPID[500].Confidence != ConfidenceExact || byPID[500].SessionID != "uuid-alpha-1" || byPID[500].MatchedProjectID != "alpha" || byPID[500].HostApp != "Ghostty" {
		t.Fatalf("unexpected candidate 500: %+v", byPID[500])
	}
	if byPID[600].Confidence != ConfidenceHigh || byPID[600].SessionID != "uuid-beta-1" || byPID[600].MatchedProjectID != "" {
		t.Fatalf("unexpected candidate 600: %+v", byPID[600])
	}

	// Verify query search filters cleanly.
	filtered, err := Discover(DiscoverOptions{
		HomeDir:       home,
		ConfigDir:     cfgDir,
		ManagedPIDs:   map[int]bool{400: true},
		ProcessLister: func() (map[int]ProcInfo, error) { return procs, nil },
		CWDResolver:   func(pid int) string { return procs[pid].CWD },
		Query:         "oauth",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 1 || filtered[0].SessionID != "uuid-alpha-1" {
		t.Fatalf("unexpected query results: %+v", filtered)
	}
}

func TestRealPTYBannerAndSafeTabClose(t *testing.T) {
	// Spawn a real interactive-like shell on a real PTY that launches a child "fake-claude"
	// process and then waits on builtin read (zero remaining children) like an idle shell prompt.
	cmd := exec.Command("/bin/sh", "-c", "sleep 30 & child=$!; echo \"PIDS:$$:$child\"; wait $child; read dummy")
	p, err := pty.Start(cmd, 24, 90)
	if err != nil {
		t.Fatalf("pty.Start: %v", err)
	}
	defer func() { _ = p.Close() }()

	waitDone := make(chan error, 1)
	outCh := make(chan string, 32)
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		buf := make([]byte, 1024)
		for {
			n, rerr := p.Read(buf)
			if n > 0 {
				outCh <- string(buf[:n])
			}
			if rerr != nil {
				return
			}
		}
	}()

	var captured strings.Builder
	var shellPID, childPID int
	deadline := time.After(3 * time.Second)
	for childPID == 0 {
		select {
		case chunk := <-outCh:
			captured.WriteString(chunk)
			for _, line := range strings.Split(captured.String(), "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "PIDS:") {
					parts := strings.Split(strings.TrimPrefix(line, "PIDS:"), ":")
					if len(parts) == 2 {
						shellPID, _ = strconv.Atoi(parts[0])
						childPID, _ = strconv.Atoi(parts[1])
					}
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for child PIDs, got %q", captured.String())
		}
	}

	// Reap shellPID asynchronously once it exits (mirrors terminal emulator parent reaping).
	go func() { waitDone <- cmd.Wait() }()

	// Stop the child "claude" process cleanly and write the moved banner to the real slave TTY.
	if err := StopExternalProcess(childPID, 2*time.Second, map[int]bool{os.Getpid(): true}); err != nil {
		t.Fatalf("StopExternalProcess: %v", err)
	}
	if err := WriteMovedBanner(p.SlaveName(), "alpha", "reviewer", "s-1", "uuid-123"); err != nil {
		t.Fatalf("WriteMovedBanner: %v", err)
	}

	deadline = time.After(3 * time.Second)
	for !strings.Contains(captured.String(), "I've moved to muster") {
		select {
		case chunk := <-outCh:
			captured.WriteString(chunk)
		case <-deadline:
			t.Fatalf("banner did not appear on old PTY, got %q", captured.String())
		}
	}

	// Verify CloseOriginTab refuses if muster's own ancestors contain shellPID.
	fakeProcs := map[int]ProcInfo{
		shellPID: {PID: shellPID, PPID: 1, TTY: p.SlaveName(), Comm: "sh"},
		childPID: {PID: childPID, PPID: shellPID, TTY: p.SlaveName(), Comm: "claude"},
	}
	closed, _, warn := CloseOriginTab(fakeProcs, childPID, p.SlaveName(), "", map[int]bool{shellPID: true}, func() (map[int]ProcInfo, error) {
		return map[int]ProcInfo{
			shellPID: {PID: shellPID, PPID: 1, TTY: p.SlaveName(), Comm: "sh"},
		}, nil
	})
	if closed || !strings.Contains(warn, "own terminal") {
		t.Fatalf("expected ancestor refusal, got closed=%v warn=%q", closed, warn)
	}

	// Now verify CloseOriginTab cleanly closes the idle shell on the real PTY.
	closed, method, warn := CloseOriginTab(fakeProcs, childPID, p.SlaveName(), "", map[int]bool{os.Getpid(): true}, func() (map[int]ProcInfo, error) {
		return map[int]ProcInfo{
			shellPID: {PID: shellPID, PPID: 1, TTY: p.SlaveName(), Comm: "sh"},
		}, nil
	})
	if !closed || (method != "shell-sighup" && method != "shell-sigterm") {
		t.Fatalf("expected shell close, got closed=%v method=%q warn=%q", closed, method, warn)
	}

	select {
	case <-waitDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for closed PTY shell to exit")
	}

	_ = fmt.Sprintf("closed=%v", closed)
}

func TestLoadTranscriptLinesAndFindPath(t *testing.T) {
	home := t.TempDir()
	cwd := filepath.Join(t.TempDir(), "my-repo")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	slug := EncodeProjectDir(cwd)
	trDir := filepath.Join(home, ".claude", "projects", slug)
	if err := os.MkdirAll(trDir, 0o755); err != nil {
		t.Fatal(err)
	}
	trPath := filepath.Join(trDir, "sess-123.jsonl")
	content := strings.Join([]string{
		`{"type":"user","isMeta":true,"message":{"role":"user","content":"hidden meta"}}`,
		`{"type":"user","message":{"role":"user","content":"<system-reminder>secret</system-reminder>Hello Claude, please inspect auth flow"}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ignored tool result"},{"type":"text","text":"<command-message>review</command-message><command-name>/review</command-name>"}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"internal thought"},{"type":"tool_use","name":"Read","input":{"file_path":"internal/auth.go"}},{"type":"text","text":"I inspected the auth flow and found no issues."}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := FindTranscriptPath(home, cwd, "sess-123"); got != trPath {
		t.Fatalf("direct FindTranscriptPath = %q, want %q", got, trPath)
	}
	if got := FindTranscriptPath(home, "/some/other/dir", "sess-123"); got != trPath {
		t.Fatalf("fallback FindTranscriptPath = %q, want %q", got, trPath)
	}

	lines, err := LoadTranscriptLines(trPath, 40, 200)
	if err != nil {
		t.Fatalf("LoadTranscriptLines: %v", err)
	}
	var joined strings.Builder
	for _, ln := range lines {
		joined.WriteString(ln.Text)
		joined.WriteByte('\n')
	}
	out := joined.String()
	for _, want := range []string{"> Hello Claude", "/review", "⚙ Read internal/auth.go", "● I inspected the auth flow", "Resumed session history"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in transcript lines:\n%s", want, out)
		}
	}
	for _, forbid := range []string{"hidden meta", "secret", "ignored tool result", "internal thought"} {
		if strings.Contains(out, forbid) {
			t.Fatalf("unexpected filtered text %q in transcript lines:\n%s", forbid, out)
		}
	}
}

func TestReadCustomTitle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s1.jsonl")
	raw := strings.Join([]string{
		`{"type":"user","message":{"role":"user","content":"hi"}}`,
		`{"type":"custom-title","customTitle":"first-name"}`,
		`{"type":"custom-title","customTitle":"api-refactor"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadCustomTitle(path); got != "api-refactor" {
		t.Fatalf("ReadCustomTitle = %q, want api-refactor", got)
	}
}
