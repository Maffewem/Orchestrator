import { useEffect, useState, type ReactNode } from "react";
import { useLocation, useNavigate } from "react-router";
import { Archive, ArrowRightLeft, Bot, Cloud, Database, ShieldCheck, Github, Globe, KeyRound, Lock, Moon, Radar, Thermometer, HardDrive } from "lucide-react";
import { api, type Settings } from "../api";
import { settingsSections, useCrumbs } from "../components/Layout";
import { Badge, Button, Card, CardHeader, CodeBlock, ErrorNote, Field, Loading, PageHeader, inputClass, SecretInput, Toggle } from "../components/ui";
import { bytes, usePoll } from "../lib";
import { copyText } from "../clipboard";
import { getTheme, setTheme, type ThemeChoice } from "../theme";
import { setTechnical, useTechnical } from "../technical";
import { HTTPSSettings } from "../components/HTTPSSettings";
import { ErrorBoundary } from "../components/ErrorBoundary";
import { SSOSettings } from "../components/SSOSettings";
import { AIWorkspaceSetting } from "./aiworkspace/Setting";
import { AgentAddresses } from "../components/AgentAddresses";
import { MoveServerPanel } from "./MoveServer";
import { ServerBackupsPanel } from "../components/ServerBackups";
import { confirmDialog } from "../components/dialogs";
import { EnrolTokens } from "../components/Rebuild";
import { CloudflareDeploy } from "../components/CloudflareDeploy";

type SettingsId = (typeof settingsSections)[number][0] | "temperature" | "cfdeploy";

