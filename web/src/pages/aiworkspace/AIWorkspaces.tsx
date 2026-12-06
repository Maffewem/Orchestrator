import { useState } from "react";
import { Link, useNavigate } from "react-router";
import { AlertTriangle, Bot, Plus } from "lucide-react";
import { api } from "../../api";
import { useCrumbs } from "../../components/Layout";
import { Badge, Button, Card, Empty, ErrorNote, Field, Loading, Modal, PageHeader, SecretInput, Table, Td, Toggle, inputClass } from "../../components/ui";
import { useMe } from "../../components/auth";
import { openWorkspaceTerminal } from "../../components/TerminalWindow";
import { cx, usePoll } from "../../lib";
import { aiApi, deviceSupportsWorkspaces, type WSMode } from "./api";
import { MODES } from "./modes";

export default function AIWorkspacesPage() {
  const [termErr, setTermErr] = useState<string | null>(null);
  useCrumbs([{ label: "AI workspaces" }]);
  const me = useMe();
  const nav = useNavigate();
  const status = usePoll(() => aiApi.status(), 0);
  const list = usePoll(() => aiApi.list().catch(() => []), 10000);
  const [creating, setCreating] = useState(false);
  if (!status.data) return <Loading />;
  const admin = me?.role === "admin";
  return (
    <div className="max-w-5xl">
      <PageHeader
        title={<span className="flex items-center gap-2">AI workspaces <Badge tone="info">Beta</Badge></span>}
        description="Claude Code running in a container on one of your devices, in a tmux session you can open from here. It manages other workers through its own limited key."
        actions={admin && status.data.enabled ? <Button variant="primary" icon={<Plus className="size-4" />} onClick={() => setCreating(true)}>New workspace</Button> : undefined}
      />
      {!status.data.enabled ? (
        <Empty icon={<Bot className="size-6" />} title="AI workspaces are switched off">
          {admin ? <>Turn them on in <Link to="/settings" className="underline">Settings</Link>. Nothing runs until you create a workspace.</> : "An administrator can turn them on in Settings."}
        </Empty>
      ) : list.data && list.data.length === 0 ? (
        <Empty icon={<Bot className="size-6" />} title="No workspaces yet">Create one to give Claude a persistent place to build and deploy.</Empty>
      ) : (
        <Card>
          {termErr && <div className="p-4"><ErrorNote>{termErr}</ErrorNote></div>}
          <Table head={["Workspace", "Device", "Access", "Projects", "Status", ""]}>
            {(list.data ?? []).map((w) => (
              <tr key={w.id}>
                <Td><Link to={`/ai-workspaces/${w.id}`} className="font-semibold hover:underline">{w.name}</Link></Td>
                <Td>{w.device_name ?? w.device_id}</Td>
                <Td>{MODES.find((m) => m.id === w.config.mode)?.title ?? w.config.mode}</Td>
                <Td>{w.projects}{w.pending_approvals > 0 && <Badge tone="warn">{w.pending_approvals} waiting</Badge>}</Td>
                <Td><Badge tone={w.state === "running" ? "ok" : w.state === "missing" ? "bad" : "neutral"}>{w.state}</Badge></Td>
                <Td><div className="flex gap-1"><Link to={`/ai-workspaces/${w.id}`}><Button size="sm">Open</Button></Link>{admin && w.state === "running" && <Button size="sm" variant="primary" onClick={() => openWorkspaceTerminal(w).then(() => setTermErr(null), (e) => setTermErr(e instanceof Error ? e.message : String(e)))}>Terminal</Button>}</div></Td>
              </tr>
            ))}
          </Table>
        </Card>
      )}
      {creating && <CreateWorkspace onClose={() => setCreating(false)} onCreated={(id) => nav(`/ai-workspaces/${id}`)} />}
    </div>
  );
}

