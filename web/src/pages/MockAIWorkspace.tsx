// THROWAWAY MOCK-UP: not part of the product. Static data only.
import { useState, type ReactNode } from "react";
import { Link, useParams } from "react-router";
import { AlertTriangle, Archive, Bell, Bot, History, PauseCircle, Smartphone, Box, Check, Container, FolderGit2, ShieldAlert, ShieldCheck, Terminal, Trash2, HardDrive } from "lucide-react";
import { Badge, Button, Card, CardHeader, Field, Modal, PageHeader, SecretInput, Table, Td, Tabs, Toggle, inputClass } from "../components/ui";
import { cx } from "../lib";
import { useCrumbs } from "../components/Layout";

const MODES = [
  { id: "proxy", icon: ShieldCheck, title: "Socket proxy", tag: "Default", tone: "ok" as const,
    sub: "Claude talks to a filtered Docker API. It can build, run and inspect containers it created, and nothing else.",
    can: ["Create and manage containers labelled for this workspace", "Read logs and stats of its own projects", "Create projects through the Orchestrator API"],
    cannot: ["Mount host paths or the Docker socket", "Run privileged or host-network containers", "Touch containers it did not create"] },
  { id: "dind", icon: Box, title: "Sandboxed Docker-in-Docker", tag: "Isolated", tone: "info" as const,
    sub: "A private Docker daemon runs inside the workspace. Claude has full control of it, but it cannot reach the host's containers or files.",
    can: ["Anything Docker can do, inside the sandbox", "Throw away and rebuild the whole sandbox", "Keep images in a dedicated volume"],
    cannot: ["See or modify other workers on the device", "Access host disks", "Publish ports without approval"] },
  { id: "sock", icon: ShieldAlert, title: "Full docker.sock access", tag: "Dangerous", tone: "bad" as const,
    sub: "The host Docker socket is mounted into the workspace. This is equivalent to root on the device.",
    can: ["Everything, on every container of this device", "Mount any host path", "Start privileged containers"],
    cannot: [] },
];

function TermLine({ children, dim }: { children: ReactNode; dim?: boolean }) {
  return <div className={cx("whitespace-pre-wrap break-words", dim && "opacity-60")}>{children}</div>;
}

function Terminal_() {
  return (
    <Card>
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 px-5 py-3">
        <div className="flex items-center gap-2 text-sm"><Terminal className="size-4" /><span className="font-semibold">Claude Code</span>
          <Badge tone="ok">tmux: claude · attached</Badge></div>
        <div className="flex gap-2"><Button size="sm">New window</Button><Button size="sm">Detach</Button><Button size="sm" variant="danger">Stop session</Button></div>
      </div>
      <div className="code-surface rounded-b-xl p-4 font-mono text-[12.5px] leading-relaxed">
        <TermLine dim>claude@ai-workspace:~/projects$ claude</TermLine>
        <TermLine><span className="text-orange-400">●</span> Claude Code v2 · Opus · /home/claude/projects</TermLine>
        <TermLine>{"\n"}<span className="text-sky-300">&gt;</span> Create a small Node API called <b>notes-api</b>, deploy it to the CM5 and give it a preview URL.</TermLine>
        <TermLine>{"\n"}<span className="text-orange-400">●</span> I'll scaffold the repo, then create the project through Orchestrator.</TermLine>
        <TermLine dim>  ⎿ git init notes-api && npm init -y … done</TermLine>
        <TermLine><span className="text-emerald-400">●</span> orch project create notes-api --device CM5 --build node</TermLine>
        <TermLine dim>  ⎿ Project prj_8f2a1c created · build queued</TermLine>
        <TermLine><span className="text-amber-300">●</span> orch worker mount notes-api --host /mnt/ssd/notes</TermLine>
        <TermLine><span className="text-amber-300">  ⎿ Waiting for approval in the dashboard (host mount)…</span></TermLine>
        <TermLine>{"\n"}<span className="text-sky-300">&gt;</span> <span className="inline-block h-4 w-2 translate-y-0.5 bg-neutral-200" /></TermLine>
      </div>
    </Card>
  );
}

