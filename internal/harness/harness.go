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

// Package harness defines pluggable CLI agent harness specifications and builds
// launch commands for Claude Code, Codex, shell, and custom user harnesses.
package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Spec describes how muster launches a CLI agent harness and maps teammate profiles.
type Spec struct {
	Name             string            `json:"name"`
	DisplayName      string            `json:"display_name"`
	Binary           string            `json:"binary"`
	DefaultArgs      []string          `json:"default_args,omitempty"`
	AgentFlag        string            `json:"agent_flag,omitempty"`
	ModelFlag        string            `json:"model_flag,omitempty"`
	SystemPromptFlag string            `json:"system_prompt_flag,omitempty"`
	AllowedToolsFlag string            `json:"allowed_tools_flag,omitempty"`
	MCPConfigFlag    string            `json:"mcp_config_flag,omitempty"`
	SettingsFlag     string            `json:"settings_flag,omitempty"`
	ResumeFlag       string            `json:"resume_flag,omitempty"`
	SessionIDFlag    string            `json:"session_id_flag,omitempty"`
	PromptMode       string            `json:"prompt_mode,omitempty"` // "arg" or "flag"
	PromptFlag       string            `json:"prompt_flag,omitempty"`
	Env              map[string]string `json:"env,omitempty"`
	SupportsHooks    bool              `json:"supports_hooks,omitempty"`
	BlockedPatterns  []string          `json:"blocked_patterns,omitempty"`
}

// LaunchRequest captures all inputs required to construct a harness exec.Cmd.
type LaunchRequest struct {
	Harness         string
	CWD             string
	SessionID       string
	SocketPath      string
	ProjectID       string
	TeammateName    string
	Model           string
	SystemPrompt    string
	AllowedTools    []string
	MCPConfig       string
	SettingsFile    string
	ResumeID        string
	ClaudeSessionID string
	InitialPrompt   string
	CommandOverride []string
}

// Registry holds built-in and user-configured HarnessSpecs.
type Registry struct {
	specs map[string]Spec
}

// Builtins returns the default set of harness specifications (claude, codex, shell).
func Builtins() map[string]Spec {
	shellBin := strings.TrimSpace(os.Getenv("SHELL"))
	if shellBin == "" {
		shellBin = "/bin/sh"
	}
	return map[string]Spec{
		"claude": {
			Name:             "claude",
			DisplayName:      "Claude Code",
			Binary:           "claude",
			AgentFlag:        "--agent",
			ModelFlag:        "--model",
			SystemPromptFlag: "--append-system-prompt",
			AllowedToolsFlag: "--allowedTools",
			MCPConfigFlag:    "--mcp-config",
			SettingsFlag:     "--settings",
			ResumeFlag:       "--resume",
			SessionIDFlag:    "--session-id",
			PromptMode:       "arg",
			SupportsHooks:    true,
			BlockedPatterns: []string{
				"Allow ",
				"Do you want to proceed?",
				"Permission required",
			},
		},
		"codex": {
			Name:          "codex",
			DisplayName:   "Codex CLI",
			Binary:        "codex",
			ModelFlag:     "--model",
			PromptMode:    "arg",
			SupportsHooks: false,
		},
		"shell": {
			Name:          "shell",
			DisplayName:   "Interactive Shell",
			Binary:        shellBin,
			SupportsHooks: false,
		},
	}
}

// LoadRegistry initializes built-ins and overlays any *.json specs from <configDir>/harnesses/.
func LoadRegistry(configDir string) (*Registry, error) {
	reg := &Registry{
		specs: Builtins(),
	}
	if configDir == "" {
		return reg, nil
	}
	harnessDir := filepath.Join(configDir, "harnesses")
	entries, err := os.ReadDir(harnessDir)
	if err != nil {
		if os.IsNotExist(err) {
			return reg, nil
		}
		return reg, fmt.Errorf("read harnesses dir: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(harnessDir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("read harness %s: %w", entry.Name(), err)
		}
		var spec Spec
		if err := json.Unmarshal(raw, &spec); err != nil {
			return nil, fmt.Errorf("decode harness %s: %w", entry.Name(), err)
		}
		if spec.Name == "" {
			spec.Name = strings.TrimSuffix(entry.Name(), ".json")
		}
		if spec.DisplayName == "" {
			spec.DisplayName = spec.Name
		}
		if spec.Binary != "" {
			reg.specs[spec.Name] = spec
		}
	}
	return reg, nil
}

// Get returns a Spec by name.
func (r *Registry) Get(name string) (Spec, bool) {
	if name == "" {
		name = "claude"
	}
	s, ok := r.specs[name]
	return s, ok
}

