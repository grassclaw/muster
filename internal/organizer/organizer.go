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

// Package organizer discovers and non-destructively synchronizes Claude Code
// skills, MCP servers, and lifecycle hooks across ~/.claude/ and <project>/.claude/.
package organizer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/grassclaw/muster/internal/teammates"
)

const redactedSecret = "••••••••"

// MusterHookEvents lists the Claude Code lifecycle events wired by InstallHooks.
var MusterHookEvents = []string{
	"SessionStart",
	"UserPromptSubmit",
	"PreToolUse",
	"PostToolUse",
	"PermissionRequest",
	"Notification",
	"Stop",
	"SessionEnd",
}

// SkillItem represents one discovered skill directory or legacy command file.
type SkillItem struct {
	Name          string   `json:"name"`
	Slug          string   `json:"slug"`
	Scope         string   `json:"scope"`       // "global" or "project"
	SourceKind    string   `json:"source_kind"` // "skill" or "command"
	Enabled       bool     `json:"enabled"`
	Description   string   `json:"description,omitempty"`
	AllowedTools  []string `json:"allowed_tools,omitempty"`
	Path          string   `json:"path"`
	BaseDir       string   `json:"base_dir"`
	IsSymlink     bool     `json:"is_symlink,omitempty"`
	SymlinkTarget string   `json:"symlink_target,omitempty"`
	Preview       string   `json:"preview,omitempty"`
}

// MCPItem represents one configured MCP server with secrets redacted.
type MCPItem struct {
	Name        string            `json:"name"`
	Scope       string            `json:"scope"`  // "global" or "project"
	Source      string            `json:"source"` // ".mcp.json", "~/.claude.json", "settings.json"
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	URL         string            `json:"url,omitempty"`
	Type        string            `json:"type,omitempty"`
	Enabled     bool              `json:"enabled"`
	RedactedEnv map[string]string `json:"redacted_env,omitempty"`
}

// HookItem describes one configured hook matcher/command entry.
type HookItem struct {
	Event        string `json:"event"`
	Scope        string `json:"scope"`
	Matcher      string `json:"matcher"`
	Command      string `json:"command"`
	IsMuster     bool   `json:"is_muster"`
	SettingsPath string `json:"settings_path"`
}

// Inventory aggregates discovered skills, MCP servers, and hooks.
type Inventory struct {
	Skills             []SkillItem `json:"skills"`
	MCPServers         []MCPItem   `json:"mcp_servers"`
	Hooks              []HookItem  `json:"hooks"`
	MusterHooksGlobal  bool        `json:"muster_hooks_global"`
	MusterHooksProject bool        `json:"muster_hooks_project"`
	Warnings           []string    `json:"warnings,omitempty"`
}

