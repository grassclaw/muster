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
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// ProcInfo holds lightweight OS process metadata needed for session correlation and safe tab closing.
type ProcInfo struct {
	PID  int
	PPID int
	PGID int
	TTY  string
	Comm string
	Args string
	CWD  string
}

// ListProcesses enumerates running processes using ps(1).
func ListProcesses() (map[int]ProcInfo, error) {
	out, err := exec.Command("ps", "-axo", "pid=,ppid=,pgid=,tty=,args=").Output()
	if err != nil {
		return nil, err
	}
	procs := make(map[int]ProcInfo)
	for _, rawLine := range strings.Split(string(out), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		pgid, err3 := strconv.Atoi(fields[2])
		if err1 != nil || err2 != nil || err3 != nil || pid <= 0 {
			continue
		}
		args := strings.Join(fields[4:], " ")
		tok := firstArgToken(args)
		procs[pid] = ProcInfo{
			PID:  pid,
			PPID: ppid,
			PGID: pgid,
			TTY:  normalizeTTY(fields[3]),
			Comm: filepath.Base(tok),
			Args: args,
		}
	}
	return procs, nil
}

// ResolveProcessCWD resolves the current working directory of pid via /proc or lsof(8).
func ResolveProcessCWD(pid int) string {
	if pid <= 0 {
		return ""
	}
	if runtime.GOOS == "linux" {
		if target, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "cwd")); err == nil {
			return target
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "lsof", "-a", "-p", strconv.Itoa(pid), "-d", "cwd", "-Fn").Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "n") && len(line) > 1 {
			return strings.TrimSpace(line[1:])
		}
	}
	return ""
}

// DetectHostTerminal walks the parent process tree to identify the terminal hosting pid.
func DetectHostTerminal(procs map[int]ProcInfo, pid int) string {
	cur := pid
	for hop := 0; hop < 16 && cur > 1; hop++ {
		p, ok := procs[cur]
		if !ok {
			break
		}
		joined := strings.ToLower(p.Comm + " " + p.Args)
		switch {
		case strings.Contains(joined, "tmux"):
			return "tmux"
		case strings.Contains(joined, "iterm2") || strings.Contains(joined, "iterm.app"):
			return "iTerm2"
		case strings.Contains(joined, "terminal.app"):
			return "Terminal"
		case strings.Contains(joined, "ghostty"):
			return "Ghostty"
		case strings.Contains(joined, "wezterm"):
			return "WezTerm"
		case strings.Contains(joined, "kitty"):
			return "kitty"
		case strings.Contains(joined, "alacritty"):
			return "Alacritty"
		case strings.Contains(joined, "warp"):
			return "Warp"
		case strings.Contains(joined, "cursor"):
			return "Cursor"
		case strings.Contains(joined, "visual studio code") || strings.Contains(joined, "/code"):
			return "VSCode"
		}
		if p.PPID == cur {
			break
		}
		cur = p.PPID
	}
	return ""
}

// IsClaudeCommand reports whether comm/args represents a Claude Code CLI process.
func IsClaudeCommand(comm, args string) bool {
	lowerComm := strings.ToLower(strings.TrimSpace(comm))
	lowerArgs := strings.ToLower(args)
	if strings.Contains(lowerArgs, "muster") || strings.Contains(lowerArgs, "claude.app") || strings.Contains(lowerArgs, "claude helper") {
		return false
	}
	if lowerComm == "claude" {
		return true
	}
	tok := strings.ToLower(filepath.Base(firstArgToken(args)))
	if tok == "claude" {
		return true
	}
	if (tok == "node" || tok == "bun" || tok == "deno") &&
		(strings.Contains(lowerArgs, "@anthropic-ai/claude-code") || strings.Contains(lowerArgs, "/claude-code/") || strings.Contains(lowerArgs, "/bin/claude")) {
		return true
	}
	return false
}

// ExtractArgFlags extracts explicit --resume/-r or --session-id values from command args.
func ExtractArgFlags(args string) (resumeID, sessionID string) {
	fields := strings.Fields(args)
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		switch {
		case (f == "--resume" || f == "-r") && i+1 < len(fields):
			if !strings.HasPrefix(fields[i+1], "-") {
				resumeID = fields[i+1]
			}
		case strings.HasPrefix(f, "--resume="):
			resumeID = strings.TrimPrefix(f, "--resume=")
		case f == "--session-id" && i+1 < len(fields):
			if !strings.HasPrefix(fields[i+1], "-") {
				sessionID = fields[i+1]
			}
		case strings.HasPrefix(f, "--session-id="):
			sessionID = strings.TrimPrefix(f, "--session-id=")
		}
	}
	return resumeID, sessionID
}

// AncestorPIDs returns the set containing pid and all of its ancestor PIDs.
func AncestorPIDs(procs map[int]ProcInfo, pid int) map[int]bool {
	out := map[int]bool{}
	cur := pid
	for hop := 0; hop < 32 && cur > 1; hop++ {
		if out[cur] {
			break
		}
		out[cur] = true
		p, ok := procs[cur]
		if !ok || p.PPID <= 1 {
			break
		}
		cur = p.PPID
	}
	return out
}

func firstArgToken(args string) string {
	fields := strings.Fields(args)
	if len(fields) == 0 {
		return ""
	}
	return strings.Trim(fields[0], `"'`)
}

func normalizeTTY(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "??" || raw == "?" {
		return ""
	}
	if strings.HasPrefix(raw, "/dev/") {
		return raw
	}
	if strings.HasPrefix(raw, "s") && len(raw) > 1 && raw[1] >= '0' && raw[1] <= '9' {
		return "/dev/tty" + raw
	}
	return "/dev/" + raw
}