function CreateWorkspace({ onClose, onCreated }: { onClose: () => void; onCreated: (id: string) => void }) {
  const devices = usePoll(() => api.devices(), 0);
  const [name, setName] = useState("claude-workspace");
  const [device, setDevice] = useState("");
  const [kind, setKind] = useState<"api_key" | "oauth_token">("api_key");
  const [cred, setCred] = useState("");
  const [mode, setMode] = useState<WSMode>("api");
  const [writes, setWrites] = useState(false);
  const [readAll, setReadAll] = useState(false);
  const [rootOK, setRootOK] = useState("");
  const [cpus, setCpus] = useState("2");
  const [mem, setMem] = useState("2048");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const usable = (devices.data ?? []).filter((d) => d.status === "online" && deviceSupportsWorkspaces(d));
  const others = (devices.data ?? []).filter((d) => !usable.includes(d));
  const submit = async () => {
    setBusy(true);
    setError(null);
    try {
      const w = await aiApi.create({
        name, device_id: device, credential_kind: kind, credential: cred, mode, proxy_writes: writes, read_all: readAll, confirm_root: rootOK === "root",
        cpus: Number(cpus) || 0, memory_mb: Number(mem) || 0,
      });
      onCreated(w.id);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  };
  const ready = name && device && cred && (mode !== "sock" || rootOK === "root");
  return (
    <Modal title="New AI workspace" onClose={onClose} wide>
      <div className="space-y-5">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Name" hint="Lowercase letters, digits and dashes."><input className={inputClass} value={name} onChange={(e) => setName(e.target.value.toLowerCase())} /></Field>
          <Field label="Device" hint="Where it runs. It can only create projects on this device.">
            <select className={inputClass} value={device} onChange={(e) => setDevice(e.target.value)}>
              <option value="">Choose a device</option>
              {usable.map((d) => <option key={d.id} value={d.id}>{d.name} · {d.host.arch}</option>)}
            </select>
          </Field>
          <Field label="Credential type">
            <select className={inputClass} value={kind} onChange={(e) => setKind(e.target.value as typeof kind)}>
              <option value="api_key">API key</option>
              <option value="oauth_token">Subscription token (claude setup-token)</option>
            </select>
          </Field>
          <Field label="Claude credential" hint="Stored encrypted and never shown again.">
            <SecretInput className={inputClass} value={cred} onChange={(e) => setCred(e.target.value)} autoComplete="off" />
          </Field>
          <Field label="CPU limit" hint="Cores, 0 = none"><input className={inputClass} inputMode="decimal" value={cpus} onChange={(e) => setCpus(e.target.value)} /></Field>
          <Field label="Memory limit" hint="MB, 0 = none"><input className={inputClass} inputMode="numeric" value={mem} onChange={(e) => setMem(e.target.value)} /></Field>
        </div>
        {others.length > 0 && <p className="text-xs text-neutral-500">Not listed: {others.map((d) => d.name).join(", ")}. They are offline, or their agent needs updating from the Updates page.</p>}
        <div>
          <p className="mb-2 text-sm font-medium">Docker access</p>
          <div className="grid gap-3 sm:grid-cols-2">
            {MODES.map((m) => (
              <button key={m.id} type="button" onClick={() => setMode(m.id)} className={cx("rounded-xl border p-3 text-left", mode === m.id ? "border-primary ring-2 ring-primary/20" : "border-neutral-200", m.id === "sock" && "bg-red-50")}>
                <div className="flex items-center justify-between"><m.icon className="size-5" /><Badge tone={m.tone}>{m.tag}</Badge></div>
                <p className="mt-2 text-sm font-semibold">{m.title}</p>
                <p className="mt-1 text-xs text-neutral-500">{m.sub}</p>
              </button>
            ))}
          </div>
          {mode === "proxy" && <div className="mt-3"><div className="flex items-center gap-3"><Toggle checked={writes} onChange={setWrites} label="Let the proxy change containers" /><span className="text-sm">Let the proxy change containers, not only read them</span></div>
            {writes && <p className="mt-2 text-xs text-bad">With writes on, the workspace can start a container that mounts any host folder, which is the same as root on the device. Prefer the Orchestrator-only mode.</p>}</div>}
          {mode === "sock" && (
            <div className="mt-3 space-y-2 rounded-lg border border-red-300 bg-red-50 p-3 text-sm text-bad">
              <p className="flex gap-2"><AlertTriangle className="size-4 shrink-0 translate-y-0.5" /><span><b>Anything the workspace runs can take over this device.</b> A mistake or a prompt injection could delete other workers, read their secrets or wipe disks.</span></p>
              <Field label='Type "root" to confirm'><input className={inputClass} value={rootOK} onChange={(e) => setRootOK(e.target.value.trim())} /></Field>
            </div>
          )}
        </div>
        <div className="flex items-start gap-3 rounded-lg border border-neutral-200 p-3">
          <Toggle checked={readAll} onChange={setReadAll} label="Read-only access to all projects" />
          <div className="text-sm"><b>Let it see existing projects (read-only)</b><p className="text-xs text-neutral-500">Off by default. When on, the workspace can look at every project, its deployments, logs and domains, with secret values hidden. It can still only change or deploy projects it created.</p></div>
        </div>
        {error && <ErrorNote>{error}</ErrorNote>}
        <div className="flex justify-end gap-2"><Button onClick={onClose}>Cancel</Button><Button variant="primary" loading={busy} disabled={!ready} onClick={submit}>Create workspace</Button></div>
        <p className="text-xs text-neutral-500">The first start pulls the workspace image, so it can take a few minutes. Claude may ask you to confirm its theme and folder trust the first time you open the terminal.</p>
      </div>
    </Modal>
  );
}
