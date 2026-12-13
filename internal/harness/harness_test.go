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

package harness

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBuildClaudeAndCustomHarness(t *testing.T) {
	cfgDir := t.TempDir()
	hDir := filepath.Join(cfgDir, "harnesses")
	if err := os.MkdirAll(hDir, 0o755); err != nil {
		t.Fatal(err)
	}
	custom := `{"name":"aider","display_name":"Aider","binary":"aider","model_flag":"--model","env":{"AIDER_NO_AUTO_COMMITS":"1"}}`
	if err := os.WriteFile(filepath.Join(hDir, "aider.json"), []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}

	reg, err := LoadRegistry(cfgDir)
	if err != nil {
		t.Fatalf("LoadRegistry: %v", err)
	}

	cmd, spec, err := reg.BuildCommand(LaunchRequest{
		Harness:      "claude",
		CWD:          cfgDir,
		SessionID:    "sess-1",
		SocketPath:   "/tmp/muster.sock",
		ProjectID:    "alpha",
		TeammateName: "reviewer",
		Model:        "sonnet",
		AllowedTools: []string{"Read", "Grep"},
		SystemPrompt: "Be concise.",
		SettingsFile: filepath.Join(cfgDir, "runtime-hooks.json"),
		ResumeID:     "uuid-999",
	})
	if err != nil {
		t.Fatalf("BuildCommand claude: %v", err)
	}
	if !spec.SupportsHooks {
		t.Fatal("expected claude spec to support hooks")
	}
	wantArgs := []string{"claude", "--resume", "uuid-999", "--agent", "reviewer", "--model", "sonnet", "--append-system-prompt", "Be concise.", "--allowedTools", "Read,Grep", "--settings", filepath.Join(cfgDir, "runtime-hooks.json")}
	if !slices.Equal(cmd.Args, wantArgs) {
		t.Fatalf("cmd.Args = %v, want %v", cmd.Args, wantArgs)
	}

	hooksFile, err := EnsureRuntimeHooksFile(cfgDir, "/usr/local/bin/muster")
	if err != nil {
		t.Fatalf("EnsureRuntimeHooksFile: %v", err)
	}
	rawHooks, err := os.ReadFile(hooksFile)
	if err != nil || !strings.Contains(string(rawHooks), "PostToolUse") || !strings.Contains(string(rawHooks), "PermissionRequest") {
		t.Fatalf("unexpected runtime hooks file (%v): %s", err, string(rawHooks))
	}
	if !slices.Contains(cmd.Env, "MUSTER_SESSION_ID=sess-1") || !slices.Contains(cmd.Env, "MUSTER_TEAMMATE=reviewer") {
		t.Fatalf("missing muster env vars in %v", cmd.Env)
	}

	customCmd, customSpec, err := reg.BuildCommand(LaunchRequest{
		Harness: "aider",
		Model:   "opus",
	})
	if err != nil {
		t.Fatalf("BuildCommand aider: %v", err)
	}
	if customSpec.DisplayName != "Aider" {
		t.Fatalf("unexpected display name %q", customSpec.DisplayName)
	}
	if !slices.Equal(customCmd.Args, []string{"aider", "--model", "opus"}) {
		t.Fatalf("customCmd.Args = %v", customCmd.Args)
	}
	foundEnv := false
	for _, e := range customCmd.Env {
		if strings.HasPrefix(e, "AIDER_NO_AUTO_COMMITS=1") {
			foundEnv = true
		}
	}
	if !foundEnv {
		t.Fatal("expected custom harness env var")
	}
}
