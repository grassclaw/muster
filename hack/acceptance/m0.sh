#!/usr/bin/env bash
# muster M0 end-to-end acceptance gate.
# Proves: build -> daemon -> project sections -> organizer (.claude sync + secret redaction + hooks)
# -> teammate creation -> live PTY spawn -> hook-driven status FSM -> send/capture -> TUI render-preview -> clean shutdown.
set -euo pipefail

cd "$(dirname "$0")/../.."
REPO_ROOT="$(pwd)"

PASS=0
FAIL=0
REACHED_END=0
DAEMON_PID=""

ladder() {
	if [ "$1" = "ok" ]; then
		echo "PASS  $2"
		PASS=$((PASS + 1))
	else
		echo "FAIL  $2"
		FAIL=$((FAIL + 1))
	fi
}

TMP_DIR="$(mktemp -d)"
SOCK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/ms.XXXXXX")"

cleanup() {
	rc=$?
	if [ -n "$DAEMON_PID" ]; then
		"$TMP_DIR/muster" daemon stop --socket "$MUSTER_SOCKET" >/dev/null 2>&1 || true
		kill "$DAEMON_PID" >/dev/null 2>&1 || true
		wait "$DAEMON_PID" >/dev/null 2>&1 || true
	fi
	rm -rf "$TMP_DIR" "$SOCK_DIR"
	if [ "$REACHED_END" -ne 1 ] || [ "$rc" -ne 0 ]; then
		echo "FAIL: m0.sh aborted unexpectedly (rc=$rc)" >&2
		exit 1
	fi
}
trap cleanup EXIT

export HOME="$TMP_DIR/home"
export MUSTER_CONFIG_DIR="$TMP_DIR/config"
export MUSTER_SOCKET="$SOCK_DIR/m.sock"
ALPHA_DIR="$TMP_DIR/projects/alpha"
BETA_DIR="$TMP_DIR/projects/beta"

mkdir -p "$HOME/.claude/skills/code-review" "$ALPHA_DIR/.claude/skills/api-lint" "$BETA_DIR"

cat > "$HOME/.claude/skills/code-review/SKILL.md" <<'EOF'
---
name: code-review
description: Global code review checklist
---

Check correctness and tests.
EOF

cat > "$ALPHA_DIR/.claude/skills/api-lint/SKILL.md" <<'EOF'
---
name: api-lint
description: Project API lint rules
---

Verify endpoint contracts.
EOF

cat > "$ALPHA_DIR/.mcp.json" <<'EOF'
{
  "mcpServers": {
    "github": {
      "command": "npx",
      "args": ["-y", "server-github"],
      "env": {
        "API_TOKEN": "m0-secret-should-redact"
      }
    }
  }
}
EOF

cat > "$HOME/.claude/settings.json" <<'EOF'
{
  "permissions": {
    "allow": ["Read"]
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "/usr/bin/true user-existing-hook"
          }
        ]
      }
    ]
  }
}
EOF

echo "==> Building muster binary"
/usr/local/go/bin/go build -o "$TMP_DIR/muster" ./cmd/muster
MUSTER="$TMP_DIR/muster"
ladder ok "m0.1  build muster binary"

"$MUSTER" daemon --socket "$MUSTER_SOCKET" --config-dir "$MUSTER_CONFIG_DIR" &
DAEMON_PID=$!

ready=0
for _ in $(seq 1 80); do
	if "$MUSTER" ls --socket "$MUSTER_SOCKET" --config-dir "$MUSTER_CONFIG_DIR" --json >/dev/null 2>&1; then
		ready=1
		break
	fi
	sleep 0.05
done
if [ "$ready" -eq 1 ]; then
	ladder ok "m0.2  daemon boots and answers ls --json"
else
	ladder no "m0.2  daemon boots and answers ls --json"
fi

"$MUSTER" project add alpha --dir "$ALPHA_DIR" --harness claude --socket "$MUSTER_SOCKET" --config-dir "$MUSTER_CONFIG_DIR" >/dev/null
"$MUSTER" project add beta --dir "$BETA_DIR" --harness codex --socket "$MUSTER_SOCKET" --config-dir "$MUSTER_CONFIG_DIR" >/dev/null
proj_json="$("$MUSTER" project ls --socket "$MUSTER_SOCKET" --config-dir "$MUSTER_CONFIG_DIR" --json)"
if echo "$proj_json" | grep -q '"alpha"' && echo "$proj_json" | grep -q '"beta"'; then
	ladder ok "m0.3  project sections alpha and beta added"
else
	ladder no "m0.3  project sections alpha and beta added"
fi

org_json="$("$MUSTER" organize ls --project-dir "$ALPHA_DIR" --json)"
if echo "$org_json" | grep -q '"api-lint"' && echo "$org_json" | grep -q '"github"' && ! echo "$org_json" | grep -q 'm0-secret-should-redact'; then
	ladder ok "m0.4  organizer discovers skills + MCP and redacts secrets"
else
	ladder no "m0.4  organizer discovers skills + MCP and redacts secrets"
fi

