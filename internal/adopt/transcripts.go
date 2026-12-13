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

// Package adopt discovers external Claude Code sessions and resumable transcripts,
// correlates live processes to session IDs, and migrates them cleanly into muster.
package adopt

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const defaultTranscriptLimit = 200

// Transcript describes a resumable Claude Code conversation transcript under ~/.claude/projects/.
type Transcript struct {
	SessionID   string    `json:"session_id"`
	CWD         string    `json:"cwd,omitempty"`
	ProjectSlug string    `json:"project_slug,omitempty"`
	FilePath    string    `json:"file_path"`
	Summary     string    `json:"summary,omitempty"`
	FirstPrompt string    `json:"first_prompt,omitempty"`
	GitBranch   string    `json:"git_branch,omitempty"`
	ModifiedAt  time.Time `json:"modified_at"`
	SizeBytes   int64     `json:"size_bytes"`
}

// EncodeProjectDir sanitizes a directory path the same way Claude Code maps
// working directories into ~/.claude/projects/<encoded-path>/.
func EncodeProjectDir(cwd string) string {
	cwd = filepath.Clean(cwd)
	replacer := strings.NewReplacer("/", "-", ".", "-", " ", "-")
	return replacer.Replace(cwd)
}

type indexEntry struct {
	SessionID   string `json:"sessionId"`
	ProjectPath string `json:"projectPath"`
	Summary     string `json:"summary"`
	FirstPrompt string `json:"firstPrompt"`
	GitBranch   string `json:"gitBranch"`
	Modified    string `json:"modified"`
}

// ScanTranscripts scans <homeDir>/.claude/projects/*/*.jsonl and returns the most
// recently modified transcripts up to limit.
func ScanTranscripts(homeDir string, limit int) ([]Transcript, error) {
	if homeDir == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = defaultTranscriptLimit
	}
	projectsRoot := filepath.Join(homeDir, ".claude", "projects")
	projDirs, err := os.ReadDir(projectsRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	byID := make(map[string]Transcript)
	for _, pd := range projDirs {
		if !pd.IsDir() {
			continue
		}
		dirPath := filepath.Join(projectsRoot, pd.Name())
		idxMap := readSessionsIndex(filepath.Join(dirPath, "sessions-index.json"))

		entries, err := os.ReadDir(dirPath)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if !strings.HasSuffix(name, ".jsonl") || strings.HasPrefix(name, "agent-") {
				continue
			}
			sid := strings.TrimSuffix(name, ".jsonl")
			if sid == "" {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			fullPath := filepath.Join(dirPath, name)
			tr := Transcript{
				SessionID:   sid,
				ProjectSlug: pd.Name(),
				FilePath:    fullPath,
				ModifiedAt:  info.ModTime().UTC(),
				SizeBytes:   info.Size(),
			}
			if idx, ok := idxMap[sid]; ok {
				tr.CWD = idx.ProjectPath
				tr.Summary = idx.Summary
				tr.FirstPrompt = idx.FirstPrompt
				tr.GitBranch = idx.GitBranch
				if idx.Modified != "" {
					if t, perr := time.Parse(time.RFC3339, idx.Modified); perr == nil {
						tr.ModifiedAt = t.UTC()
					}
				}
			}
			if prev, exists := byID[sid]; !exists || tr.ModifiedAt.After(prev.ModifiedAt) {
				byID[sid] = tr
			}
		}
	}

	out := make([]Transcript, 0, len(byID))
	for _, tr := range byID {
		out = append(out, tr)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ModifiedAt.Equal(out[j].ModifiedAt) {
			return out[i].ModifiedAt.After(out[j].ModifiedAt)
		}
		return out[i].SessionID < out[j].SessionID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	for i := range out {
		sniffJSONLHeader(&out[i], out[i].FilePath)
		if out[i].Summary == "" && out[i].FirstPrompt != "" {
			out[i].Summary = truncateOneLine(out[i].FirstPrompt, 80)
		}
	}
	return out, nil
}

func readSessionsIndex(path string) map[string]indexEntry {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	out := make(map[string]indexEntry)
	var wrapper struct {
		Entries []indexEntry `json:"entries"`
	}
	if err := json.Unmarshal(raw, &wrapper); err == nil && len(wrapper.Entries) > 0 {
		for _, e := range wrapper.Entries {
			if e.SessionID != "" {
				out[e.SessionID] = e
			}
		}
		return out
	}
	var arr []indexEntry
	if err := json.Unmarshal(raw, &arr); err == nil {
		for _, e := range arr {
			if e.SessionID != "" {
				out[e.SessionID] = e
			}
		}
	}
	return out
}

func sniffJSONLHeader(tr *Transcript, path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 8192), 256*1024)
	linesRead := 0
	for sc.Scan() && linesRead < 64 {
		linesRead++
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var obj struct {
			Type      string          `json:"type"`
			CWD       string          `json:"cwd"`
			GitBranch string          `json:"gitBranch"`
			Summary   string          `json:"summary"`
			SessionID string          `json:"sessionId"`
			Message   json.RawMessage `json:"message"`
		}
		if err := json.Unmarshal(line, &obj); err != nil {
			continue
		}
		if tr.CWD == "" && obj.CWD != "" {
			tr.CWD = obj.CWD
		}
		if tr.GitBranch == "" && obj.GitBranch != "" {
			tr.GitBranch = obj.GitBranch
		}
		if tr.Summary == "" && obj.Summary != "" {
			tr.Summary = truncateOneLine(obj.Summary, 80)
		}
		if tr.FirstPrompt == "" && obj.Type == "user" && len(obj.Message) > 0 {
			tr.FirstPrompt = extractMessageText(obj.Message)
		}
		if tr.CWD != "" && tr.GitBranch != "" && tr.FirstPrompt != "" && tr.Summary != "" {
			break
		}
	}
}

