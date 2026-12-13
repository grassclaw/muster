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

// Command muster runs the terminal multiplexer UI, persistent background daemon,
// Claude Code hook bridge, and workspace/organizer CLI.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/grassclaw/muster/internal/adopt"
	"github.com/grassclaw/muster/internal/config"
	"github.com/grassclaw/muster/internal/daemon"
	"github.com/grassclaw/muster/internal/organizer"
	"github.com/grassclaw/muster/internal/protocol"
	"github.com/grassclaw/muster/internal/pty"
	"github.com/grassclaw/muster/internal/teammates"
	"github.com/grassclaw/muster/internal/tui"
)

// Version is the muster build version.
var Version = "0.1.0"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "muster: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return cmdAttach(nil)
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "attach":
		return cmdAttach(rest)
	case "daemon":
		return cmdDaemon(rest)
	case "ls":
		return cmdList(rest)
	case "project":
		return cmdProject(rest)
	case "spawn":
		return cmdSpawn(rest)
	case "send":
		return cmdSend(rest)
	case "capture":
		return cmdCapture(rest)
	case "kill":
		return cmdKill(rest)
	case "rename", "mv":
		return cmdRename(rest)
	case "teammate":
		return cmdTeammate(rest)
	case "organize":
		return cmdOrganize(rest)
	case "import", "adopt":
		return cmdImport(rest)
	case "setup":
		return cmdSetup(rest)
	case "hook":
		return cmdHook(rest)
	case "render-preview":
		return cmdRenderPreview(rest)
	case "version", "--version", "-v":
		fmt.Printf("muster %s (%s/%s)\n", Version, runtime.GOOS, runtime.GOARCH)
		return nil
	case "help", "--help", "-h":
		printUsage()
		return nil
	default:
		return fmt.Errorf("unknown subcommand %q (run 'muster help')", sub)
	}
}

func printUsage() {
	fmt.Print(`muster — terminal agent multiplexer with project sections, teammates, and .claude organizer

Usage:
  muster [attach]                       Attach interactive TUI (starts daemon if needed)
  muster daemon [stop|restart]          Run, stop, or restart Unix-socket daemon
  muster ls [--json]                    List project sections and live sessions
  muster project add|ls|rm              Manage project sections
  muster spawn                          Spawn a PTY session in a project
  muster send <id> [--enter] <text>     Send input bytes to a session
  muster capture <id> [--scrollback]    Capture rendered terminal text
  muster kill <id>                      Kill a running session
  muster rename <id> [--label L] [--project P]  Rename or move a running session
  muster teammate ls|create             Discover or create .claude/agents/*.md profiles
  muster organize <action>              Inspect and toggle skills, MCP servers, and hooks
  muster import ls|run                  Discover, search, and migrate Claude sessions
  muster setup [--bin-dir DIR]          Install muster on PATH, /muster skill, and global hooks
  muster hook <EventName>               Claude Code hook bridge (reads JSON from stdin)
  muster render-preview                 Render a TUI snapshot frame
  muster version                        Print version info
`)
}

func cmdAttach(args []string) error {
	fs := flag.NewFlagSet("attach", flag.ContinueOnError)
	sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
	cfgDir := fs.String("config-dir", config.ConfigDir(), "config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !pty.IsTerminal(os.Stdin.Fd()) || !pty.IsTerminal(os.Stdout.Fd()) {
		return errors.New("muster attach requires an interactive terminal (use 'muster ls' or 'muster render-preview' non-interactively)")
	}
	return tui.Run(context.Background(), *sock, *cfgDir)
}