function WorkerHeader({ tab }: { tab: string }) {
  return (
    <>
      <PageHeader back={{ to: "/projects", label: "Workers" }}
        title={<span className="flex items-center gap-3"><Bot className="size-6 text-brand" />claude-workspace <Badge tone="ok">Running</Badge></span>}
        description="AI workspace · CM5 (192.168.0.125) · Claude Code in tmux · socket proxy"
        actions={<><Button>Restart</Button><Button variant="danger">Stop</Button></>} />
      <div className="mb-6"><Tabs items={[
        { to: "/mock/overview", label: "Overview" }, { to: "/mock/terminal", label: "Open terminal" },
        { to: "/mock/permissions", label: "Permissions" }, { to: "/mock/projects", label: "Created projects (2)" },
        { to: "/mock/activity", label: "Activity" }, { to: "/mock/notifications", label: "Notifications" }, { to: "/mock/settings", label: "Limits & backup" }]} /></div>
      <span className="hidden">{tab}</span>
    </>
  );
}

function Limits({ compact }: { compact?: boolean }) {
  const devs = [["CM5", true], ["cm4", true], ["Claude (server Pi)", false], ["Portainer VM", false]] as const;
  return (
    <div className="space-y-5">
      <div><p className="text-sm font-medium">Allowed devices</p><p className="mb-2 text-xs text-neutral-500">Where this workspace may deploy projects. Everything else is invisible to it.</p>
        <div className="flex flex-wrap gap-2">{devs.map(([d, on]) => <span key={d} className={cx("inline-flex items-center gap-1.5 rounded-full border px-3 py-1.5 text-sm", on ? "border-primary bg-blue-50 text-primary" : "border-neutral-200 text-neutral-500")}>{on ? <Check className="size-3.5" /> : <span className="text-xs">＋</span>}{d}</span>)}</div></div>
      <div className="grid gap-4 sm:grid-cols-3">
        <Field label="Max projects created"><input className={inputClass} defaultValue="10" /></Field>
        <Field label="Monthly token budget" hint="Pauses at the limit. 41% used."><select className={inputClass}><option>5M tokens</option></select></Field>
        <Field label="Max concurrent builds"><input className={inputClass} defaultValue="1" /></Field>
      </div>
      <div className="flex items-center justify-between gap-6"><div><p className="text-sm font-semibold flex items-center gap-2"><Archive className="size-4" />Back up workspace</p><p className="text-xs text-neutral-500">Home folder, repos and tmux history, included in scheduled backups. Credentials are excluded.</p></div><Toggle checked onChange={() => {}} label="Backup" /></div>
      {!compact && <div className="rounded-lg border border-red-200 bg-red-50 p-4"><p className="flex items-center gap-2 text-sm font-semibold"><PauseCircle className="size-4 text-bad" />Pause workspace</p>
        <p className="mt-1 text-xs text-neutral-600">Instantly stops Claude and freezes its API access. Projects it created keep running.</p><Button className="mt-3" variant="danger">Pause now</Button></div>}
    </div>
  );
}

function SettingsView() { return <Card><CardHeader title="Limits, scope and backup" subtitle="Applies to claude-workspace only." /><div className="p-5"><Limits /></div></Card>; }

const LOG = [
  ["00:12", "Claude", "orch project create notes-api --device CM5", "Done", "ok", "Roll back"],
  ["00:12", "Claude", "Host mount /mnt/ssd/notes → notes-api", "Awaiting approval", "warn", ""],
  ["00:09", "You", "Approved: publish port 20134 for pdf-worker", "Approved", "ok", ""],
  ["00:03", "Claude", "Delete project scratch-test", "Awaiting approval", "warn", ""],
  ["23:58", "You", "Denied: docker.sock mount for pdf-worker", "Denied", "bad", ""],
  ["23:51", "Claude", "orch project create landing-page --device cm4", "Done", "ok", "Roll back"],
] as const;

function ActivityView() {
  return <Card><CardHeader title="Activity trail" subtitle="Every command Claude ran and every approval, newest first." action={<Button size="sm">Export</Button>} />
    <Table head={["Time", "Who", "Action", "Result", ""]}>{LOG.map((r, i) => <tr key={i}><Td>{r[0]}</Td><Td>{r[1]}</Td><Td className="font-mono text-xs">{r[2]}</Td><Td><Badge tone={r[4] as any}>{r[3]}</Badge></Td><Td>{r[5] && <Button size="sm" variant="ghost" icon={<History className="size-3.5" />}>{r[5]}</Button>}</Td></tr>)}</Table></Card>;
}

