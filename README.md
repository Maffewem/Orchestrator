# Orchestrator

**One dashboard for every Raspberry Pi, VM and server you own.**

Orchestrator is a self-hosted, Portainer-style manager for a fleet of machines, with a dashboard modelled on Cloudflare Workers & Pages. Push to GitHub and your project is built and deployed on the device you chose. Every deployment shows a step timeline and timestamped logs, and every device reports its health, containers, IP addresses and ports.

No cloud account, no per-seat pricing, no port forwarding. A small agent on each device connects out to your server, and everything is managed from the web. The only command you run by hand is the one-line agent install.

![A deployment in Orchestrator: step timeline (Initializing, Pulling image, Deploying, Verifying) with timestamped logs and a Retry button](docs/images/deployment.png)

> **Status.** Under active development. Stable (`main`) and Beta (`dev`) channels are published. Several features are Beta or not yet tested on real infrastructure; see [What is Beta or untested live](#what-is-beta-or-untested-live).

## Contents

- [What you get](#what-you-get)
- [How it works](#how-it-works)
- [Quick start](#quick-start)
- [Configuration](#configuration)
- [Release channels](#release-channels)
- [Security](#security)
- [Supported platforms](#supported-platforms)
- [What is Beta or untested live](#what-is-beta-or-untested-live)
- [Development](#development)
- [Documentation](#documentation)

## What you get

**Deploying**
- **GitHub push-to-deploy** through a signed webhook, with 60-second polling as a fallback for servers GitHub cannot reach.
- **Sources:** GitHub repositories (built on the device from your Dockerfile), Node.js servers and static sites (no Dockerfile needed), container images, and Docker Compose stacks (pasted or kept in a repository).
- **Deployment page** with a Cloudflare-style step timeline (Initialising, Building or Pulling, Deploying, Verifying), timestamped logs and Retry.
- **Blue/green rollouts** with automatic rollback if the new container fails to start or stay up, and one-click rollback to any earlier successful deployment.
- **Pull request previews** for same-repository pull requests, each in its own container, rebuilt on every push and removed on close. Fork pull requests are never built.
- **Environment variables** edited as a table, raw text or an imported `.env`; values are encrypted at rest.
- **Adopt existing containers** started by hand, by Compose or by Portainer, without stopping them.
- **Cloudflare Pages and Workers** as a deploy target, with monitoring and import of existing projects.

**Fleet and devices**
- **Fleet-wide view** of every worker and stack with its device, IP addresses and ports.
- **Device health** at a glance: CPU, memory, disk, temperature, cores and RAM, with persisted metric history and per-worker metrics (resources and proxy traffic over 1 hour to 30 days).
- **Start, stop, restart, live logs** and an **interactive container shell** (admins only, audited), all over outbound long-polls.
- **Maintenance mode**, graceful device restart and shutdown, and **moving a project** to another device with its data.
- **Disks:** list, partition, format and mount disks and network shares from the dashboard, with typed confirmation for destructive actions.
- **Hardware helpers:** identify a device by blinking an LED, and Compute Blade support (fan and LED control).
- **Rebuild from a gold image** with enrolment tokens for devices that rejoin the pool by themselves (see [docs/REBUILD.md](docs/REBUILD.md)).

![Per-worker metrics: CPU, memory, network, disk and processes over the last hour to 30 days](docs/images/metrics.png)

**Networking and domains**
- **Domains:** set a base domain and every project gets `name.<base>`, plus custom domains and path routes. Each device runs its own Caddy proxy with automatic certificates.
- **Cloudflare Tunnel** per device (direct or via Caddy), with public hostnames and DNS records managed for you, and a cloudflared update badge.
- **Private network (Beta)** between devices on different networks through Cloudflare Mesh (64-bit devices); see [docs/PRIVATE_NETWORK.md](docs/PRIVATE_NETWORK.md).
- **Worker login:** require an Orchestrator account before a worker's site loads.
- **Dedicated address per worker** using macvlan ([docs/DEDICATED_IP.md](docs/DEDICATED_IP.md)).

**Reliability**
- **Backups** of container configuration and volumes, optionally encrypted with AES-256-GCM, with schedules, retention and restore.
- **Server backup** of Orchestrator's own database, mirrored to S3-compatible storage, folders, other devices and cloud storage through rclone, with checksum verification and restore from any copy.
- **Cluster and failover:** automatic movement of workers when a device is offline, replicas, and a standby server ([docs/CLUSTER.md](docs/CLUSTER.md)).
- **Updates** for the server and agents from the dashboard, with an update schedule, health check and automatic revert.
- **Server migration** to another device ([docs/MOVING.md](docs/MOVING.md)).

**Access, auditing and integration**
- **Accounts and roles:** viewer, operator and admin, with sign-in security settings and the admin token as break-glass.
- **Single sign-on:** GitHub and OpenID Connect (including Cloudflare Access, Google, Authentik, Keycloak and Entra).
- **API keys** limited to the projects, devices, actions and addresses you choose, an OpenAPI description at `/api/openapi.json`, and **signed outbound webhooks**.
- **Activity feed and alerts** (a bell for admins) for offline devices, failed deployments, container kills and certificate expiry.
- **Dashboard HTTPS** with an uploaded or automatic Let's Encrypt certificate.
- **AI workspaces** (Beta, off by default): a Claude Code terminal running on one of your devices ([docs/AI_WORKSPACE.md](docs/AI_WORKSPACE.md)).

## How it works

```
                 ┌──────────────────────────────────────────────┐
  Browser ──────▶│  orchestrator-server                         │◀── GitHub webhook
                 │  dashboard (React) · REST API · SQLite       │
                 └──────────────▲───────────────────────────────┘
                                │ HTTPS, outbound from each device
          ┌─────────────────────┼─────────────────────┐
   ┌──────┴───────┐      ┌──────┴───────┐      ┌──────┴───────┐
   │ agent (Pi 5) │      │ agent (Pi 3) │      │ agent (VM)   │
   │ Docker       │      │ Docker       │      │ Docker       │
   └──────────────┘      └──────────────┘      └──────────────┘
```

- **Control plane** (`cmd/orchestrator-server`): one Go binary serving the dashboard, the admin API, the agent API and the GitHub webhook. State lives in SQLite. The React dashboard is embedded in the binary.
- **Agent** (`cmd/orchestrator-agent`): a small static Go binary using only the standard library. It registers once with a join token, heartbeats every 5 seconds with host info, metrics and containers, and runs the commands the server queues. It only makes outbound connections, so devices behind NAT need no port forwarding.
- **Builds happen on the device.** The agent clones the exact commit and builds with Docker, so images are native to the device's architecture and no registry is needed.

## Quick start

On a fresh Debian, Raspberry Pi OS or Ubuntu machine, one command installs Docker if needed and starts the control plane:

```sh
curl -fsSL https://raw.githubusercontent.com/Maffewem/Orchestrator/main/scripts/install-server.sh | sudo sh
```

Or run the published image directly (amd64 and arm64):

```sh
docker run -d --name orchestrator --restart unless-stopped -p 8080:8080 -p 8443:8443 \
  -v orchestrator-data:/data ghcr.io/maffewem/orchestrator:latest
docker logs orchestrator   # copy the admin token printed on first start
```

Or with Docker Compose from a clone:

```sh
git clone https://github.com/Maffewem/Orchestrator && cd Orchestrator
docker compose up -d
docker compose logs orchestrator   # copy the admin token
```

Or without Docker, as a binary (needs Go and Node.js; see the [full guide](docs/GUIDE.md) for a systemd unit):

```sh
make all && ./bin/orchestrator-server -downloads bin/downloads
```

To try the Beta channel on a separate server, add `--channel beta` to the installer.

Open `http://<server>:8080`, sign in with the admin token, then:

1. **Devices → Add device.** Copy the install command and run it on a Pi or VM. The installer sets up Docker and `git` if they are missing. The device appears within seconds.
2. **Settings → GitHub.** Paste a fine-grained token with read-only *Contents* and *Metadata* access, and add the webhook URL and secret shown there to your repository.
3. **Projects → Create project.** Pick a repository or image, a device, ports and environment variables. Saving starts the first deployment.
4. **Optional:** set a base domain, connect Cloudflare, create user accounts, turn on backups.

Running without Docker (`make all`, then `./bin/orchestrator-server -downloads bin/downloads`), keeping it running as a systemd service, and troubleshooting a dashboard that stops loading are covered in the [full guide](docs/GUIDE.md).

## Configuration

Most settings are in the dashboard under **Settings**. Server startup options:

| Variable or flag | Purpose |
| --- | --- |
| `ORCH_ADDR` / `-addr` | Listen address (default `:8080`). |
| `ORCH_DB` / `-db` | SQLite database path. |
| `ORCH_DOWNLOADS` / `-downloads` | Directory of agent binaries served to `/install.sh`. |
| `ORCH_BACKUPS` / `-backups` | Directory for container backups (default: beside the database). |
| `-poll` | How often to check GitHub projects for new commits (default 60s, `0` disables). |
| `ORCH_ADMIN_TOKEN` | Set the admin token instead of generating one. |
| `ORCH_SECRET_KEY` | Key that encrypts stored secrets. Otherwise a `<db>.key` file is created. Back it up. |
| `ORCH_BACKUP_PASSWORD` | Used by `decrypt-backup` and `import-backup` commands. |
| `ORCH_TRUSTED_PROXIES` | Proxies whose forwarded client addresses are trusted. |
| `ORCH_BUILD_IMAGE`, `ORCH_BUILD_DIR` | Image and directory for Cloudflare Pages and Workers builds. |
| `DOCKER_HOST` | Docker endpoint for web updates and builds, if not the default socket. |
| `ORCH_AI_WORKSPACE` | Enable or disable the AI workspace feature. |
| `ORCH_TLS_MIN_VERSION` | Set `1.2` to allow TLS 1.2 (default is stricter). |
| `ORCH_HTTPS_RECOVERY` | Recover from an expired certificate or HSTS lockout. |
| `ORCH_WEB_UPDATE=0` | Opt out of mounting the Docker socket for web updates (installer). |

Agents read `ORCH_SERVER` (one or more comma-separated URLs), `ORCH_TOKEN`, `ORCH_NAME`, `ORCH_LABELS` and `ORCH_JOIN_TOKEN` from `/etc/orchestrator-agent/env`. The server also has maintenance subcommands: `self-update`, `decrypt-backup`, `import-backup` and `https-reset`.

## Release channels

| Branch | Channel | Image tags |
| --- | --- | --- |
| `main` | **Stable** | `:stable`, `:latest` |
| `dev` | **Beta** | `:dev` |

Feature work lands on `dev` first and is promoted to `main` in batches. Keep production on Stable. The installer accepts `--channel beta` and `--channel stable`, and administrators can switch a running server from the Updates page; the database is snapshotted before a switch so you can go back. See [docs/RELEASING.md](docs/RELEASING.md).

## Security

- Roles (viewer, operator, admin) are enforced per API route. Host-level options (bind mounts, host networking, Compose stacks) are admin-only, as is changing what a project that uses them runs, the container shell and Cloudflare builds.
- New projects get their own Docker network, no extra privileges and a process limit.
- Passwords use salted PBKDF2-SHA256; agent, admin and API tokens are stored as hashes; environment values and integration secrets are encrypted at rest.
- The GitHub token is added to clone URLs only when a command is handed to an agent, and agents redact credentials from logs.
- **Docker socket:** web updates need the Docker socket in the server container, which gives it control of Docker on that host. It is on by default; opt out with `--no-web-update` or `ORCH_WEB_UPDATE=0`.
- Operators can run workloads on devices, so treat operator accounts as highly trusted.
- Put the dashboard behind HTTPS (built-in dashboard HTTPS, Caddy or a Cloudflare Tunnel) before exposing it to the internet.
- Cryptography and post-quantum status: [docs/POST_QUANTUM.md](docs/POST_QUANTUM.md).

## Supported platforms

| | |
| --- | --- |
| Agent | `linux/amd64`, `linux/arm64` (Pi 3/4/5 on 64-bit OS), `linux/armv7` (32-bit Raspberry Pi OS), `linux/armv6` (Pi Zero / Pi 1) |
| Server image | `linux/amd64`, `linux/arm64` |
| Installer | Debian, Raspberry Pi OS, Ubuntu |
| Requirements | Docker on each device; `git` for GitHub and Node.js projects |

## What is Beta or untested live

Beta means the feature is on the `dev` channel and may change. Several features have unit and integration tests but have **not yet been exercised end to end on real infrastructure**, including: Caddy domains and worker login, pull request previews through Caddy, Cloudflare Pages and Workers deploys, Cloudflare Tunnel management, the Cloudflare Mesh private network, server backup restore and cloud destinations, SSO with a real identity provider, Node.js builds with real Docker, adopted-container redeploys, cluster failover and standby promotion, disk partitioning and formatting, device rebuild from a gold image, and AI workspaces. Test these on non-critical devices first, and read the matching page in `docs/`.

Roadmap ideas: alerts to email and Discord, previews for fork pull requests, real VM support, deploying one project to several devices, and a GitHub App instead of a personal access token.

## Development

Requires Go and Node.js.

```sh
make dev-server     # API on :8080
make dev-web        # dashboard on :5173 with hot reload, proxying /api
make test           # go vet, go test, TypeScript typecheck and web tests
make all            # dashboard, server and agents for every architecture into bin/
```

| Path | What |
| --- | --- |
| `cmd/orchestrator-server`, `cmd/orchestrator-agent` | Entry points |
| `internal/api` | Wire types shared by server and agent |
| `internal/store` | SQLite persistence |
| `internal/server` | HTTP API, webhooks, health rules, metrics, `install.sh` |
| `internal/agent` | Heartbeat loop, Docker client, deployments, host metrics |
| `web/` | React, TypeScript and Tailwind dashboard, embedded in the server |

Pull requests target `dev`. CI runs vet, tests and the web typecheck. The full API is described at `/api/openapi.json` on a running server and tabulated in the [full guide](docs/GUIDE.md#api-overview).

## Documentation

- [Full guide](docs/GUIDE.md): detailed behaviour of backups, domains, previews, accounts, updates, Cloudflare, stacks, HTTPS, API reference and more
- [Releasing and channels](docs/RELEASING.md) · [Cluster and failover](docs/CLUSTER.md) · [Metrics](docs/METRICS.md)
- [Moving the server](docs/MOVING.md) · [Rebuilding devices](docs/REBUILD.md) · [Dedicated IP per worker](docs/DEDICATED_IP.md)
- [AI workspaces](docs/AI_WORKSPACE.md) · [Post-quantum status](docs/POST_QUANTUM.md)