// Discover scans global (~/.claude/, ~/.claude.json) and optional project (<projectDir>/.claude/, .mcp.json).
func Discover(homeDir, projectDir string) (*Inventory, error) {
	inv := &Inventory{}

	if homeDir != "" {
		base := filepath.Join(homeDir, ".claude")
		inv.Skills = append(inv.Skills, scanSkills(base, "global", &inv.Warnings)...)
		inv.Skills = append(inv.Skills, scanCommands(base, "global", &inv.Warnings)...)
	}
	if projectDir != "" {
		base := filepath.Join(projectDir, ".claude")
		inv.Skills = append(inv.Skills, scanSkills(base, "project", &inv.Warnings)...)
		inv.Skills = append(inv.Skills, scanCommands(base, "project", &inv.Warnings)...)
	}
	sort.Slice(inv.Skills, func(i, j int) bool {
		if inv.Skills[i].Scope != inv.Skills[j].Scope {
			return inv.Skills[i].Scope == "project"
		}
		if inv.Skills[i].Enabled != inv.Skills[j].Enabled {
			return inv.Skills[i].Enabled
		}
		return strings.ToLower(inv.Skills[i].Name) < strings.ToLower(inv.Skills[j].Name)
	})

	disabledSet, enabledSet := readProjectMCPAllowDeny(projectDir, &inv.Warnings)
	if homeDir != "" {
		inv.MCPServers = append(inv.MCPServers, scanClaudeJSON(homeDir, projectDir, disabledSet, enabledSet, &inv.Warnings)...)
		globalSettings := filepath.Join(homeDir, ".claude", "settings.json")
		inv.MCPServers = append(inv.MCPServers, scanSettingsMCP(globalSettings, "global", disabledSet, enabledSet, &inv.Warnings)...)
		hooks, hasMuster := scanSettingsHooks(globalSettings, "global", &inv.Warnings)
		inv.Hooks = append(inv.Hooks, hooks...)
		inv.MusterHooksGlobal = hasMuster
	}
	if projectDir != "" {
		inv.MCPServers = append(inv.MCPServers, scanDotMCP(projectDir, disabledSet, enabledSet, &inv.Warnings)...)
		projSettings := filepath.Join(projectDir, ".claude", "settings.json")
		inv.MCPServers = append(inv.MCPServers, scanSettingsMCP(projSettings, "project", disabledSet, enabledSet, &inv.Warnings)...)
		hooks, hasMuster := scanSettingsHooks(projSettings, "project", &inv.Warnings)
		inv.Hooks = append(inv.Hooks, hooks...)
		inv.MusterHooksProject = hasMuster
	}

	sort.Slice(inv.MCPServers, func(i, j int) bool {
		if inv.MCPServers[i].Scope != inv.MCPServers[j].Scope {
			return inv.MCPServers[i].Scope == "project"
		}
		return strings.ToLower(inv.MCPServers[i].Name) < strings.ToLower(inv.MCPServers[j].Name)
	})

	return inv, nil
}

// ToggleSkill moves a skill directory or symlink atomically between skills/ and skills-disabled/.
func ToggleSkill(item SkillItem) (SkillItem, error) {
	if item.SourceKind != "skill" {
		return item, errors.New("only skill directories can be toggled between skills/ and skills-disabled/")
	}
	slug, err := teammates.ValidateSlug(item.Slug)
	if err != nil {
		return item, err
	}
	base := filepath.Clean(item.BaseDir)
	skillsDir := filepath.Join(base, "skills")
	disabledDir := filepath.Join(base, "skills-disabled")

	var srcDir, dstDir string
	if item.Enabled {
		srcDir = filepath.Join(skillsDir, slug)
		dstDir = filepath.Join(disabledDir, slug)
	} else {
		srcDir = filepath.Join(disabledDir, slug)
		dstDir = filepath.Join(skillsDir, slug)
	}

	if filepath.Clean(item.Path) != srcDir {
		return item, fmt.Errorf("unexpected skill path %q (expected %q)", item.Path, srcDir)
	}
	if err := os.MkdirAll(filepath.Dir(dstDir), 0o755); err != nil {
		return item, fmt.Errorf("prepare target dir: %w", err)
	}
	if _, err := os.Lstat(dstDir); err == nil {
		return item, fmt.Errorf("destination already exists: %s", dstDir)
	}
	if err := os.Rename(srcDir, dstDir); err != nil {
		return item, fmt.Errorf("move skill: %w", err)
	}

	updated := item
	updated.Enabled = !item.Enabled
	updated.Path = dstDir
	return updated, nil
}

// CreateSkill creates a new <base>/skills/<slug>/SKILL.md file atomically.
func CreateSkill(homeDir, projectDir, scope, name, description string) (string, error) {
	slug, err := teammates.ValidateSlug(name)
	if err != nil {
		return "", err
	}
	var base string
	switch scope {
	case "global":
		if homeDir == "" {
			return "", errors.New("home directory required")
		}
		base = filepath.Join(homeDir, ".claude")
	case "project":
		if projectDir == "" {
			return "", errors.New("project directory required")
		}
		base = filepath.Join(projectDir, ".claude")
	default:
		return "", fmt.Errorf("invalid scope %q", scope)
	}

	skillDir := filepath.Join(base, "skills", slug)
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		return "", err
	}
	skillFile := filepath.Join(skillDir, "SKILL.md")
	if _, err := os.Stat(skillFile); err == nil {
		return "", fmt.Errorf("skill %q already exists", slug)
	}
	if description == "" {
		description = "Custom skill created in muster"
	}
	content := fmt.Sprintf("---\nname: %s\ndescription: %q\n---\n\n# %s\n\nInstructions for %s.\n", slug, description, slug, slug)
	if err := writeFileAtomic(skillFile, []byte(content), 0o644); err != nil {
		return "", err
	}
	return skillFile, nil
}