func cmdDaemon(args []string) error {
	if len(args) > 0 && args[0] == "restart" {
		fs := flag.NewFlagSet("daemon restart", flag.ContinueOnError)
		sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
		cfgDir := fs.String("config-dir", config.ConfigDir(), "config directory")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		_, _, _ = daemon.StopSocket(*sock, false)
		c, err := daemon.EnsureDaemon(*sock, *cfgDir)
		if err != nil {
			return err
		}
		_ = c.Close()
		fmt.Println("restarted muster daemon")
		return nil
	}
	if len(args) > 0 && args[0] == "stop" {
		fs := flag.NewFlagSet("daemon stop", flag.ContinueOnError)
		sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		c, err := daemon.Dial(*sock)
		if err != nil {
			return fmt.Errorf("connect daemon: %w", err)
		}
		defer func() { _ = c.Close() }()
		return c.Shutdown()
	}

	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
	cfgDir := fs.String("config-dir", config.ConfigDir(), "config directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	srv, err := daemon.NewServer(*sock, *cfgDir, home)
	if err != nil {
		return err
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		<-sigCh
		_ = srv.Close()
	}()

	return srv.Serve()
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
	cfgDir := fs.String("config-dir", config.ConfigDir(), "config directory")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := daemon.EnsureDaemon(*sock, *cfgDir)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()

	resp, err := c.Snapshot("", 0)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(map[string]any{
			"active_project": resp.ActiveProject,
			"projects":       resp.Projects,
			"sessions":       resp.Sessions,
		})
	}
	if len(resp.Projects) == 0 && len(resp.Sessions) == 0 {
		fmt.Println("No projects or active sessions. Add one with: muster project add <name> --dir <path>")
		return nil
	}
	for _, p := range resp.Projects {
		fmt.Printf("[%s] %s (%s)\n", p.ID, p.RootDir, p.DefaultHarness)
		for _, s := range resp.Sessions {
			if s.ProjectID == p.ID {
				lbl := s.Label
				if s.Teammate != "" {
					lbl = "◈ " + lbl
				}
				fmt.Printf("  %-8s %-18s %-8s %-8s %s\n", s.ID, lbl, s.Harness, s.Status, s.StatusDetail)
			}
		}
	}
	return nil
}

func cmdProject(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: muster project <add|ls|rm>")
	}
	switch args[0] {
	case "add":
		if len(args) < 2 {
			return errors.New("usage: muster project add <name> --dir <path> [--harness claude]")
		}
		// Allow flags both before and after <name>.
		var name string
		var flagArgs []string
		for _, a := range args[1:] {
			if !strings.HasPrefix(a, "-") && name == "" && (len(flagArgs) == 0 || !strings.HasPrefix(flagArgs[len(flagArgs)-1], "-")) {
				name = a
			} else {
				flagArgs = append(flagArgs, a)
			}
		}
		fs := flag.NewFlagSet("project add", flag.ContinueOnError)
		sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
		cfgDir := fs.String("config-dir", config.ConfigDir(), "config directory")
		dir := fs.String("dir", "", "project root directory")
		harnessName := fs.String("harness", "claude", "default harness")
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}
		if name == "" && fs.NArg() > 0 {
			name = fs.Arg(0)
		}
		if name == "" || *dir == "" {
			return errors.New("usage: muster project add <name> --dir <path> [--harness claude]")
		}
		c, err := daemon.EnsureDaemon(*sock, *cfgDir)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		resp, err := c.ProjectAdd(name, *dir, *harnessName)
		if err != nil {
			return err
		}
		fmt.Printf("added project %s (%d total)\n", name, len(resp.Projects))
		return nil

	case "ls":
		fs := flag.NewFlagSet("project ls", flag.ContinueOnError)
		sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
		cfgDir := fs.String("config-dir", config.ConfigDir(), "config directory")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		c, err := daemon.EnsureDaemon(*sock, *cfgDir)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		resp, err := c.Snapshot("", 0)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(resp.Projects)
		}
		for _, p := range resp.Projects {
			fmt.Printf("%-16s %-10s %s\n", p.ID, p.DefaultHarness, p.RootDir)
		}
		return nil

	case "rm":
		if len(args) < 2 {
			return errors.New("usage: muster project rm <id-or-name>")
		}
		fs := flag.NewFlagSet("project rm", flag.ContinueOnError)
		sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
		cfgDir := fs.String("config-dir", config.ConfigDir(), "config directory")
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		c, err := daemon.EnsureDaemon(*sock, *cfgDir)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()
		if _, err := c.ProjectRemove(args[1]); err != nil {
			return err
		}
		fmt.Printf("removed project %s\n", args[1])
		return nil

	default:
		return fmt.Errorf("unknown project subcommand %q", args[0])
	}
}

