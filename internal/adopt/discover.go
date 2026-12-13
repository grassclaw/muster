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
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grassclaw/muster/internal/config"
)

// Correlation confidence levels for discovered sessions.
const (
	ConfidenceExact      = "exact"
	ConfidenceHigh       = "high"
	ConfidenceAmbiguous  = "ambiguous"
	ConfidenceUnresolved = "unresolved"
)

// Candidate represents one external live Claude session or recent resumable transcript.
type Candidate struct {
	ID                   string    `json:"id"`
	Live                 bool      `json:"live"`
	PID                  int       `json:"pid,omitempty"`
	PPID                 int       `json:"ppid,omitempty"`
	TTY                  string    `json:"tty,omitempty"`
	HostApp              string    `json:"host_app,omitempty"`
	CWD                  string    `json:"cwd,omitempty"`
	SessionID            string    `json:"session_id,omitempty"`
	TranscriptPath       string    `json:"transcript_path,omitempty"`
	SessionName          string    `json:"session_name,omitempty"`
	Summary              string    `json:"summary,omitempty"`
	FirstPrompt          string    `json:"first_prompt,omitempty"`
	GitBranch            string    `json:"git_branch,omitempty"`
	ModifiedAt           time.Time `json:"modified_at,omitempty"`
	Confidence           string    `json:"confidence"`
	MatchedProjectID     string    `json:"matched_project_id,omitempty"`
	SuggestedProjectName string    `json:"suggested_project_name,omitempty"`
	AlreadyInMuster      bool      `json:"already_in_muster,omitempty"`
}

// DiscoverOptions configures live process and transcript discovery.
type DiscoverOptions struct {
	HomeDir          string
	ConfigDir        string
	Projects         []config.Project
	ManagedPIDs      map[int]bool
	ManagedClaudeIDs map[string]bool
	LiveOnly         bool
	Query            string
	Limit            int
	ProcessLister    func() (map[int]ProcInfo, error)
	CWDResolver      func(int) string
}