// AssignSkillToTeammate adds or removes skillName from a teammate's frontmatter skills list.
func AssignSkillToTeammate(teammatePath, skillName string, add bool) error {
	raw, err := os.ReadFile(teammatePath)
	if err != nil {
		return err
	}
	fallback := strings.TrimSuffix(filepath.Base(teammatePath), ".md")
	tm, err := teammates.ParseMarkdown(string(raw), fallback, "project", teammatePath)
	if err != nil {
		return err
	}
	if add {
		if !slices.Contains(tm.Skills, skillName) {
			tm.Skills = append(tm.Skills, skillName)
		}
	} else {
		filtered := tm.Skills[:0]
		for _, s := range tm.Skills {
			if s != skillName {
				filtered = append(filtered, s)
			}
		}
		tm.Skills = filtered
	}
	return writeFileAtomic(teammatePath, []byte(teammates.FormatMarkdown(tm)), 0o644)
}

// ToggleMCP enables or disables a project MCP server inside <projectDir>/.claude/settings.local.json
// without disturbing any other configuration keys.
func ToggleMCP(projectDir, serverName string, enable bool) error {
	if projectDir == "" {
		return errors.New("project directory required")
	}
	if strings.TrimSpace(serverName) == "" {
		return errors.New("server name required")
	}
	settingsPath := filepath.Join(projectDir, ".claude", "settings.local.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		return err
	}

	root, err := readJSONObjectOrEmpty(settingsPath)
	if err != nil {
		return err
	}

	disabled := stringSliceFromMap(root["disabledMcpjsonServers"])
	enabled := stringSliceFromMap(root["enabledMcpjsonServers"])

	if enable {
		disabled = removeFromSlice(disabled, serverName)
		if !slices.Contains(enabled, serverName) {
			enabled = append(enabled, serverName)
		}
	} else {
		enabled = removeFromSlice(enabled, serverName)
		if !slices.Contains(disabled, serverName) {
			disabled = append(disabled, serverName)
		}
	}

	if len(disabled) > 0 {
		root["disabledMcpjsonServers"] = disabled
	} else {
		delete(root, "disabledMcpjsonServers")
	}
	if len(enabled) > 0 {
		root["enabledMcpjsonServers"] = enabled
	} else {
		delete(root, "enabledMcpjsonServers")
	}

	return writeJSONAtomic(settingsPath, root, 0o600)
}

// InstallHooks idempotently installs muster hook handlers into settingsPath while
// preserving every existing top-level key and user hook entry.
func InstallHooks(settingsPath, musterBin string) error {
	if settingsPath == "" {
		return errors.New("settings path required")
	}
	if strings.TrimSpace(musterBin) == "" {
		musterBin = "muster"
	}
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		return err
	}
	root, err := readJSONObjectOrEmpty(settingsPath)
	if err != nil {
		return err
	}

	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		hooksMap = map[string]any{}
	}

	for _, event := range MusterHookEvents {
		cmdStr := fmt.Sprintf("%s hook %s", shellQuoteIfNeeded(musterBin), event)
		entries, _ := hooksMap[event].([]any)
		if hasMusterHook(entries, event) {
			continue
		}
		entries = append(entries, map[string]any{
			"matcher": "",
			"hooks": []any{
				map[string]any{
					"type":    "command",
					"command": cmdStr,
				},
			},
		})
		hooksMap[event] = entries
	}

	root["hooks"] = hooksMap
	return writeJSONAtomic(settingsPath, root, 0o600)
}

