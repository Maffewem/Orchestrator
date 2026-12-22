import { useEffect, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { AlertTriangle, Check, SquareTerminal, Trash2 } from "lucide-react";
import { useCrumbs } from "../../components/Layout";
import EnvEditor from "../../components/EnvEditor";
import { envText, normalizeEnv } from "../../env";
import { Shell } from "../../components/Streams";
import { openWorkspaceTerminal } from "../../components/TerminalWindow";
import { Badge, Button, Card, CardHeader, Empty, ErrorNote, Field, Loading, PageHeader, SecretInput, Table, Td, Toggle, inputClass } from "../../components/ui";
import { confirmDialog } from "../../components/dialogs";
import { useMe } from "../../components/auth";
import { ago, cx, usePoll } from "../../lib";
import { aiApi, type WSMode, type Workspace } from "./api";
import { MODES } from "./modes";
import PowerControls from "../../components/PowerControls";
import { WorkspaceClusterSettings } from "./ClusterCard";
import SSHCard from "./SSHCard";

type Tab = "overview" | "terminal" | "permissions" | "projects" | "approvals" | "activity";

export default function AIWorkspacePage() {
  const { id = "" } = useParams();
  const me = useMe();
  const nav = useNavigate();
  const [params] = useSearchParams();
  const [tab, setTab] = useState<Tab>(params.get("tab") === "terminal" ? "terminal" : "overview");
  const [openErr, setOpenErr] = useState<string | null>(null);
  const data = usePoll(() => aiApi.get(id), 8000, [id]);
  const w = data.data?.workspace;
  useCrumbs([{ label: "AI workspaces", to: "/ai-workspaces" }, { label: w?.name ?? "…" }]);
  if (data.error && !w) return <ErrorNote>{data.error}</ErrorNote>;
  if (!w) return <Loading />;
  const admin = me?.role === "admin";
  const tabs: [Tab, string][] = [["overview", "Overview"], ...(admin ? [["terminal", "Open terminal"] as [Tab, string]] : []), ["permissions", "Permissions"], ["projects", `Created projects (${w.projects})`], ["approvals", w.pending_approvals ? `Approvals (${w.pending_approvals})` : "Approvals"], ["activity", "Activity"]];
  const remove = async () => {
    if (!(await confirmDialog({ title: `Delete workspace ${w.name}?`, message: "Its containers and key are removed and the key stops working. Its volumes (work files and Claude's settings) and the projects it created are kept.", confirmLabel: "Delete workspace", danger: true }))) return;
    await aiApi.remove(w.id);
    nav("/ai-workspaces");
  };
  return (
    <div className="max-w-5xl">
      <PageHeader
        back={{ to: "/ai-workspaces", label: "AI workspaces" }}
        title={<span className="flex items-center gap-3">{w.name}<Badge tone={w.state === "running" ? "ok" : "neutral"}>{w.state}</Badge><Badge tone="info">Beta</Badge></span>}
        description={`${w.device_name ?? w.device_id} · ${MODES.find((m) => m.id === w.config.mode)?.title}`}
        actions={admin ? <div className="flex gap-2"><Button variant="primary" icon={<SquareTerminal className="size-4" />} disabled={w.state !== "running"} onClick={() => openWorkspaceTerminal(w).catch((e) => setOpenErr(e instanceof Error ? e.message : String(e)))}>Open terminal</Button><Button variant="danger" icon={<Trash2 className="size-4" />} onClick={remove}>Delete</Button></div> : undefined}
      />
      {openErr && <div className="mb-4"><ErrorNote>{openErr}</ErrorNote></div>}
      {w.pending_approvals > 0 && tab !== "approvals" && (
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-amber-200 bg-amber-50 px-4 py-3 text-sm">
          <span className="flex items-center gap-2"><AlertTriangle className="size-4" /><b>{w.pending_approvals} request{w.pending_approvals > 1 ? "s" : ""}</b> waiting for an administrator.</span>
          <Button size="sm" variant="primary" onClick={() => setTab("approvals")}>Review</Button>
        </div>
      )}
      <div className="mb-4 flex flex-wrap gap-1" role="tablist">
        {tabs.map(([t, label]) => <Button key={t} role="tab" aria-selected={tab === t} variant={tab === t ? "primary" : "secondary"} onClick={() => setTab(t)}>{label}</Button>)}
      </div>
      {tab === "overview" && <><Overview w={w} onChanged={data.reload} /><ClaudeCard w={w} admin={admin} onChanged={data.reload} /></>}
      {tab === "terminal" && admin && <Terminal w={w} />}
      {tab === "permissions" && <Permissions w={w} admin={admin} onChanged={data.reload} />}
      {tab === "projects" && <Projects created={data.data?.created ?? []} />}
      {tab === "approvals" && <Approvals w={w} admin={admin} onChanged={data.reload} />}
      {tab === "activity" && <Activity id={w.id} />}
    </div>
  );
}

function Overview({ w, onChanged }: { w: Workspace; onChanged: () => void }) {
  const [error, setError] = useState<string | null>(null);
  const mode = MODES.find((m) => m.id === w.config.mode)!;
  const rows: [string, string][] = [
    ["Device", w.device_name ?? w.device_id], ["Image", w.config.image], ["Docker access", mode.title],
    ["CPU limit", w.config.cpus ? `${w.config.cpus} cores` : "none"], ["Memory limit", w.config.memory_mb ? `${w.config.memory_mb} MB` : "none"],
    ["Claude credential", w.config.credential === "ANTHROPIC_API_KEY" ? "API key (encrypted)" : "Subscription token (encrypted)"], ["Created", `${ago(w.created_at)} by ${w.created_by}`],
  ];
  return (
    <Card>
      <CardHeader title="Workspace" subtitle="This is an ordinary worker with a tmux session inside, so logs, metrics, restarts and backups work from its worker page." action={<div className="flex items-center gap-2">{w.container_id && <PowerControls deviceId={w.device_id} containerId={w.container_id} name={w.container ?? "this workspace"} state={w.state} onError={setError} onDone={onChanged} />}{w.container && <Link to={`/workers/${w.device_id}/${w.container}`}><Button size="sm">Worker page</Button></Link>}</div>} />
      {error && <div className="px-5 pt-4"><ErrorNote>{error}. Stopping and starting needs the device's agent to be up to date; if it is offline or old, update it from the Updates page.</ErrorNote></div>}
      {!w.container_id && w.state !== "missing" && <p className="px-5 pt-4 text-sm text-neutral-500">The workspace container does not exist on the device yet, so it cannot be started from here. Saving its Permissions redeploys it.</p>}
      <dl className="grid grid-cols-[9rem_1fr] gap-y-2 p-5 text-sm">
        {rows.map(([k, v]) => <><dt key={k} className="text-neutral-500">{k}</dt><dd key={k + v} className="break-all">{v}</dd></>)}
      </dl>
    </Card>
  );
}

function ClaudeCard({ w, admin, onChanged }: { w: Workspace; admin: boolean; onChanged: () => void }) {
  const c = w.config.claude;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const run = async (body: Parameters<typeof aiApi.claude>[1]) => {
    setBusy(true);
    setError(null);
    try { await aiApi.claude(w.id, body); onChanged(); } catch (e) { setError(e instanceof Error ? e.message : String(e)); } finally { setBusy(false); }
  };
  const running = w.state === "running";
  const behind = !!c?.latest && !!c.version && c.latest !== c.version;
  const pending = !!c?.version && !!c.running && c.running !== c.version;
  const queued = w.config.claude_request;
  return (
    <Card className="mt-4">
      <CardHeader title="Claude Code" subtitle="Updates install into the workspace's Claude volume, so they survive a redeploy. A running session is never changed: a new version is used the next time Claude starts." />
      <div className="space-y-4 p-5">
        {c ? (
          <dl className="grid grid-cols-[9rem_1fr] gap-y-2 text-sm">
            <dt className="text-neutral-500">Installed</dt><dd>{c.version || "unknown"} {c.state === "updating" && <Badge tone="info">updating…</Badge>}{c.state === "failed" && <Badge tone="bad">update failed</Badge>}{!behind && c.version && c.state === "idle" && c.latest && <Badge tone="ok">up to date</Badge>}{behind && c.state !== "updating" && <Badge tone="warn">{c.latest} available</Badge>}</dd>
            <dt className="text-neutral-500">Running session</dt><dd>{c.running || "not started"} {pending && <Badge tone="warn">restart Claude to use {c.version}</Badge>}</dd>
            <dt className="text-neutral-500">Latest release</dt><dd>{c.latest || "not checked yet"}</dd>
            {c.note && <><dt className="text-neutral-500">Last result</dt><dd className="break-words">{c.note}</dd></>}
            <dt className="text-neutral-500">Reported</dt><dd>{ago(new Date(c.reported_at * 1000).toISOString())}</dd>
          </dl>
        ) : <p className="text-sm text-neutral-500">The workspace has not reported its Claude Code version yet. It does so a minute after it starts; workspaces created before this feature need a redeploy of the newer image first.</p>}
        {queued && <p className="text-sm text-neutral-600">Queued: {queued}. The workspace picks it up within a minute.</p>}
        {admin && (
          <>
            <div className="flex flex-wrap gap-2">
              <Button disabled={busy || !running} onClick={() => run({ action: "update" })}>Update Claude</Button>
              <Button disabled={busy || !running} onClick={() => run({ action: "check" })}>Check for updates</Button>
              <Button disabled={busy || !running} onClick={async () => {
                if (await confirmDialog({ title: "Restart Claude?", message: "The current Claude session in the terminal ends and starts again with --continue, which resumes the last conversation. Anything Claude is doing right now is interrupted.", confirmLabel: "Restart Claude", danger: true })) run({ action: "restart" });
              }}>Restart Claude</Button>
            </div>
            <div className="flex items-center gap-3 text-sm"><Toggle checked={!w.config.no_claude_update} label="Keep Claude Code up to date" onChange={(v) => run({ keep_updated: v })} />
              <span>Keep Claude Code up to date <span className="text-neutral-500">(when the workspace starts, and with the server's update schedule when one is set)</span></span></div>
            <div className="flex items-center gap-3 text-sm"><Toggle checked={!!w.config.auto_relaunch} label="Relaunch Claude when it exits" onChange={(v) => run({ auto_relaunch: v })} />
              <span>Relaunch Claude when it exits <span className="text-neutral-500">(with --continue, e.g. after /exit; Ctrl+C in the terminal during the countdown leaves a shell)</span></span></div>
          </>
        )}
        {error && <ErrorNote>{error}</ErrorNote>}
      </div>
    </Card>
  );
}

function Terminal({ w }: { w: Workspace }) {
  const [target, setTarget] = useState<{ device_id: string; container: string } | null>(null);
  const [error, setError] = useState<string | null>(null);
  if (target) return <Shell deviceId={target.device_id} container={target.container} name={w.name} onClose={() => setTarget(null)} />;
  return (
    <Card>
      <CardHeader title="Terminal" subtitle="Opens the workspace's tmux session (Claude Code). Closing the tab does not stop it. Administrators only; opening it is recorded." />
      <div className="space-y-3 p-5">
        <Button variant="primary" icon={<SquareTerminal className="size-4" />} disabled={w.state !== "running"} onClick={async () => {
          try { setError(null); setTarget(await aiApi.terminal(w.id)); } catch (e) { setError(e instanceof Error ? e.message : String(e)); }
        }}>Open terminal</Button>
        {w.state !== "running" && <p className="text-sm text-neutral-500">The workspace is not running yet. The first start pulls the image.</p>}
        {error && <ErrorNote>{error}</ErrorNote>}
      </div>
    </Card>
  );
}

function Permissions({ w, admin, onChanged }: { w: Workspace; admin: boolean; onChanged: () => void }) {
  const [cpus, setCpus] = useState(String(w.config.cpus ?? 0));
  const [mem, setMem] = useState(String(w.config.memory_mb ?? 0));
  const [kind, setKind] = useState<"api_key" | "oauth_token">("api_key");
  const [cred, setCred] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const apply = async (body: Parameters<typeof aiApi.update>[1], ok: string) => {
    setBusy(true);
    setError(null);
    try { await aiApi.update(w.id, body); setCred(""); onChanged(); } catch (e) { setError(e instanceof Error ? e.message : String(e)); } finally { setBusy(false); }
    void ok;
  };
  const switchTo = async (m: WSMode) => {
    const root = m === "sock";
    if (!(await confirmDialog({
      title: root ? "Give the workspace full Docker access?" : `Switch to ${MODES.find((x) => x.id === m)!.title}?`,
      message: root ? "The host's Docker socket is mounted into the workspace. Anything it runs can take over this device. The workspace restarts." : "The workspace restarts to apply this.",
      confirmLabel: root ? "I understand, switch" : "Switch", danger: root,
    }))) return;
    apply({ mode: m, confirm_root: root }, "switched");
  };
  return (
    <div className="space-y-4">
      <Card>
        <CardHeader title="Docker access" subtitle="What the workspace may do on this device besides its own Orchestrator key. Changing it restarts the workspace." />
        <div className="space-y-3 p-5">
          {MODES.map((m) => (
            <div key={m.id} className={cx("rounded-xl border p-4", w.config.mode === m.id ? "border-primary ring-2 ring-primary/20" : "border-neutral-200", m.id === "sock" && "border-red-300 bg-red-50")}>
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="flex gap-3"><m.icon className={cx("mt-0.5 size-5", m.id === "sock" && "text-bad")} />
                  <div><p className="flex flex-wrap items-center gap-2 text-sm font-semibold">{m.title} <Badge tone={m.tone}>{m.tag}</Badge>{w.config.mode === m.id && <Badge>Current</Badge>}</p>
                    <p className="mt-1 text-sm text-neutral-600">{m.sub}</p></div></div>
                {admin && w.config.mode !== m.id && <Button size="sm" variant={m.id === "sock" ? "danger" : "secondary"} disabled={busy} onClick={() => switchTo(m.id)}>Switch</Button>}
              </div>
              <div className="mt-3 grid gap-3 text-xs sm:grid-cols-2 sm:pl-8">
                <ul className="space-y-1">{m.can.map((c) => <li key={c} className="flex gap-1.5"><Check className="mt-0.5 size-3.5 shrink-0 text-ok" />{c}</li>)}</ul>
                <ul className="space-y-1">{m.cannot.map((c) => <li key={c} className="flex gap-1.5 text-neutral-600"><span className="text-bad">✕</span>{c}</li>)}</ul>
              </div>
              {m.id === "proxy" && w.config.mode === "proxy" && admin && (
                <div className="mt-3 flex items-center gap-3 sm:pl-8"><Toggle checked={!!w.config.proxy_writes} label="Let the proxy change containers" onChange={async (v) => {
                  if (v && !(await confirmDialog({ title: "Allow writes through the proxy?", message: "It could then start a container that mounts any host folder. That is equivalent to root on the device.", confirmLabel: "Allow writes", danger: true }))) return;
                  apply({ proxy_writes: v }, "updated");
                }} /><span className="text-sm">Let the proxy change containers <span className="text-neutral-500">(the same as root on the device)</span></span></div>
              )}
            </div>
          ))}
        </div>
      </Card>
      {admin && (
        <>
          <Card>
            <CardHeader title="Limits" subtitle="Applied by restarting the workspace." />
            <div className="flex flex-wrap items-end gap-4 p-5">
              <Field label="CPU cores (0 = none)"><input className={inputClass} inputMode="decimal" value={cpus} onChange={(e) => setCpus(e.target.value)} /></Field>
              <Field label="Memory MB (0 = none)"><input className={inputClass} inputMode="numeric" value={mem} onChange={(e) => setMem(e.target.value)} /></Field>
              <Button disabled={busy} onClick={() => apply({ cpus: Number(cpus) || 0, memory_mb: Number(mem) || 0 }, "limits")}>Apply</Button>
            </div>
          </Card>
          <WorkspaceClusterSettings w={w} onChanged={onChanged} />
          <WorkspaceEnv w={w} />
          <Card>
            <CardHeader title="Claude credential" subtitle="Replace the stored credential. The current one is never shown." />
            <div className="flex flex-wrap items-end gap-4 p-5">
              <Field label="Kind"><select className={inputClass} value={kind} onChange={(e) => setKind(e.target.value as typeof kind)}><option value="api_key">API key</option><option value="oauth_token">Subscription token</option></select></Field>
              <Field label="New credential"><SecretInput className={inputClass} value={cred} onChange={(e) => setCred(e.target.value)} autoComplete="off" /></Field>
              <Button disabled={busy || !cred} onClick={() => apply({ credential_kind: kind, credential: cred }, "credential")}>Replace</Button>
            </div>
          </Card>
        </>
      )}
      <Card>
        <CardHeader title="Read-only access to all projects" subtitle="Lets the workspace see projects it did not create. Off by default." />
        <div className="flex items-start gap-3 p-5 text-sm">
          <Toggle checked={!!w.config.read_all} label="Read-only access to all projects" onChange={(v) => apply({ read_all: v }, v ? "read-only access on" : "read-only access off")} />
          <p className="text-neutral-600">When on, the key can list and read every project, deployment, log and domain. Secret values are hidden, as for a viewer. Changing, deploying or deleting stays limited to projects the workspace created. Turning this on or off is recorded in the audit trail.</p>
        </div>
      </Card>
      {admin && <SSHCard w={w} onChanged={onChanged} />}
      <Card>
        <CardHeader title="What the workspace's own key allows" />
        <ul className="space-y-1 p-5 text-sm">
          <li className="flex gap-1.5"><Check className="mt-0.5 size-4 shrink-0 text-ok" />Create projects on this device and deploy, retry and roll back the ones it created</li>
          <li className="flex gap-1.5"><Check className="mt-0.5 size-4 shrink-0 text-ok" />Read and set environment variables of its own projects</li>
          <li className="flex gap-1.5"><span className="text-bad">✕</span>Change, deploy or delete projects, devices or settings it did not create (the key is operator-level at most, never admin)</li>
          <li className="flex gap-1.5"><span className="text-bad">✕</span>Host mounts, host networking, privileged mode, Compose or Cloudflare projects, unless an administrator approves each one</li>
        </ul>
      </Card>
      {error && <ErrorNote>{error}</ErrorNote>}
    </div>
  );
}

function Projects({ created }: { created: { id: string; name: string; source: { type: string; image?: string; repo?: string } }[] }) {
  if (created.length === 0) return <Empty title="Nothing created yet">Projects the workspace creates appear here, and in Workers like any other.</Empty>;
  return (
    <Card>
      <CardHeader title="Projects created by this workspace" subtitle="They are ordinary workers. Deleting the workspace keeps them." />
      <Table head={["Project", "Source", ""]}>
        {created.map((p) => (
          <tr key={p.id}><Td><b>{p.name}</b></Td><Td className="font-mono text-xs">{p.source.image ?? p.source.repo ?? p.source.type}</Td><Td><Link to={`/projects/${p.id}`}><Button size="sm">Open</Button></Link></Td></tr>
        ))}
      </Table>
    </Card>
  );
}

function Approvals({ w, admin, onChanged }: { w: Workspace; admin: boolean; onChanged: () => void }) {
  const list = usePoll(() => aiApi.approvals(w.id), 5000, [w.id]);
  const [error, setError] = useState<string | null>(null);
  const decide = async (aid: string, d: "approve" | "deny") => {
    if (d === "approve" && !(await confirmDialog({ title: "Approve this request?", message: "The worker is created on the workspace's device exactly as described, including any host-level options.", confirmLabel: "Approve" }))) return;
    try { setError(null); await aiApi.decide(w.id, aid, d); list.reload(); onChanged(); } catch (e) { setError(e instanceof Error ? e.message : String(e)); }
  };
  const rows = list.data ?? [];
  if (rows.length === 0) return <Empty title="No requests">When Claude needs a host mount, privileged mode or host networking for a worker it creates, it asks here and waits for you.</Empty>;
  return (
    <div className="space-y-3">
      {error && <ErrorNote>{error}</ErrorNote>}
      <Card>
        <Table head={["Request", "Status", "When", ""]}>
          {rows.map((a) => (
            <tr key={a.id}>
              <Td>{a.summary}{a.result && a.status === "failed" && <p className="text-xs text-bad">{a.result}</p>}</Td>
              <Td><Badge tone={a.status === "pending" ? "warn" : a.status === "approved" ? "ok" : a.status === "failed" ? "bad" : "neutral"}>{a.status}</Badge>{a.decided_by && <span className="ml-2 text-xs text-neutral-500">{a.decided_by}</span>}</Td>
              <Td>{ago(a.created_at)}</Td>
              <Td>{admin && a.status === "pending" && <span className="flex gap-2"><Button size="sm" onClick={() => decide(a.id, "deny")}>Deny</Button><Button size="sm" variant="primary" onClick={() => decide(a.id, "approve")}>Approve</Button></span>}</Td>
            </tr>
          ))}
        </Table>
      </Card>
    </div>
  );
}

function Activity({ id }: { id: string }) {
  const list = usePoll(() => aiApi.audit(id), 10000, [id]);
  const rows = list.data ?? [];
  if (rows.length === 0) return <Empty title="No activity yet" />;
  return (
    <Card>
      <CardHeader title="Audit trail" subtitle="Everything the workspace did with its key is marked “workspace”; the rest was done by people." />
      <Table head={["When", "By", "Action", "Detail"]}>
        {rows.map((a) => (
          <tr key={a.id}><Td>{ago(a.created_at)}</Td><Td><Badge tone={a.actor === "workspace" ? "info" : "neutral"}>{a.actor}</Badge></Td><Td className="font-mono text-xs">{a.action}</Td><Td className="break-all text-xs">{a.detail}</Td></tr>
        ))}
      </Table>
    </Card>
  );
}

function WorkspaceEnv({ w }: { w: Workspace }) {
  const [env, setEnv] = useState<string | null>(null);
  const [saved, setSaved] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    aiApi.getEnv(w.id).then((r) => { const t = envText(r.env); setEnv(t); setSaved(t); }).catch((e) => setError(e instanceof Error ? e.message : String(e)));
  }, [w.id]);
  const save = async () => {
    if (env === null) return;
    if (!(await confirmDialog({ title: "Save and restart the workspace?", message: "The variables are set for the terminal where Claude runs. The workspace restarts to apply them; its files and Claude's conversation are kept.", confirmLabel: "Save and restart" }))) return;
    setBusy(true); setError(null);
    try { const r = await aiApi.setEnv(w.id, normalizeEnv(env)); const t = envText(r.env); setEnv(t); setSaved(t); } catch (e) { setError(e instanceof Error ? e.message : String(e)); } finally { setBusy(false); }
  };
  return (
    <Card>
      <CardHeader title="Environment variables" subtitle="Available to Claude and every command it runs. Stored encrypted. The workspace key, Claude credential and Docker settings are managed by the workspace and can't be set here." />
      <div className="space-y-3 p-5">
        {env !== null && <EnvEditor value={env} onChange={setEnv} />}
        {error && <ErrorNote>{error}</ErrorNote>}
        <Button disabled={busy || env === null || env === saved} onClick={save}>Save and restart</Button>
      </div>
    </Card>
  );
}