function NotifyView() {
  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <Card><CardHeader title="Dashboard bell" subtitle="Pending requests appear here and on the Created projects tab." />
        <div className="divide-y divide-neutral-200">{[["Host mount for notes-api", "claude-workspace · 2 min ago"], ["Delete project scratch-test", "claude-workspace · 9 min ago"]].map(([t, m]) => <div key={t} className="flex items-center gap-3 p-4"><Bell className="size-4 text-warn" /><div className="min-w-0 flex-1"><p className="text-sm font-medium">{t}</p><p className="text-xs text-neutral-500">{m}</p></div><Button size="sm" variant="primary">Review</Button></div>)}</div></Card>
      <Card><CardHeader title="Push to Claude app" subtitle="Approve or deny from your phone's lock screen." />
        <div className="p-5"><div className="mx-auto max-w-xs rounded-3xl border-4 border-neutral-300 bg-neutral-100 p-4">
          <p className="mb-3 flex items-center gap-1 text-xs text-neutral-500"><Smartphone className="size-3.5" />Fri 00:12</p>
          <div className="rounded-2xl bg-white p-3 shadow"><p className="text-xs text-neutral-500">Claude · Orchestrator</p><p className="mt-1 text-sm font-semibold">claude-workspace needs approval</p><p className="text-sm">Mount /mnt/ssd/notes (read-write) into notes-api on CM5.</p>
            <div className="mt-3 flex gap-2"><Button size="sm">Deny</Button><Button size="sm" variant="primary">Approve</Button></div></div></div></div></Card>
      <div className="lg:col-span-2"><Card><CardHeader title="Notification settings" /><div className="space-y-4 p-5">{[["Push to Claude app", true], ["Bell and email digest", true], ["Auto-expire requests after 30 minutes", true]].map(([l, v]) => <div key={l as string} className="flex items-center justify-between"><span className="text-sm">{l}</span><Toggle checked={v as boolean} onChange={() => {}} label={l as string} /></div>)}</div></Card></div>
    </div>
  );
}

