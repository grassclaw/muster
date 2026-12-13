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

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIHookNoopOutsideMusterAndVersion(t *testing.T) {
	t.Setenv("MUSTER_SESSION_ID", "")
	t.Setenv("MUSTER_SOCKET", "")
	t.Setenv("MUSTER_CONFIG_DIR", t.TempDir())
	if err := run([]string{"hook", "PreToolUse"}); err != nil {
		t.Fatalf("hook outside muster failed: %v", err)
	}
	if err := run([]string{"version"}); err != nil {
		t.Fatalf("version failed: %v", err)
	}
}

func TestCLIExternalHookRecordingAndSetup(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("MUSTER_CONFIG_DIR", cfgDir)
	t.Setenv("MUSTER_SESSION_ID", "")
	t.Setenv("MUSTER_SOCKET", filepath.Join(tmp, "test.sock"))

	// Preserve existing user hook in settings.json during setup + uninstall.
	settingsPath := filepath.Join(home, ".claude", "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"hooks":{"Stop":[{"matcher":"","hooks":[{"type":"command","command":"/bin/true user-stop"}]}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	fakeBin := filepath.Join(tmp, "muster-src")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := run([]string{"setup", "--bin-dir", binDir, "--bin", fakeBin}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(binDir, "muster")); err != nil {
		t.Fatalf("expected installed binary: %v", err)
	}
	skillRaw, err := os.ReadFile(filepath.Join(home, ".claude", "skills", "muster", "SKILL.md"))
	if err != nil || !strings.Contains(string(skillRaw), "name: muster") {
		t.Fatalf("expected /muster skill (%v): %s", err, string(skillRaw))
	}
	settingsRaw, err := os.ReadFile(settingsPath)
	if err != nil || !strings.Contains(string(settingsRaw), "hook PreToolUse") || !strings.Contains(string(settingsRaw), "user-stop") {
		t.Fatalf("setup hooks issue (%v): %s", err, string(settingsRaw))
	}

	if err := run([]string{"setup", "--bin-dir", binDir, "--uninstall"}); err != nil {
		t.Fatalf("setup uninstall: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "muster")); !os.IsNotExist(err) {
		t.Fatal("expected /muster skill removed on uninstall")
	}
	settingsAfter, _ := os.ReadFile(settingsPath)
	if !strings.Contains(string(settingsAfter), "user-stop") || strings.Contains(string(settingsAfter), "hook PreToolUse") {
		t.Fatalf("uninstall failed to preserve user hook or remove muster hook: %s", string(settingsAfter))
	}

	// Verify external hook recording via stdin pipe.
	oldStdin := os.Stdin
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdin = r
	_, _ = fmt.Fprintf(w, `{"session_id":"ext-uuid-1","cwd":%q}`, tmp)
	_ = w.Close()
	err = run([]string{"hook", "SessionStart"})
	os.Stdin = oldStdin
	_ = r.Close()
	if err != nil {
		t.Fatalf("external hook SessionStart: %v", err)
	}
	recFile := filepath.Join(cfgDir, "external-sessions", fmt.Sprintf("%d.json", os.Getppid()))
	recRaw, err := os.ReadFile(recFile)
	if err != nil || !strings.Contains(string(recRaw), "ext-uuid-1") {
		t.Fatalf("expected external session record (%v): %s", err, string(recRaw))
	}
	if err := run([]string{"hook", "SessionEnd"}); err != nil {
		t.Fatalf("external hook SessionEnd: %v", err)
	}
	if _, err := os.Stat(recFile); !os.IsNotExist(err) {
		t.Fatal("expected SessionEnd to clean up external session record")
	}
}

func TestCLIProjectTeammateOrganizeWithTempHome(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	proj := filepath.Join(tmp, "proj")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)

	if err := run([]string{"organize", "create-skill", "--name", "lint-check", "--scope", "project", "--project-dir", proj, "--description", "Lint"}); err != nil {
		t.Fatalf("create-skill: %v", err)
	}
	if err := run([]string{"teammate", "create", "--name", "reviewer", "--scope", "project", "--project-dir", proj, "--skills", "lint-check"}); err != nil {
		t.Fatalf("teammate create: %v", err)
	}
	if err := run([]string{"organize", "toggle-skill", "--name", "lint-check", "--scope", "project", "--project-dir", proj}); err != nil {
		t.Fatalf("toggle-skill: %v", err)
	}
	if _, err := os.Stat(filepath.Join(proj, ".claude", "skills-disabled", "lint-check", "SKILL.md")); err != nil {
		t.Fatalf("expected toggled skill in skills-disabled: %v", err)
	}
}