// UninstallHooks removes only muster hook handlers from settingsPath, leaving all
// user hooks and settings intact.
func UninstallHooks(settingsPath string) error {
	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return err
	}
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		return nil
	}

	for event, val := range hooksMap {
		entries, ok := val.([]any)
		if !ok {
			continue
		}
		var keptEntries []any
		for _, entry := range entries {
			obj, ok := entry.(map[string]any)
			if !ok {
				keptEntries = append(keptEntries, entry)
				continue
			}
			inner, ok := obj["hooks"].([]any)
			if !ok {
				keptEntries = append(keptEntries, entry)
				continue
			}
			var keptInner []any
			for _, h := range inner {
				hm, ok := h.(map[string]any)
				if !ok {
					keptInner = append(keptInner, h)
					continue
				}
				cmd, _ := hm["command"].(string)
				if isMusterHookCommand(cmd) {
					continue
				}
				keptInner = append(keptInner, h)
			}
			if len(keptInner) > 0 {
				obj["hooks"] = keptInner
				keptEntries = append(keptEntries, obj)
			}
		}
		if len(keptEntries) > 0 {
			hooksMap[event] = keptEntries
		} else {
			delete(hooksMap, event)
		}
	}

	if len(hooksMap) == 0 {
		delete(root, "hooks")
	} else {
		root["hooks"] = hooksMap
	}
	return writeJSONAtomic(settingsPath, root, 0o600)
}

func scanSkills(base, scope string, warnings *[]string) []SkillItem {
	var out []SkillItem
	for _, pair := range []struct {
		dir     string
		enabled bool
	}{
		{filepath.Join(base, "skills"), true},
		{filepath.Join(base, "skills-disabled"), false},
	} {
		entries, err := os.ReadDir(pair.dir)
		if err != nil {
			if !os.IsNotExist(err) {
				*warnings = append(*warnings, fmt.Sprintf("read %s: %v", pair.dir, err))
			}
			continue
		}
		for _, entry := range entries {
			full := filepath.Join(pair.dir, entry.Name())
			linfo, err := os.Lstat(full)
			if err != nil {
				continue
			}
			isSymlink := linfo.Mode()&os.ModeSymlink != 0
			var target string
			if isSymlink {
				target, _ = os.Readlink(full)
			}
			statInfo, err := os.Stat(full)
			if err != nil || !statInfo.IsDir() {
				continue
			}
			skillMD := filepath.Join(full, "SKILL.md")
			raw, err := os.ReadFile(skillMD)
			if err != nil {
				continue
			}
			name, desc, tools, preview := parseSkillMarkdown(string(raw), entry.Name())
			out = append(out, SkillItem{
				Name:          name,
				Slug:          entry.Name(),
				Scope:         scope,
				SourceKind:    "skill",
				Enabled:       pair.enabled,
				Description:   desc,
				AllowedTools:  tools,
				Path:          full,
				BaseDir:       base,
				IsSymlink:     isSymlink,
				SymlinkTarget: target,
				Preview:       preview,
			})
		}
	}
	return out
}

func scanCommands(base, scope string, warnings *[]string) []SkillItem {
	dir := filepath.Join(base, "commands")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			*warnings = append(*warnings, fmt.Sprintf("read %s: %v", dir, err))
		}
		return nil
	}
	var out []SkillItem
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		slug := strings.TrimSuffix(entry.Name(), ".md")
		name, desc, tools, preview := parseSkillMarkdown(string(raw), slug)
		out = append(out, SkillItem{
			Name:         name,
			Slug:         slug,
			Scope:        scope,
			SourceKind:   "command",
			Enabled:      true,
			Description:  desc,
			AllowedTools: tools,
			Path:         full,
			BaseDir:      base,
			Preview:      preview,
		})
	}
	return out
}

