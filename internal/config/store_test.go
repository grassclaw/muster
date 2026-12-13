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

package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreRoundTripAndProjects(t *testing.T) {
	cfgDir := t.TempDir()
	projA := filepath.Join(t.TempDir(), "alpha")
	projB := filepath.Join(t.TempDir(), "beta")
	if err := os.MkdirAll(projA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(projB, 0o755); err != nil {
		t.Fatal(err)
	}

	store := NewStore(cfgDir)
	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load default: %v", err)
	}
	if cfg.SidebarWidth != DefaultSidebarWidth || cfg.PrefixKey != DefaultPrefixKey {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	pA, err := AddProject(cfg, "Alpha API", projA, "")
	if err != nil {
		t.Fatalf("AddProject alpha: %v", err)
	}
	if pA.ID != "Alpha-API" || pA.DefaultHarness != "claude" {
		t.Fatalf("unexpected project A: %+v", pA)
	}
	if _, err := AddProject(cfg, "Alpha API", projA, "claude"); err == nil {
		t.Fatal("expected duplicate project error")
	}
	if _, err := AddProject(cfg, "beta", projB, "codex"); err != nil {
		t.Fatalf("AddProject beta: %v", err)
	}

	collapsed, err := SetCollapsed(cfg, "beta", true, false)
	if err != nil || !collapsed {
		t.Fatalf("SetCollapsed = %v, %v", collapsed, err)
	}

	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	reloaded, err := store.Load()
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if len(reloaded.Projects) != 2 {
		t.Fatalf("len(Projects) = %d, want 2", len(reloaded.Projects))
	}
	if !reloaded.Projects[1].Collapsed || reloaded.Projects[1].DefaultHarness != "codex" {
		t.Fatalf("unexpected reloaded beta: %+v", reloaded.Projects[1])
	}

	if !RemoveProject(reloaded, "Alpha-API") {
		t.Fatal("RemoveProject returned false")
	}
	if reloaded.ActiveProject != "beta" {
		t.Fatalf("ActiveProject = %q, want beta", reloaded.ActiveProject)
	}
}