// List returns all registered harness specs sorted by name.
func (r *Registry) List() []Spec {
	out := make([]Spec, 0, len(r.specs))
	for _, s := range r.specs {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}

// BuildCommand creates an *exec.Cmd configured for the requested harness and muster env.
func (r *Registry) BuildCommand(req LaunchRequest) (*exec.Cmd, Spec, error) {
	harnessName := req.Harness
	if harnessName == "" {
		harnessName = "claude"
	}
	spec, ok := r.Get(harnessName)
	if !ok && len(req.CommandOverride) == 0 {
		return nil, Spec{}, fmt.Errorf("unknown harness %q", harnessName)
	}

	var bin string
	var args []string

	if len(req.CommandOverride) > 0 {
		bin = req.CommandOverride[0]
		args = append(args, req.CommandOverride[1:]...)
		if !ok {
			spec = Spec{Name: harnessName, DisplayName: harnessName, Binary: bin}
		}
	} else {
		bin = spec.Binary
		args = append(args, spec.DefaultArgs...)
		if req.ResumeID != "" && spec.ResumeFlag != "" {
			args = append(args, spec.ResumeFlag, req.ResumeID)
		} else if req.ClaudeSessionID != "" && spec.SessionIDFlag != "" {
			args = append(args, spec.SessionIDFlag, req.ClaudeSessionID)
		}
		if req.TeammateName != "" && spec.AgentFlag != "" {
			args = append(args, spec.AgentFlag, req.TeammateName)
		}
		if req.Model != "" && spec.ModelFlag != "" {
			args = append(args, spec.ModelFlag, req.Model)
		}
		if req.SystemPrompt != "" && spec.SystemPromptFlag != "" {
			args = append(args, spec.SystemPromptFlag, req.SystemPrompt)
		}
		if len(req.AllowedTools) > 0 && spec.AllowedToolsFlag != "" {
			args = append(args, spec.AllowedToolsFlag, strings.Join(req.AllowedTools, ","))
		}
		if req.MCPConfig != "" && spec.MCPConfigFlag != "" {
			args = append(args, spec.MCPConfigFlag, req.MCPConfig)
		}
		if req.SettingsFile != "" && spec.SettingsFlag != "" {
			args = append(args, spec.SettingsFlag, req.SettingsFile)
		}
		if req.InitialPrompt != "" {
			if spec.PromptMode == "flag" && spec.PromptFlag != "" {
				args = append(args, spec.PromptFlag, req.InitialPrompt)
			} else if spec.PromptMode == "arg" {
				args = append(args, req.InitialPrompt)
			}
		}
	}

	cmd := exec.Command(bin, args...)
	if req.CWD != "" {
		cmd.Dir = req.CWD
	}

	env := os.Environ()
	env = setEnv(env, "TERM", "xterm-256color")
	env = setEnv(env, "COLORTERM", "truecolor")
	if req.SessionID != "" {
		env = setEnv(env, "MUSTER_SESSION_ID", req.SessionID)
	}
	if req.SocketPath != "" {
		env = setEnv(env, "MUSTER_SOCKET", req.SocketPath)
	}
	if req.ProjectID != "" {
		env = setEnv(env, "MUSTER_PROJECT", req.ProjectID)
	}
	if req.TeammateName != "" {
		env = setEnv(env, "MUSTER_TEAMMATE", req.TeammateName)
	}
	env = setEnv(env, "MUSTER_HARNESS", spec.Name)
	for k, v := range spec.Env {
		env = setEnv(env, k, v)
	}
	cmd.Env = env
	return cmd, spec, nil
}

func setEnv(env []string, key, val string) []string {
	prefix := key + "="
	for i, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			env[i] = prefix + val
			return env
		}
	}
	return append(env, prefix+val)
}

// EnsureRuntimeHooksFile writes <configDir>/runtime-hooks.json atomically so spawned
// or resumed Claude Code sessions always report lifecycle status signals via muster hook.
func EnsureRuntimeHooksFile(configDir, musterBin string) (string, error) {
	if configDir == "" {
		return "", fmt.Errorf("configDir required")
	}
	if strings.TrimSpace(musterBin) == "" {
		musterBin = "muster"
	}
	if strings.ContainsAny(musterBin, " \t") {
		musterBin = `"` + musterBin + `"`
	}
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return "", err
	}

	events := []string{
		"SessionStart",
		"UserPromptSubmit",
		"PreToolUse",
		"PostToolUse",
		"PermissionRequest",
		"Notification",
		"Stop",
		"SessionEnd",
	}
	hooksObj := make(map[string]any, len(events))
	for _, ev := range events {
		hooksObj[ev] = []any{
			map[string]any{
				"matcher": "",
				"hooks": []any{
					map[string]any{
						"type":    "command",
						"command": musterBin + " hook " + ev,
					},
				},
			},
		}
	}
	data, err := json.MarshalIndent(map[string]any{"hooks": hooksObj}, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')

	target := filepath.Join(configDir, "runtime-hooks.json")
	tmp, err := os.CreateTemp(configDir, ".runtime-hooks-*.tmp")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return target, nil
}