func cmdSpawn(args []string) error {
	// Split at "--" so callers can pass `-- cmd arg1 arg2`.
	var flagArgs, trailingCmd []string
	for i, a := range args {
		if a == "--" {
			flagArgs = args[:i]
			trailingCmd = args[i+1:]
			break
		}
	}
	if trailingCmd == nil {
		flagArgs = args
	}

	fs := flag.NewFlagSet("spawn", flag.ContinueOnError)
	sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
	cfgDir := fs.String("config-dir", config.ConfigDir(), "config directory")
	project := fs.String("project", "", "project ID or name")
	teammate := fs.String("teammate", "", "teammate name")
	harnessName := fs.String("harness", "", "harness name")
	model := fs.String("model", "", "model override")
	label := fs.String("label", "", "session display label")
	prompt := fs.String("prompt", "", "initial prompt")
	cmdStr := fs.String("cmd", "", "explicit shell command override")
	rows := fs.Int("rows", 24, "PTY rows")
	cols := fs.Int("cols", 80, "PTY cols")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if *project == "" {
		return errors.New("--project is required")
	}

	var command []string
	if *cmdStr != "" {
		command = []string{"/bin/sh", "-c", *cmdStr}
	} else if len(trailingCmd) > 0 {
		command = trailingCmd
	} else if fs.NArg() > 0 {
		command = fs.Args()
	}

	c, err := daemon.EnsureDaemon(*sock, *cfgDir)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()

	sess, err := c.SessionSpawn(protocol.Request{
		ProjectID: *project,
		Teammate:  *teammate,
		Harness:   *harnessName,
		Model:     *model,
		Label:     *label,
		Prompt:    *prompt,
		Command:   command,
		Rows:      *rows,
		Cols:      *cols,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(sess)
	}
	fmt.Println(sess.ID)
	return nil
}

func cmdSend(args []string) error {
	if len(args) < 2 {
		return errors.New("usage: muster send <session-id> [--enter] <text>")
	}
	sessID := args[0]
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
	enter := fs.Bool("enter", false, "append carriage return")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	text := strings.Join(fs.Args(), " ")
	if *enter {
		text += "\r"
	}
	c, err := daemon.Dial(*sock)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	return c.SessionInput(sessID, []byte(text))
}

func cmdCapture(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: muster capture <session-id> [--lines N] [--scrollback]")
	}
	sessID := args[0]
	fs := flag.NewFlagSet("capture", flag.ContinueOnError)
	sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
	lines := fs.Int("lines", 0, "maximum trailing lines")
	scrollback := fs.Bool("scrollback", false, "include scrollback history")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	c, err := daemon.Dial(*sock)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	out, err := c.SessionCapture(sessID, *scrollback, *lines)
	if err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}

func cmdKill(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: muster kill <session-id>")
	}
	sessID := args[0]
	fs := flag.NewFlagSet("kill", flag.ContinueOnError)
	sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	c, err := daemon.Dial(*sock)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	return c.SessionKill(sessID)
}

func cmdRename(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: muster rename <session-id> [--label LABEL] [--project PROJECT]")
	}
	sessID := args[0]
	fs := flag.NewFlagSet("rename", flag.ContinueOnError)
	sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
	cfgDir := fs.String("config-dir", config.ConfigDir(), "config directory")
	label := fs.String("label", "", "new session label")
	project := fs.String("project", "", "target project section ID or name")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if strings.TrimSpace(*label) == "" && strings.TrimSpace(*project) == "" {
		return errors.New("specify --label and/or --project")
	}
	c, err := daemon.EnsureDaemon(*sock, *cfgDir)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()

	updated, err := c.SessionUpdate(sessID, *label, *project)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(updated)
	}
	fmt.Printf("updated %s -> %s/%s\n", updated.ID, updated.ProjectID, updated.Label)
	return nil
}

