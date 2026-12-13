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

package organizer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillsMCPRedactionAndNonDestructiveHooks(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()

	// Seed global skill, project skill, legacy command, .mcp.json with secret, and existing user hook.
	if _, err := CreateSkill(home, proj, "global", "code-review", "Review PRs"); err != nil {
		t.Fatalf("CreateSkill global: %v", err)
	}
	if _, err := CreateSkill(home, proj, "project", "api-lint", "Lint API"); err != nil {
		t.Fatalf("CreateSkill project: %v", err)
	}

	cmdDir := filepath.Join(home, ".claude", "commands")
	if err := os.MkdirAll(cmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cmdDir, "ship.md"), []byte("---\ndescription: Ship release\n---\nShip it.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	mcpJSON := `{
  "mcpServers": {
    "github": {
      "command": "npx",
      "args": ["-y", "server-github"],
      "env": {
        "GITHUB_TOKEN": "super-secret-value-123"
      }
    }
  }
}`
	if err := os.WriteFile(filepath.Join(proj, ".mcp.json"), []byte(mcpJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	globalSettings := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(globalSettings), 0o755); err != nil {
		t.Fatal(err)
	}
	existingSettings := `{
  "permissions": {"allow": ["Read"]},
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "/usr/local/bin/user-audit"}]}
    ]
  }
}`
	if err := os.WriteFile(globalSettings, []byte(existingSettings), 0o600); err != nil {
		t.Fatal(err)
	}

	inv, err := Discover(home, proj)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(inv.Skills) != 3 {
		t.Fatalf("len(Skills) = %d, want 3", len(inv.Skills))
	}
	if len(inv.MCPServers) != 1 || inv.MCPServers[0].RedactedEnv["GITHUB_TOKEN"] != redactedSecret {
		t.Fatalf("unexpected MCP servers: %+v", inv.MCPServers)
	}
	rawInv, _ := json.Marshal(inv)
	if strings.Contains(string(rawInv), "super-secret-value-123") {
		t.Fatal("raw secret leaked into Inventory JSON")
	}

	// Toggle project skill off and back on.
	var apiLint SkillItem
	for _, s := range inv.Skills {
		if s.Slug == "api-lint" {
			apiLint = s
		}
	}
	disabled, err := ToggleSkill(apiLint)
	if err != nil || disabled.Enabled {
		t.Fatalf("ToggleSkill off: %+v err=%v", disabled, err)
	}
	if _, err := os.Stat(filepath.Join(proj, ".claude", "skills-disabled", "api-lint", "SKILL.md")); err != nil {
		t.Fatalf("expected skill in skills-disabled/: %v", err)
	}
	enabled, err := ToggleSkill(disabled)
	if err != nil || !enabled.Enabled {
		t.Fatalf("ToggleSkill on: %+v err=%v", enabled, err)
	}

	// Toggle MCP server disabled -> enabled while preserving other settings.
	if err := ToggleMCP(proj, "github", false); err != nil {
		t.Fatalf("ToggleMCP disable: %v", err)
	}
	inv2, err := Discover(home, proj)
	if err != nil {
		t.Fatal(err)
	}
	if inv2.MCPServers[0].Enabled {
		t.Fatal("expected github MCP disabled")
	}
	if err := ToggleMCP(proj, "github", true); err != nil {
		t.Fatalf("ToggleMCP enable: %v", err)
	}

	// Install hooks twice (idempotent) and verify existing user hook + permissions stay intact.
	if err := InstallHooks(globalSettings, "muster"); err != nil {
		t.Fatalf("InstallHooks 1: %v", err)
	}
	if err := InstallHooks(globalSettings, "muster"); err != nil {
		t.Fatalf("InstallHooks 2: %v", err)
	}
	inv3, err := Discover(home, proj)
	if err != nil {
		t.Fatal(err)
	}
	if !inv3.MusterHooksGlobal {
		t.Fatal("expected MusterHooksGlobal=true")
	}
	userAuditCount := 0
	musterPreToolCount := 0
	for _, h := range inv3.Hooks {
		if h.Command == "/usr/local/bin/user-audit" {
			userAuditCount++
		}
		if h.Event == "PreToolUse" && h.IsMuster {
			musterPreToolCount++
		}
	}
	if userAuditCount != 1 || musterPreToolCount != 1 {
		t.Fatalf("unexpected hook counts: userAudit=%d musterPreTool=%d", userAuditCount, musterPreToolCount)
	}

	if err := UninstallHooks(globalSettings); err != nil {
		t.Fatalf("UninstallHooks: %v", err)
	}
	inv4, err := Discover(home, proj)
	if err != nil {
		t.Fatal(err)
	}
	if inv4.MusterHooksGlobal {
		t.Fatal("expected MusterHooksGlobal=false after uninstall")
	}
	data, _ := os.ReadFile(globalSettings)
	if !strings.Contains(string(data), "/usr/local/bin/user-audit") || !strings.Contains(string(data), `"permissions"`) {
		t.Fatalf("uninstall clobbered user settings:\n%s", string(data))
	}
}
