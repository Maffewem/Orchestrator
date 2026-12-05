# AI workspaces (Beta)

An AI workspace is a worker that runs [Claude Code](https://docs.claude.com/en/docs/claude-code) in a tmux session on one of your devices. You open its terminal from the dashboard, ask Claude to build something, and it creates and deploys other workers through a limited Orchestrator API key, so routing, backups, logs and metrics work for what it makes.

It is **off by default** and self-contained: it can be switched off in Settings, or removed by reverting one pull request (see [Removing it](#removing-it)).

## Claude Code updates and restarts

Claude Code is installed in the image with npm, which a non-root user cannot update in place, so `ws-claude` (in the image) installs newer releases into the `<name>-claude` volume (`.claude/cli`), ahead of the image's copy on `PATH`. Claude's own in-process updater is switched off (`DISABLE_AUTOUPDATER=1`).

* **Keep Claude Code up to date** (per workspace, on by default): updates when the workspace starts, and with the server's update schedule (Settings, Updates) when one is set. Without a schedule it updates on start only.
* **Update Claude**, **Check for updates** and **Restart Claude** buttons on the workspace Overview. The page shows the installed version, the version the running session started with, and the latest release. An update never touches a running session; the page says when a restart is needed. **Restart Claude** ends the session and starts `claude --continue`, so the last conversation resumes.
* **Relaunch Claude when it exits** (off by default): after `/exit` the session restarts with `claude --continue` after a 3 second countdown; Ctrl+C during it leaves a shell. Three exits within seconds in a row stop the relaunching. Off, an exit leaves a shell where `claude --continue` resumes.
* The container reports to `POST /api/workspace/claude` every minute and collects settings and queued actions in the reply, so none of this needs a redeploy or a newer device agent. An image built before this change needs one redeploy first (re-pull the image) to gain it.
* An image newer than the volume copy wins, so rebuilding the image never leaves Claude older.

## Turning it on

Settings, then **AI workspaces (Beta)**, then the switch. Or set `ORCH_AI_WORKSPACE=1` on the server, which overrides the switch (`0` forces it off). While it is off, every `/api/ai-workspaces` and `/api/workspace` route answers 404, the sidebar entry is hidden, and workspace keys are refused.

A device needs a current agent (it reports the `workspace` capability) to host one; update older agents from the Updates page.

## What a workspace is

* A normal image worker named after the workspace, running `ghcr.io/<owner>/orchestrator-workspace:<channel>` (Node, the `claude` CLI, git, tmux, the Docker CLI, jq and an `orch` helper; amd64 and arm64). It appears under Workers and has the usual logs, metrics, restart and backup controls.
* Two named volumes, `<name>-workspace` (the work files) and `<name>-claude` (Claude's settings and sign-in), so a redeploy keeps everything.
* A tmux session called `claude` that the entrypoint keeps alive. The dashboard terminal is the existing administrator-only shell, and the image's `.bashrc` attaches it to that session, so closing the tab never stops Claude.
* Optionally a sidecar worker (`<name>-docker` or `<name>-dind`) on a private `orch-ws-<name>` bridge network, depending on the Docker access mode.

## Credentials

The create form takes either an Anthropic API key (`ANTHROPIC_API_KEY`) or a token from `claude setup-token` (`CLAUDE_CODE_OAUTH_TOKEN`, which uses your Claude subscription). It is stored like any other environment secret: encrypted at rest, never returned by the API, replaceable from Permissions. Interactive account sign-in inside the terminal also works and is kept in the `.claude` volume. Remote Control is not wired up (follow-up).

Your own environment variables (a GitHub token, proxy settings, …) are set under Environment variables on the workspace page (`GET`/`PUT /api/ai-workspaces/{id}/env`, administrators). They are encrypted at rest, exported into the terminal where Claude runs, and applied by restarting the workspace. The workspace key (`ORCH_*`), the Claude credential, `DOCKER_HOST`, `HOME`, `PATH`, `TERM`, `TMUX` and `CLAUDE_CONFIG_DIR` are reserved and refused.

## What the workspace can do: its own key

Creating a workspace mints an API key with the internal role `workspace`. It acts as an **operator at most, never admin**, and is further limited to **projects the workspace created**:

| Allowed | Notes |
| --- | --- |
| `GET /api/workspace/self`, `GET`/`POST /api/workspace/projects` | create projects on the workspace's own device only |
| `GET`/`PATCH`/`DELETE /api/projects/{id}`, `GET`/`POST …/deployments`, `GET`/`PUT …/env`, `GET …/metrics`, deployment get/retry/rollback | only for projects it created; it cannot move one to another device |
| `GET`/`POST /api/workspace/approvals` | ask an administrator to approve host-level options |

Everything else is refused, including projects the workspace did not create, devices, settings, keys and webhooks. New routes are closed to workspaces until added to `workspaceRoutes`. Host-level options (host folder mounts, host networking, privileged mode, dedicated addresses, Compose, reserved labels) stay administrator-only: a workspace asks with `POST /api/workspace/approvals` and an administrator approves or denies it under the workspace's **Approvals** tab. Cloudflare projects cannot be created by a workspace at all.

The key is delivered to the workspace as `ORCH_URL` and `ORCH_API_KEY`, and the `orch` command wraps it (`orch self`, `create`, `env`, `deploy`, `request-approval`, …).

## Docker access modes

| Mode | What it means |
| --- | --- |
| Orchestrator only (default) | No Docker access. |
| Docker socket proxy | A `tecnativa/docker-socket-proxy` sidecar mounts the host socket read-only and exposes list/inspect/logs only. Turning on **writes** lets it create containers, which can mount any host folder, so it is equivalent to root. The proxy filters by API area, not by who owns a container. |
| Sandboxed Docker-in-Docker | A privileged `docker:dind` sidecar with its own daemon. The workspace cannot see the host's containers; the sidecar itself is privileged. |
| Full Docker socket | The host socket is mounted into the workspace: root on the device. Needs an explicit confirmation (typed `root` in the dashboard, `confirm_root` in the API). |

CPU and memory limits apply to the workspace (and to the Docker-in-Docker sidecar). Mode, limits and credential can be changed later under **Permissions**, which redeploys the workspace.

## Clustering

An AI workspace is an ordinary worker, so it can use the [cluster](CLUSTER.md) features. Under the workspace's **Permissions** tab, **Clustering** sets:

* **Allowed devices.** Where the workspace may fail over to, and the placement rule for projects it creates: `POST /api/workspace/projects` accepts a `device_id` on the workspace's own device or any allowed device (it is refused elsewhere, as before). With the list empty nothing changes.
* **Fail over.** Applies a failover policy to the workspace and to every project it creates (new ones included). It only acts while failover is also switched on for the server on the Cluster page. The workspace is moved with the usual migration: the newest server backup of its two volumes is restored on the new device. Fail back is never applied to a workspace.
* **Fail over even with no backup.** Otherwise a workspace with no backup stays where it is. Starting empty means Claude's sign-in and files are gone.
* **Replicate projects.** Each project the workspace creates gets an independent copy on every other allowed device, as for any worker (see Replicas in the cluster docs). The workspace itself is never replicated.

After a move the server updates the workspace record and moves its Docker sidecar to the new device, and the entrypoint starts Claude with `claude --continue`, so the last conversation resumes when the `.claude` volume came back from a backup (a fresh start otherwise). The **Cluster** page lists every workspace with its device, limits, failover state and the CPU and memory reserved per device.

Limits, stated plainly: a running Claude session cannot migrate, so a failover restarts it; data written after the last backup is lost, so back workspaces up on a schedule; Docker socket, proxy and Docker-in-Docker access are per device, so containers started inside a sandbox stay behind; copies of projects are not synced and have no public route; the shared Cloudflare tunnel token across nodes is not built. All of this is untested live.

Removal: the clustering code is `internal/server/aiworkspace_cluster.go`, `web/src/pages/aiworkspace/ClusterCard.tsx` and a few hook lines (the `cluster` section of the workspace config, the placement check in `handleWorkspaceCreateProject`, `syncWorkspacePlacement` in the cluster sweep and the Cluster page section). Policies already written stay as ordinary per-worker cluster settings.

## Terminal shortcuts and SSH

**Browser terminal.** An **Open terminal** button sits in the workspace header and, for running workspaces, in the workspace list; `/ai-workspaces/<id>?tab=terminal` opens it directly. It is the administrator-only shell, attached to the `claude` tmux session.

**SSH (optional, off by default).** Under Permissions, **SSH** runs `sshd` inside the workspace image as the workspace user (not root) on container port 2222, published on a host port you choose. Key-only (public keys you paste; keys with options such as `command=` are refused), no password login, no port/agent/X11 forwarding, root login off. Every session is forced into `tmux new-session -A -s claude`, the same session as the dashboard terminal, so scp and remote commands do not work. The port is bound to `127.0.0.1` unless **Publish on the network** is chosen. The host key is kept in the `.claude` volume. Turning it on or off, and changing keys or port, restarts the workspace and is recorded in the audit trail; logins are written to the container's logs (`sshd -e`, `LogLevel VERBOSE`). Administrators only. An image built before this change needs a redeploy to gain `sshd`.

**Behind Cloudflare Zero Trust.** Browser terminal: put an Access application with your SSO policy on the dashboard hostname; Orchestrator's own administrator check still applies on top. SSH: keep it on localhost, add a tunnel public hostname with service `ssh://localhost:<port>` (use the device's address if the tunnel runs in a container), add an Access application for that hostname, and connect with `ProxyCommand cloudflared access ssh --hostname %h`. The card shows the `~/.ssh/config` snippet. Cloudflare-issued short-lived SSH certificates are not built (later option). Not tested live.

## Audit trail

Each workspace has an **Activity** tab. Everything done with the workspace's key is recorded as actor `workspace` (and the global Activity log names it `workspace:<name>`); changes by people, including opening the terminal and approving or denying requests, are recorded under their name. The trail keeps the latest 1000 entries per workspace.

## API additions

Added for this feature and available to everyone: `GET`/`PUT /api/projects/{id}/env` (set and remove single variables, comments preserved, optional `redeploy`), request and response schemas for the main project, deployment, environment and workspace routes in `/api/openapi.json`, and the per-container `cpus` and `privileged` runtime settings (`privileged` is administrator-only).

## Removing it

**Switch off (reversible):** Settings, AI workspaces, off (or `ORCH_AI_WORKSPACE=0`). Workspace keys stop working at once. Running workspace containers are left alone.

**Remove the feature:**

1. In the dashboard, delete each workspace (AI workspaces, open one, Delete). This removes its containers and revokes its key. Its volumes and the projects it created remain, as ordinary workers.
2. Revert the pull request that added the feature (`git revert -m 1 <merge commit>`), or delete `internal/server/aiworkspace*.go`, `internal/server/openapi_schemas.go`'s workspace entries, `internal/store/aiworkspace.go`, `web/src/pages/aiworkspace/`, `workspace/`, and the handful of hook lines listed in the pull request description.
3. Optional clean-up: `DROP TABLE ai_workspaces, ai_workspace_resources, ai_workspace_approvals, ai_workspace_audit;` and remove the leftover `*-workspace` and `*-claude` volumes with `docker volume rm`.

The migration is additive (four new tables, no changed columns), so an older server can open a newer database. A workspace key left behind (step 1 skipped) has the role `workspace`, which an older server ranks below viewer: it can do nothing.

## Not tested live

Nothing here has run against real Docker (the Claude update, restart and relaunch script was only exercised against fake `claude`, `npm` and server stand-ins), an arm64 device, or the Claude CLI yet: container creation with `NanoCpus` and `Privileged`, the private network, the socket-proxy and Docker-in-Docker sidecars, tmux attach through the dashboard shell, the `docker.sock` group handling, and the workspace image build on arm64 (CI only builds amd64 on pull requests; the arm64 image is built on publish).

## Read-only access to all projects

By default a workspace's key reaches only the projects it created. An administrator can switch on **Read-only access to all projects** per workspace (on the create form, or on the workspace's Permissions panel). The key can then use `GET /api/projects` and the read routes for any project (project, deployments, deployment logs and steps, environment, domains, metrics). Secret values are hidden exactly as for a viewer, including in deployments. Changing, deploying or deleting stays limited to the projects the workspace created. Each change of the switch is written to the workspace audit trail. Selecting individual projects is not supported yet.
