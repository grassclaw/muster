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

// Package acceptance verifies integrity between docs/PHASES.md,
// hack/acceptance/phases.json, and the executable gate scripts on disk.
package acceptance

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

type gateRow struct {
	Gate     string   `json:"gate"`
	Args     []string `json:"args"`
	Tier     string   `json:"tier"`
	Requires []string `json:"requires"`
	Manual   bool     `json:"manual"`
	Skeleton bool     `json:"skeleton"`
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Dir(file)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not find go.mod above %s", file)
		}
		dir = parent
	}
}

func loadManifest(t *testing.T, root string) map[string]gateRow {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "hack", "acceptance", "phases.json"))
	if err != nil {
		t.Fatalf("read phases.json: %v", err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("decode phases.json: %v", err)
	}
	rows := make(map[string]gateRow)
	for k, v := range top {
		if strings.HasPrefix(k, "_") {
			continue
		}
		var row gateRow
		if err := json.Unmarshal(v, &row); err != nil {
			t.Fatalf("decode row %q: %v", k, err)
		}
		if row.Gate == "" {
			t.Fatalf("row %q has empty gate", k)
		}
		rows[k] = row
	}
	return rows
}

func TestPhasesGatePathsResolve(t *testing.T) {
	root := repoRoot(t)
	rows := loadManifest(t, root)

	referenced := make(map[string]bool, len(rows))
	for id, row := range rows {
		referenced[filepath.ToSlash(filepath.Clean(row.Gate))] = true
		full := filepath.Join(root, filepath.FromSlash(row.Gate))
		info, err := os.Stat(full)
		if err != nil {
			t.Fatalf("milestone %s gate %q missing: %v", id, row.Gate, err)
		}
		if info.Mode()&0o111 == 0 {
			t.Fatalf("milestone %s gate %q is not executable", id, row.Gate)
		}
	}

	matches, err := filepath.Glob(filepath.Join(root, "hack", "acceptance", "m*.sh"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(matches)
	for _, m := range matches {
		rel, err := filepath.Rel(root, m)
		if err != nil {
			t.Fatal(err)
		}
		rel = filepath.ToSlash(rel)
		if !referenced[rel] {
			t.Fatalf("orphan gate script %q not referenced in phases.json", rel)
		}
	}
}

func TestNonManualSkeletonsAlwaysRed(t *testing.T) {
	root := repoRoot(t)
	rows := loadManifest(t, root)
	for id, row := range rows {
		if row.Manual || !row.Skeleton {
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(row.Gate))
		raw, err := os.ReadFile(full)
		if err != nil {
			t.Fatalf("read skeleton %s: %v", id, err)
		}
		if !strings.Contains(string(raw), "# MUSTER-SKELETON") {
			t.Fatalf("skeleton %s (%s) missing # MUSTER-SKELETON marker", id, row.Gate)
		}
		cmd := exec.Command(full, row.Args...)
		cmd.Dir = root
		if err := cmd.Run(); err == nil {
			t.Fatalf("non-manual skeleton %s (%s) exited 0; expected non-zero failure", id, row.Gate)
		}
	}
}

func TestPhasesLedgerMatchesManifest(t *testing.T) {
	root := repoRoot(t)
	rows := loadManifest(t, root)
	raw, err := os.ReadFile(filepath.Join(root, "docs", "PHASES.md"))
	if err != nil {
		t.Fatalf("read docs/PHASES.md: %v", err)
	}
	idRe := regexp.MustCompile(`(?m)^\s*-\s+id:\s+(M[0-9]+)\s*$`)
	found := map[string]bool{}
	for _, m := range idRe.FindAllStringSubmatch(string(raw), -1) {
		found[m[1]] = true
	}
	for id := range rows {
		if !found[id] {
			t.Fatalf("manifest milestone %q missing from docs/PHASES.md", id)
		}
	}
}