// Discover finds live external Claude Code processes and recent resumable transcripts,
// excluding sessions already managed by muster.
func Discover(opts DiscoverOptions) ([]Candidate, error) {
	if opts.Limit <= 0 {
		opts.Limit = 200
	}
	listProcs := opts.ProcessLister
	if listProcs == nil {
		listProcs = ListProcesses
	}
	resolveCWD := opts.CWDResolver
	if resolveCWD == nil {
		resolveCWD = ResolveProcessCWD
	}

	transcripts, err := ScanTranscripts(opts.HomeDir, opts.Limit)
	if err != nil {
		return nil, err
	}
	trByID := make(map[string]Transcript, len(transcripts))
	trByCWD := make(map[string][]Transcript)
	for _, tr := range transcripts {
		trByID[tr.SessionID] = tr
		if tr.CWD != "" {
			clean := filepath.Clean(tr.CWD)
			trByCWD[clean] = append(trByCWD[clean], tr)
		}
	}

	extRecords := LoadExternalRecords(opts.ConfigDir)
	sessionFiles := LoadClaudeSessionFiles(opts.HomeDir)

	procs, procErr := listProcs()
	if procErr != nil {
		procs = map[int]ProcInfo{}
	}

	type rawLive struct {
		pid     int
		ppid    int
		tty     string
		hostApp string
		cwd     string
		args    string
		ext     *ExternalRecord
		sf      *ClaudeSessionFile
	}

	liveByPID := make(map[int]*rawLive)
	for pid, p := range procs {
		if !IsClaudeCommand(p.Comm, p.Args) {
			continue
		}
		if hasManagedAncestor(procs, pid, opts.ManagedPIDs) {
			continue
		}
		cwd := p.CWD
		if cwd == "" {
			cwd = resolveCWD(pid)
		}
		liveByPID[pid] = &rawLive{
			pid:     pid,
			ppid:    p.PPID,
			tty:     p.TTY,
			hostApp: DetectHostTerminal(procs, pid),
			cwd:     cwd,
			args:    p.Args,
		}
	}

	// Include live hook-recorded external PIDs even if ps(1) was unavailable (e.g. sandboxed).
	for pid, rec := range extRecords {
		if opts.ManagedPIDs[pid] || hasManagedAncestor(procs, pid, opts.ManagedPIDs) {
			continue
		}
		item, ok := liveByPID[pid]
		if !ok {
			if !pidAlive(pid) {
				continue
			}
			item = &rawLive{
				pid: pid,
				tty: rec.TTY,
				cwd: rec.CWD,
			}
			if p, pok := procs[pid]; pok {
				item.ppid = p.PPID
				item.hostApp = DetectHostTerminal(procs, pid)
				item.args = p.Args
				if item.tty == "" {
					item.tty = p.TTY
				}
			}
			liveByPID[pid] = item
		}
		recCopy := rec
		item.ext = &recCopy
		if item.cwd == "" {
			item.cwd = rec.CWD
		}
		if item.tty == "" {
			item.tty = rec.TTY
		}
	}

	for pid, sf := range sessionFiles {
		if opts.ManagedPIDs[pid] || hasManagedAncestor(procs, pid, opts.ManagedPIDs) {
			continue
		}
		if item, ok := liveByPID[pid]; ok {
			sfCopy := sf
			item.sf = &sfCopy
			if item.cwd == "" {
				item.cwd = sf.CWD
			}
		}
	}

	// Count live processes per CWD to detect multi-tab ambiguity when hooks aren't present.
	cwdLiveCount := make(map[string]int)
	for _, item := range liveByPID {
		if item.cwd != "" {
			cwdLiveCount[filepath.Clean(item.cwd)]++
		}
	}

	matchedSessionIDs := make(map[string]bool)
	var liveCandidates []Candidate

	for _, item := range liveByPID {
		cand := Candidate{
			ID:         fmt.Sprintf("live:%d", item.pid),
			Live:       true,
			PID:        item.pid,
			PPID:       item.ppid,
			TTY:        item.tty,
			HostApp:    item.hostApp,
			CWD:        item.cwd,
			Confidence: ConfidenceUnresolved,
		}

		var sid, trPath, sname string
		if item.ext != nil && item.ext.SessionID != "" {
			sid = item.ext.SessionID
			trPath = item.ext.TranscriptPath
			cand.Confidence = ConfidenceExact
			cand.ModifiedAt = item.ext.UpdatedAt
		} else if resID, sesFlagID := ExtractArgFlags(item.args); resID != "" || sesFlagID != "" {
			if resID != "" {
				sid = resID
			} else {
				sid = sesFlagID
			}
			cand.Confidence = ConfidenceExact
		} else if item.sf != nil && item.sf.SessionID != "" {
			sid = item.sf.SessionID
			sname = item.sf.Name
			cand.Confidence = ConfidenceExact
		} else if item.sf != nil {
			sname = item.sf.Name
		}

		if sid == "" && item.cwd != "" {
			cleanCWD := filepath.Clean(item.cwd)
			if list := trByCWD[cleanCWD]; len(list) > 0 {
				sid = list[0].SessionID
				trPath = list[0].FilePath
				if cwdLiveCount[cleanCWD] <= 1 {
					cand.Confidence = ConfidenceHigh
				} else {
					cand.Confidence = ConfidenceAmbiguous
				}
			}
		}

		if sid != "" {
			cand.SessionID = sid
			if opts.ManagedClaudeIDs[sid] {
				cand.AlreadyInMuster = true
			}
			matchedSessionIDs[sid] = true
			if tr, ok := trByID[sid]; ok {
				if cand.CWD == "" {
					cand.CWD = tr.CWD
				}
				if trPath == "" {
					trPath = tr.FilePath
				}
				cand.Summary = tr.Summary
				cand.FirstPrompt = tr.FirstPrompt
				cand.GitBranch = tr.GitBranch
				cand.ModifiedAt = tr.ModifiedAt
			}
		}
		cand.TranscriptPath = trPath
		cand.SessionName = sname
		cand.MatchedProjectID = matchProjectID(opts.Projects, cand.CWD)
		cand.SuggestedProjectName = suggestProjectName(cand.CWD)
		if cand.AlreadyInMuster {
			continue
		}
		if MatchesQuery(cand, opts.Query) {
			liveCandidates = append(liveCandidates, cand)
		}
	}

	sort.Slice(liveCandidates, func(i, j int) bool {
		if !liveCandidates[i].ModifiedAt.Equal(liveCandidates[j].ModifiedAt) {
			return liveCandidates[i].ModifiedAt.After(liveCandidates[j].ModifiedAt)
		}
		return liveCandidates[i].PID < liveCandidates[j].PID
	})

	if opts.LiveOnly {
		return liveCandidates, nil
	}

	var recentCandidates []Candidate
	for _, tr := range transcripts {
		if matchedSessionIDs[tr.SessionID] || opts.ManagedClaudeIDs[tr.SessionID] {
			continue
		}
		cand := Candidate{
			ID:                   "recent:" + tr.SessionID,
			Live:                 false,
			CWD:                  tr.CWD,
			SessionID:            tr.SessionID,
			TranscriptPath:       tr.FilePath,
			Summary:              tr.Summary,
			FirstPrompt:          tr.FirstPrompt,
			GitBranch:            tr.GitBranch,
			ModifiedAt:           tr.ModifiedAt,
			Confidence:           ConfidenceExact,
			MatchedProjectID:     matchProjectID(opts.Projects, tr.CWD),
			SuggestedProjectName: suggestProjectName(tr.CWD),
		}
		if MatchesQuery(cand, opts.Query) {
			recentCandidates = append(recentCandidates, cand)
		}
	}

	return append(liveCandidates, recentCandidates...), nil
}

