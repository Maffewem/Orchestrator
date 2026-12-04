#!/bin/bash
# ws-claude: keeps Claude Code current and running inside the workspace.
#   start  before the session: prefer the newest install, optionally update, report
#   loop   in the background: report every minute and carry out requests from the dashboard
#   run    the command of the tmux session: runs claude, optionally relaunching it when it exits
#
# Updates are installed with npm into the .claude volume ($CLAUDE_CONFIG_DIR/cli), which comes first on
# PATH, so they survive a redeploy and never need root. The copy baked into the image is the fallback.
# A running session is never touched: a new version is used the next time claude starts.
set -u
CONF="${CLAUDE_CONFIG_DIR:-$HOME/.claude}"
CLI="$CONF/cli"
STATE="$CONF/ws-state"
PKG=@anthropic-ai/claude-code
BAKED=/usr/local/bin/claude
export NPM_CONFIG_PREFIX="$CLI"
mkdir -p "$STATE"

ver() { "$1" --version 2>/dev/null | awk 'NR==1{print $1}'; }
installed() { ver "$(command -v claude)"; }
newest() { printf '%s\n' "$@" | grep -v '^$' | sort -V | tail -1; }
put() { printf '%s' "$2" > "$STATE/$1"; }
get() { cat "$STATE/$1" 2>/dev/null || true; }

# An image newer than the copy in the volume wins, so rebuilding the image never leaves Claude older.
prune_stale() {
  [ -x "$CLI/bin/claude" ] || return 0
  local v b; v=$(ver "$CLI/bin/claude"); b=$(ver "$BAKED")
  if [ -z "$v" ] || { [ -n "$b" ] && [ "$v" != "$b" ] && [ "$(newest "$v" "$b")" = "$b" ]; }; then rm -rf "$CLI"; fi
}

# The newest published version, looked up at most every 6 hours unless forced.
latest() {
  local f="$STATE/latest"
  if [ "${1:-}" != force ] && [ -s "$f" ] && [ -n "$(find "$f" -mmin -360 2>/dev/null)" ]; then cat "$f"; return; fi
  local v; v=$(timeout 30 npm view "$PKG" version 2>/dev/null | tail -1)
  if [ -n "$v" ]; then put latest "$v"; echo "$v"; else get latest; fi
}

do_update() {
  put state updating; put note ""
  push
  local l cur; l=$(latest force); cur=$(installed)
  if [ -z "$l" ]; then put note "could not look up the newest version"; put state failed
  elif [ "$l" = "$cur" ]; then put note "already the newest version"; put state idle
  elif timeout 600 npm install -g --no-audit --no-fund --loglevel=error "$PKG@$l" > "$STATE/update.log" 2>&1; then
    put note "installed $l; takes effect the next time Claude starts"; put state idle
  else
    put note "update failed: $(tail -n 1 "$STATE/update.log" | cut -c1-200)"; put state failed
  fi
}

# Report to the server; its reply carries the settings and at most one request.
push() {
  [ -n "${ORCH_URL:-}" ] && [ -n "${ORCH_API_KEY:-}" ] || return 1
  local body resp
  body=$(jq -n --arg v "$(installed)" --arg r "$(get running)" --arg l "$(get latest)" --arg s "$(get state)" --arg n "$(get note)" \
    '{version:$v, running:$r, latest:$l, state:($s|if .=="" then "idle" else . end), note:$n}')
  resp=$(curl -fsS --max-time 20 -X POST -H "Authorization: Bearer $ORCH_API_KEY" -H 'Content-Type: application/json' -d "$body" "$ORCH_URL/api/workspace/claude") || return 1
  put auto_update "$(jq -r 'if .auto_update then 1 else 0 end' <<<"$resp")"
  put auto_relaunch "$(jq -r 'if .auto_relaunch then 1 else 0 end' <<<"$resp")"
  put request "$(jq -r '.request // ""' <<<"$resp")"
}

cmd=${1:-}
case $cmd in
  start)
    prune_stale
    put state idle
    if push; then :; else put auto_update 1; fi   # offline: default to keeping up to date
    if [ "$(get auto_update)" != 0 ]; then do_update; fi
    put state "$([ "$(get state)" = failed ] && echo failed || echo idle)"
    push || true
    ;;
  loop)
    while true; do
      sleep 60
      if push; then
        req=$(get request); put request ""
        case $req in
          check) latest force >/dev/null; put note ""; put state idle ;;
          update) do_update ;;
          restart) tmux respawn-pane -k -t claude 2>/dev/null || true ;;
        esac
        [ -n "$req" ] && { push || true; }
        # The scheduled check also refreshes the "latest" figure shown in the dashboard.
        [ -z "$req" ] && latest >/dev/null
      fi
    done
    ;;
  run)
    quick=0
    while true; do
      put running "$(installed)"
      started=$(date +%s)
      # Resume the last conversation when there is one, otherwise start fresh.
      claude --continue || { [ $(( $(date +%s) - started )) -lt 5 ] && claude; }
      if [ $(( $(date +%s) - started )) -lt 10 ]; then quick=$((quick+1)); else quick=0; fi
      # Three exits in a row within seconds mean something is wrong: stop relaunching and leave a shell.
      if [ "$(get auto_relaunch)" = 1 ] && [ "$quick" -lt 3 ]; then
        stop=0
        echo; echo "Claude exited. Restarting with --continue in 3 seconds. Press Ctrl+C for a shell."
        trap 'stop=1' INT; sleep 3; trap - INT
        [ "$stop" = 0 ] && continue
      fi
      echo; echo "Claude is not running. Type 'claude --continue' to resume, or use Restart Claude in the dashboard."
      exec bash
    done
    ;;
  *) echo "usage: ws-claude start | loop | run" >&2; exit 2 ;;
esac
