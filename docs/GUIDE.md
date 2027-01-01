# Orchestrator full guide

Detailed behaviour and reference. For an overview, see the [README](../README.md).

A self-hosted manager for a group of Raspberry Pis, VMs and servers. Think Portainer
across many machines, with a Cloudflare Pages-style dashboard: projects, step-by-step
deployments with live logs, GitHub push-to-deploy, and Server Manager-style health for
every device.

Everything is done from the web dashboard. The only command you run is the one-line
agent install on each new device.

## How it works

```
                 ┌──────────────────────────────────────────────┐
  Browser ──────▶│  orchestrator-server                         │◀── GitHub push webhook
                 │  dashboard (React) · REST API · SQLite       │
                 └──────────────▲───────────────────────────────┘
                                │ HTTPS, outbound from each device
          ┌─────────────────────┼─────────────────────┐
   ┌──────┴───────┐      ┌──────┴───────┐      ┌──────┴───────┐
   │ agent (Pi 5) │      │ agent (Pi 3) │      │ agent (VM)   │
   │ Docker       │      │ Docker       │      │ Docker       │
   └──────────────┘      └──────────────┘      └──────────────┘
```

- **Control plane** (`cmd/orchestrator-server`): a single Go binary that serves the
  dashboard, the admin API, the agent API and the GitHub webhook. It stores state in SQLite.
- **Agent** (`cmd/orchestrator-agent`): a small, static Go binary for each device. It
  registers once with a join token and then heartbeats every 5 seconds. Each heartbeat
  reports host info, CPU/memory/disk and the containers on the device, and picks up any
  queued commands (deploy, start, stop, restart, logs). The agent only makes outbound
  connections, so devices behind NAT work with no port forwarding. It talks to the local
  Docker engine over its socket and uses only the Go standard library.
- **Deployments** run on the device in four steps that the dashboard shows as a timeline:
  **Initialising → Building / Pulling image → Deploying → Verifying**. Logs stream back
  with timestamps. Each rollout is a blue/green swap: the previous container is kept and
  restored automatically if the new one fails to start or doesn't stay up.
- **GitHub projects** are built on the device itself. The Docker engine clones the repository at
  the exact commit and builds the Dockerfile, so images are native to the Pi's
  architecture and no registry is needed. Pushes to the production branch deploy
  automatically through the webhook.
- **Node.js projects** need no Dockerfile. Choose "Node.js server" or "Node.js static site"
  on the project form and set the root directory (where `package.json` is) plus optional
  install, build and start commands, output directory and Node version. Anything left empty
  is detected: npm/pnpm/yarn from the lock file, `npm run build` and `npm start` from
  `scripts`, the version from `.nvmrc` or `engines.node` (else 22). The agent clones the
  commit (the device needs `git` and the `docker` CLI), generates a multi-stage Dockerfile and
  shows **Cloning → Installing → Building → Deploying → Verifying**. A server gets `PORT` set
  to its container port (default `3000:3000`); a static site is served by nginx on `8080:80`.
  Environment variables are available at run time, and for static sites also at build time
  (so `VITE_*` values are baked in). Static sites use the domains and proxy like any worker.

- **Auto-deploy** happens two ways. A GitHub push webhook deploys immediately. As a
  fallback for servers GitHub can't reach, the control plane also polls each auto-deploy
  project's branch every 60 seconds (`-poll`, `0` disables) and deploys when the head moves.
- **Environment variables** are edited as a table (secret-looking values are masked), as one
  raw box, or imported from a `.env` file, which merges into what is already there.
- **Backups** (Workers page, archive button) stream a container's configuration and the data
  in its writable volumes and bind mounts to the control plane as one `.tar.gz`, with nothing
  staged on the device. Download them from the Backups page, or restore one: the data is
  written back into the container of the same name on the original device, which is stopped
  while files are copied and then started again. Files are copied live, so databases may want
  to be stopped first. Archives are stored in `-backups` (default: beside the
  database). They are unencrypted unless you set a **backup password** under Settings: then
  new backups are encrypted with AES-256-GCM as they arrive (files end in `.tar.gz.enc`), and
  the dashboard decrypts them for download and restore. The password is kept on the server so
  scheduled backups work, so it protects the files on disk and copies of them, not a
  compromised server. Old backups keep the password they were made with, and a lost password
  can't be recovered. To open an encrypted copy elsewhere:
  `ORCH_BACKUP_PASSWORD=... orchestrator-server decrypt-backup -in x.tar.gz.enc -out x.tar.gz`.

- **Backups from a worker's page** have a schedule (daily or weekly, with a number of
  backups to keep) under the worker's Backups tab, as well as "Back up now". Agents that are
  too old to back up are named in the error, with the fix (Updates page, or re-run the
  install command).