export default function SettingsPage() {
  useCrumbs([{ label: "Settings" }]);
  const settings = usePoll(api.settings, 0);
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [login, setLogin] = useState<string | null>(null);
  const [base, setBase] = useState<string | null>(null);
  const [baseMsg, setBaseMsg] = useState<string | null>(null);
  const [cfToken, setCfToken] = useState("");
  const [cfMsg, setCfMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [sslMsg, setSslMsg] = useState<string | null>(null);
  const [bkPw, setBkPw] = useState("");
  const [bkMsg, setBkMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [find, setFind] = useState("");
  const navigate = useNavigate();
  const { hash } = useLocation();

  const s = settings.data;
  if (!s) return <Loading />;
  const webhook = `${window.location.origin}${s.github.webhook_path}`;

  const save = async (value: string) => {
    setBusy(true);
    setError(null);
    try {
      const r = await api.setGitHubToken(value);
      setLogin(r.login ?? null);
      setToken("");
      settings.reload();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const cf = async (b: { token?: string; proxied?: boolean }, done: (r: Awaited<ReturnType<typeof api.setCloudflare>>) => string) => {
    setCfMsg(null);
    try {
      const r = await api.setCloudflare(b);
      setCfToken("");
      setCfMsg({ ok: true, text: done(r) });
      settings.reload();
    } catch (e) {
      setCfMsg({ ok: false, text: e instanceof Error ? e.message : String(e) });
    }
  };

  const setSSL = async (mode: "http" | "dns") => {
    setSslMsg(null);
    try {
      await api.setSSLMode(mode);
      settings.reload();
    } catch (e) {
      setSslMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const saveBackupPassword = async (value: string) => {
    setBkMsg(null);
    try {
      await api.setBackupPassword(value);
      setBkPw("");
      setBkMsg({ ok: true, text: value ? "Saved. New backups are encrypted with this password." : "Removed. New backups are not encrypted." });
      settings.reload();
    } catch (e) {
      setBkMsg({ ok: false, text: e instanceof Error ? e.message : String(e) });
    }
  };

  const setPlainKey = async (enabled: boolean) => {
    if (
      enabled &&
      !(await confirmDialog({
        title: "Include the secret key in unprotected backups?",
        message:
          "Anyone who gets a backup file will be able to read every secret in it (tokens, environment values, passwords). Setting a backup password is safer and also carries the key. Only continue if the files stay somewhere you fully control.",
        confirmLabel: "Include the key",
        danger: true,
      }))
    )
      return;
    setBkMsg(null);
    try {
      await api.setBackupPlainKey(enabled);
      settings.reload();
    } catch (e) {
      setBkMsg({ ok: false, text: e instanceof Error ? e.message : String(e) });
    }
  };

  const saveBase = async () => {
    setBaseMsg(null);
    try {
      const r = await api.setBaseDomain(base ?? s.base_domain);
      setBase(r.base_domain);
      setBaseMsg(r.base_domain ? "Saved. Workers now get name." + r.base_domain : "Saved. Built-in worker URLs are off.");
      settings.reload();
    } catch (e) {
      setBaseMsg(e instanceof Error ? e.message : String(e));
    }
  };

  // Typed by section so a new section without search words fails the build instead of the page.
  const keywords: Record<SettingsId, string> = {
    appearance: "appearance theme dark light technical details advanced logs expert",
    temperature: "temperature heat thermal warning critical alert",
    security: "security session lifetime password length https redirect",
    https: "https tls certificate lets encrypt dashboard hsts",
    sso: "sso single sign-on oidc cloudflare access google github login",
    github: "github token webhook repositories",
    cloudflare: "cloudflare dns token zone",
    cfdeploy: "cloudflare pages workers deploy account id wrangler",
    ssl: "ssl https certificates caddy",
    domains: "domains base domain wildcard",
    backups: "backup password encrypt",
    images: "image retention docker prune build cache keep versions",
    graphs: "graph history retention metrics cpu memory temperature sd card storage downsample days",
    serverbackup: "server backup restore database schedule download",
    mainserver: "main server move migrate promote device new server hand over standby",
    join: "join token tokens temporary enrolment enrol devices register card disk",
    agents: "server address agents ip url discovery offline recover network",
    aiworkspace: "ai workspaces workspace claude assistant beta",
  };
  const vis = (id: SettingsId) => !find.trim() || keywords[id].includes(find.trim().toLowerCase());

  return (
    <div className="max-w-3xl">
      <PageHeader title="Settings" />
      {/* The section list lives in the sidebar on wide screens; on phones and tablets it is a native picker here. */}
      <select
        aria-label="Jump to section"
        className={`${inputClass} mb-3 lg:hidden`}
        value={settingsSections.some(([id]) => hash === `#${id}`) ? hash.slice(1) : ""}
        onChange={(e) => {
          const id = e.target.value;
          if (!id) return;
          navigate({ hash: `#${id}` }, { replace: true });
          requestAnimationFrame(() => document.getElementById(`sec-${id}`)?.scrollIntoView({ block: "start", behavior: "smooth" }));
        }}
      >
        <option value="">Jump to section…</option>
        {settingsSections.filter(([id]) => vis(id)).map(([id, name]) => (
          <option key={id} value={id}>{name}</option>
        ))}
      </select>
      <input className={`${inputClass} mb-4 sm:max-w-xs`} type="search" placeholder="Search settings" aria-label="Search settings" value={find} onChange={(e) => setFind(e.target.value)} />
      {(Object.keys(keywords) as SettingsId[]).every((k) => !vis(k)) && <p className="mb-4 text-sm text-neutral-500">No settings match. Try a word such as token, domain or theme.</p>}
      <div className="space-y-6">
        {vis("appearance") && (
          <Collapsible
            id="appearance"
            defaultOpen={false}
            title={
              <span className="flex items-center gap-2">
                <Moon className="size-4" /> Appearance
              </span>
            }
            subtitle="Light or dark, and how much technical detail to show."
          >
            <AppearanceChoice />
          </Collapsible>
        )}
        {vis("temperature") && (
          <Collapsible
            id="temperature"
            defaultOpen={false}
            title={<span className="flex items-center gap-2"><Thermometer className="size-4" /> Device temperature</span>}
            subtitle="When a device raises a warning or critical alert for running hot."
            action={<Badge tone="ok">{s.temperature.warn_c}° / {s.temperature.crit_c}°C</Badge>}
          >
            <TemperatureSettings value={s.temperature} onSaved={() => settings.reload()} />
          </Collapsible>
        )}
        {vis("security") && (
          <Collapsible
            id="security"
            defaultOpen={false}
            title={
              <span className="flex items-center gap-2">
                <ShieldCheck className="size-4" /> Sign-in security
              </span>
            }
            subtitle="Session lifetime, password length and the HTTPS redirect."
            action={<Badge tone="ok">{s.security.session_hours >= 24 ? `${Math.round(s.security.session_hours / 24)} day sessions` : `${s.security.session_hours} hour sessions`}</Badge>}
          >
            <SecuritySettings value={s.security} onSaved={() => settings.reload()} />
          </Collapsible>
        )}
        {vis("https") && (
          <Collapsible
            id="https"
            defaultOpen={false}
            title={
              <span className="flex items-center gap-2">
                <Lock className="size-4" /> Dashboard HTTPS
              </span>
            }
            subtitle="A certificate for this dashboard, uploaded or issued automatically."
            action={s.https.listening ? <Badge tone="ok">{s.https.mode === "auto" ? "Automatic" : "Uploaded cert"}</Badge> : <Badge>Plain HTTP</Badge>}
          >
            <HTTPSSettings value={s.https} onSaved={() => settings.reload()} />
          </Collapsible>
        )}
        {vis("sso") && (
          <Collapsible
            id="sso"
            defaultOpen={false}
            title={
              <span className="flex items-center gap-2">
                <KeyRound className="size-4" /> Single sign-on
              </span>
            }
            subtitle="Let people sign in with GitHub, Cloudflare Access or another OpenID Connect provider."
            action={s.sso.github.enabled || s.sso.oidc.enabled ? <Badge tone="ok">On</Badge> : <Badge>Off</Badge>}
          >
            <ErrorBoundary inline><SSOSettings value={s.sso} onSaved={() => settings.reload()} /></ErrorBoundary>
          </Collapsible>
        )}
        {vis("aiworkspace") && (
          <Collapsible id="aiworkspace" defaultOpen={false} title={<span className="flex items-center gap-2"><Bot className="size-4" /> AI workspaces (Beta)</span>}
            subtitle="A worker that runs Claude Code in tmux and manages other workers through its own limited key. Off by default.">
            <ErrorBoundary inline><AIWorkspaceSetting /></ErrorBoundary>
          </Collapsible>
        )}
        {vis("github") && (
        <Collapsible
          id="github"
          defaultOpen={!s.github.connected}
          openLabel="Set up"
            title={
              <span className="flex items-center gap-2">
                <Github className="size-4" /> GitHub
              </span>
            }
            subtitle="Deploy from repositories and redeploy on every push."
            action={s.github.connected ? <Badge tone="ok">Connected{login ? ` as ${login}` : ""}</Badge> : <Badge>Not connected</Badge>}
        >
          <div className="space-y-6 p-5">
            <div>
              <p className="mb-2 text-sm font-medium">1. Access token</p>
              <div className="mb-3">
                <Help title="How to create the token">
                  <p>
                    Create a fine-grained personal access token with read-only <b>Contents</b> and <b>Metadata</b> access to the repositories you want to
                    deploy. It is used to list repositories, read commits and clone private repositories on your devices. Public repositories work without one.
                  </p>
                </Help>
              </div>
              <div className="flex gap-2">
                <SecretInput
                  className={inputClass}
                  placeholder={s.github.connected ? "Paste a new token to replace the current one" : "github_pat_…"}
                  value={token}
                  onChange={(e) => setToken(e.target.value)}
                />
                <Button variant="primary" loading={busy} disabled={!token.trim()} onClick={() => save(token)}>
                  Connect
                </Button>
                {s.github.connected && (
                  <Button variant="danger" onClick={() => save("")}>
                    Disconnect
                  </Button>
                )}
              </div>
              {error && (
                <div className="mt-3">
                  <ErrorNote>{error}</ErrorNote>
                </div>
              )}
            </div>
            <div>
              <p className="mb-2 text-sm font-medium">2. Push webhook</p>
              <div className="mb-3">
                <Help title="How to add the webhook">
                  <p>
                    In each repository go to <b>Settings → Webhooks → Add webhook</b>, use content type <code>application/json</code>, the secret
                    below, and the <b>Just the push event</b> option. The dashboard must be reachable from GitHub for this to work.
                  </p>
                </Help>
              </div>
              <div className="space-y-3">
                <Field label="Payload URL">
                  <CodeBlock code={webhook} />
                </Field>
                <Field label="Secret">
                  <SecretBlock value={s.github.webhook_secret} />
                </Field>
              </div>
            </div>
          </div>
        </Collapsible>
        )}

        {vis("cloudflare") && (
        <Collapsible
          id="cloudflare"
          defaultOpen={!s.cloudflare.connected}
          openLabel="Set up"
            title={
              <span className="flex items-center gap-2">
                <Cloud className="size-4" /> Cloudflare
              </span>
            }
            subtitle="Create and update DNS records for your workers automatically."
            action={s.cloudflare.connected ? <Badge tone="ok">Connected</Badge> : <Badge>Not connected</Badge>}
        >
          <div className="space-y-3 p-5">
            <Help title="How to create the token">
              <p>
                Create an API token at <b>Cloudflare → My Profile → API Tokens</b> with <b>Zone → Zone → Read</b> and <b>Zone → DNS → Edit</b> on the zones you use. The
                token is stored on this server and sent to a device only when SSL uses the DNS challenge.
              </p>
            </Help>
            <div className="flex gap-2">
              <SecretInput
                className={inputClass}
                autoComplete="off"
                placeholder={s.cloudflare.connected ? "Paste a new token to replace the current one" : "Cloudflare API token"}
                value={cfToken}
                onChange={(e) => setCfToken(e.target.value)}
              />
              <Button variant="primary" disabled={!cfToken.trim()} onClick={() => cf({ token: cfToken }, (r) => `Token verified. Zones: ${r.zones?.length ? r.zones.join(", ") : "none visible to this token"}.`)}>
                {s.cloudflare.connected ? "Replace" : "Connect"}
              </Button>
              {s.cloudflare.connected && (
                <Button variant="danger" onClick={async () => (await confirmDialog({ title: "Disconnect Cloudflare?", message: "Existing DNS records stay; SSL goes back to the default challenge.", confirmLabel: "Disconnect", danger: true })) && cf({}, () => "Disconnected.")}>
                  Disconnect
                </Button>
              )}
            </div>
            {s.cloudflare.connected && (
              <label className="flex items-center gap-2 text-sm">
                <input type="checkbox" checked={s.cloudflare.proxied} onChange={(e) => cf({ proxied: e.target.checked }, () => "Saved.")} />
                Proxy records through Cloudflare (orange cloud)
              </label>
            )}
            {cfMsg && (cfMsg.ok ? <p className="text-sm text-neutral-600">{cfMsg.text}</p> : <ErrorNote>{cfMsg.text}</ErrorNote>)}
            <Help title="What gets created">
            <ul className="list-disc space-y-1 pl-5">
              <li>Each hostname a device serves gets an A record pointing at that device's first IPv4 address. Existing A records are updated; a name that already has a CNAME is left alone, and records are never deleted.</li>
              <li>Records point at the address the device reports, which is often a private LAN address. That works on your network; for access from outside, port-forward or use a public address.</li>
            </ul>
            </Help>
          </div>
        </Collapsible>
        )}
        {vis("cfdeploy") && (
        <Collapsible
          id="cfdeploy"
          defaultOpen={false}
          title={
            <span className="flex items-center gap-2">
              <Cloud className="size-4" /> Cloudflare Pages &amp; Workers
            </span>
          }
          subtitle="Build projects here and deploy them to Cloudflare, then watch them from the dashboard."
          action={s.cloudflare.deploy.configured ? <Badge tone="ok">Connected</Badge> : <Badge>Not connected</Badge>}
        >
          <CloudflareDeploy s={s} reload={settings.reload} />
        </Collapsible>
        )}
        {vis("ssl") && (
        <Collapsible
          id="ssl"
          defaultOpen={false}
            title={
              <span className="flex items-center gap-2">
                <Lock className="size-4" /> SSL
              </span>
            }
            subtitle="How each device's proxy gets HTTPS certificates (Let's Encrypt, via Caddy)."
            action={<Badge tone="ok">{s.ssl_mode === "dns" ? "DNS challenge" : "HTTP challenge"}</Badge>}
        >
          <div className="space-y-3 p-5">
            {(
              [
                ["http", "HTTP challenge (default)", "Needs ports 80 and 443 on the device reachable from the internet and DNS pointing straight at it."],
                ["dns", "Cloudflare DNS challenge", "Proves ownership through a DNS record, so ports can stay closed and it works behind the Cloudflare proxy. Needs Cloudflare connected above."],
              ] as const
            ).map(([mode, label, text]) => (
              <label key={mode} className="flex cursor-pointer items-start gap-2 text-sm">
                <input type="radio" className="mt-1" name="ssl" checked={s.ssl_mode === mode} disabled={mode === "dns" && !s.cloudflare.connected} onChange={() => setSSL(mode)} />
                <span>
                  <span className="font-medium">{label}</span>
                  <br />
                  <span className="text-neutral-500">{text}</span>
                </span>
              </label>
            ))}
            {sslMsg && <ErrorNote>{sslMsg}</ErrorNote>}
            <p className="text-sm text-neutral-500">
              The DNS challenge runs a Caddy build that includes the Cloudflare module (<code>ghcr.io/caddybuilds/caddy-cloudflare</code>). Switching modes recreates the proxy container on each device, keeping its certificates.
            </p>
          </div>
        </Collapsible>
        )}
        {vis("domains") && (
        <Collapsible
          id="domains"
          defaultOpen={!s.base_domain}
            title={
              <span className="flex items-center gap-2">
                <Globe className="size-4" /> Domains
              </span>
            }
            subtitle="Every worker gets name.<base domain>. Point a wildcard DNS record at your device, or add records per worker."
        >
          <div className="p-5">
            <p className="mb-1 text-sm font-medium">Base domain</p>
            <div className="flex gap-2">
              <input className={inputClass} placeholder="example.com" value={base ?? s.base_domain} onChange={(e) => setBase(e.target.value)} />
              <Button variant="primary" onClick={saveBase}>
                Save
              </Button>
            </div>
            {baseMsg && <p className="mt-2 text-sm text-neutral-600">{baseMsg}</p>}
          </div>
        </Collapsible>
        )}
        {vis("agents") && (
        <Collapsible
          id="agents"
          defaultOpen={false}
            title={
              <span className="flex items-center gap-2">
                <Radar className="size-4" /> Server connectivity
              </span>
            }
            subtitle="How each device reaches this server, and what happens when an address changes."
        >
          <AgentAddresses urls={s.agent_urls ?? []} onSaved={settings.reload} />
        </Collapsible>
        )}
        {vis("backups") && (
        <Collapsible
          id="backups"
          defaultOpen={false}
            title={
              <span className="flex items-center gap-2">
                <Archive className="size-4" /> Backup password
              </span>
            }
            subtitle="Optional. With a password set, new backups are encrypted (AES-256) before they are written to disk."
            action={s.backup_password_set ? <Badge tone="ok">Encrypting</Badge> : <Badge>Off</Badge>}
        >
          <div className="space-y-3 p-5">
            <div className="flex gap-2">
              <SecretInput
                className={inputClass}
                autoComplete="new-password"
                placeholder={s.backup_password_set ? "Enter a new password to replace the current one" : "At least 8 characters"}
                value={bkPw}
                onChange={(e) => setBkPw(e.target.value)}
              />
              <Button variant="primary" disabled={bkPw.length === 0} onClick={() => saveBackupPassword(bkPw)}>
                {s.backup_password_set ? "Change" : "Set"}
              </Button>
              {s.backup_password_set && (
                <Button
                  variant="danger"
                  onClick={async () => (await confirmDialog({ title: "Stop encrypting new backups?", message: "Backups already made stay encrypted and need this password to restore.", confirmLabel: "Remove password", danger: true })) && saveBackupPassword("")}
                >
                  Remove
                </Button>
              )}
            </div>
            {!s.backup_password_set && (
              <div className="rounded-md border border-amber-300 bg-amber-50 p-3 text-sm text-amber-900">
                <p>
                  Without a password, backups do not include the secret key. Restoring one on a new server leaves stored secrets (join token, environment values, tokens) unreadable unless you also keep this server's key file. Set a password above, or tick the box below.
                </p>
                <label className="mt-2 flex items-center gap-2">
                  <input type="checkbox" checked={!!s.backup_plain_key} onChange={(e) => setPlainKey(e.target.checked)} />
                  Include the secret key in unprotected backups (anyone with the file can read every secret)
                </label>
              </div>
            )}
            {bkMsg && (bkMsg.ok ? <p className="text-sm text-neutral-600">{bkMsg.text}</p> : <ErrorNote>{bkMsg.text}</ErrorNote>)}
            <Help title="What this protects">
            <ul className="list-disc space-y-1 pl-5">
              <li>The password is kept on this server so scheduled backups can run and the dashboard can restore and download them. What it protects is the backup files on disk and any copy of them taken elsewhere.</li>
              <li>Changing it does not re-encrypt old backups: restoring one needs the password it was made with, so keep the old password until those backups are gone. There is no way to recover a lost password.</li>
              <li>
                To open an encrypted copy without this server: <code>ORCH_BACKUP_PASSWORD=… orchestrator-server decrypt-backup -in x.tar.gz.enc -out x.tar.gz</code>
              </li>
            </ul>
            </Help>
          </div>
        </Collapsible>
        )}
        {vis("images") && (
          <Collapsible
            id="images"
            defaultOpen={false}
            title={<span className="flex items-center gap-2"><HardDrive className="size-4" /> Image retention</span>}
            subtitle="How many old worker images each device keeps, and when unused Docker images and build cache are pruned."
            action={<Badge tone="ok">keep {s.docker_gc.keep || "all"}{s.docker_gc.max_gb ? ` · ${s.docker_gc.max_gb} GB` : ""}</Badge>}
          >
            <ImageRetentionSettings value={s.docker_gc} onSaved={() => settings.reload()} />
          </Collapsible>
        )}
        {vis("graphs") && (
          <Collapsible
            id="graphs"
            defaultOpen={false}
            title={<span className="flex items-center gap-2"><Thermometer className="size-4" /> Graph history</span>}
            subtitle="How long each device's CPU, memory, disk, temperature, network and power graphs are kept."
          >
            <GraphHistorySettings />
          </Collapsible>
        )}
        {vis("serverbackup") && (
          <Collapsible
            id="serverbackup"
            defaultOpen={false}
            title={
              <span className="flex items-center gap-2">
                <Database className="size-4" /> Server backup
              </span>
            }
            subtitle="Back up Orchestrator itself: users, projects, settings and history."
          >
            <ServerBackupsPanel />
          </Collapsible>
        )}
        {vis("mainserver") && (
          <Collapsible
            id="mainserver"
            defaultOpen={false}
            title={
              <span className="flex items-center gap-2">
                <ArrowRightLeft className="size-4" /> Server migration
              </span>
            }
            subtitle="Promote another device to run the dashboard and its data."
          >
            <MoveServerPanel />
          </Collapsible>
        )}
        {vis("join") && (
        <Collapsible
          id="join"
          defaultOpen={false}
            title={
              <span className="flex items-center gap-2">
                <KeyRound className="size-4" /> Join tokens
              </span>
            }
            subtitle="How new devices register. Each device then gets its own credential. Use a temporary token for cards, drives and rebuilt disks."
            action={
              <Button
                size="sm"
                onClick={async () => {
                  if (!(await confirmDialog({ title: "Rotate the join token?", message: "Install commands you've already copied will stop working.", confirmLabel: "Rotate", danger: true }))) return;
                  await api.rotateJoinToken();
                  settings.reload();
                }}
              >
                Rotate
              </Button>
            }
        >
          <div className="p-5 pb-0">
            <h3 className="mb-1 text-sm font-semibold">Permanent join token</h3>
            <p className="mb-2 text-xs text-neutral-500">Used by the Add device command. Rotate it if it leaks; registered devices keep working.</p>
            <SecretBlock value={s.join_token} />
          </div>
          <div className="mt-2 border-t border-neutral-100">
            <EnrolTokens />
          </div>
        </Collapsible>
        )}

        <Card>
          <CardHeader title="About" />
          <dl className="space-y-2 p-5 text-sm">
            <div className="flex justify-between">
              <dt className="text-neutral-500">Version</dt>
              <dd>{s.version}</dd>
            </div>
            <div className="flex justify-between">
              <dt className="text-neutral-500">Agent heartbeat</dt>
              <dd>every {s.heartbeat_interval_seconds}s</dd>
            </div>
          </dl>
        </Card>
      </div>
    </div>
  );
}

/** A settings card that opens and closes, and opens itself when the sidebar links to it (/settings#id). */
function Collapsible({
  id,
  title,
  subtitle,
  action,
  defaultOpen,
  openLabel = "Manage",
  children,
}: {
  id: string;
  title: ReactNode;
  subtitle?: ReactNode;
  action?: ReactNode;
  defaultOpen: boolean;
  openLabel?: string;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(defaultOpen);
  const { hash } = useLocation();
  useEffect(() => {
    if (hash !== `#${id}`) return;
    setOpen(true);
    requestAnimationFrame(() => document.getElementById(`sec-${id}`)?.scrollIntoView({ block: "start", behavior: "smooth" }));
  }, [hash, id]);
  return (
    <section id={`sec-${id}`} className="scroll-mt-20">
      <Card>
        <CardHeader
          title={title}
          subtitle={subtitle}
          action={
            <span className="flex items-center gap-2">
              {action}
              <Button size="sm" aria-expanded={open} onClick={() => setOpen(!open)}>
                {open ? "Close" : openLabel}
              </Button>
            </span>
          }
        />
        {open && children}
      </Card>
    </section>
  );
}

/** Setup steps and background reading, tucked away once the section is working. */
function Help({ title, children }: { title: string; children: ReactNode }) {
  return (
    <details className="rounded-lg border border-neutral-200 bg-neutral-50">
      <summary className="cursor-pointer px-3 py-2.5 text-sm font-medium">{title}</summary>
      <div className="space-y-2 px-3 pb-3 text-sm text-neutral-500">{children}</div>
    </details>
  );
}

/** A secret shown as dots until asked for, so it cannot be read off a shared screen by accident. */
function SecretBlock({ value }: { value: string }) {
  const [shown, setShown] = useState(false);
  const [copied, setCopied] = useState(false);
  return (
    <div className="flex items-center gap-2 code-surface rounded-lg py-2 pl-3 pr-2 font-mono text-xs">
      <span className="min-w-0 flex-1 break-all">{shown ? value : "•".repeat(28)}</span>
      <button className="shrink-0 rounded-md bg-white/10 px-3 py-3 sm:px-2.5 sm:py-1.5 hover:bg-white/20" onClick={() => setShown(!shown)}>
        {shown ? "Hide" : "Reveal"}
      </button>
      <button
        className="shrink-0 rounded-md bg-white/10 px-3 py-3 sm:px-2.5 sm:py-1.5 hover:bg-white/20"
        onClick={async () => {
          if (await copyText(value)) {
            setCopied(true);
            setTimeout(() => setCopied(false), 1500);
          }
        }}
      >
        {copied ? "Copied" : "Copy"}
      </button>
    </div>
  );
}

function AppearanceChoice() {
  const technical = useTechnical();
  const [choice, setChoice] = useState<ThemeChoice>(getTheme());
  return (
    <div className="space-y-3 p-5">
      {(
        [
          ["light", "Light", "Always light."],
          ["dark", "Dark", "Always dark."],
          ["auto", "Auto", "Follows this device's setting."],
        ] as const
      ).map(([v, label, text]) => (
        <label key={v} className="flex cursor-pointer items-start gap-2 text-sm">
          <input
            type="radio"
            className="mt-1"
            name="theme"
            checked={choice === v}
            onChange={() => {
              setChoice(v);
              setTheme(v);
            }}
          />
          <span>
            <span className="font-medium">{label}</span>
            <br />
            <span className="text-neutral-500">{text}</span>
          </span>
        </label>
      ))}
      <p className="text-sm text-neutral-500">Saved in this browser, so each device can use its own.</p>
      <div className="flex items-center justify-between gap-6 border-t border-neutral-200 pt-4">
        <div>
          <p className="text-sm font-medium">Show technical details</p>
          <p className="mt-0.5 text-sm text-neutral-500">Opens the steps and log of a failed deployment without an extra tap.</p>
        </div>
        <Toggle checked={technical} onChange={setTechnical} label="Show technical details" />
      </div>
    </div>
  );
}

const lifetimes: [number, string][] = [[1, "1 hour"], [8, "8 hours"], [24, "1 day"], [168, "7 days"], [336, "14 days"], [720, "30 days"], [2160, "90 days"]];

function GraphHistorySettings() {
  const cur = usePoll(() => api.deviceMetricsSettings(), 60000);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const v = cur.data;
  if (!v) return <div className="p-5"><Loading /></div>;
  const set = async (days: number) => {
    setMsg(null);
    try {
      await api.setDeviceMetricsSettings(days);
      setMsg({ ok: true, text: days < v.retention_days ? "Saved. History older than that has been removed." : "Saved." });
      cur.reload();
    } catch (e) {
      setMsg({ ok: false, text: e instanceof Error ? e.message : String(e) });
    }
  };
  const label = (d: number) => (d === 1 ? "1 day" : `${d} days`);
  return (
    <div className="space-y-4 p-5">
      <p className="text-sm text-neutral-500">
        Every heartbeat is kept in memory for the live hour. It is also stored in the server's database as averages so graphs survive a restart and can look further back: one-minute points for
        24 hours, five-minute points for 7 days, and hourly points for as long as you choose below (shorter choices also shorten the finer steps). Peaks are kept for temperature, kernel out-of-memory kills and power flags.
        Container and request graphs have their own retention on each worker.
      </p>
      <Field label="Keep device history for" hint={`Using ${bytes(v.bytes)} now across ${v.rows.toLocaleString()} stored points. Estimated at most ${bytes(v.per_device_bytes[v.choices.indexOf(v.retention_days)] ?? 0)} per device at this setting.`}>
        <select className={`${inputClass} max-w-xs`} value={v.retention_days} onChange={(e) => set(Number(e.target.value))}>
          {v.choices.map((d, i) => (
            <option key={d} value={d}>{label(d)} (about {bytes(v.per_device_bytes[i])} per device)</option>
          ))}
        </select>
      </Field>
      {msg && <p className={`text-sm ${msg.ok ? "text-emerald-700" : "text-red-700"}`}>{msg.text}</p>}
    </div>
  );
}

function ImageRetentionSettings({ value, onSaved }: { value: Settings["docker_gc"]; onSaved: () => void }) {
  const [v, setV] = useState(value);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const save = async () => {
    setMsg(null);
    try {
      const { next_run: _n, ...body } = v;
      await api.setDockerGC(body);
      setMsg({ ok: true, text: "Saved. Applies to the next deployment and the next scheduled prune." });
      onSaved();
    } catch (e) {
      setMsg({ ok: false, text: e instanceof Error ? e.message : String(e) });
    }
  };
  return (
    <div className="space-y-4 p-5">
      <p className="text-sm text-neutral-500">
        Every commit of a GitHub project builds a new image on the device, and pulling a moved tag leaves the old layers behind. After each deployment the device removes
        a worker's older built images beyond the limits below. The running image is never removed, and a removed version is rebuilt from its commit if you roll back to it.
        Devices need the updated agent.
      </p>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Versions to keep per worker" hint="0 keeps every version. 3 keeps the newest three, including the running one.">
          <input className={`${inputClass} max-w-[8rem]`} type="number" min={0} max={100} value={v.keep} onChange={(e) => setV({ ...v, keep: Number(e.target.value) })} />
        </Field>
        <Field label="Size budget per device (GB)" hint="0 for none. Over the budget, the oldest versions go first; the newest of each worker always stays.">
          <input className={`${inputClass} max-w-[8rem]`} type="number" min={0} value={v.max_gb} onChange={(e) => setV({ ...v, max_gb: Number(e.target.value) })} />
        </Field>
        <Field label="Scheduled prune">
          <select className={`${inputClass} max-w-xs`} value={v.mode} onChange={(e) => setV({ ...v, mode: e.target.value as typeof v.mode })}>
            <option value="off">Off</option>
            <option value="daily">Daily</option>
            <option value="weekly">Weekly</option>
          </select>
        </Field>
        {v.mode !== "off" && (
          <Field label="Time (HH:MM)" hint={`Time zone ${v.tz}.${value.next_run ? ` Next run ${new Date(value.next_run).toLocaleString()}.` : ""}`}>
            <input className={`${inputClass} max-w-[8rem]`} value={v.time} onChange={(e) => setV({ ...v, time: e.target.value })} />
          </Field>
        )}
        {v.mode === "weekly" && (
          <Field label="Day">
            <select className={`${inputClass} max-w-xs`} value={v.weekday} onChange={(e) => setV({ ...v, weekday: Number(e.target.value) })}>
              {["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"].map((d, i) => <option key={d} value={i}>{d}</option>)}
            </select>
          </Field>
        )}
      </div>
      {v.mode !== "off" && (
        <div className="space-y-2 text-sm">
          <label className="flex items-center gap-2"><input type="checkbox" checked={v.dangling} onChange={(e) => setV({ ...v, dangling: e.target.checked })} /> Remove untagged images</label>
          <label className="flex flex-wrap items-center gap-2">
            <input type="checkbox" checked={v.build_cache} onChange={(e) => setV({ ...v, build_cache: e.target.checked })} /> Remove build cache older than
            <input className={`${inputClass} w-20`} type="number" min={1} value={v.cache_days} onChange={(e) => setV({ ...v, cache_days: Number(e.target.value) })} /> days
          </label>
        </div>
      )}
      <div className="flex flex-wrap items-center gap-3">
        <Button onClick={save}>Save</Button>
        {msg && (msg.ok ? <span className="text-sm text-ok">{msg.text}</span> : <ErrorNote>{msg.text}</ErrorNote>)}
      </div>
    </div>
  );
}

function TemperatureSettings({ value, onSaved }: { value: Settings["temperature"]; onSaved: () => void }) {
  const [warn, setWarn] = useState(value.warn_c);
  const [crit, setCrit] = useState(value.crit_c);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const save = async () => {
    setMsg(null);
    try {
      await api.setTemperature({ warn_c: warn, crit_c: crit });
      setMsg({ ok: true, text: "Saved. Applies to every device straight away." });
      onSaved();
    } catch (e) {
      setMsg({ ok: false, text: e instanceof Error ? e.message : String(e) });
    }
  };
  return (
    <div className="space-y-4 p-5">
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Warning at (°C)" hint="The hottest sensor on a device reaching this raises a warning in Needs attention and the alerts bell.">
          <input className={`${inputClass} max-w-[8rem]`} type="number" min={30} max={149} value={warn} onChange={(e) => setWarn(Number(e.target.value))} />
        </Field>
        <Field label="Critical at (°C)" hint="Raises a critical alert. A Raspberry Pi starts throttling near 80°C and shuts down near 85°C.">
          <input className={`${inputClass} max-w-[8rem]`} type="number" min={31} max={150} value={crit} onChange={(e) => setCrit(Number(e.target.value))} />
        </Field>
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <Button onClick={save}>Save</Button>
        {msg && (msg.ok ? <span className="text-sm text-ok">{msg.text}</span> : <ErrorNote>{msg.text}</ErrorNote>)}
      </div>
    </div>
  );
}

function SecuritySettings({ value, onSaved }: { value: Settings["security"]; onSaved: () => void }) {
  const [hours, setHours] = useState(value.session_hours);
  const [minLen, setMinLen] = useState(value.min_password);
  const [force, setForce] = useState(value.force_https);
  const [agentsHTTPS, setAgentsHTTPS] = useState(value.require_https_agents);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const save = async () => {
    setMsg(null);
    try {
      await api.setSecurity({ session_hours: hours, min_password: minLen, force_https: force, require_https_agents: agentsHTTPS });
      setMsg({ ok: true, text: "Saved. New sign-ins use these settings." });
      onSaved();
    } catch (e) {
      setMsg({ ok: false, text: e instanceof Error ? e.message : String(e) });
    }
  };
  const options = lifetimes.some(([h]) => h === hours) ? lifetimes : [...lifetimes, [hours, `${hours} hours`] as [number, string]];
  return (
    <div className="space-y-4 p-5">
      <Field label="Session lifetime" hint="People must sign in again after this long. Existing sessions keep their old expiry.">
        <select className={`${inputClass} max-w-xs`} value={hours} onChange={(e) => setHours(Number(e.target.value))}>
          {options.map(([h, l]) => (
            <option key={h} value={h}>{l}</option>
          ))}
        </select>
      </Field>
      <Field label="Minimum password length" hint="Applies to new and changed passwords.">
        <input className={`${inputClass} max-w-[8rem]`} type="number" min={8} max={64} value={minLen} onChange={(e) => setMinLen(Number(e.target.value))} />
      </Field>
      <label className="flex cursor-pointer items-start gap-2 text-sm">
        <input type="checkbox" className="mt-1" checked={force} onChange={(e) => setForce(e.target.checked)} />
        <span>
          <span className="font-medium">Redirect HTTP to HTTPS</span>
          <br />
          <span className="text-neutral-500">Browsers on plain HTTP are sent to the HTTPS address. Agents, webhooks and the installer are not redirected. Turn it on while you are viewing the dashboard over HTTPS, for example behind a reverse proxy or tunnel.</span>
        </span>
      </label>
      <label className="flex cursor-pointer items-start gap-2 text-sm">
        <input type="checkbox" className="mt-1" checked={agentsHTTPS} onChange={(e) => setAgentsHTTPS(e.target.checked)} />
        <span>
          <span className="font-medium">Require HTTPS for agents</span>
          <br />
          <span className="text-neutral-500">The server refuses agents that connect over plain HTTP. Every online device must already be connected over HTTPS, otherwise saving lists the ones that would be cut off. To switch a device over, open the dashboard on HTTPS and re-run the install command there.</span>
        </span>
      </label>
      <div className="flex items-center gap-3">
        <Button onClick={save}>Save</Button>
        {msg && (msg.ok ? <span className="text-sm text-ok">{msg.text}</span> : <ErrorNote>{msg.text}</ErrorNote>)}
      </div>
    </div>
  );
}
