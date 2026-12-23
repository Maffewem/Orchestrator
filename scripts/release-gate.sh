#!/usr/bin/env bash
# Release gate: proves a candidate build (the working tree) is safe to promote to Stable.
# It runs real server and agent binaries against the real Docker engine of this machine:
#
#   1. install the Stable build (BASE_REF, default origin/main) and deploy an app
#   2. upgrade the server, then the agent, to the candidate on the same data
#   3. run orchestrator-livetest against the candidate
#   4. go back to Stable on the database the candidate has used
#
# Needs Go, Docker, curl, jq and free ports 8099 and 18080-18099. Run it on a disposable
# machine (CI runner or test VM): it creates containers there.
set -euo pipefail

BASE_REF=${BASE_REF:-origin/main}
# Checks that need no outside account. Extend with LIVETEST_* variables and RUN.
RUN=${RUN:-'^(core|lifecycle|streams)/|^backup/(container|server)$|^env/encryption$'}
PORT=${PORT:-8099}

root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
export ORCH_ADMIN_TOKEN=release-gate-$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
url=http://127.0.0.1:$PORT
server_pid= agent_pid=

stop() { # stop PID
	[ -n "$1" ] && kill "$1" 2>/dev/null && wait "$1" 2>/dev/null || true
}

finish() {
	status=$?
	set +e
	if [ $status -ne 0 ]; then
		echo "--- server log"; tail -n 40 "$work/server.log" 2>/dev/null || true
		echo "--- agent log"; tail -n 40 "$work/agent.log" 2>/dev/null || true
		echo "--- containers"; docker ps -a
	fi
	stop "$agent_pid"; stop "$server_pid"
	# The agent is stopped first, so a check's last cleanup may still be waiting for it.
	docker ps -aq --filter name='^/(gate-app|livetest-)' | xargs -r docker rm -f >/dev/null 2>&1
	git -C "$root" worktree remove --force "$work/base" 2>/dev/null || true
	rm -rf "$work"
}
trap finish EXIT

api() { # api METHOD PATH [JSON]
	curl -fsS -X "$1" -H "Authorization: Bearer $ORCH_ADMIN_TOKEN" ${3:+-H 'Content-Type: application/json' -d "$3"} "$url$2"
}

deployments_succeeded() { # deployments_succeeded COUNT
	api GET "/api/projects/$project/deployments" | jq -e --argjson n "$1" '[.[] | select(.status == "succeeded")] | length == $n'
}

wait_for() { # wait_for DESCRIPTION COMMAND...
	local what=$1; shift
	for _ in $(seq 60); do
		if "$@" >/dev/null 2>&1; then return 0; fi
		sleep 2
	done
	echo "FAIL: timed out waiting for $what"
	return 1
}

build() { # build SOURCE_DIR OUTPUT_DIR
	(cd "$1" && CGO_ENABLED=0 go build -ldflags "-X main.version=$3 -X github.com/Maffewem/Orchestrator/internal/agent.Version=$3" -o "$2/" ./cmd/orchestrator-server ./cmd/orchestrator-agent)
}

start_server() { # start_server BUILD
	stop "$server_pid"
	"$work/$1-bin/orchestrator-server" -addr ":$PORT" -db "$work/data/orchestrator.db" >>"$work/server.log" 2>&1 &
	server_pid=$!
	wait_for "the $1 server" curl -fsS "$url/api/health"
}

start_agent() { # start_agent BUILD [JOIN_TOKEN]
	stop "$agent_pid"
	"$work/$1-bin/orchestrator-agent" -server "$url" -name gate-device -state "$work/data/agent.json" ${2:+-join-token "$2"} >>"$work/agent.log" 2>&1 &
	agent_pid=$!
}

# The device must report in with the given agent version, not just look online from before.
device_runs() {
	api GET /api/devices | jq -e --arg v "$1" '.[] | select(.name == "gate-device" and .status == "online" and .host.agent_version == $v)'
}

app_ok() {
	curl -fsS http://127.0.0.1:18099/ | grep -q nginx &&
		api GET /api/projects | jq -e '.[] | select(.name == "gate-app")'
}

mkdir -p "$work/data"
git -C "$root" worktree add --quiet --detach "$work/base" "$BASE_REF"
echo "== building Stable ($BASE_REF) and the candidate"
build "$work/base" "$work/stable-bin" gate-stable
build "$root" "$work/candidate-bin" gate-candidate
docker pull -q nginx:alpine

echo "== 1. Stable install with one app"
start_server stable
start_agent stable "$(api GET /api/settings | jq -r .join_token)"
wait_for "the Stable agent" device_runs gate-stable
device=$(api GET /api/devices | jq -r '.[] | select(.name == "gate-device") | .id')
project=$(api POST /api/projects "$(jq -n --arg d "$device" '{name:"gate-app",device_id:$d,source:{type:"image",image:"nginx:alpine"},runtime:{ports:["18099:80"],env:[],restart:"unless-stopped"}}')" | jq -r .id)
api POST "/api/projects/$project/deployments" >/dev/null
# A page that answers is not enough: the agent may still be verifying, and restarting it then
# would abort the deployment.
wait_for "the deployment on Stable" deployments_succeeded 1
wait_for "the app on Stable" app_ok

echo "== 2. upgrade the server, then the agent"
start_server candidate
wait_for "the Stable agent on the candidate server" device_runs gate-stable
wait_for "the app after the server upgrade" app_ok
start_agent candidate
wait_for "the candidate agent" device_runs gate-candidate
wait_for "the app after the agent upgrade" app_ok

echo "== 3. live checks on the candidate"
(cd "$root" && go build -o "$work/livetest" ./cmd/orchestrator-livetest)
ORCH_URL=$url LIVETEST_DEVICE=gate-device LIVETEST_DB_PATH="$work/data/orchestrator.db" "$work/livetest" -yes -run "$RUN"

echo "== 4. back to Stable on the same data"
start_server stable
start_agent stable
wait_for "the Stable agent after going back" device_runs gate-stable
wait_for "the app after going back" app_ok
api POST "/api/projects/$project/deployments" >/dev/null
wait_for "a redeploy on Stable" deployments_succeeded 2
wait_for "the app after the redeploy" app_ok

echo "== release gate passed"