func cmdTeammate(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: muster teammate <ls|create>")
	}
	home, _ := os.UserHomeDir()
	switch args[0] {
	case "ls":
		fs := flag.NewFlagSet("teammate ls", flag.ContinueOnError)
		projDir := fs.String("project-dir", "", "optional project directory")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		list, err := teammates.Discover(home, *projDir)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(list)
		}
		for _, tm := range list {
			fmt.Printf("◈ %-16s %-8s %-8s %-10s %s\n", tm.Name, tm.Scope, tm.Harness, tm.Model, tm.Description)
		}
		return nil

	case "create":
		fs := flag.NewFlagSet("teammate create", flag.ContinueOnError)
		name := fs.String("name", "", "teammate name")
		scope := fs.String("scope", "project", "scope: global or project")
		projDir := fs.String("project-dir", "", "project directory (required for project scope)")
		harnessName := fs.String("harness", "claude", "harness name")
		model := fs.String("model", "", "model name")
		desc := fs.String("description", "", "short description")
		prompt := fs.String("prompt", "", "system prompt body")
		skillsCSV := fs.String("skills", "", "comma-separated skill names")
		toolsCSV := fs.String("tools", "", "comma-separated tool names")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *name == "" {
			return errors.New("--name is required")
		}
		path, err := teammates.Save(home, *projDir, teammates.Teammate{
			Name:        *name,
			Scope:       *scope,
			Harness:     *harnessName,
			Model:       *model,
			Description: *desc,
			PromptBody:  *prompt,
			Skills:      splitCSV(*skillsCSV),
			Tools:       splitCSV(*toolsCSV),
		})
		if err != nil {
			return err
		}
		fmt.Println(path)
		return nil

	default:
		return fmt.Errorf("unknown teammate subcommand %q", args[0])
	}
}

func cmdOrganize(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: muster organize <ls|toggle-skill|create-skill|assign-skill|toggle-mcp|install-hooks|uninstall-hooks>")
	}
	home, _ := os.UserHomeDir()
	switch args[0] {
	case "ls":
		fs := flag.NewFlagSet("organize ls", flag.ContinueOnError)
		projDir := fs.String("project-dir", "", "project directory")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		inv, err := organizer.Discover(home, *projDir)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(inv)
		}
		fmt.Printf("Skills (%d):\n", len(inv.Skills))
		for _, sk := range inv.Skills {
			state := "disabled"
			if sk.Enabled {
				state = "enabled"
			}
			fmt.Printf("  %-18s %-8s %-8s %s\n", sk.Slug, sk.Scope, state, sk.Description)
		}
		fmt.Printf("MCP Servers (%d):\n", len(inv.MCPServers))
		for _, m := range inv.MCPServers {
			fmt.Printf("  %-18s %-8s enabled=%v source=%s\n", m.Name, m.Scope, m.Enabled, m.Source)
		}
		fmt.Printf("Hooks (%d): global=%v project=%v\n", len(inv.Hooks), inv.MusterHooksGlobal, inv.MusterHooksProject)
		return nil

	case "toggle-skill":
		fs := flag.NewFlagSet("organize toggle-skill", flag.ContinueOnError)
		name := fs.String("name", "", "skill slug")
		scope := fs.String("scope", "project", "global or project")
		projDir := fs.String("project-dir", "", "project directory")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		inv, err := organizer.Discover(home, *projDir)
		if err != nil {
			return err
		}
		for _, sk := range inv.Skills {
			if (sk.Slug == *name || sk.Name == *name) && sk.Scope == *scope {
				updated, err := organizer.ToggleSkill(sk)
				if err != nil {
					return err
				}
				fmt.Printf("%s enabled=%v (%s)\n", updated.Slug, updated.Enabled, updated.Path)
				return nil
			}
		}
		return fmt.Errorf("skill %q (%s) not found", *name, *scope)

	case "create-skill":
		fs := flag.NewFlagSet("organize create-skill", flag.ContinueOnError)
		name := fs.String("name", "", "skill name")
		scope := fs.String("scope", "project", "global or project")
		projDir := fs.String("project-dir", "", "project directory")
		desc := fs.String("description", "", "skill description")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		path, err := organizer.CreateSkill(home, *projDir, *scope, *name, *desc)
		if err != nil {
			return err
		}
		fmt.Println(path)
		return nil

	case "assign-skill":
		fs := flag.NewFlagSet("organize assign-skill", flag.ContinueOnError)
		tmName := fs.String("teammate", "", "teammate name")
		skillName := fs.String("skill", "", "skill slug")
		projDir := fs.String("project-dir", "", "project directory")
		remove := fs.Bool("remove", false, "remove instead of add")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		tm, ok, err := teammates.Find(home, *projDir, *tmName)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("teammate %q not found", *tmName)
		}
		return organizer.AssignSkillToTeammate(tm.FilePath, *skillName, !*remove)

	case "toggle-mcp":
		fs := flag.NewFlagSet("organize toggle-mcp", flag.ContinueOnError)
		name := fs.String("name", "", "MCP server name")
		projDir := fs.String("project-dir", "", "project directory")
		enable := fs.Bool("enable", false, "enable server")
		disable := fs.Bool("disable", false, "disable server")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *enable == *disable {
			return errors.New("specify exactly one of --enable or --disable")
		}
		return organizer.ToggleMCP(*projDir, *name, *enable)

	case "install-hooks":
		fs := flag.NewFlagSet("organize install-hooks", flag.ContinueOnError)
		scope := fs.String("scope", "global", "global or project")
		projDir := fs.String("project-dir", "", "project directory")
		bin := fs.String("bin", "", "muster binary path for hook command")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		settingsPath, err := resolveSettingsPath(home, *projDir, *scope)
		if err != nil {
			return err
		}
		musterBin := *bin
		if musterBin == "" {
			if exe, err := os.Executable(); err == nil && exe != "" {
				musterBin = exe
			} else {
				musterBin = "muster"
			}
		}
		if err := organizer.InstallHooks(settingsPath, musterBin); err != nil {
			return err
		}
		fmt.Printf("installed muster hooks in %s\n", settingsPath)
		return nil

	case "uninstall-hooks":
		fs := flag.NewFlagSet("organize uninstall-hooks", flag.ContinueOnError)
		scope := fs.String("scope", "global", "global or project")
		projDir := fs.String("project-dir", "", "project directory")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		settingsPath, err := resolveSettingsPath(home, *projDir, *scope)
		if err != nil {
			return err
		}
		if err := organizer.UninstallHooks(settingsPath); err != nil {
			return err
		}
		fmt.Printf("removed muster hooks from %s\n", settingsPath)
		return nil

	default:
		return fmt.Errorf("unknown organize subcommand %q", args[0])
	}
}

