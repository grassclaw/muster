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

package teammates

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDiscoverSaveAndPreserveUnknownFrontmatter(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()

	globalAgents := filepath.Join(home, ".claude", "agents")
	if err := os.MkdirAll(globalAgents, 0o755); err != nil {
		t.Fatal(err)
	}
	globalMD := `---
name: reviewer
description: "Global reviewer: check invariants"
model: sonnet
tools: Read, Grep, Glob
customField: keep-me-intact
skills:
  - code-review
---

Review changes carefully.
`
	if err := os.WriteFile(filepath.Join(globalAgents, "reviewer.md"), []byte(globalMD), 0o644); err != nil {
		t.Fatal(err)
	}

	// Save a project-scoped teammate that shadows reviewer and also create a new one.
	path, err := Save(home, proj, Teammate{
		Name:        "security-auditor",
		Scope:       "project",
		Description: "Audit auth paths",
		Harness:     "claude",
		Model:       "opus",
		Tools:       []string{"Read", "Bash"},
		Skills:      []string{"api-lint"},
		PromptBody:  "Check input boundaries.",
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !strings.HasSuffix(path, filepath.Join(".claude", "agents", "security-auditor.md")) {
		t.Fatalf("unexpected save path %q", path)
	}

	// Re-save parsed global teammate and verify customField survives round-trip.
	all, err := Discover(home, proj)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("len(all) = %d, want 2", len(all))
	}

	rev, ok, err := Find(home, proj, "reviewer")
	if err != nil || !ok {
		t.Fatalf("Find reviewer: ok=%v err=%v", ok, err)
	}
	if rev.ExtraFrontmatter["customField"] != "keep-me-intact" {
		t.Fatalf("lost unknown frontmatter: %+v", rev.ExtraFrontmatter)
	}
	if !slices.Equal(rev.Tools, []string{"Read", "Grep", "Glob"}) {
		t.Fatalf("unexpected tools: %v", rev.Tools)
	}
	rev.Skills = append(rev.Skills, "api-lint")
	if _, err := Save(home, proj, rev); err != nil {
		t.Fatalf("re-Save reviewer: %v", err)
	}
	raw, err := os.ReadFile(rev.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "customField: keep-me-intact") {
		t.Fatalf("customField missing after round-trip:\n%s", string(raw))
	}

	if err := Delete(filepath.Join(home, "outside.md")); err == nil {
		t.Fatal("expected refusal deleting file outside .claude/agents/")
	}
	if err := Delete(path); err != nil {
		t.Fatalf("Delete project teammate: %v", err)
	}
}
