#!/bin/bash
# Optional SSH into the workspace. Runs only when ORCH_SSH_KEYS (base64 of authorized public keys)
# is set, which the dashboard does when an administrator turns SSH on. sshd runs as the workspace
# user (never root) on port 2222, key-only, with no forwarding, and every login is forced into the
# shared tmux session "claude", the one the dashboard terminal uses. Logins appear in the container logs.
set -u
[ -n "${ORCH_SSH_KEYS:-}" ] || exit 0
D="$HOME/.claude/ssh"
mkdir -p "$D" && chmod 700 "$D"
# The host key lives in the .claude volume, so clients do not see a new key after every redeploy.
[ -f "$D/host_ed25519" ] || ssh-keygen -q -t ed25519 -N '' -f "$D/host_ed25519"
echo "$ORCH_SSH_KEYS" | base64 -d > "$D/authorized_keys" || exit 1
chmod 600 "$D/authorized_keys"
cat > "$D/sshd_config" <<EOF
Port 2222
HostKey $D/host_ed25519
PidFile $D/sshd.pid
AuthorizedKeysFile $D/authorized_keys
AllowUsers $(id -un)
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
PermitRootLogin no
PermitEmptyPasswords no
UsePAM no
AllowTcpForwarding no
AllowAgentForwarding no
X11Forwarding no
PermitTunnel no
PermitUserEnvironment no
MaxAuthTries 3
LoginGraceTime 20
LogLevel VERBOSE
ForceCommand tmux new-session -A -s claude -c $HOME/workspace
EOF
exec /usr/sbin/sshd -D -e -f "$D/sshd_config"
