#!/bin/bash
# Keeps a tmux session named "claude" running, so the dashboard terminal and the claude process
# outlive any one browser tab. Runs as the workspace user.
set -u
cd "$HOME/workspace"

# With the host's Docker socket mounted, join the group that owns it. A tmux server started
# through sg carries that group into every window it opens.
START=(tmux new-session -d -s claude -c "$HOME/workspace" "ws-claude run")
if [ -S /var/run/docker.sock ]; then
  if sudo /usr/local/bin/ws-docker-group; then
    START=(sg dockersock -c "tmux new-session -d -s claude -c '$HOME/workspace' 'ws-claude run'")
  fi
fi

# Use the newest Claude Code (updating it first unless that is switched off) and keep it current.
ws-claude start || true
ws-claude loop &

# Optional key-only SSH into the same tmux session; does nothing unless an administrator turned it on.
ws-sshd &

# Describe the setup once, for people and for Claude, without overwriting edits.
if [ ! -f "$HOME/workspace/CLAUDE.md" ] && [ -n "${ORCH_URL:-}" ]; then
  cat > "$HOME/workspace/CLAUDE.md" <<EOF
# Orchestrator workspace

You are running in an Orchestrator AI workspace ("${ORCH_WORKSPACE:-workspace}"). Use the \`orch\` command to
manage workers: \`orch self\` shows what you may do, \`orch projects\`, \`orch create\`, \`orch env\`, \`orch deploy\`,
\`orch request-approval\`. You can only touch projects you created. Host mounts, privileged mode and host
networking need an administrator's approval. Docker: ${DOCKER_HOST:-no Docker access is configured}.
EOF
fi

while true; do
  tmux has-session -t claude 2>/dev/null || "${START[@]}"
  sleep 5
done