// MatchesQuery performs case-insensitive multi-token matching across candidate fields.
func MatchesQuery(c Candidate, query string) bool {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(tokens) == 0 {
		return true
	}
	liveTag := "past recent"
	if c.Live {
		liveTag = "live active"
	}
	haystack := strings.ToLower(strings.Join([]string{
		c.SessionID,
		c.CWD,
		c.MatchedProjectID,
		c.SuggestedProjectName,
		c.Summary,
		c.FirstPrompt,
		c.GitBranch,
		c.SessionName,
		c.HostApp,
		c.TTY,
		strconv.Itoa(c.PID),
		liveTag,
	}, " "))
	for _, tok := range tokens {
		if !strings.Contains(haystack, tok) {
			return false
		}
	}
	return true
}

func hasManagedAncestor(procs map[int]ProcInfo, pid int, managed map[int]bool) bool {
	if len(managed) == 0 {
		return false
	}
	if managed[pid] {
		return true
	}
	cur := pid
	for hop := 0; hop < 16 && cur > 1; hop++ {
		if managed[cur] {
			return true
		}
		p, ok := procs[cur]
		if !ok || p.PPID <= 1 || p.PPID == cur {
			break
		}
		cur = p.PPID
	}
	return false
}

func matchProjectID(projects []config.Project, cwd string) string {
	if cwd == "" {
		return ""
	}
	cleanCWD := filepath.Clean(cwd)
	bestID := ""
	bestLen := -1
	for _, p := range projects {
		root := filepath.Clean(p.RootDir)
		if cleanCWD == root || strings.HasPrefix(cleanCWD, root+string(os.PathSeparator)) {
			if len(root) > bestLen {
				bestLen = len(root)
				bestID = p.ID
			}
		}
	}
	return bestID
}

func suggestProjectName(cwd string) string {
	if cwd == "" {
		return "imported"
	}
	base := filepath.Base(filepath.Clean(cwd))
	if base == "" || base == "/" || base == "." {
		return "imported"
	}
	return base
}
