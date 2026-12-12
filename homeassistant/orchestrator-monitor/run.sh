#!/bin/sh
# Downloads the agent from your Orchestrator server (checking the checksum the server publishes)
# and runs it in monitor-only mode: it reports health and hardware and never touches Docker.
set -eu
OPT=/data/options.json
SERVER=$(jq -r '.server // ""' "$OPT" | sed 's#/*$##')
TOKEN=$(jq -r '.join_token // ""' "$OPT")
[ -n "$SERVER" ] || { echo "Set the server address in the add-on configuration (for example http://192.168.0.184:8080)." >&2; exit 1; }
case "$(uname -m)" in
  x86_64) ARCH=amd64 ;; aarch64) ARCH=arm64 ;; armv7l) ARCH=armv7 ;;
  *) echo "unsupported architecture $(uname -m)" >&2; exit 1 ;;
esac
BIN=/data/orchestrator-agent
echo "Downloading the agent ($ARCH) from $SERVER"
curl -fsSL "$SERVER/downloads/orchestrator-agent-linux-$ARCH" -o "$BIN.new"
# The install script served by the server carries the published checksums; use them when present.
WANT=$(curl -fsSL "$SERVER/install.sh" 2>/dev/null | awk '/^SUMS="/ {f=1} f {print} f && /"$/ {exit}' | sed 's/^SUMS="//; s/"$//')
[ -n "$WANT" ] || echo "warning: the server published no checksums, so the download could not be verified" >&2
if [ -n "$WANT" ]; then
  WANT=$(printf '%s\n' "$WANT" | awk -v f="orchestrator-agent-linux-$ARCH" '$2 == f { print $1 }')
  if [ -n "$WANT" ] && [ "$(sha256sum "$BIN.new" | awk '{print $1}')" != "$WANT" ]; then
    rm -f "$BIN.new"; echo "the downloaded agent does not match the server's checksum; refusing to run it" >&2; exit 1
  fi
fi
chmod +x "$BIN.new"; mv "$BIN.new" "$BIN"
export ORCH_SERVER="$SERVER" ORCH_JOIN_TOKEN="$TOKEN"
export ORCH_NAME="$(jq -r '.name // ""' "$OPT")" ORCH_LABELS="$(jq -r '.labels // ""' "$OPT")"
export ORCH_STATE=/data/state.json ORCH_MONITOR_ONLY=1 ORCH_HOST_HARDWARE=1
exec "$BIN"