func cmdHook(args []string) error {
	if len(args) < 1 {
		return nil
	}
	payload, _ := io.ReadAll(io.LimitReader(os.Stdin, 256*1024))
	var raw json.RawMessage
	if len(payload) > 0 && json.Valid(payload) {
		raw = json.RawMessage(payload)
	}

	sessID := strings.TrimSpace(os.Getenv("MUSTER_SESSION_ID"))
	sockPath := strings.TrimSpace(os.Getenv("MUSTER_SOCKET"))
	if sessID == "" || sockPath == "" {
		// External Claude Code session: record PID -> session_id mapping for `muster import`.
		_ = adopt.RecordExternalHook(config.ConfigDir(), args[0], payload)
		return nil
	}

	c, err := daemon.Dial(sockPath)
	if err != nil {
		// Fail open so Claude Code never stalls if daemon is down.
		return nil
	}
	defer func() { _ = c.Close() }()
	_ = c.HookEvent(sessID, args[0], raw)
	return nil
}

func cmdImport(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: muster import <ls|run>")
	}
	switch args[0] {
	case "ls":
		fs := flag.NewFlagSet("import ls", flag.ContinueOnError)
		sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
		cfgDir := fs.String("config-dir", config.ConfigDir(), "config directory")
		liveOnly := fs.Bool("live-only", false, "only list currently running external sessions")
		query := fs.String("query", "", "filter by project, cwd, summary, branch, or session ID")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		c, err := daemon.EnsureDaemon(*sock, *cfgDir)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()

		cands, err := c.SessionDiscover(*liveOnly, *query)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(cands)
		}
		if len(cands) == 0 {
			fmt.Println("No external or resumable sessions found.")
			return nil
		}
		for _, cand := range cands {
			kind := "PAST"
			meta := cand.SessionID
			if cand.Live {
				kind = "LIVE"
				meta = fmt.Sprintf("pid=%d %s", cand.PID, cand.TTY)
			}
			proj := cand.MatchedProjectID
			if proj == "" {
				proj = cand.SuggestedProjectName + " (new)"
			}
			summary := cand.Summary
			if summary == "" {
				summary = cand.FirstPrompt
			}
			fmt.Printf("[%-4s] %-16s %-10s %-20s %s\n", kind, proj, cand.Confidence, meta, summary)
		}
		return nil

	case "run":
		var flagArgs, trailingCmd []string
		for i, a := range args[1:] {
			if a == "--" {
				flagArgs = args[1 : 1+i]
				trailingCmd = args[1+i+1:]
				break
			}
		}
		if trailingCmd == nil {
			flagArgs = args[1:]
		}

		fs := flag.NewFlagSet("import run", flag.ContinueOnError)
		sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
		cfgDir := fs.String("config-dir", config.ConfigDir(), "config directory")
		allLive := fs.Bool("all-live", false, "import all live external Claude sessions")
		pid := fs.Int("pid", 0, "live external PID to migrate")
		sessionID := fs.String("session", "", "Claude session UUID to import/resume")
		project := fs.String("project", "", "target project ID (auto-detected/created if empty)")
		mode := fs.String("mode", "", "handoff mode for live sessions: banner, close, or copy")
		label := fs.String("label", "", "display label for imported session")
		rows := fs.Int("rows", 24, "PTY rows")
		cols := fs.Int("cols", 80, "PTY cols")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(flagArgs); err != nil {
			return err
		}

		c, err := daemon.EnsureDaemon(*sock, *cfgDir)
		if err != nil {
			return err
		}
		defer func() { _ = c.Close() }()

		if *allLive {
			cands, err := c.SessionDiscover(true, "")
			if err != nil {
				return err
			}
			var results []protocol.Response
			for _, cand := range cands {
				resp, ierr := c.SessionImport(protocol.Request{
					AdoptPID:  cand.PID,
					AdoptTTY:  cand.TTY,
					ResumeID:  cand.SessionID,
					RootDir:   cand.CWD,
					ProjectID: *project,
					AdoptMode: *mode,
					Label:     *label,
					Command:   trailingCmd,
					Rows:      *rows,
					Cols:      *cols,
				})
				if ierr != nil {
					return ierr
				}
				results = append(results, resp)
			}
			if *asJSON {
				return printJSON(results)
			}
			fmt.Printf("imported %d live session(s)\n", len(results))
			return nil
		}

		if *pid == 0 && *sessionID == "" {
			return errors.New("specify --pid, --session, or --all-live")
		}
		resp, err := c.SessionImport(protocol.Request{
			AdoptPID:  *pid,
			ResumeID:  *sessionID,
			ProjectID: *project,
			AdoptMode: *mode,
			Label:     *label,
			Command:   trailingCmd,
			Rows:      *rows,
			Cols:      *cols,
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(resp)
		}
		if resp.Session != nil {
			fmt.Printf("imported %s into project %s (resume=%s)\n", resp.Session.ID, resp.Session.ProjectID, resp.Session.ClaudeSessionID)
		}
		return nil

	default:
		return fmt.Errorf("unknown import subcommand %q (want ls or run)", args[0])
	}
}

