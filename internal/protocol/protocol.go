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

// Package protocol defines the NDJSON RPC and event stream wire types exchanged
// between muster clients and the persistent background daemon.
package protocol

import (
	"encoding/json"
	"time"

	"github.com/grassclaw/muster/internal/adopt"
	"github.com/grassclaw/muster/internal/config"
	"github.com/grassclaw/muster/internal/vt"
)

// ProtocolVersion identifies the daemon RPC schema supported by this binary.
// Version 4 adds workspace theme persistence in snapshot and workspace_update.
const ProtocolVersion = 4

// Session status values surfaced in the sidebar and CLI.
const (
	StatusWorking = "working"
	StatusBlocked = "blocked"
	StatusDone    = "done"
	StatusIdle    = "idle"
	StatusExited  = "exited"
)

// RPC operations supported over the daemon Unix socket.
const (
	OpPing            = "ping"
	OpSnapshot        = "snapshot"
	OpProjectAdd      = "project_add"
	OpProjectRm       = "project_rm"
	OpProjectToggle   = "project_toggle"
	OpSessionSpawn    = "session_spawn"
	OpSessionKill     = "session_kill"
	OpSessionRestart  = "session_restart"
	OpSessionUpdate   = "session_update"
	OpSessionInput    = "session_input"
	OpSessionResize   = "session_resize"
	OpSessionCapture  = "session_capture"
	OpHookEvent       = "hook_event"
	OpSessionDiscover = "session_discover"
	OpSessionImport   = "session_import"
	OpWorkspaceUpdate = "workspace_update"
	OpSubscribe       = "subscribe"
	OpSetFocus        = "set_focus"
	OpShutdown        = "shutdown"
)

// SessionSummary describes the live metadata and status of one daemon session.
type SessionSummary struct {
	ID              string    `json:"id"`
	ProjectID       string    `json:"project_id"`
	Label           string    `json:"label"`
	Teammate        string    `json:"teammate,omitempty"`
	Harness         string    `json:"harness"`
	CWD             string    `json:"cwd"`
	Status          string    `json:"status"`
	StatusDetail    string    `json:"status_detail,omitempty"`
	Title           string    `json:"title,omitempty"`
	PID             int       `json:"pid,omitempty"`
	ExitCode        int       `json:"exit_code,omitempty"`
	StartedAt       time.Time `json:"started_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	ClaudeSessionID string    `json:"claude_session_id,omitempty"`
	Command         []string  `json:"command,omitempty"`
}

// Request is a client-to-daemon NDJSON message.
type Request struct {
	ID                string          `json:"id,omitempty"`
	Op                string          `json:"op"`
	Name              string          `json:"name,omitempty"`
	RootDir           string          `json:"root_dir,omitempty"`
	Harness           string          `json:"harness,omitempty"`
	ProjectID         string          `json:"project_id,omitempty"`
	Collapsed         bool            `json:"collapsed,omitempty"`
	Toggle            bool            `json:"toggle,omitempty"`
	SessionID         string          `json:"session_id,omitempty"`
	Label             string          `json:"label,omitempty"`
	Teammate          string          `json:"teammate,omitempty"`
	Model             string          `json:"model,omitempty"`
	Prompt            string          `json:"prompt,omitempty"`
	Command           []string        `json:"command,omitempty"`
	InputB64          string          `json:"input_b64,omitempty"`
	Rows              int             `json:"rows,omitempty"`
	Cols              int             `json:"cols,omitempty"`
	ScrollOffset      int             `json:"scroll_offset,omitempty"`
	IncludeScrollback bool            `json:"include_scrollback,omitempty"`
	MaxLines          int             `json:"max_lines,omitempty"`
	Event             string          `json:"event,omitempty"`
	Payload           json.RawMessage `json:"payload,omitempty"`
	ResumeID          string          `json:"resume_id,omitempty"`
	AdoptPID          int             `json:"adopt_pid,omitempty"`
	AdoptTTY          string          `json:"adopt_tty,omitempty"`
	AdoptMode         string          `json:"adopt_mode,omitempty"`
	LiveOnly          bool            `json:"live_only,omitempty"`
	Query             string          `json:"query,omitempty"`
	SidebarWidth      int             `json:"sidebar_width,omitempty"`
	Theme             string          `json:"theme,omitempty"`
}

// Response is a daemon-to-client NDJSON reply to a Request.
type Response struct {
	ID              string               `json:"id,omitempty"`
	OK              bool                 `json:"ok"`
	Error           string               `json:"error,omitempty"`
	ProtocolVersion int                  `json:"protocol_version,omitempty"`
	Projects        []config.Project     `json:"projects,omitempty"`
	Sessions        []SessionSummary     `json:"sessions,omitempty"`
	Session         *SessionSummary      `json:"session,omitempty"`
	Frame           *vt.Frame            `json:"frame,omitempty"`
	Capture         string               `json:"capture,omitempty"`
	ActiveProject   string               `json:"active_project,omitempty"`
	Collapsed       bool                 `json:"collapsed,omitempty"`
	SidebarWidth    int                  `json:"sidebar_width,omitempty"`
	Theme           string               `json:"theme,omitempty"`
	Candidates      []adopt.Candidate    `json:"candidates,omitempty"`
	Handoff         *adopt.HandoffResult `json:"handoff,omitempty"`
	ProjectCreated  bool                 `json:"project_created,omitempty"`
}

// Event is an asynchronous daemon push message on a subscribed stream connection.
type Event struct {
	Type          string           `json:"type"` // "state" or "frame"
	Projects      []config.Project `json:"projects,omitempty"`
	Sessions      []SessionSummary `json:"sessions,omitempty"`
	ActiveProject string           `json:"active_project,omitempty"`
	SessionID     string           `json:"session_id,omitempty"`
	Frame         *vt.Frame        `json:"frame,omitempty"`
}