function NewForm() {
  const [mode, setMode] = useState("proxy");
  const [kind, setKind] = useState("ai");
  const [auth, setAuth] = useState("acct");
  return (
    <>
      <PageHeader back={{ to: "/projects", label: "Projects" }} title="Create project" description="Choose what kind of worker to run." />
      <div className="grid gap-3 sm:grid-cols-4">
        {[["docker", Box, "Dockerfile"], ["node", Container, "Node.js"], ["static", FolderGit2, "Static site"], ["ai", Bot, "AI workspace"]].map(([k, I, t]: any) => (
          <button key={k} onClick={() => setKind(k)} className={cx("rounded-xl border bg-white p-4 text-left", kind === k ? "border-primary ring-2 ring-primary/20" : "border-neutral-200")}>
            <I className="size-5" /><p className="mt-2 text-sm font-semibold">{t}</p>
            {k === "ai" && <Badge tone="info">New · Beta</Badge>}
          </button>))}
      </div>
      <Card className="mt-6">
        <CardHeader title="AI workspace" subtitle="A persistent container running Claude Code that can create and manage other projects for you." />
        <div className="grid gap-5 p-5 sm:grid-cols-2">
          <Field label="Name"><input className={inputClass} defaultValue="claude-workspace" /></Field>
          <Field label="Device" hint="Where the workspace runs. Projects it creates can target any device."><select className={inputClass}><option>CM5 · 192.168.0.125 · arm64 · 8 GB</option><option>cm4 · 192.168.0.189</option></select></Field>
          <Field as="div" label="Claude credential" hint={auth === "acct" ? "Opens a sign-in link. Sessions also appear in the Claude desktop and mobile apps (Remote Control). Token stored encrypted." : "Stored as an encrypted secret. Never shown again or passed to projects it creates."}>
            <div className="mb-2 inline-flex rounded-lg border border-neutral-200 bg-neutral-100 p-1 text-sm">
              {[["acct", "Sign in with Claude account"], ["key", "API key"]].map(([k, l]) => <button key={k} type="button" onClick={() => setAuth(k)} className={cx("rounded-md px-3 py-1.5", auth === k ? "border border-neutral-200 bg-white font-medium shadow-sm" : "text-neutral-600")}>{l}</button>)}</div>
            {auth === "key" ? <SecretInput className={inputClass} defaultValue="sk-ant-api03-xxxxxxxxxxxxxxxx" /> : <div className="flex items-center gap-2 rounded-lg border border-neutral-200 bg-white px-3 py-2 text-sm"><Check className="size-4 text-ok" />Signed in as matthew · Max plan <Button size="sm" className="ml-auto">Re-authenticate</Button></div>}</Field>
          <Field label="Model"><select className={inputClass}><option>Default (latest)</option></select></Field>
          <Field label="CPU limit"><select className={inputClass}><option>2 cores</option></select></Field>
          <Field label="Memory limit"><select className={inputClass}><option>2 GB</option></select></Field>
        </div>
        <div className="border-t border-neutral-200 p-5"><Limits compact /></div>
        <div className="border-t border-neutral-200 p-5">
          <p className="mb-3 text-sm font-medium">Permission mode</p>
          <div className="grid gap-3 sm:grid-cols-3">
            {MODES.map((m) => (
              <button key={m.id} onClick={() => setMode(m.id)} className={cx("rounded-xl border p-3 text-left", mode === m.id ? "border-primary ring-2 ring-primary/20" : "border-neutral-200", m.id === "sock" && "bg-red-50")}>
                <div className="flex items-center justify-between"><m.icon className="size-5" /><Badge tone={m.tone}>{m.tag}</Badge></div>
                <p className="mt-2 text-sm font-semibold">{m.title}</p><p className="mt-1 text-xs text-neutral-500">{m.sub}</p>
              </button>))}
          </div>
          <div className="mt-4 flex items-center justify-between gap-6"><div><p className="text-sm font-semibold">Ask me before privileged actions</p>
            <p className="text-xs text-neutral-500">Host mounts, deleting projects and published ports wait for your approval.</p></div><Toggle checked onChange={() => {}} label="Approvals" /></div>
        </div>
        <div className="flex justify-end gap-2 border-t border-neutral-200 p-4"><Button>Cancel</Button><Button variant="primary">Create workspace</Button></div>
      </Card>
    </>
  );
}

function Permissions() {
  const [mode, setMode] = useState("proxy");
  return (
    <Card>
      <CardHeader title="Docker permissions" subtitle="What Claude may do on this device. Changing mode restarts the workspace." />
      <div className="space-y-3 p-5">
        {MODES.map((m) => (
          <div key={m.id} className={cx("rounded-xl border p-4", mode === m.id ? "border-primary ring-2 ring-primary/20" : "border-neutral-200", m.id === "sock" && "border-red-300 bg-red-50")}>
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div className="flex gap-3"><m.icon className={cx("mt-0.5 size-5", m.id === "sock" && "text-bad")} />
                <div><p className="flex flex-wrap items-center gap-2 text-sm font-semibold">{m.title} <Badge tone={m.tone}>{m.tag}</Badge>{mode === m.id && <Badge tone="neutral">Current</Badge>}</p>
                  <p className="mt-1 text-sm text-neutral-600">{m.sub}</p></div></div>
              {mode !== m.id && <Button size="sm" variant={m.id === "sock" ? "danger" : "secondary"} onClick={() => setMode(m.id)}>Switch</Button>}
            </div>
            <div className="mt-3 grid gap-3 text-xs sm:grid-cols-2 sm:pl-8">
              <ul className="space-y-1">{m.can.map((c) => <li key={c} className="flex gap-1.5"><Check className="mt-0.5 size-3.5 shrink-0 text-ok" />{c}</li>)}</ul>
              <ul className="space-y-1">{m.cannot.map((c) => <li key={c} className="flex gap-1.5 text-neutral-600"><span className="text-bad">✕</span>{c}</li>)}</ul>
            </div>
            {m.id === "sock" && <div className="mt-3 flex gap-2 rounded-lg border border-red-300 bg-white p-3 text-sm text-bad sm:ml-8"><AlertTriangle className="size-4 shrink-0 translate-y-0.5" />
              <span><b>Anything Claude runs can take over this device.</b> A mistake or a prompt injection could delete other workers, read their secrets or wipe disks. Only use on a device with nothing else you care about, with backups.</span></div>}
          </div>))}
      </div>
    </Card>
  );
}