"$MUSTER" organize toggle-skill --name api-lint --scope project --project-dir "$ALPHA_DIR" >/dev/null
if [ -f "$ALPHA_DIR/.claude/skills-disabled/api-lint/SKILL.md" ]; then
	"$MUSTER" organize toggle-skill --name api-lint --scope project --project-dir "$ALPHA_DIR" >/dev/null
	if [ -f "$ALPHA_DIR/.claude/skills/api-lint/SKILL.md" ]; then
		ladder ok "m0.5  organizer toggles skill skills <-> skills-disabled cleanly"
	else
		ladder no "m0.5  organizer toggles skill back to skills/"
	fi
else
	ladder no "m0.5  organizer moves skill to skills-disabled/"
fi

"$MUSTER" organize install-hooks --scope global --bin "$MUSTER" >/dev/null
"$MUSTER" organize install-hooks --scope global --bin "$MUSTER" >/dev/null
pre_count=$(grep -c "hook PreToolUse" "$HOME/.claude/settings.json" || true)
if [ "$pre_count" -eq 1 ] && grep -q "user-existing-hook" "$HOME/.claude/settings.json" && grep -q '"permissions"' "$HOME/.claude/settings.json"; then
	ladder ok "m0.6  install-hooks is idempotent and preserves existing user settings/hooks"
else
	ladder no "m0.6  install-hooks idempotency/preservation check failed"
fi

"$MUSTER" teammate create --name reviewer --scope project --project-dir "$ALPHA_DIR" --harness claude --model sonnet --description "Code review specialist" --skills api-lint >/dev/null
if [ -f "$ALPHA_DIR/.claude/agents/reviewer.md" ] && "$MUSTER" teammate ls --project-dir "$ALPHA_DIR" --json | grep -q '"reviewer"'; then
	ladder ok "m0.7  teammate created in .claude/agents/reviewer.md and discovered"
else
	ladder no "m0.7  teammate creation/discovery failed"
fi

cat > "$TMP_DIR/harness-sim.sh" <<EOF
#!/bin/sh
printf '\033]2;sim-claude\007\033[36mStarting tool...\033[0m\n'
printf '{"tool_name":"Bash"}\n' | "$MUSTER" hook PreToolUse
sleep 0.2
printf 'Allow Bash? '
printf '{"tool_name":"Bash"}\n' | "$MUSTER" hook PermissionRequest
read ans
printf '{"stop_hook_active":false}\n' | "$MUSTER" hook Stop
printf 'APPROVED_OK:%s\n' "\$ans"
sleep 5
EOF
chmod +x "$TMP_DIR/harness-sim.sh"

sess_id="$("$MUSTER" spawn --project alpha --teammate reviewer --label review-pr --socket "$MUSTER_SOCKET" --config-dir "$MUSTER_CONFIG_DIR" -- "$TMP_DIR/harness-sim.sh")"

wait_status() {
	target="$1"
	for _ in $(seq 1 80); do
		out="$("$MUSTER" ls --socket "$MUSTER_SOCKET" --config-dir "$MUSTER_CONFIG_DIR" --json)"
		if echo "$out" | grep -q "\"status\": \"$target\""; then
			return 0
		fi
		sleep 0.05
	done
	return 1
}

if wait_status "blocked"; then
	ladder ok "m0.8  live PTY session reached hook-driven blocked status"
else
	ladder no "m0.8  live PTY session did not reach blocked status"
fi

preview="$("$MUSTER" render-preview --width 115 --height 32 --socket "$MUSTER_SOCKET" --config-dir "$MUSTER_CONFIG_DIR")"
if echo "$preview" | grep -q "alpha (1)" && echo "$preview" | grep -q "beta (0)" && echo "$preview" | grep -q "review-pr" && echo "$preview" | grep -q "TEAMMATES (1)" && echo "$preview" | grep -q "ORGANIZER \[o\]" && echo "$preview" | grep -q "Allow Bash?"; then
	ladder ok "m0.9  render-preview displays project sections, teammates, organizer, and live PTY"
else
	echo "$preview" >&2
	ladder no "m0.9  render-preview missing expected UI elements"
fi

"$MUSTER" send "$sess_id" --socket "$MUSTER_SOCKET" --enter "yes"
if wait_status "done"; then
	cap="$("$MUSTER" capture "$sess_id" --socket "$MUSTER_SOCKET")"
	if echo "$cap" | grep -q "APPROVED_OK:yes"; then
		ladder ok "m0.10 send -> hook Stop -> done -> capture APPROVED_OK:yes"
	else
		echo "$cap" >&2
		ladder no "m0.10 capture missing APPROVED_OK:yes"
	fi
else
	ladder no "m0.10 session did not transition to done after input + Stop hook"
fi

"$MUSTER" kill "$sess_id" --socket "$MUSTER_SOCKET"