func parseSkillMarkdown(raw, fallbackName string) (name, desc string, allowedTools []string, preview string) {
	tm, err := teammates.ParseMarkdown(raw, fallbackName, "", "")
	if err == nil {
		name = tm.Name
		desc = tm.Description
		if v, ok := tm.ExtraFrontmatter["allowed-tools"]; ok {
			for _, p := range strings.Split(v, ",") {
				if t := strings.TrimSpace(p); t != "" {
					allowedTools = append(allowedTools, t)
				}
			}
		}
		preview = tm.PromptBody
	}
	if name == "" {
		name = fallbackName
	}
	if len(preview) > 240 {
		preview = preview[:240] + "..."
	}
	return name, desc, allowedTools, preview
}

func readProjectMCPAllowDeny(projectDir string, warnings *[]string) (disabled map[string]bool, enabled map[string]bool) {
	disabled = map[string]bool{}
	enabled = map[string]bool{}
	if projectDir == "" {
		return disabled, enabled
	}
	path := filepath.Join(projectDir, ".claude", "settings.local.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			*warnings = append(*warnings, fmt.Sprintf("read %s: %v", path, err))
		}
		return disabled, enabled
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		*warnings = append(*warnings, fmt.Sprintf("parse %s: %v", path, err))
		return disabled, enabled
	}
	for _, s := range stringSliceFromMap(obj["disabledMcpjsonServers"]) {
		disabled[s] = true
	}
	for _, s := range stringSliceFromMap(obj["enabledMcpjsonServers"]) {
		enabled[s] = true
	}
	return disabled, enabled
}

func scanDotMCP(projectDir string, disabled, enabled map[string]bool, warnings *[]string) []MCPItem {
	path := filepath.Join(projectDir, ".mcp.json")
	return parseMCPFile(path, "project", ".mcp.json", disabled, enabled, warnings)
}

func scanSettingsMCP(settingsPath, scope string, disabled, enabled map[string]bool, warnings *[]string) []MCPItem {
	return parseMCPFile(settingsPath, scope, "settings.json", disabled, enabled, warnings)
}

func scanClaudeJSON(homeDir, projectDir string, disabled, enabled map[string]bool, warnings *[]string) []MCPItem {
	path := filepath.Join(homeDir, ".claude.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			*warnings = append(*warnings, fmt.Sprintf("read %s: %v", path, err))
		}
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		*warnings = append(*warnings, fmt.Sprintf("parse %s: %v", path, err))
		return nil
	}
	var out []MCPItem
	if servers, ok := obj["mcpServers"].(map[string]any); ok {
		out = append(out, extractMCPServers(servers, "global", "~/.claude.json", disabled, enabled)...)
	}
	if projectDir != "" {
		if projs, ok := obj["projects"].(map[string]any); ok {
			if projObj, ok := projs[projectDir].(map[string]any); ok {
				if servers, ok := projObj["mcpServers"].(map[string]any); ok {
					out = append(out, extractMCPServers(servers, "project", "~/.claude.json", disabled, enabled)...)
				}
			}
		}
	}
	return out
}

func parseMCPFile(path, scope, source string, disabled, enabled map[string]bool, warnings *[]string) []MCPItem {
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			*warnings = append(*warnings, fmt.Sprintf("read %s: %v", path, err))
		}
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		*warnings = append(*warnings, fmt.Sprintf("parse %s: %v", path, err))
		return nil
	}
	servers, ok := obj["mcpServers"].(map[string]any)
	if !ok {
		return nil
	}
	return extractMCPServers(servers, scope, source, disabled, enabled)
}

