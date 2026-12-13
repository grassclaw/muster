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

// Package teammates manages specialized agent definitions stored in
// ~/.claude/agents/*.md and <project>/.claude/agents/*.md.
package teammates

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var slugRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// Teammate represents one specialized harness agent profile.
type Teammate struct {
	Name             string            `json:"name"`
	Scope            string            `json:"scope"` // "global" or "project"
	FilePath         string            `json:"file_path"`
	Description      string            `json:"description"`
	Harness          string            `json:"harness"`
	Model            string            `json:"model,omitempty"`
	PermissionMode   string            `json:"permission_mode,omitempty"`
	Tools            []string          `json:"tools,omitempty"`
	DisallowedTools  []string          `json:"disallowed_tools,omitempty"`
	Skills           []string          `json:"skills,omitempty"`
	PromptBody       string            `json:"prompt_body,omitempty"`
	ExtraFrontmatter map[string]string `json:"extra_frontmatter,omitempty"`
}

// ValidateSlug verifies that name is a safe teammate filename slug without traversal.
func ValidateSlug(name string) (string, error) {
	s := strings.TrimSpace(name)
	s = strings.ReplaceAll(s, " ", "-")
	if !slugRe.MatchString(s) || strings.Contains(s, "..") || strings.ContainsAny(s, `/\`) {
		return "", fmt.Errorf("invalid teammate name %q", name)
	}
	return s, nil
}

// Discover reads all global (<homeDir>/.claude/agents/*.md) and project
// (<projectDir>/.claude/agents/*.md) teammate files.
func Discover(homeDir, projectDir string) ([]Teammate, error) {
	var out []Teammate
	if homeDir != "" {
		items, err := readAgentsDir(filepath.Join(homeDir, ".claude", "agents"), "global")
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	if projectDir != "" {
		items, err := readAgentsDir(filepath.Join(projectDir, ".claude", "agents"), "project")
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Scope != out[j].Scope {
			return out[i].Scope == "project"
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// Find resolves a teammate by name, preferring project-scoped over global-scoped.
func Find(homeDir, projectDir, name string) (Teammate, bool, error) {
	all, err := Discover(homeDir, projectDir)
	if err != nil {
		return Teammate{}, false, err
	}
	var globalMatch *Teammate
	for i := range all {
		if strings.EqualFold(all[i].Name, name) {
			if all[i].Scope == "project" {
				return all[i], true, nil
			}
			cp := all[i]
			globalMatch = &cp
		}
	}
	if globalMatch != nil {
		return *globalMatch, true, nil
	}
	return Teammate{}, false, nil
}

// Save writes tm atomically to global or project .claude/agents/<slug>.md.
func Save(homeDir, projectDir string, tm Teammate) (string, error) {
	slug, err := ValidateSlug(tm.Name)
	if err != nil {
		return "", err
	}
	tm.Name = slug
	if tm.Harness == "" {
		tm.Harness = "claude"
	}

	var dir string
	switch tm.Scope {
	case "global":
		if homeDir == "" {
			return "", errors.New("home directory required for global teammate")
		}
		dir = filepath.Join(homeDir, ".claude", "agents")
	case "project":
		if projectDir == "" {
			return "", errors.New("project directory required for project teammate")
		}
		dir = filepath.Join(projectDir, ".claude", "agents")
	default:
		return "", fmt.Errorf("invalid teammate scope %q (want global or project)", tm.Scope)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create agents dir: %w", err)
	}
	target := filepath.Join(dir, slug+".md")
	content := FormatMarkdown(tm)
	if err := writeFileAtomic(target, []byte(content), 0o644); err != nil {
		return "", err
	}
	return target, nil
}

// Delete removes a teammate markdown file only after verifying it sits inside .claude/agents/.
func Delete(filePath string) error {
	clean := filepath.Clean(filePath)
	parent := filepath.Base(filepath.Dir(clean))
	grand := filepath.Base(filepath.Dir(filepath.Dir(clean)))
	if parent != "agents" || grand != ".claude" || filepath.Ext(clean) != ".md" {
		return fmt.Errorf("refusing to delete path outside .claude/agents/: %s", filePath)
	}
	return os.Remove(clean)
}

func readAgentsDir(dir, scope string) ([]Teammate, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read agents dir %s: %w", dir, err)
	}
	var out []Teammate
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(full)
		if err != nil {
			return nil, fmt.Errorf("read teammate %s: %w", full, err)
		}
		fallbackName := strings.TrimSuffix(entry.Name(), ".md")
		tm, err := ParseMarkdown(string(raw), fallbackName, scope, full)
		if err != nil {
			continue
		}
		out = append(out, tm)
	}
	return out, nil
}

// ParseMarkdown parses a Claude Code agent markdown file with YAML frontmatter.
func ParseMarkdown(raw, fallbackName, scope, filePath string) (Teammate, error) {
	tm := Teammate{
		Name:             fallbackName,
		Scope:            scope,
		FilePath:         filePath,
		Harness:          "claude",
		ExtraFrontmatter: map[string]string{},
	}

	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		tm.PromptBody = strings.TrimSpace(normalized)
		return tm, nil
	}

	rest := normalized[len("---\n"):]
	endIdx := strings.Index(rest, "\n---\n")
	bodyOffset := len("\n---\n")
	if endIdx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			endIdx = len(rest) - len("\n---")
			bodyOffset = len("\n---")
		} else {
			tm.PromptBody = strings.TrimSpace(normalized)
			return tm, nil
		}
	}

	fmText := rest[:endIdx]
	tm.PromptBody = strings.TrimSpace(rest[endIdx+bodyOffset:])

	lines := strings.Split(fmText, "\n")
	var currentListKey string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "- ") && currentListKey != "" {
			item := unquote(strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
			if item != "" {
				assignListItem(&tm, currentListKey, item)
			}
			continue
		}

		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			currentListKey = ""
			continue
		}
		key := strings.TrimSpace(line[:colon])
		val := strings.TrimSpace(line[colon+1:])
		if val == "" {
			currentListKey = key
			continue
		}
		currentListKey = ""
		assignField(&tm, key, val)
	}

	if tm.Name == "" {
		tm.Name = fallbackName
	}
	return tm, nil
}

// FormatMarkdown serializes a Teammate back to YAML frontmatter + prompt markdown.
func FormatMarkdown(tm Teammate) string {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("name: " + tm.Name + "\n")
	if tm.Description != "" {
		b.WriteString("description: " + formatScalar(tm.Description) + "\n")
	}
	if tm.Harness != "" && tm.Harness != "claude" {
		b.WriteString("harness: " + formatScalar(tm.Harness) + "\n")
	}
	if tm.Model != "" {
		b.WriteString("model: " + formatScalar(tm.Model) + "\n")
	}
	if tm.PermissionMode != "" {
		b.WriteString("permissionMode: " + formatScalar(tm.PermissionMode) + "\n")
	}
	if len(tm.Tools) > 0 {
		b.WriteString("tools: " + strings.Join(tm.Tools, ", ") + "\n")
	}
	if len(tm.DisallowedTools) > 0 {
		b.WriteString("disallowedTools: " + strings.Join(tm.DisallowedTools, ", ") + "\n")
	}
	if len(tm.Skills) > 0 {
		b.WriteString("skills:\n")
		for _, s := range tm.Skills {
			b.WriteString("  - " + formatScalar(s) + "\n")
		}
	}
	if len(tm.ExtraFrontmatter) > 0 {
		keys := make([]string, 0, len(tm.ExtraFrontmatter))
		for k := range tm.ExtraFrontmatter {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString(k + ": " + tm.ExtraFrontmatter[k] + "\n")
		}
	}
	b.WriteString("---\n")
	if body := strings.TrimSpace(tm.PromptBody); body != "" {
		b.WriteString("\n" + body + "\n")
	}
	return b.String()
}

func assignField(tm *Teammate, key, val string) {
	switch key {
	case "name":
		tm.Name = unquote(val)
	case "description":
		tm.Description = unquote(val)
	case "harness":
		tm.Harness = unquote(val)
	case "model":
		tm.Model = unquote(val)
	case "permissionMode":
		tm.PermissionMode = unquote(val)
	case "tools":
		tm.Tools = parseListValue(val)
	case "disallowedTools":
		tm.DisallowedTools = parseListValue(val)
	case "skills":
		tm.Skills = parseListValue(val)
	default:
		tm.ExtraFrontmatter[key] = val
	}
}

func assignListItem(tm *Teammate, key, item string) {
	switch key {
	case "tools":
		tm.Tools = append(tm.Tools, item)
	case "disallowedTools":
		tm.DisallowedTools = append(tm.DisallowedTools, item)
	case "skills":
		tm.Skills = append(tm.Skills, item)
	}
}

func parseListValue(val string) []string {
	val = strings.TrimSpace(val)
	if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
		val = val[1 : len(val)-1]
	}
	if val == "" {
		return nil
	}
	parts := strings.Split(val, ",")
	var out []string
	for _, p := range parts {
		item := unquote(strings.TrimSpace(p))
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func unquote(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func formatScalar(s string) string {
	if strings.ContainsAny(s, ":#[]") {
		return fmt.Sprintf("%q", s)
	}
	return s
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