- **Domains** (a worker's Domains tab): set a base domain under Settings and every project
  gets `name.<base domain>`, with an optional `<branch>-name.<base domain>` URL for each
  preview (see below; create a wildcard `*.<base domain>` DNS record so they resolve). Add custom domains, or a hostname plus path route such as `example.com/api/*`. Each
  one shows the DNS record to create (an A record to the device's IPv4 address) and whether
  DNS already points there. With Cloudflare connected the record is added for you, also for a
  network-only address: it holds the device's private IP, so the name can be looked up publicly
  but only opens on your network. Records Orchestrator made are removed when the address is
  switched off or its project is deleted. The control plane renders a Caddyfile per device and the agent
  runs a `caddy:2-alpine` container (`orchestrator-proxy`, host network, restarts with
  Docker) with it, so there is no central proxy. Caddy gets certificates itself, which needs
  ports 80 and 443 reachable from the internet (or use a Cloudflare Tunnel instead).

- **Adopting existing containers** (Workers page, "Import containers", or the adopt button on a
  row): containers that already run on a device, whether started by hand, by Portainer or by
  Docker Compose, can become projects. Orchestrator reads each container (image, environment,
  ports, volumes, labels, network, restart policy), shows what it found, and creates an
  image-source project named after the container. Adopting never stops, renames or recreates the
  container; it keeps running as it was and is linked to its project. Start, stop, restart,
  logs, backups and the env editor work straight away. A project's first deployment pulls the
  image and replaces the container (you are asked to confirm), and settings the project can't
  express (privileged mode, devices, limits, several networks and so on) are listed before
  you adopt and again before that deployment. Portainer's own database is not read. Needs a
  recent agent.

- **Previews and rollback** (a worker's Previews tab and the deployment menu): turn previews
  on for a GitHub project and every open pull request from the same repository, into the
  tracked branch, is built as its own container (`name--branch`) on a free host port in
  20000-29999, rebuilt on each push and removed when the pull request closes or when more than
  the chosen maximum are open. Pull requests from forks are never built, and branches without a
  pull request are not previewed. With a base domain and the Preview URL switch on, each is
  served at `https://branch-name.<base domain>` (and inherits the worker's login setting);
  otherwise at `http://<device ip>:<port>`. Needs a recent agent. Any succeeded production
  deployment can be rolled back to from its "..." menu: GitHub builds reuse the image if the
  device still has it, otherwise rebuild that commit. Image projects redeploy the earlier
  image reference, so a moving tag such as `latest` is pulled again.

- **Live logs and shell** (a worker's Logs and Shell buttons, and the container tables): Logs
  follows a container's output as it happens, with pause, clear and a line filter (operators
  and up). Shell opens an interactive terminal (bash, else sh) inside a running container
  (administrators only; each one is recorded in Activity). Both run over plain HTTP
  long-polls that the agent makes outwards, so they work through proxies and need no extra
  ports. An idle shell closes after 15 minutes, a device keeps at most 8 streams open, and
  a shell has the same power as `docker exec` on that device. Needs a recent agent.

- **Accounts and roles** (Users page): sign in with a username and password instead of the
  shared admin token. The first visit asks for the admin token once, to create the first
  administrator. Roles: *viewer* (read-only), *operator* (deploy, restart, back up, projects,
  domains; no host-level options, see below) and *admin* (users, settings, updates, deleting). Passwords are stored as salted
  PBKDF2-SHA256, sessions last 14 days and end when a password or role changes, and repeated
  wrong passwords lock that user and address out for a minute. The admin token keeps working
  as a fallback.
- **Login for a worker** (Domains tab, Access): Caddy on the device asks the control plane
  (`forward_auth`) to check the visitor's Orchestrator username and password, any role,
  before the worker loads. If the device's agent doesn't know the control plane address, the
  site refuses everyone rather than serving unprotected. Needs a recent agent.

- **Updates** (Updates page): check for the latest published build, update the server on
  demand, and set a schedule (daily or weekly, at a time in your time zone, or off). The
  server pulls the new image, then a short-lived helper container from that image swaps the
  server's container and keeps the old one as `orchestrator-previous`. If the new container
  doesn't report healthy within 90 seconds, the helper puts the old one back. Agents
  download the build the server carries, check its SHA-256 and that it runs, keep their old
  binary, and fall back to it if the new one never manages a heartbeat. Agents running as
  containers are updated by pulling a newer image instead.

  Updating the server from the dashboard needs the Docker socket inside the server
  container, which gives that container full control of Docker on the host. The installer
  and compose file turn it on by default; opt out with
  `curl ... install-server.sh | sudo sh -s -- --no-web-update` (or `ORCH_WEB_UPDATE=0`), or
  by removing the socket and `group_add` lines from compose. With it off, the page still
  shows versions, and agent updates and schedules for agents work. If you started the
  server some other way, add
  `-v /var/run/docker.sock:/var/run/docker.sock --group-add "$(stat -c %g /var/run/docker.sock)"`
  to its `docker run`.

### Supported devices

The agent is built for `linux/amd64`, `linux/arm64` (Pi 3/4/5 on 64-bit OS),
`linux/armv7` (32-bit Raspberry Pi OS) and `linux/armv6` (Pi Zero / Pi 1). The installer
picks the right one automatically. On Debian, Raspberry Pi OS and Ubuntu the installer sets
up everything from scratch: if Docker or `git` are missing it installs them (Docker through
get.docker.com), enables the Docker service, then installs the agent.

## Quick start

On a fresh Debian, Raspberry Pi OS or Ubuntu machine, one command installs Docker if needed
and starts the control plane:

```sh
curl -fsSL https://raw.githubusercontent.com/Maffewem/Orchestrator/main/scripts/install-server.sh | sudo sh
```

Pre-built multi-arch images (amd64 and arm64) are published to GitHub Container Registry by
CI on every push to `main`, so on a server or a Pi 4/5 you can run the control plane with one
command:

```sh
docker run -d --name orchestrator --restart unless-stopped -p 8080:8080 -p 8443:8443 \
  -v orchestrator-data:/data ghcr.io/maffewem/orchestrator:latest
docker logs orchestrator   # copy the admin token printed on first start
```

Pre-built images follow two channels: `:stable` (the same as `:latest`, built from `main`) and
`:dev` (Beta, built from `dev`, untested work in progress). Production should stay on stable; to
run a separate Beta test server, see [RELEASING.md](RELEASING.md).

Cryptography and post-quantum status: [POST_QUANTUM.md](POST_QUANTUM.md).
The install script takes `--channel beta` (or `ORCH_CHANNEL=beta`; `--channel stable` goes back, `--restore-snapshot` restores the database saved before a switch), and `ORCH_NAME` and
`ORCH_PORT` to run a second server beside the first. Administrators can also move a running
server between channels from the Updates page.

Or build it yourself from a clone:

```sh
docker compose up -d
docker compose logs orchestrator   # copy the admin token printed on first start
```

Open http://localhost:8080 and sign in with that token. Then:

1. **Devices → Add device.** Copy the install command and run it on a Pi or VM. The device
   appears within a few seconds.
2. **Settings → GitHub.** Paste a fine-grained token with read-only *Contents* and
   *Metadata* access, and add the webhook URL and secret shown there to your repository.
3. **Projects → Create project.** Pick a repository (or a container image), a device,
   ports and environment variables. Save to start the first deployment.

### Without Docker

```sh
make all                         # dashboard, server, and agents for every architecture
./bin/orchestrator-server -downloads bin/downloads
```

Run like this, the server is tied to your terminal and stops when the SSH session ends. To
keep it running, make it a service:

```sh
sudo tee /etc/systemd/system/orchestrator.service >/dev/null <<'UNIT'
[Unit]
Description=Orchestrator control plane
After=network-online.target

[Service]
WorkingDirectory=/opt/orchestrator
ExecStart=/opt/orchestrator/orchestrator-server -db /opt/orchestrator/orchestrator.db -downloads /opt/orchestrator/downloads
Restart=always

[Install]
WantedBy=multi-user.target
UNIT
sudo systemctl enable --now orchestrator
```

## When the dashboard stops loading

First check whether the server is still running. It answers `curl http://<server>:8080/api/health`
with `{"status":"ok",...}`.

| Server runs as | What happened | Check |
| --- | --- | --- |
| Docker (`install-server.sh`, `docker run`, compose) | The container stopped or was removed | `docker ps -a`, then `docker logs --tail 100 orchestrator` |
| `docker compose up` without `-d` | Compose stops when the terminal closes | Use `docker compose up -d` |
| A binary started by hand | It was killed with your SSH session | Run it as a service (above) |
| systemd service | It crashed or isn't enabled | `systemctl status orchestrator`, `journalctl -u orchestrator -n 100` |

Both installers enforce this: they enable the Docker service at boot, set `--restart unless-stopped`, repair workers that were created without a restart policy, and print a checklist at the end. Re-running `install-server.sh` (or the agent install command) repairs an existing install.

Docker restarts the container by itself (`--restart unless-stopped`) after a crash or reboot,
as long as the Docker service is enabled (`systemctl is-enabled docker`). Device agents run as
the `orchestrator-agent` service, so on a device that looks offline use
`systemctl status orchestrator-agent` and `journalctl -u orchestrator-agent -n 100`. Agents
reconnect on their own once the server is back.

### When the server's address changes

An agent is installed with one server URL (`ORCH_SERVER`, which may also be several
comma-separated URLs). It also saves the addresses listed under **Settings → Server
connectivity**, so add a new address there before a planned move. If every known address
fails three times in a row, the agent looks for the server itself: it tries this machine and
then every host on its own local IPv4 networks, on the port it already knows, and reconnects
only to one that signs a fresh challenge with the identity key the agent saved earlier. The
agent only dials out. Discovery covers plain-HTTP addresses on the same LAN; devices on other
networks need a hostname or address that does not change. **Settings → Server connectivity**
shows the address each device uses, warns when devices depend on a DHCP address, and lists
recent changes; a device whose IP or server address changed also shows a warning on the
Overview for six hours and an entry in Activity. To change it by hand, edit
`ORCH_SERVER` in `/etc/orchestrator-agent/env` and restart the service.

## Development

```sh
make dev-server     # API on :8080 (Go)
make dev-web        # dashboard on :5173 with hot reload, proxying /api
make test           # go vet, go test, TypeScript typecheck
```

Layout:

| Path | What |
| --- | --- |
| `cmd/orchestrator-server` | control plane entrypoint |
| `cmd/orchestrator-agent` | device agent entrypoint |
| `internal/api` | wire types shared by server and agent |
| `internal/store` | SQLite persistence: devices, projects, deployments, steps, events |
| `internal/server` | HTTP API, GitHub webhook, health rules, metrics history, `install.sh` |
| `internal/agent` | heartbeat loop, Docker client, deployment executor, host metrics |
| `web/` | React + TypeScript + Tailwind dashboard, embedded into the server binary |

### API overview

Admin endpoints need `Authorization: Bearer <admin token>`.

| | |
| --- | --- |
| `GET /api/overview` | device counts and recent activity |
| `GET /api/devices`, `GET/PATCH/DELETE /api/devices/{id}` | devices with health and status |
| `GET /api/devices/{id}/metrics` | the last hour of CPU/memory/disk figures, as 30 s averages (`?range=6h` to `90d` for stored history) |
| `GET /api/devices/{id}/workers/{name}/metrics?range=1h\|24h\|7d\|30d` | a container's stored resource and proxy history |
| `GET /api/projects/{id}/metrics?range=...` | deployment history, and hourly Worker analytics for Cloudflare projects |
| `GET/PUT /api/projects/{id}/metrics/prefs`, `GET/PUT /api/devices/{id}/workers/{name}/metrics/prefs` | which metrics a worker collects, its sample interval and retention |
| `POST /api/devices/{id}/commands` | `container.start/stop/restart/logs` |
| `GET /api/containers` | every container across all devices |
| `GET/POST /api/projects`, `GET/PATCH/DELETE /api/projects/{id}` | projects |
| `POST /api/devices/{id}/adopt` | read containers and create projects from them (`dry_run` previews) |
| `PUT /api/projects/{id}/env`, `POST /api/projects/{id}/env/dismiss` | set or remove variables; stop reporting new ones that aren't needed |
| `POST /api/projects/{id}/deployments` | deploy (GitHub projects use the branch head) |
| `GET /api/deployments/{id}`, `POST /api/deployments/{id}/retry` | deployment with steps and logs |
| `POST /api/devices/{id}/containers/{cid}/backup` | back up a container |
| `GET /api/backups`, `GET /api/backups/{id}/download`, `DELETE /api/backups/{id}` | backups |
| `POST /api/backups/{id}/restore` | restore a backup into its container; `?safety=1` copies the current data first |
| `GET /api/restores` | latest safe restore of each worker, and whether it can be undone |
| `GET /api/github/inspect?repo=&branch=&dir=` | how a repository is built, its port and the variables in its example `.env` |
| `GET /api/image-search?q=` | search Docker Hub |
| `POST /api/projects/{id}/domains/check` | ask one of a project's addresses for a page, as a visitor would |
| `POST /api/projects/{id}/migrate` | move a project to another device (`device_id`, `with_data`, `stop_source`); `GET /api/projects/{id}/migration` is its progress |
| `PUT /api/settings/backup-password` | set or remove the backup password |
| `GET /api/system/update`, `POST /api/system/update/check`, `POST /api/system/update/apply` | update status, check, update the server |
| `PUT /api/system/update/schedule`, `POST /api/system/update/agents` | update schedule, update agents |
| `GET/PUT /api/devices/{id}/workers/{name}/backup-policy` | automatic backups for a worker |
| `GET/POST /api/projects/{id}/domains`, `PUT .../domains/urls`, `DELETE .../domains/{did}` | domains and the worker URLs |
| `PUT /api/settings/domain` | base domain |
| `POST /api/devices/{id}/streams`, `GET /api/streams/{id}/output?from=N`, `POST /api/streams/{id}/input`, `DELETE /api/streams/{id}` | live logs and shells |
| `POST /api/deployments/{id}/rollback` | roll back to an earlier deployment |
| `GET /api/projects/{id}/previews`, `PUT .../previews/settings`, `DELETE .../previews/{pid}` | preview deployments |
| `GET /api/auth/status`, `POST /api/auth/login`, `POST /api/auth/setup` | sign in, first-run setup (no token needed) |
| `GET /api/auth/me`, `POST /api/auth/logout`, `POST /api/auth/password` | the signed-in user |
| `GET/POST /api/users`, `PATCH/DELETE /api/users/{id}` | accounts (admin) |
| `PUT /api/projects/{id}/domains/access` | require login for a worker |
| `GET /api/projects/{id}/cloudflare`, `POST .../cloudflare/refresh` | what Cloudflare reports about a Pages or Workers project |
| `GET /api/cloudflare/discover`, `POST /api/cloudflare/import` | Pages projects and Workers already in the account, and importing them |
| `PUT /api/settings/cloudflare/deploy` | Cloudflare account ID and token for Pages and Workers |
| `GET/POST /api/api-keys`, `PATCH/DELETE /api/api-keys/{id}` | API keys (sign-in required; keys can't call these) |
| `GET/POST /api/webhooks`, `PATCH/DELETE /api/webhooks/{id}`, `POST .../test`, `GET .../deliveries` | signed outbound webhooks |
| `GET /api/openapi.json` | OpenAPI 3 description of every route and the role it needs (no sign-in) |
| `GET /api/events` | activity feed |
| `GET /api/settings`, `PUT /api/settings/github`, `POST /api/settings/join-token/rotate` | settings |

The agent uses `POST /api/agent/register`, `/heartbeat`, `/commands/{id}/result` and
`/deployments/{id}/steps/{n}`, plus `/backups/{id}` to upload or fetch a backup archive. GitHub calls `POST /api/github/webhook`, which is verified
with HMAC-SHA256.

## API keys and webhooks

**Keys.** *API & webhooks > API keys* creates a key (`orch_...`) with an expiry. It is shown once and stored only as a hash. Send it as `Authorization: Bearer <key>`. No key can use the key, webhook and user routes, which need a signed-in person. Use *Last used* to spot stale keys and revoke them in one click.

*Create key* asks what the key is for. *Deploy a project* makes a key for one project, *See what's running* makes one that can only view, and *Something else* opens every option. A project's settings also have *Create deploy key*. The key is then shown with a command, or a GitHub Actions step, that uses it. For GitHub Actions, GitHub has to be able to reach the server.

A new key is **limited**. Under *Something else*, *It can* offers *View only*, *Deploy* (deploy, roll back, start, stop and read logs) and *Choose permissions…*, where you tick exactly what it needs:

| Permission | Allows |
|---|---|
| View | projects, deployments, devices and usage; variables show names only |
| Logs | following container logs |
| Deploy and roll back | deploying, retrying and rolling back |
| Start and stop | starting, stopping and restarting containers |
| Variables | reading and changing variables, including secret values |
| Project settings | creating and changing projects, domains and previews |
| Backups | making, downloading, restoring and deleting backups |

You can also limit it to certain projects and, under *More limits*, to devices and IP addresses. For example, a key for a CI job might have *Deploy* on one project. Points to know:

- **Project settings** decides what a project runs, so a key with it could run something that prints the project's variables. Give it only where *Variables* would be acceptable too.
- A key limited to projects or devices can't use fleet-wide routes (overview, activity, alerts), rename projects, join a shared network, or mount another project's volume. A key limited to projects can't create new ones.
- Limited keys can never remove containers, delete projects, use host-level options or touch Orchestrator's own containers. A route that isn't on the list of allowed ones is refused, and `/api/openapi.json` gives the permission each route needs as `x-permission`.
- Address limits compare the address the server sees. Behind a reverse proxy or tunnel, set `ORCH_TRUSTED_PROXIES` so that is the caller's address and not the proxy's.
- Deleting the last project or device a key is limited to leaves it with nothing. It never widens.

A key can still act with a **whole role** (viewer, operator or admin). Keys from before limits existed do, and keep working until you edit them. Editing changes what a key may do without changing the key itself.

**Webhooks.** Each webhook gets a URL, a set of events (`deployment.*`, `device.*`, `backup.*`, a single kind such as `device.offline`, or `*`) and a secret. Every matching activity event is POSTed as JSON (`id`, `type`, `level`, `message`, `device_id`, `created_at`) with `X-Orchestrator-Event`, `X-Orchestrator-Delivery`, `X-Orchestrator-Timestamp` and `X-Orchestrator-Signature: sha256=<hex HMAC-SHA256 of "<timestamp>.<body>">`. A 5xx, 429 or network failure is retried after 2 s and 10 s; other 4xx answers are not. The last 50 deliveries per webhook (with payloads) are listed, and *Send test event* sends a `ping`. Redirects are not followed.

## Compose stacks and Cloudflare Tunnel

**Stacks.** Create a project with the *Docker Compose* source and paste a `docker-compose.yml`. The `${VAR}` and `${VAR:?message}` references are filled from the project's environment variables (a missing required one is reported before anything is queued). Deploying runs `docker compose pull` and `up -d` on the device under the project name, with the usual step timeline and logs; Start, Stop and Remove act on the whole stack. Needs the docker CLI with the compose plugin on the device (the agent image includes it) and an up-to-date agent (`compose` capability). Stacks pasted as YAML don't support relative bind mounts (`./data`); use named volumes. Compose recreates only changed services, so there is no blue/green swap or automatic rollback.

**Stacks from GitHub.** Choose *From GitHub* to keep the compose file in a repository (repo, branch, file path). Each deploy reads the file at the pushed commit, so a merge or push to the branch redeploys the stack (webhook or polling, with optional watch paths). The agent also checks the commit out on the device (needs git) and runs `docker compose up --build` inside it, so services with `build:` and relative bind mounts work; the checkout persists between deploys. Pull request previews are not available for stacks.

**Reaching the server from other networks.** Under Settings > Server connectivity > External address, enter a hostname and choose Publish. Orchestrator adds it to the Cloudflare Tunnel on the device the server runs on (creating the tunnel if needed), creates the DNS record, and announces it to connected agents. It is repointed when the server's device or port changes. The server's device needs the agent installed. Do not put a Cloudflare Access login in front of it: agents cannot sign in.

**Tunnel.** With Cloudflare connected in Settings, choosing *People I choose* or *Anyone* for a worker's web address creates a tunnel for a device that only has a private address, and adds the hostname and its DNS record. The token needs *Account > Cloudflare Tunnel > Edit*. To use a tunnel you already have, paste its token (or the whole connector command) on the device page instead. Either way the device runs `cloudflared` on the host network, as the `orchestrator-tunnel` container. Any worker or stack on the device can then be published through it. With Cloudflare connected in Settings (token needs *Account > Cloudflare Tunnel > Edit*), the *Public hostnames* list is pushed to the tunnel's ingress and CNAME records are created; otherwise add the hostnames in the Cloudflare dashboard. Hostnames you added yourself in the Cloudflare dashboard are kept; Orchestrator only changes the ones it routes. A service is a URL like `http://localhost:3000` or `project:<name>`. Each project's *Domains* tab also has a Cloudflare Tunnel card where you pick a hostname and one of its published ports (for a stack, the ports of its services) without leaving the project; routes set there are kept apart from the device page's.

**Keeping cloudflared current.** The tunnel card shows the cloudflared version running on the device (read from inside the container), the newest release, and an *update available* badge. *Update tunnel* pulls `cloudflare/cloudflared:latest` and recreates the container with the same token and settings (the tunnel is down for a few seconds; if the image has not changed nothing is recreated, and a failed pull leaves the running container alone). *Update cloudflared automatically* is opt-in per device: it runs whenever the server's update schedule (Updates page) fires, so unattended changes share one window; it does nothing while that schedule is off, and skips devices in maintenance mode. Devices need an agent that supports tunnel updates, so re-run the install command or update the agent first.

## Guided and advanced views

New projects open in **Guided**: short steps that look inside the repository or image, name each port, check it against what already runs on the device, and end with a summary. **All options** shows every setting on one page with the same values, and you can switch at any time. Turn on **Settings → Appearance → Show technical details** to start there and to have logs, routine events and worker details open already.

Restoring a worker's backup first saves a copy of its current data, so the restore can be undone from the Backups page. Only the latest copy of each worker is kept. A restore writes files over the current ones and never deletes any, so Undo brings back every file that was changed, but a file that existed only in the older backup stays.

## New variables in a push

If a repository has an example env file (`.env.example`, `.env.sample`, `.env.template`, `.env.dist` or `example.env`, in the project's build folder), each push, poll or manual deploy compares it with what it listed before. Variables that were added and have no value are shown in one entry per project on the Overview, in a card on the project page and in a line on the latest deployment, to operators and admins. Save a value, or choose **Not needed**, and it isn't reported again.

The deployment is never held back. Only variables in the example file are seen, not ones that appear only in the code. A project's first deployment reports nothing, and rollbacks, retries and previews aren't checked. Cloudflare projects aren't covered.

## Host-level options are admin-only

Some options give a container control of the device it runs on, so only administrators can add or change them: bind mounts of host folders (any volume source that is a path, such as `/` or `/var/run/docker.sock`), `host` or `container:` networking, Orchestrator's own volumes and networks, and Compose stacks (a Compose file can request privileged mode, added capabilities, devices, `pid`/`ipc: host` and bind mounts). The server enforces this when a project is created or edited; adopting containers, migrating projects, server settings and the container shell were already admin-only.

On a project that uses one of these options, only administrators can change what it runs: the image, repository, branch, build, command, container, device and environment variables, and whether pull requests get previews. Host access is granted to an app, so nobody else may put a different program in its place, and variables such as `NODE_OPTIONS` or a `${VAR}` path in a Compose file can do the same. Operators still deploy, retry, roll back, restart, stop, back up and restore these projects. The one exception is a deployment from before the project had host access, which only an administrator can run again.

The logs, backups and backup schedule of Orchestrator's own containers are admin-only too: the server's first log lines hold the admin token, and its volume holds the database and secret key.

Projects that already use them (for example one an operator created before this rule) keep running and can still be deployed; the project page shows a warning listing the options, and an operator's edit is accepted only if it leaves them unchanged. Other named volumes are not restricted. Note that a named volume is shared by name across the device's projects.

## Container protections

New projects start with three protections, under *All options → Container protections*. They limit what someone could do from inside a container they broke into.

| Setting | What it does | Turn it off when |
|---|---|---|
| Its own network | Other containers on the device can't connect to it, and it can't connect to them. | Two projects need to talk to each other |
| No extra privileges | Programs can't gain more rights than they started with (`no-new-privileges`). | The app uses `sudo` or another setuid program |
| Process limit (1024) | One container can't use up the device's processes. | The app really needs more; raise the number |

**How the network works.** On Docker's default network every container can reach every port of every other one, published or not. With this setting the agent creates a bridge network called `orch-net-<worker>` when it deploys and removes it with the worker. Published ports, domains and tunnels keep working, because that traffic arrives through the device's own address. The agent picks a range that nothing on the device uses (from `10.201.0.0/16`, `10.202.0.0/16` and `172.29.0.0/16`), so there is room for thousands of networks and no clash with a home network.

**Connecting two projects.** Set *Network* to *With projects I choose* in both, and give the same network name. They then reach each other by container name, such as `http://api:3000`. Both have to be on the same device.

**Existing projects** keep running exactly as before. Open the project's settings, choose the protections and redeploy. If an app used another container's internal address, give both a shared network.

**What it doesn't do.** A container can still connect out to the internet, to your local network, and to ports published on the device, including those of other projects. Stacks aren't changed: Docker Compose already gives each one its own network, and the rest is set in the Compose file. A device whose agent is too old deploys without the protections and says so in the activity log. They apply at the next deployment after the agent is updated.

## Cloudflare Pages and Workers

**Deploying.** In *Settings → Cloudflare Pages & Workers*, enter your account ID and an API token with *Account → Cloudflare Pages → Edit*, *Account → Workers Scripts → Edit* and, for request counts, *Account → Account Analytics → Read*. (If the token you connected for DNS already has those, leave the token field empty.) Then create a project with the *Cloudflare Pages or Workers* source: pick a GitHub repository and branch, choose *Pages* or *Worker*, and optionally set install and build commands, the output directory (Pages) or entry file (Worker), and the root directory. A project like this has no device.

The server downloads the commit from GitHub and runs the install and build commands in a **throwaway Docker container** (default image `node:22-bookworm-slim`; `ORCH_BUILD_IMAGE` changes it), then uploads the result: Pages through the direct-upload API, a Worker as one ES module. The container runs as a non-root user with no bind mounts, no Docker socket, all capabilities dropped, `no-new-privileges`, 2 GiB of memory, 2 CPUs and a process limit, and its environment is only the build's own variables (`CF_PAGES*`, `CI`, and the project's variables): none of the server's environment, database or secret key is visible to it. Source goes in and the built files come back as tar streams through the Docker API, and the container is removed afterwards, including when a build is cancelled. It can reach the internet and your LAN through Docker's default network, as any container can. The server therefore needs Docker access (mount `/var/run/docker.sock` or set `DOCKER_HOST`; the same access web updates use). If Docker is unavailable the deployment fails with a message saying so; a build is never run on the server itself. The deployment page shows the usual step timeline (Cloning, Installing, Building, Uploading, Verifying) with logs, and the new address is fetched before the deployment is called successful. Pushes to the production branch deploy it, as for any GitHub project.

**Importing what is already there.** With Cloudflare connected, the Projects page lists Pages projects and Workers in the account that Orchestrator isn't managing and offers to import them. Importing changes nothing on Cloudflare: each project starts watched only (status, address, Worker request counts) with automatic deploys off. A Pages project connected to GitHub brings its repository and branch; others need a repository added in the project settings before they can deploy from here.

**Previews.** Turn on *Builds for Preview branches* and each open same-repository pull request is deployed as a Pages preview deployment (Cloudflare serves it at a branch alias) or, for a Worker, as its own script named `<worker>-<branch>` that is deleted when the pull request closes. Fork pull requests are never built.

**Rollback.** A Pages deployment is rolled back by promoting the earlier Cloudflare deployment again, with no rebuild. A Worker is built and uploaded again from that commit.

**Monitoring.** Every two minutes the server asks Cloudflare for each project's latest deployment state, address and domains, and for Workers the last 24 hours of requests, errors, subrequests and CPU time (GraphQL analytics). They appear on the project page, the Projects list, *Workers & stacks* and the Overview, and a failing deployment or a Worker error rate above 5% raises an Activity event. Cloudflare has no request analytics for static Pages sites in its API, so those show status only.

Limits: builds run on the control plane with the server's privileges, so only deploy repositories you trust. Build commands see only a minimal environment plus the project's environment variables, never the server's own secrets. A Worker has to build to a single bundled module; use a bundler such as `wrangler deploy --dry-run --outdir dist` in the build command. Environment variables are build-time only; Worker bindings and secrets are not managed here.

## Server backup

Settings > Server backup snapshots Orchestrator's own database (users, projects, settings,
devices, history) into `<backups dir>/server`. Files are encrypted with the backup password when
one is set (`orchestrator-server decrypt-backup` reads them). Backups can run daily or weekly with
a retention count, be downloaded, deleted, or restored. A restore stages the database and exits;
Docker's `--restart unless-stopped` brings the server back on it, keeping the old database as
`<db>.pre-restore`. Worker data is not included; use the Backups page for that.

Server backups can also be copied to destinations: an S3 compatible bucket (AWS, R2, B2, MinIO),
a folder on the server (bind-mount a NAS share there), a folder on another device, or cloud
storage (Google Drive, Dropbox, OneDrive and others, through the rclone binary bundled in the
server image). For cloud storage, run `rclone config` once on any computer, then paste the output
of `rclone config show <remote>` into the destination; the server renews the sign-in itself.
Google Drive, Dropbox and OneDrive can also be connected with a sign-in button: register your own
OAuth app with the provider, enter its client ID and secret under Settings > Server backups, and
add `<dashboard URL>/api/backup-oauth/callback` as the redirect URI (providers require HTTPS, or
localhost). The dashboard writes the rclone configuration itself.

Copies are mirrors: the schedule picks which destinations receive each backup (none ticked means
all enabled ones), they are written in parallel, a failed copy is retried twice, and every copy is
read back and compared with the SHA-256 of the local file. Each backup shows one row per
destination (verified, failed, missing), and the activity feed reports a partial mirror as an
error. From there you can re-sync a missing copy, re-verify all copies, or restore from the copy
on any destination, even after the local file is gone. Each destination can keep its own number
of backups, S3 included. Devices need the current agent to report checksums.
Folders, devices and cloud storage keep the same number of copies as the local retention; expire
S3 objects with a bucket lifecycle rule.

The Backups page shows how much of the disk the backups use, and the alerts bell warns admins when
backups hold most of what is left. A worker's schedule shows an estimated size (from its latest
backups), and a daily schedule can thin older backups to one per week.

Container backups of the Orchestrator server itself leave out the server's own backup folder
(marked with `.orchestrator-no-backup`), so they do not grow with every backup. Agents older than
this change still include it; update them. The server also refuses to queue a backup when under
512 MiB is free, and reports "ran out of disk space" instead of a generic upload error.

## Sign-in and HTTPS

- **Sign-in security** sets the session lifetime, the minimum password length and an HTTP to
  HTTPS redirect for browsers (agents, webhooks and the installer are never redirected).
- **Single sign-on** supports GitHub (restricted to listed organisations) and OpenID Connect,
  which covers Cloudflare Access (Zero Trust > Access > Applications > SaaS > OIDC), Google,
  Authentik, Keycloak and Entra. New users can start pending approval. Roles can follow a group
  claim. Existing password accounts are never claimed by name. The admin token always works.
- **Dashboard HTTPS** serves the dashboard on a second port (default `:8443`) with an uploaded
  certificate or an automatic Let's Encrypt one. The container must publish that port (`-p
  8443:8443`; the installer does this). The default challenge (TLS-ALPN-01) needs internet port
  443 to reach it; for a LAN-only name, connect Cloudflare and pick the Cloudflare DNS challenge
  under SSL, which needs no inbound access. It applies without a restart. Leave it off when you run your own
  proxy or tunnel.
  The certificate is watched: Settings shows how long it has left, and the alerts bell and
  activity feed warn 30 days ahead for an uploaded certificate (14 days for an automatic one,
  which should have renewed at 30) and again when it is close to ending, and report a failed
  renewal. Plain HTTP on port 8080 stays published, so the dashboard is always reachable.

### Recovering from an expired certificate or an HSTS lockout

With HSTS on, a browser refuses an expired certificate and offers no click-through. To get in:

1. Open `http://<server IP address>:8080`. Use the **IP address**: browsers apply HSTS per
   name, so the dashboard's hostname keeps being upgraded to HTTPS but an IP address is not.
   The HTTP to HTTPS redirect is skipped automatically while the certificate is expired.
   Then upload a new certificate (or fix the automatic renewal) under Settings.
2. If the dashboard itself is unreachable or you want HSTS and the redirect off, run on the
   server: `docker exec orchestrator orchestrator-server https-reset` (add `-off` to also switch
   dashboard HTTPS off; `-db PATH` if the database is not at the default), then
   `docker restart orchestrator`.
3. Without shell access to the container, set `ORCH_HTTPS_RECOVERY=1` (or `off` to also turn
   HTTPS off) in its environment and restart it. Remove the variable once you are back in.
4. To clear a cached HSTS entry in Chrome or Edge, open `chrome://net-internals/#hsts` and
   delete the domain; in Firefox, forget the site in its history.

## Security notes

- Dashboard accounts have roles (viewer, operator, admin); the API enforces them per route.
  The admin token acts as an administrator and works as a break-glass login.
- The admin token, agent tokens and the GitHub token are random secrets. Agent and admin
  tokens are stored only as SHA-256 hashes.
- The GitHub token is never stored with deployments. It is added to the clone URL only
  when a command is handed to an agent, and agents redact credentials from all logs.
- Put the dashboard behind HTTPS (for example Caddy or a Cloudflare Tunnel) before exposing
  it to the internet. That is also what GitHub webhooks need to reach it.

## Roadmap

- Live log streaming over WebSocket, instead of 1s step updates and 5s heartbeats
- Deploying one project to several devices or groups (by role label), with rolling rollouts
- Preview deployments for pull requests and branches, and one-click rollback to any earlier deployment
- Docker Compose stacks as a project source
- GitHub App installation instead of a personal access token
- Multiple users with roles, and an audit log
- Alerts (email, webhook, push) on top of the stored metrics
- Agent self-update from the dashboard

### Shutting down or restarting a device

On a device's **Settings** tab, once the device is in maintenance mode, admins can **Restart** or **Shut down** the whole machine. Type the device name to confirm. The agent stops Docker (every container gets its stop signal and grace period, and keeps its restart policy), flushes the disks, then asks systemd to reboot or power off. The device shows as *Restarting* until the agent reconnects after boot; maintenance mode is kept unless you tick *Leave maintenance mode automatically once the device is back*. A shut-down device cannot be started again from the dashboard: it needs power, or its blade or BMC. Workers on the device stay down meanwhile, because failover skips devices in maintenance mode. If the Orchestrator server runs on the device, the dashboard goes offline too; a restart brings it back by itself (the container has a restart policy), a standby server must be promoted by hand. Agents need the `power` capability: re-run the install command or update the agent first. The agent must run on the host under systemd (not as a container).