func cmdSetup(args []string) error {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return errors.New("cannot resolve user home directory")
	}
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	binDir := fs.String("bin-dir", filepath.Join(home, ".local", "bin"), "directory to install muster binary")
	srcBin := fs.String("bin", "", "source muster binary path (defaults to current executable)")
	sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
	uninstall := fs.Bool("uninstall", false, "remove installed binary, /muster skill, and global hooks")
	if err := fs.Parse(args); err != nil {
		return err
	}

	targetBin := filepath.Join(*binDir, "muster")
	skillDir := filepath.Join(home, ".claude", "skills", "muster")
	settingsPath := filepath.Join(home, ".claude", "settings.json")

	if *uninstall {
		_ = os.RemoveAll(skillDir)
		if err := organizer.UninstallHooks(settingsPath); err != nil {
			return err
		}
		if err := os.Remove(targetBin); err != nil && !os.IsNotExist(err) {
			return err
		}
		fmt.Printf("uninstalled muster from %s, %s, and %s\n", targetBin, skillDir, settingsPath)
		return nil
	}

	source := *srcBin
	if source == "" {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("resolve executable: %w", err)
		}
		source = exe
	}

	if err := os.MkdirAll(*binDir, 0o755); err != nil {
		return err
	}
	absSrc, _ := filepath.Abs(source)
	absDst, _ := filepath.Abs(targetBin)
	if absSrc != absDst {
		if err := copyBinaryAtomic(source, targetBin); err != nil {
			return fmt.Errorf("install binary to %s: %w", targetBin, err)
		}
	}

	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		return err
	}
	skillContent := fmt.Sprintf(`---
name: muster
description: Open muster session multiplexer, search active & past Claude sessions, import/migrate this session into muster, or manage teammates and .claude tools/skills.
allowed-tools: Bash
---

# /muster — Session Multiplexer & Importer

Use the `+"`%s`"+` CLI to inspect, search, and migrate Claude Code sessions into **muster**:

1. **Search all active & past sessions**:
   `+"`%s import ls --json`"+` (or `+"`--query <term>`"+` / `+"`--live-only`"+`)
2. **Import / move a live session into muster** (notifies old tab with "I've moved to muster", or closes tab with `+"`--mode close`"+`):
   `+"`%s import run --pid <PID> --mode banner`"+`
   To import the current session you are running in, first tell the user the exact command to run in another tab or `+"`muster`"+` TUI (`+"`Ctrl-B /`"+` or `+"`Ctrl-B i`"+`) so the transition stays clean.
3. **Inspect live muster sessions & signals** (`+"`working`"+`/`+"`blocked`"+`/`+"`done`"+`):
   `+"`%s ls --json`"+`
4. **Create a specialized teammate**:
   `+"`%s teammate create --name <name> --scope project --project-dir <dir> --model sonnet`"+`
5. **Rename or move a live session between project sections**:
   `+"`%s rename <id> --label <name> --project <project>`"+` (alias `+"`mv`"+`)
6. **Open the interactive TUI** (from an interactive terminal):
   `+"`%s`"+`
`, targetBin, targetBin, targetBin, targetBin, targetBin, targetBin, targetBin)
	skillFile := filepath.Join(skillDir, "SKILL.md")
	if err := writeFileAtomic(skillFile, []byte(skillContent), 0o644); err != nil {
		return err
	}

	if err := organizer.InstallHooks(settingsPath, targetBin); err != nil {
		return err
	}

	fmt.Printf("Installed muster binary: %s\n", targetBin)
	fmt.Printf("Installed /muster skill: %s\n", skillFile)
	fmt.Printf("Installed global hooks:  %s\n", settingsPath)
	stopped, active, _ := daemon.StopSocket(*sock, true)
	if stopped {
		fmt.Println("Stopped idle muster daemon (next run uses updated binary)")
	} else if active > 0 {
		if c, derr := daemon.Dial(*sock); derr == nil {
			ver, perr := c.PingVersion()
			_ = c.Close()
			if perr == nil && ver < protocol.ProtocolVersion {
				fmt.Printf("Note: older muster daemon is running with %d active session(s); run 'muster daemon restart' when ready\n", active)
			}
		}
	}
	if !pathContains(*binDir) {
		fmt.Printf("Note: add %s to your PATH (e.g. export PATH=%q:$PATH)\n", *binDir, *binDir)
	}
	return nil
}

