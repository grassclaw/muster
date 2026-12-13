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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ExternalRecord records a live Claude Code session observed outside muster via hooks.
type ExternalRecord struct {
	PID            int       `json:"pid"`
	TTY            string    `json:"tty,omitempty"`
	CWD            string    `json:"cwd,omitempty"`
	SessionID      string    `json:"session_id,omitempty"`
	TranscriptPath string    `json:"transcript_path,omitempty"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// ClaudeSessionFile mirrors Claude Code's ~/.claude/sessions/<pid>.json metadata.
type ClaudeSessionFile struct {
	PID       int    `json:"pid"`
	CWD       string `json:"cwd"`
	Name      string `json:"name"`
	SessionID string `json:"sessionId"`
	ProcStart string `json:"procStart"`
}

// RecordExternalHook updates or removes <configDir>/external-sessions/<pid>.json
// when `muster hook` is invoked from a Claude session running outside muster.
func RecordExternalHook(configDir, event string, payload []byte) error {
	if configDir == "" {
		return nil
	}
	var data struct {
		PID            int    `json:"pid"`
		SessionID      string `json:"session_id"`
		CWD            string `json:"cwd"`
		TranscriptPath string `json:"transcript_path"`
	}
	if len(payload) > 0 {
		_ = json.Unmarshal(payload, &data)
	}

	pid := data.PID
	var tty string
	if pid <= 0 {
		pid, tty = resolveHookOwner()
	} else {
		tty = queryProcessTTY(pid)
	}
	if pid <= 1 {
		return nil
	}

	dir := filepath.Join(configDir, "external-sessions")
	path := filepath.Join(dir, fmt.Sprintf("%d.json", pid))

	if event == "SessionEnd" {
		_ = os.Remove(path)
		return nil
	}
	if data.SessionID == "" && data.CWD == "" && data.TranscriptPath == "" {
		return nil
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	// Prune stale files for exited PIDs opportunistically.
	pruneDeadRecords(dir)

	rec := ExternalRecord{
		PID:            pid,
		TTY:            tty,
		CWD:            data.CWD,
		SessionID:      data.SessionID,
		TranscriptPath: data.TranscriptPath,
		UpdatedAt:      time.Now().UTC(),
	}
	// Preserve existing session_id / cwd if a subsequent hook omits one.
	if prevRaw, err := os.ReadFile(path); err == nil {
		var prev ExternalRecord
		if json.Unmarshal(prevRaw, &prev) == nil {
			if rec.SessionID == "" {
				rec.SessionID = prev.SessionID
			}
			if rec.CWD == "" {
				rec.CWD = prev.CWD
			}
			if rec.TranscriptPath == "" {
				rec.TranscriptPath = prev.TranscriptPath
			}
			if rec.TTY == "" {
				rec.TTY = prev.TTY
			}
		}
	}

	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeFileAtomic(path, raw, 0o600)
}

// LoadExternalRecords loads live external-session records and ignores dead PIDs.
func LoadExternalRecords(configDir string) map[int]ExternalRecord {
	out := make(map[int]ExternalRecord)
	if configDir == "" {
		return out
	}
	dir := filepath.Join(configDir, "external-sessions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var rec ExternalRecord
		if err := json.Unmarshal(raw, &rec); err != nil || rec.PID <= 1 {
			continue
		}
		if !pidAlive(rec.PID) {
			continue
		}
		out[rec.PID] = rec
	}
	return out
}

// LoadClaudeSessionFiles reads ~/.claude/sessions/*.json for active PID metadata.
func LoadClaudeSessionFiles(homeDir string) map[int]ClaudeSessionFile {
	out := make(map[int]ClaudeSessionFile)
	if homeDir == "" {
		return out
	}
	dir := filepath.Join(homeDir, ".claude", "sessions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var sf ClaudeSessionFile
		if err := json.Unmarshal(raw, &sf); err != nil {
			continue
		}
		if sf.PID <= 1 {
			if p, perr := strconv.Atoi(strings.TrimSuffix(e.Name(), ".json")); perr == nil {
				sf.PID = p
			}
		}
		if sf.PID > 1 && pidAlive(sf.PID) {
			out[sf.PID] = sf
		}
	}
	return out
}

func resolveHookOwner() (int, string) {
	ppid := os.Getppid()
	if ppid <= 1 {
		return 0, ""
	}
	cur := ppid
	firstTTY := ""
	for hop := 0; hop < 4 && cur > 1; hop++ {
		nextPPID, tty, args, ok := queryPSLine(cur)
		if !ok {
			break
		}
		if firstTTY == "" && tty != "" {
			firstTTY = tty
		}
		if IsClaudeCommand(firstArgToken(args), args) {
			return cur, tty
		}
		cur = nextPPID
	}
	if firstTTY == "" {
		firstTTY = queryProcessTTY(ppid)
	}
	return ppid, firstTTY
}

func queryProcessTTY(pid int) string {
	_, tty, _, ok := queryPSLine(pid)
	if !ok {
		return ""
	}
	return tty
}

func queryPSLine(pid int) (ppid int, tty string, args string, ok bool) {
	out, err := exec.Command("ps", "-o", "ppid=,tty=,args=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0, "", "", false
	}
	line := strings.TrimSpace(string(out))
	if line == "" {
		return 0, "", "", false
	}
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return 0, "", "", false
	}
	p, err := strconv.Atoi(fields[0])
	if err != nil {
		return 0, "", "", false
	}
	return p, normalizeTTY(fields[1]), strings.Join(fields[2:], " "), true
}

func pruneDeadRecords(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), ".json")
		pid, err := strconv.Atoi(stem)
		if err != nil || pid <= 1 {
			continue
		}
		if !pidAlive(pid) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func pidAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func writeFileAtomic(target string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// ReadClaudeSessionName reads Claude Code's ~/.claude/sessions/<pid>.json metadata name and modtime.
func ReadClaudeSessionName(homeDir string, pid int) (string, time.Time) {
	if homeDir == "" || pid <= 1 {
		return "", time.Time{}
	}
	path := filepath.Join(homeDir, ".claude", "sessions", fmt.Sprintf("%d.json", pid))
	info, err := os.Stat(path)
	if err != nil {
		return "", time.Time{}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", time.Time{}
	}
	var sf ClaudeSessionFile
	if json.Unmarshal(raw, &sf) != nil {
		return "", info.ModTime().UTC()
	}
	return strings.TrimSpace(sf.Name), info.ModTime().UTC()
}