# m0.12: Capture & import a real external PTY tab (banner + close) and verify setup (/muster skill)
GAMMA_DIR="$TMP_DIR/projects/gamma-migrate"
mkdir -p "$GAMMA_DIR" "$HOME/.claude/projects/gamma-migrate"
cat > "$HOME/.claude/projects/gamma-migrate/uuid-ext-99.jsonl" <<EOF
{"type":"user","cwd":"$GAMMA_DIR","gitBranch":"feat/oauth-migrate","sessionId":"uuid-ext-99","message":{"role":"user","content":"Migrate oauth-migrate flow"}}
EOF

cat > "$TMP_DIR/ext-claude.sh" <<EOF
#!/bin/sh
printf '{"session_id":"uuid-ext-99","cwd":"%s"}\n' "$GAMMA_DIR" | "$MUSTER" hook SessionStart
echo "\$\$" > "$TMP_DIR/ext.pid"
trap 'exit 0' INT TERM
sleep 30 &
wait \$!
EOF
chmod +x "$TMP_DIR/ext-claude.sh"

python3 - "$TMP_DIR/ext-claude.sh" "$TMP_DIR/ext-pty.log" "$TMP_DIR/ext-pty.rc" <<'PY' &
import os, pty, subprocess, sys
script, log_path, rc_path = sys.argv[1], sys.argv[2], sys.argv[3]
m, s = pty.openpty()
proc = subprocess.Popen(
    ["/bin/sh", "-c", f'"{script}"; read dummy'],
    stdin=s, stdout=s, stderr=s, start_new_session=True,
)
os.close(s)
buf = bytearray()
while True:
    try:
        chunk = os.read(m, 4096)
        if not chunk:
            break
        buf.extend(chunk)
    except OSError:
        break
rc = proc.wait()
os.close(m)
with open(log_path, "wb") as f:
    f.write(buf)
with open(rc_path, "w") as f:
    f.write(str(rc))
PY
EXT_WRAPPER_PID=$!

ext_pid=""
for _ in $(seq 1 80); do
	if [ -s "$TMP_DIR/ext.pid" ]; then
		ext_pid="$(tr -d ' \n\r' < "$TMP_DIR/ext.pid")"
		break
	fi
	sleep 0.05
done

if [ -n "$ext_pid" ] && "$MUSTER" import ls --live-only --query "oauth-migrate" --socket "$MUSTER_SOCKET" --config-dir "$MUSTER_CONFIG_DIR" --json | grep -q '"uuid-ext-99"'; then
	im_json="$("$MUSTER" import run --pid "$ext_pid" --mode close --socket "$MUSTER_SOCKET" --config-dir "$MUSTER_CONFIG_DIR" --json -- /bin/sh -c 'echo RESUMED_SESSION_OK; sleep 5')"
	wait "$EXT_WRAPPER_PID" >/dev/null 2>&1 || true
	if echo "$im_json" | grep -q '"tab_closed": true' && grep -q "I've moved to muster" "$TMP_DIR/ext-pty.log"; then
		res_id="$(echo "$im_json" | python3 -c 'import json,sys; print(json.load(sys.stdin)["session"]["id"])')"
		ls_json="$("$MUSTER" ls --socket "$MUSTER_SOCKET" --config-dir "$MUSTER_CONFIG_DIR" --json)"
		cap_res="$("$MUSTER" capture "$res_id" --socket "$MUSTER_SOCKET")"
		if echo "$ls_json" | grep -q '"uuid-ext-99"' && echo "$ls_json" | grep -q '"gamma-migrate"' && echo "$cap_res" | grep -q "RESUMED_SESSION_OK"; then
			"$MUSTER" setup --bin-dir "$TMP_DIR/bin" --bin "$MUSTER" >/dev/null
			if [ -x "$TMP_DIR/bin/muster" ] && [ -f "$HOME/.claude/skills/muster/SKILL.md" ]; then
				ladder ok "m0.12 capture/import live PTY tab (banner + close + resume + setup)"
			else
				ladder no "m0.12 setup did not install binary and /muster skill"
			fi
		else
			echo "$ls_json" >&2
			echo "$cap_res" >&2
			ladder no "m0.12 resumed session missing from muster ls/capture"
		fi
		"$MUSTER" kill "$res_id" --socket "$MUSTER_SOCKET" >/dev/null 2>&1 || true
	else
		echo "$im_json" >&2
		cat "$TMP_DIR/ext-pty.log" >&2 || true
		ladder no "m0.12 import did not emit moved banner or close external tab"
	fi
else
	kill "$EXT_WRAPPER_PID" >/dev/null 2>&1 || true
	ladder no "m0.12 failed to discover live external session"
fi

"$MUSTER" daemon stop --socket "$MUSTER_SOCKET"
wait "$DAEMON_PID" >/dev/null 2>&1 || true
DAEMON_PID=""

if [ ! -e "$MUSTER_SOCKET" ]; then
	ladder ok "m0.11 session kill and daemon shutdown removed socket cleanly"
else
	ladder no "m0.11 socket still exists after daemon stop"
fi

echo "----------------------------------------"
echo "M0: $PASS passed, $FAIL failed"
REACHED_END=1
[ "$FAIL" -eq 0 ] || exit 1
echo "================ M0 GREEN ================"