const ROWS = [
  ["notes-api", "Node.js", "CM5", "https://notes-api.example.dev", "Running", "ok", "12 min ago"],
  ["landing-page", "Static site", "cm4", "https://landing.example.dev", "Running", "ok", "Yesterday"],
  ["pdf-worker", "Dockerfile", "CM5", ":20134", "Building", "info", "2 min ago"],
  ["scratch-test", "Node.js", "cm4", "—", "Waiting for approval", "warn", "Just now"],
] as const;

function Approval({ onClose }: { onClose: () => void }) {
  return (
    <Modal title="Claude is asking to mount a host folder" onClose={onClose}>
      <div className="space-y-4 text-sm">
        <div className="flex gap-2 rounded-lg border border-amber-200 bg-amber-50 p-3"><HardDrive className="size-4 shrink-0 translate-y-0.5" />
          <span><b>claude-workspace</b> wants <b>notes-api</b> to read and write a folder on the CM5's disk.</span></div>
        <dl className="grid grid-cols-[7rem_1fr] gap-y-2 rounded-lg border border-neutral-200 p-3">
          <dt className="text-neutral-500">Action</dt><dd>Host mount, read-write</dd>
          <dt className="text-neutral-500">Host path</dt><dd className="font-mono text-xs">/mnt/ssd/notes</dd>
          <dt className="text-neutral-500">In container</dt><dd className="font-mono text-xs">/data</dd>
          <dt className="text-neutral-500">Device</dt><dd>CM5 (192.168.0.125)</dd>
          <dt className="text-neutral-500">Reason given</dt><dd>“notes-api needs persistent storage for its SQLite file.”</dd>
        </dl>
        <div className="flex flex-wrap justify-end gap-2"><Button onClick={onClose}>Deny</Button><Button onClick={onClose}>Approve read-only</Button><Button variant="primary" onClick={onClose}>Approve</Button></div>
        <p className="text-xs text-neutral-500">Approvals are recorded in the Activity log. Pending requests expire after 30 minutes.</p>
      </div>
    </Modal>
  );
}

function Created() {
  const [ask, setAsk] = useState(true);
  return (
    <>
      <div className="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-amber-200 bg-amber-50 px-4 py-3 text-sm">
        <span className="flex items-center gap-2"><AlertTriangle className="size-4" /><b>2 requests</b> are waiting for you: host mount for notes-api, delete project scratch-test.</span>
        <Button size="sm" variant="primary" onClick={() => setAsk(true)}>Review</Button></div>
      <Card>
        <CardHeader title="Projects created by this workspace" subtitle="Everything claude-workspace has made. You can adopt any of these as a normal project." />
        <Table head={["Project", "Type", "Device", "URL", "Status", "Created", ""]}>
          {ROWS.map((r) => (<tr key={r[0]}><Td><b>{r[0]}</b></Td><Td>{r[1]}</Td><Td>{r[2]}</Td><Td className="font-mono text-xs">{r[3]}</Td>
            <Td><Badge tone={r[5] as any}>{r[4]}</Badge></Td><Td>{r[6]}</Td><Td><Button size="sm" variant="ghost" icon={<Trash2 className="size-3.5" />}>Delete</Button></Td></tr>))}
        </Table>
      </Card>
      {ask && <Approval onClose={() => setAsk(false)} />}
    </>
  );
}

export default function MockAIWorkspace() {
  const { view = "new" } = useParams();
  useCrumbs([{ label: "Workers" }, { label: "claude-workspace" }]);
  if (view === "new") return <NewForm />;
  return (
    <>
      <WorkerHeader tab={view} />
      {view === "terminal" && <Terminal_ />}
      {view === "permissions" && <Permissions />}
      {view === "projects" && <Created />}
      {view === "activity" && <ActivityView />}
      {view === "notifications" && <NotifyView />}
      {view === "settings" && <SettingsView />}
      {view === "approve" && <><Created /></>}
      {!["terminal", "permissions", "projects", "approve", "activity", "notifications", "settings"].includes(view) && <Card><div className="p-5 text-sm text-neutral-500">Not part of this mock-up. <Link to="/mock/terminal" className="underline">Open terminal</Link></div></Card>}
    </>
  );
}
