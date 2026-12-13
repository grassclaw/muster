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

// Package config manages muster workspace metadata, project sections, and
// runtime paths (config directory and Unix socket path).
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// CurrentVersion is the workspace config schema version.
	CurrentVersion = 1
	// DefaultSidebarWidth is the default left sidebar width in terminal columns.
	DefaultSidebarWidth = 28
	// DefaultPrefixKey is Ctrl-B (0x02).
	DefaultPrefixKey byte = 0x02
)

var slugRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// Project defines one collapsible project section in the sidebar.
type Project struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	RootDir        string    `json:"root_dir"`
	DefaultHarness string    `json:"default_harness"`
	Collapsed      bool      `json:"collapsed,omitempty"`
	PinnedSkills   []string  `json:"pinned_skills,omitempty"`
	PinnedMCPs     []string  `json:"pinned_mcps,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// SessionPref remembers a user-chosen label and project section for a Claude session UUID.
type SessionPref struct {
	Label     string `json:"label,omitempty"`
	ProjectID string `json:"project_id,omitempty"`
}

// WorkspaceConfig holds persistent project sections and UI preferences.
type WorkspaceConfig struct {
	Version       int                    `json:"version"`
	Projects      []Project              `json:"projects"`
	ActiveProject string                 `json:"active_project,omitempty"`
	SidebarWidth  int                    `json:"sidebar_width"`
	Theme         string                 `json:"theme,omitempty"`
	PrefixKey     byte                   `json:"prefix_key"`
	SessionPrefs  map[string]SessionPref `json:"session_prefs,omitempty"`
}

// ConfigDir returns the directory for muster configuration files, honoring MUSTER_CONFIG_DIR.
func ConfigDir() string {
	if env := strings.TrimSpace(os.Getenv("MUSTER_CONFIG_DIR")); env != "" {
		return ExpandHome(env)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "muster-config")
	}
	return filepath.Join(home, ".config", "muster")
}

// SocketPath returns the Unix socket path for the daemon, honoring MUSTER_SOCKET.
// Paths are kept compact so they stay well under Darwin's 104-byte sun_path limit.
func SocketPath() string {
	if env := strings.TrimSpace(os.Getenv("MUSTER_SOCKET")); env != "" {
		return ExpandHome(env)
	}
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("muster-%d", os.Getuid()))
	sock := filepath.Join(dir, "daemon.sock")
	if len(sock) >= 96 {
		sock = filepath.Join("/tmp", fmt.Sprintf("muster-%d", os.Getuid()), "daemon.sock")
	}
	return sock
}

// ExpandHome resolves a leading ~/ prefix against the current user's home directory.
func ExpandHome(path string) string {
	path = strings.TrimSpace(path)
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return home
		}
		return path
	}
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

// NormalizeSlug validates and normalizes a project or object identifier.
func NormalizeSlug(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, " ", "-")
	if !slugRe.MatchString(s) || strings.Contains(s, "..") {
		return "", fmt.Errorf("invalid identifier %q (use letters, digits, '.', '-', '_')", raw)
	}
	return s, nil
}

// Store persists WorkspaceConfig atomically to workspace.json.
type Store struct {
	path string
}

// NewStore returns a Store backed by <configDir>/workspace.json.
func NewStore(configDir string) *Store {
	if configDir == "" {
		configDir = ConfigDir()
	}
	return &Store{
		path: filepath.Join(configDir, "workspace.json"),
	}
}

// Path returns the workspace configuration file path.
func (s *Store) Path() string {
	return s.path
}

// Load reads workspace.json or returns a clean default WorkspaceConfig when absent.
func (s *Store) Load() (*WorkspaceConfig, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return defaultConfig(), nil
		}
		return nil, fmt.Errorf("read workspace config: %w", err)
	}
	var cfg WorkspaceConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("decode workspace config: %w", err)
	}
	if cfg.Version == 0 {
		cfg.Version = CurrentVersion
	}
	if cfg.SidebarWidth <= 0 {
		cfg.SidebarWidth = DefaultSidebarWidth
	}
	if cfg.PrefixKey == 0 {
		cfg.PrefixKey = DefaultPrefixKey
	}
	return &cfg, nil
}

// Save writes cfg atomically using a same-directory temp file and rename.
func (s *Store) Save(cfg *WorkspaceConfig) error {
	if cfg == nil {
		return errors.New("nil workspace config")
	}
	if cfg.Version == 0 {
		cfg.Version = CurrentVersion
	}
	if cfg.SidebarWidth <= 0 {
		cfg.SidebarWidth = DefaultSidebarWidth
	}
	if cfg.PrefixKey == 0 {
		cfg.PrefixKey = DefaultPrefixKey
	}

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode workspace config: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".workspace-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// AddProject validates and adds a new project section to cfg.
func AddProject(cfg *WorkspaceConfig, name, rootDir, defaultHarness string) (Project, error) {
	id, err := NormalizeSlug(name)
	if err != nil {
		return Project{}, err
	}
	for _, p := range cfg.Projects {
		if strings.EqualFold(p.ID, id) || strings.EqualFold(p.Name, strings.TrimSpace(name)) {
			return Project{}, fmt.Errorf("project %q already exists", name)
		}
	}

	expanded := ExpandHome(rootDir)
	if expanded == "" {
		return Project{}, errors.New("project root_dir is required")
	}
	absDir, err := filepath.Abs(expanded)
	if err != nil {
		return Project{}, fmt.Errorf("resolve root_dir: %w", err)
	}
	info, err := os.Stat(absDir)
	if err != nil || !info.IsDir() {
		return Project{}, fmt.Errorf("project directory does not exist: %s", absDir)
	}

	if strings.TrimSpace(defaultHarness) == "" {
		defaultHarness = "claude"
	}

	proj := Project{
		ID:             id,
		Name:           strings.TrimSpace(name),
		RootDir:        absDir,
		DefaultHarness: strings.TrimSpace(defaultHarness),
		CreatedAt:      time.Now().UTC(),
	}
	cfg.Projects = append(cfg.Projects, proj)
	if cfg.ActiveProject == "" {
		cfg.ActiveProject = proj.ID
	}
	return proj, nil
}

// RemoveProject removes a project section by ID or name.
func RemoveProject(cfg *WorkspaceConfig, idOrName string) bool {
	idx := -1
	for i, p := range cfg.Projects {
		if p.ID == idOrName || strings.EqualFold(p.Name, idOrName) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	removedID := cfg.Projects[idx].ID
	cfg.Projects = append(cfg.Projects[:idx], cfg.Projects[idx+1:]...)
	if cfg.ActiveProject == removedID {
		if len(cfg.Projects) > 0 {
			cfg.ActiveProject = cfg.Projects[0].ID
		} else {
			cfg.ActiveProject = ""
		}
	}
	return true
}

// FindProject returns a pointer to the matching project by ID or name.
func FindProject(cfg *WorkspaceConfig, idOrName string) *Project {
	for i := range cfg.Projects {
		if cfg.Projects[i].ID == idOrName || strings.EqualFold(cfg.Projects[i].Name, idOrName) {
			return &cfg.Projects[i]
		}
	}
	return nil
}

// SetCollapsed updates a project's collapsed state (or toggles if toggle is true).
func SetCollapsed(cfg *WorkspaceConfig, idOrName string, collapsed, toggle bool) (bool, error) {
	p := FindProject(cfg, idOrName)
	if p == nil {
		return false, fmt.Errorf("project %q not found", idOrName)
	}
	if toggle {
		p.Collapsed = !p.Collapsed
	} else {
		p.Collapsed = collapsed
	}
	return p.Collapsed, nil
}

// SetSessionPref saves or merges a persisted label and/or project section for claudeSessionID.
func SetSessionPref(cfg *WorkspaceConfig, claudeSessionID, label, projectID string) {
	claudeSessionID = strings.TrimSpace(claudeSessionID)
	label = strings.TrimSpace(label)
	projectID = strings.TrimSpace(projectID)
	if cfg == nil || claudeSessionID == "" || (label == "" && projectID == "") {
		return
	}
	if cfg.SessionPrefs == nil {
		cfg.SessionPrefs = make(map[string]SessionPref)
	}
	pref := cfg.SessionPrefs[claudeSessionID]
	if label != "" {
		pref.Label = label
	}
	if projectID != "" {
		pref.ProjectID = projectID
	}
	cfg.SessionPrefs[claudeSessionID] = pref
}

// GetSessionPref retrieves persisted label/project preferences for claudeSessionID.
func GetSessionPref(cfg *WorkspaceConfig, claudeSessionID string) (SessionPref, bool) {
	if cfg == nil || len(cfg.SessionPrefs) == 0 {
		return SessionPref{}, false
	}
	pref, ok := cfg.SessionPrefs[strings.TrimSpace(claudeSessionID)]
	return pref, ok
}

func defaultConfig() *WorkspaceConfig {
	return &WorkspaceConfig{
		Version:      CurrentVersion,
		Projects:     []Project{},
		SidebarWidth: DefaultSidebarWidth,
		PrefixKey:    DefaultPrefixKey,
	}
}
