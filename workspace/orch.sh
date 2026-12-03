#!/bin/bash
# orch: a thin command line for the Orchestrator API, using this workspace's own key.
# It can only see and change projects this workspace created.
set -euo pipefail
: "${ORCH_URL:?ORCH_URL is not set}" "${ORCH_API_KEY:?ORCH_API_KEY is not set}"
call() { # method path [json]
  local m=$1 p=$2 d=${3:-}
  if [ -n "$d" ]; then curl -fsS -X "$m" -H "Authorization: Bearer $ORCH_API_KEY" -H 'Content-Type: application/json' -d "$d" "$ORCH_URL$p"
  else curl -fsS -X "$m" -H "Authorization: Bearer $ORCH_API_KEY" "$ORCH_URL$p"; fi
}
fail() { echo "orch: $*" >&2; exit 1; }
cmd=${1:-help}; shift || true
case $cmd in
  self) call GET /api/workspace/self | jq . ;;
  projects) call GET /api/workspace/projects | jq -r '.[] | [.id, .name, (.source.image // .source.repo // "")] | @tsv' ;;
  create) # orch create NAME IMAGE [HOST_PORT:CONTAINER_PORT ...]
    name=${1:-}; image=${2:-}; [ -n "$name" ] && [ -n "$image" ] || fail "usage: orch create NAME IMAGE [HOST:CONTAINER ...]"; shift 2
    ports=$(printf '%s\n' "$@" | jq -R . | jq -s 'map(select(length>0))')
    call POST /api/workspace/projects "$(jq -n --arg n "$name" --arg i "$image" --argjson p "$ports" '{name:$n, source:{type:"image", image:$i}, runtime:{ports:$p, restart:"unless-stopped"}}')" | jq . ;;
  create-json) call POST /api/workspace/projects "$(cat)" | jq . ;; # a full project body on stdin
  env) # orch env PROJECT_ID [KEY=value ...] [-KEY]
    id=${1:-}; [ -n "$id" ] || fail "usage: orch env PROJECT_ID [KEY=value ...] [-KEY ...]"; shift
    if [ $# -eq 0 ]; then call GET "/api/projects/$id/env" | jq -r '.vars[] | "\(.name)=\(.value)"'; exit; fi
    set_=$(jq -n '{}'); unset_='[]'
    for a in "$@"; do case $a in -*) unset_=$(jq -c --arg k "${a#-}" '. + [$k]' <<<"$unset_") ;; *=*) set_=$(jq -c --arg k "${a%%=*}" --arg v "${a#*=}" '.[$k]=$v' <<<"$set_") ;; *) fail "bad argument $a" ;; esac; done
    call PUT "/api/projects/$id/env" "$(jq -n --argjson s "$set_" --argjson u "$unset_" '{set:$s, unset:$u}')" | jq . ;;
  deploy) id=${1:-}; [ -n "$id" ] || fail "usage: orch deploy PROJECT_ID"; call POST "/api/projects/$id/deployments" | jq . ;;
  deployment) id=${1:-}; [ -n "$id" ] || fail "usage: orch deployment DEPLOYMENT_ID"; call GET "/api/deployments/$id" | jq . ;;
  delete) id=${1:-}; [ -n "$id" ] || fail "usage: orch delete PROJECT_ID"; call DELETE "/api/projects/$id?remove_container=1" && echo deleted ;;
  request-approval) # a project body with host-level options on stdin
    call POST /api/workspace/approvals "$(jq -c '{kind:"project.create", payload:.}')" | jq . ;;
  approvals) call GET /api/workspace/approvals | jq -r '.[] | [.id, .status, .summary] | @tsv' ;;
  *) cat <<EOF
orch self | projects | create NAME IMAGE [HOST:CONTAINER ...] | create-json | env ID [KEY=v|-KEY ...]
     deploy ID | deployment ID | delete ID | request-approval | approvals
Reads ORCH_URL and ORCH_API_KEY (set for you). Only projects this workspace created are visible.
EOF
  ;;
esac