func extractMessageText(raw json.RawMessage) string {
	var msg struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil || len(msg.Content) == 0 {
		var plain string
		if json.Unmarshal(raw, &plain) == nil {
			return truncateOneLine(plain, 120)
		}
		return ""
	}
	var s string
	if json.Unmarshal(msg.Content, &s) == nil {
		return truncateOneLine(s, 120)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(msg.Content, &blocks) == nil {
		for _, b := range blocks {
			if b.Text != "" {
				return truncateOneLine(b.Text, 120)
			}
		}
	}
	return ""
}

func truncateOneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

// TranscriptLineKind classifies formatted transcript scrollback lines.
type TranscriptLineKind uint8

const (
	LineUser TranscriptLineKind = iota
	LineAssistant
	LineTool
	LineSep
)

// TranscriptLine represents one wrapped display line extracted from a Claude transcript.
type TranscriptLine struct {
	Kind TranscriptLineKind
	Text string
}

// FindTranscriptPath locates <sessionID>.jsonl under <homeDir>/.claude/projects/.
func FindTranscriptPath(homeDir, cwd, sessionID string) string {
	if homeDir == "" || sessionID == "" {
		return ""
	}
	projectsRoot := filepath.Join(homeDir, ".claude", "projects")
	if cwd != "" {
		direct := filepath.Join(projectsRoot, EncodeProjectDir(cwd), sessionID+".jsonl")
		if info, err := os.Stat(direct); err == nil && !info.IsDir() {
			return direct
		}
	}
	projDirs, err := os.ReadDir(projectsRoot)
	if err != nil {
		return ""
	}
	target := sessionID + ".jsonl"
	for _, pd := range projDirs {
		if !pd.IsDir() {
			continue
		}
		cand := filepath.Join(projectsRoot, pd.Name(), target)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}

// LoadTranscriptLines reads a Claude Code JSONL transcript and formats user prompts,
// assistant replies, and tool call summaries wrapped to width (capped at maxLines).
func LoadTranscriptLines(path string, width, maxLines int) ([]TranscriptLine, error) {
	if width < 20 {
		width = 80
	}
	if maxLines <= 0 {
		maxLines = 2000
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	reader := bufio.NewReaderSize(f, 64*1024)
	var lines []TranscriptLine
	var lastAssistantText string

	for {
		rawLine, rerr := reader.ReadBytes('\n')
		if len(rawLine) > 0 {
			trimmed := strings.TrimSpace(string(rawLine))
			if trimmed != "" {
				var rec struct {
					Type    string          `json:"type"`
					IsMeta  bool            `json:"isMeta"`
					Message json.RawMessage `json:"message"`
				}
				if json.Unmarshal([]byte(trimmed), &rec) == nil && !rec.IsMeta && len(rec.Message) > 0 {
					switch rec.Type {
					case "user":
						if txt := extractTranscriptUserText(rec.Message); txt != "" {
							lastAssistantText = ""
							if len(lines) > 0 {
								lines = append(lines, TranscriptLine{Kind: LineAssistant, Text: ""})
							}
							wrapped := wrapPrefixedParagraphs(txt, "> ", "  ", width)
							for _, wline := range wrapped {
								lines = append(lines, TranscriptLine{Kind: LineUser, Text: wline})
							}
						}
					case "assistant":
						lines, lastAssistantText = appendAssistantMessage(lines, lastAssistantText, rec.Message, width)
					}
				}
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				break
			}
			return lines, rerr
		}
	}

	if len(lines) > 0 {
		lines = append(lines,
			TranscriptLine{Kind: LineAssistant, Text: ""},
			TranscriptLine{Kind: LineSep, Text: truncateRunes("─── Resumed session history (scroll down for live session) ───", width)},
		)
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines, nil
}

func extractTranscriptUserText(raw json.RawMessage) string {
	var msg struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &msg) != nil || len(msg.Content) == 0 {
		return ""
	}
	var plain string
	if json.Unmarshal(msg.Content, &plain) == nil {
		return cleanUserTranscriptText(plain)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(msg.Content, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			if cleaned := cleanUserTranscriptText(b.Text); cleaned != "" {
				parts = append(parts, cleaned)
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func cleanUserTranscriptText(s string) string {
	s = stripTagBlock(s, "<system-reminder>", "</system-reminder>")
	cmdName := extractTagContent(s, "<command-name>", "</command-name>")
	s = stripTagBlock(s, "<command-message>", "</command-message>")
	s = stripTagBlock(s, "<command-name>", "</command-name>")
	s = strings.TrimSpace(s)
	if cmdName != "" {
		if s == "" {
			return cmdName
		}
		return cmdName + " " + s
	}
	return s
}

func stripTagBlock(s, openTag, closeTag string) string {
	for {
		start := strings.Index(s, openTag)
		if start < 0 {
			return s
		}
		rest := s[start+len(openTag):]
		endRel := strings.Index(rest, closeTag)
		if endRel < 0 {
			return strings.TrimSpace(s[:start])
		}
		s = s[:start] + rest[endRel+len(closeTag):]
	}
}

func extractTagContent(s, openTag, closeTag string) string {
	start := strings.Index(s, openTag)
	if start < 0 {
		return ""
	}
	rest := s[start+len(openTag):]
	end := strings.Index(rest, closeTag)
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

func appendAssistantMessage(lines []TranscriptLine, lastText string, raw json.RawMessage, width int) ([]TranscriptLine, string) {
	var msg struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &msg) != nil || len(msg.Content) == 0 {
		return lines, lastText
	}

	var plain string
	if json.Unmarshal(msg.Content, &plain) == nil {
		txt := strings.TrimSpace(plain)
		if txt != "" && txt != lastText {
			if len(lines) > 0 {
				lines = append(lines, TranscriptLine{Kind: LineAssistant, Text: ""})
			}
			for _, wline := range wrapPrefixedParagraphs(txt, "● ", "  ", width) {
				lines = append(lines, TranscriptLine{Kind: LineAssistant, Text: wline})
			}
			lastText = txt
		}
		return lines, lastText
	}

	var blocks []struct {
		Type  string         `json:"type"`
		Text  string         `json:"text"`
		Name  string         `json:"name"`
		Input map[string]any `json:"input"`
	}
	if json.Unmarshal(msg.Content, &blocks) != nil {
		return lines, lastText
	}

	for _, b := range blocks {
		switch b.Type {
		case "text":
			txt := strings.TrimSpace(b.Text)
			if txt == "" || txt == lastText {
				continue
			}
			if len(lines) > 0 {
				lines = append(lines, TranscriptLine{Kind: LineAssistant, Text: ""})
			}
			for _, wline := range wrapPrefixedParagraphs(txt, "● ", "  ", width) {
				lines = append(lines, TranscriptLine{Kind: LineAssistant, Text: wline})
			}
			lastText = txt
		case "tool_use":
			if b.Name == "" {
				continue
			}
			summary := "  ⚙ " + b.Name
			if arg := extractToolSummaryArg(b.Input); arg != "" {
				summary += " " + arg
			}
			lines = append(lines, TranscriptLine{Kind: LineTool, Text: truncateRunes(summary, width)})
		}
	}
	return lines, lastText
}

func extractToolSummaryArg(input map[string]any) string {
	for _, key := range []string{"command", "file_path", "path", "pattern", "query"} {
		if val, ok := input[key]; ok {
			if s, ok := val.(string); ok {
				s = strings.Join(strings.Fields(s), " ")
				if s != "" {
					return s
				}
			}
		}
	}
	return ""
}

func wrapPrefixedParagraphs(text, firstPrefix, contPrefix string, width int) []string {
	contentWidth := width - len([]rune(firstPrefix))
	if contentWidth < 12 {
		contentWidth = 12
	}
	rawParas := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var out []string
	first := true
	emit := func(body string) {
		p := contPrefix
		if first {
			p = firstPrefix
			first = false
		}
		out = append(out, p+body)
	}

	for _, para := range rawParas {
		words := strings.Fields(para)
		if len(words) == 0 {
			emit("")
			continue
		}
		cur := ""
		for _, w := range words {
			wRunes := []rune(w)
			if cur == "" {
				for len(wRunes) > contentWidth {
					emit(string(wRunes[:contentWidth]))
					wRunes = wRunes[contentWidth:]
				}
				cur = string(wRunes)
				continue
			}
			if len([]rune(cur))+1+len(wRunes) <= contentWidth {
				cur += " " + w
				continue
			}
			emit(cur)
			for len(wRunes) > contentWidth {
				emit(string(wRunes[:contentWidth]))
				wRunes = wRunes[contentWidth:]
			}
			cur = string(wRunes)
		}
		if cur != "" {
			emit(cur)
		}
	}
	return out
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	if max <= 3 {
		return string(rs[:max])
	}
	return string(rs[:max-3]) + "..."
}

// ReadCustomTitle returns the most recent Claude Code `/rename` custom title
// recorded near the end of transcript path (checking the trailing 32 KiB).
func ReadCustomTitle(path string) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()

	if info, err := f.Stat(); err == nil && info.Size() > 32768 {
		if _, serr := f.Seek(info.Size()-32768, io.SeekStart); serr == nil {
			r := bufio.NewReaderSize(f, 32*1024)
			_, _ = r.ReadBytes('\n') // discard partial first line
			return scanCustomTitleLines(r)
		}
	}
	return scanCustomTitleLines(bufio.NewReaderSize(f, 32*1024))
}

func scanCustomTitleLines(r *bufio.Reader) string {
	latest := ""
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(string(line))
			if trimmed != "" {
				var obj struct {
					Type        string `json:"type"`
					CustomTitle string `json:"customTitle"`
					AgentName   string `json:"agentName"`
				}
				if json.Unmarshal([]byte(trimmed), &obj) == nil {
					if obj.Type == "custom-title" && strings.TrimSpace(obj.CustomTitle) != "" {
						latest = strings.TrimSpace(obj.CustomTitle)
					} else if obj.Type == "agent-name" && strings.TrimSpace(obj.AgentName) != "" {
						latest = strings.TrimSpace(obj.AgentName)
					}
				}
			}
		}
		if err != nil {
			break
		}
	}
	return latest
}