func copyBinaryAtomic(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return writeFileAtomic(dst, data, 0o755)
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

func pathContains(dir string) bool {
	clean := filepath.Clean(dir)
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.Clean(p) == clean {
			return true
		}
	}
	return false
}

func cmdRenderPreview(args []string) error {
	fs := flag.NewFlagSet("render-preview", flag.ContinueOnError)
	sock := fs.String("socket", config.SocketPath(), "daemon Unix socket path")
	cfgDir := fs.String("config-dir", config.ConfigDir(), "config directory")
	width := fs.Int("width", 120, "preview columns")
	height := fs.Int("height", 36, "preview rows")
	ansi := fs.Bool("ansi", false, "emit ANSI color escapes")
	theme := fs.String("theme", "", "override color theme (obsidian|amber|nord|paper)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := daemon.EnsureDaemon(*sock, *cfgDir)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()

	home, _ := os.UserHomeDir()
	app := tui.NewApp(&tui.DaemonBackend{Client: c}, home, *cfgDir)
	if err := app.RefreshState(); err != nil {
		return err
	}
	if *theme != "" {
		app.SetThemeName(*theme)
	}
	fmt.Println(app.RenderToString(*width, *height, *ansi))
	return nil
}

func resolveSettingsPath(home, projDir, scope string) (string, error) {
	switch scope {
	case "global":
		if home == "" {
			return "", errors.New("cannot resolve user home directory")
		}
		return filepath.Join(home, ".claude", "settings.json"), nil
	case "project":
		if projDir == "" {
			return "", errors.New("--project-dir required for project scope")
		}
		return filepath.Join(projDir, ".claude", "settings.json"), nil
	default:
		return "", fmt.Errorf("invalid scope %q (want global or project)", scope)
	}
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	var out []string
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