func extractMCPServers(servers map[string]any, scope, source string, disabled, enabled map[string]bool) []MCPItem {
	names := make([]string, 0, len(servers))
	for n := range servers {
		names = append(names, n)
	}
	sort.Strings(names)

	var out []MCPItem
	for _, name := range names {
		cfg, ok := servers[name].(map[string]any)
		if !ok {
			continue
		}
		item := MCPItem{
			Name:    name,
			Scope:   scope,
			Source:  source,
			Enabled: !disabled[name],
		}
		if enabled[name] && !disabled[name] {
			item.Enabled = true
		}
		item.Command, _ = cfg["command"].(string)
		item.URL, _ = cfg["url"].(string)
		item.Type, _ = cfg["type"].(string)
		if item.Type == "" {
			if item.URL != "" {
				item.Type = "http"
			} else if item.Command != "" {
				item.Type = "stdio"
			}
		}
		if rawArgs, ok := cfg["args"].([]any); ok {
			for _, a := range rawArgs {
				if s, ok := a.(string); ok {
					item.Args = append(item.Args, s)
				}
			}
		}
		if envMap, ok := cfg["env"].(map[string]any); ok && len(envMap) > 0 {
			item.RedactedEnv = make(map[string]string, len(envMap))
			for k := range envMap {
				item.RedactedEnv[k] = redactedSecret
			}
		}
		out = append(out, item)
	}
	return out
}

func scanSettingsHooks(settingsPath, scope string, warnings *[]string) ([]HookItem, bool) {
	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		if !os.IsNotExist(err) {
			*warnings = append(*warnings, fmt.Sprintf("read %s: %v", settingsPath, err))
		}
		return nil, false
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		*warnings = append(*warnings, fmt.Sprintf("parse %s: %v", settingsPath, err))
		return nil, false
	}
	hooksMap, ok := obj["hooks"].(map[string]any)
	if !ok {
		return nil, false
	}

	events := make([]string, 0, len(hooksMap))
	for ev := range hooksMap {
		events = append(events, ev)
	}
	sort.Strings(events)

	var out []HookItem
	hasMuster := false
	for _, ev := range events {
		entries, ok := hooksMap[ev].([]any)
		if !ok {
			continue
		}
		for _, entry := range entries {
			em, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			matcher, _ := em["matcher"].(string)
			inner, ok := em["hooks"].([]any)
			if !ok {
				continue
			}
			for _, h := range inner {
				hm, ok := h.(map[string]any)
				if !ok {
					continue
				}
				cmd, _ := hm["command"].(string)
				isMuster := isMusterHookCommand(cmd)
				if isMuster {
					hasMuster = true
				}
				out = append(out, HookItem{
					Event:        ev,
					Scope:        scope,
					Matcher:      matcher,
					Command:      cmd,
					IsMuster:     isMuster,
					SettingsPath: settingsPath,
				})
			}
		}
	}
	return out, hasMuster
}

func hasMusterHook(entries []any, event string) bool {
	for _, entry := range entries {
		em, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		inner, ok := em["hooks"].([]any)
		if !ok {
			continue
		}
		for _, h := range inner {
			hm, ok := h.(map[string]any)
			if !ok {
				continue
			}
			cmd, _ := hm["command"].(string)
			if isMusterHookCommand(cmd) && strings.Contains(cmd, "hook "+event) {
				return true
			}
		}
	}
	return false
}

func isMusterHookCommand(cmd string) bool {
	fields := strings.Fields(cmd)
	if len(fields) < 2 {
		return false
	}
	bin := strings.Trim(fields[0], `"'`)
	return filepath.Base(bin) == "muster" && fields[1] == "hook"
}

func shellQuoteIfNeeded(s string) string {
	if strings.ContainsAny(s, " \t") {
		return `"` + s + `"`
	}
	return s
}

func readJSONObjectOrEmpty(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, nil
		}
		return nil, err
	}
	if strings.TrimSpace(string(raw)) == "" {
		return map[string]any{}, nil
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("parse JSON %s: %w", path, err)
	}
	if obj == nil {
		obj = map[string]any{}
	}
	return obj, nil
}

func writeJSONAtomic(path string, obj map[string]any, mode os.FileMode) error {
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(path, data, mode)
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

func stringSliceFromMap(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func removeFromSlice(in []string, target string) []string {
	var out []string
	for _, s := range in {
		if s != target {
			out = append(out, s)
		}
	}
	return out
}
