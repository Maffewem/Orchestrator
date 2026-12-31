// Entering maintenance mode: choose whether to move the workers first, where each should go,
// and follow the moves.
import { useEffect, useState } from "react";
import { Link } from "react-router";
import { api, type Device, type Migration, type Project } from "../api";
import { bytes, usePoll } from "../lib";
import { freePort, hostPortKeys, recommend, type Need, type Room } from "../recommend";
import { Badge, Button, ErrorNote, Field, inputClass, Modal } from "./ui";

const hourOptions: [number, string][] = [
  [0, "Until I turn it off"],
  [1, "1 hour"],
  [4, "4 hours"],
  [24, "1 day"],
  [168, "1 week"],
];

// Matches serviceName in the server.
const containerName = (p: Project) => p.runtime.container || p.name.trim().toLowerCase().replace(/[^a-z0-9_.-]/g, "-").replace(/^[-.]+|[-.]+$/g, "") || "service";

const roomOf = (t: Device): Room => ({
  id: t.id,
  arch: t.host.arch,
  cpus: t.host.cpus,
  cpuPercent: t.metrics.cpu_percent,
  memoryTotal: t.metrics.memory_total,
  memoryUsed: t.metrics.memory_used,
  diskTotal: t.metrics.disk_total,
  diskUsed: t.metrics.disk_used,
  usedPorts: published(t).map((x) => x.key),
});

/** Host ports running containers publish on a device, with who holds each. */
const published = (t: Device, except?: string) =>
  t.containers
    .filter((c) => (c.state === "running" || c.state === "restarting") && c.name !== except)
    .flatMap((c) => (c.ports ?? []).filter((x) => x.public_port).map((x) => ({ key: `${x.public_port}/${x.type}`, by: c.name })));

/** The host ports a project needs on a device: none for stacks or a dedicated address, which can't be checked or can't clash. */
export const portsNeeded = (p: Project) => (p.source.type === "compose" || p.runtime.dedicated ? [] : hostPortKeys(p.runtime.ports));

const changed = (key: string, changes: Record<string, string> = {}) => {
  const [port, proto] = key.split("/");
  return `${changes[port] || port}/${proto}`;
};

export interface Clash {
  key: string;
  by: string;
}

/** Ports of p, after any changes, that are already taken on t or wanted by another worker moving there. */
export function clashes(p: Project, t: Device, changes: Record<string, string> = {}, alsoMoving: { name: string; ports: string[] }[] = []): Clash[] {
  const taken = [...published(t, containerName(p)), ...alsoMoving.flatMap((o) => o.ports.map((key) => ({ key, by: o.name })))];
  return portsNeeded(p).flatMap((key) => {
    const hit = taken.find((x) => x.key === changed(key, changes));
    return hit ? [{ key, by: hit.by }] : [];
  });
}

/**
 * The choices for a port that is already taken: another port here, or (through the caller) another
 * device. It stays on screen while a new port is typed, so the input keeps its place.
 */
export function PortFix({ p, t, clash, value, resolved, onChange, others }: { p: Project; t: Device; clash: Clash; value?: string; resolved: boolean; onChange: (port: string) => void; others: Device[] }) {
  const [port, proto] = clash.key.split("/");
  const suggestion = freePort(clash.key, [...published(t).map((x) => x.key), ...portsNeeded(p)]);
  const free = others.filter((o) => o.id !== t.id && clashes(p, o).length === 0).map((o) => o.name);
  return (
    <div className={`space-y-2 rounded-md border p-2.5 text-xs ${resolved ? "border-neutral-200" : "border-amber-300 bg-amber-50/60"}`}>
      <p>
        <strong>
          Port {port}/{proto} is taken on {t.name}
        </strong>{" "}
        by {clash.by}.
        {!resolved && (free.length ? ` It is free on ${free.join(" and ")}: choose that device, or use another port.` : " Use another port, or leave the worker where it is.")}
      </p>
      {value === undefined ? (
        <Button size="sm" onClick={() => onChange(suggestion)}>
          Use port {suggestion} on {t.name}
        </Button>
      ) : (
        <label className="flex items-center gap-2">
          Use port
          <input className={`${inputClass} w-24`} inputMode="numeric" maxLength={5} value={value} onChange={(e) => onChange(e.target.value.replace(/\D/g, ""))} />
          {!resolved && <span className="text-amber-700">{value ? "Also taken" : "Enter a port"}</span>}
        </label>
      )}
    </div>
  );
}

/** The changes to send: only for ports that actually clash on the chosen device. */
export const neededChanges = (p: Project, t: Device, changes: Record<string, string> = {}, alsoMoving: { name: string; ports: string[] }[] = []) =>
  Object.fromEntries(
    clashes(p, t, {}, alsoMoving)
      .map((c) => c.key.split("/")[0])
      .filter((port) => changes[port])
      .map((port) => [port, changes[port]]),
  );

/** Current memory, CPU and volume size of each worker, where the device reports them. Stacks have no single figure. */
function useNeeds(d: Device, mine: Project[]): Need[] | null {
  const [needs, setNeeds] = useState<Need[] | null>(null);
  const key = mine.map((p) => p.id).join(",");
  useEffect(() => {
    let live = true;
    Promise.all(
      mine.map(async (p): Promise<Need> => {
        if (p.source.type === "compose") return { id: p.id };
        const ports = portsNeeded(p);
        try {
          const w = await api.workerMetrics(d.id, containerName(p), "1h");
          return { id: p.id, ports, memory: w.current?.mem, cpu: w.current?.cpu, disk: w.volumes.reduce((sum, v) => sum + Math.max(v.size, 0), 0) || undefined };
        } catch {
          return { id: p.id, ports };
        }
      }),
    ).then((n) => live && setNeeds(n));
    return () => {
      live = false;
    };
  }, [d.id, key]);
  return needs;
}

/** One resource on a destination: what is used now, plus what the moving workers would add. */
function Capacity({ label, used, add, total, text }: { label: string; used: number; add: number; total: number; text: string }) {
  const share = (n: number) => (total ? Math.min(100, (n / total) * 100) : 0);
  const after = share(used + add);
  const tone = after >= 90 ? "bg-bad" : after >= 75 ? "bg-warn" : "bg-primary";
  return (
    <div className="grid grid-cols-[3.5rem_minmax(0,1fr)] items-center gap-x-2 text-xs sm:grid-cols-[3.5rem_minmax(0,1fr)_11rem]">
      <span className="text-neutral-500">{label}</span>
      <div className="flex h-2 overflow-hidden rounded-full bg-neutral-200" role="img" aria-label={`${label}: ${text}`}>
        <div className="bg-neutral-400" style={{ width: `${share(used)}%` }} />
        <div className={tone} style={{ width: `${after - share(used)}%` }} />
      </div>
      <span className="col-start-2 tabular-nums text-neutral-500 sm:col-start-3 sm:text-right">{text}</span>
    </div>
  );
}

function TargetCard({ t, add, recommended, source }: { t: Device; add: Need[]; recommended: boolean; source: Device }) {
  const m = t.metrics;
  const sum = (f: (n: Need) => number | undefined) => add.reduce((s, n) => s + (f(n) ?? 0), 0);
  const mem = sum((n) => n.memory);
  const disk = sum((n) => n.disk);
  const cpu = sum((n) => n.cpu) / (t.host.cpus || 1);
  const free = (total: number, used: number) => (total ? `${bytes(Math.max(total - used, 0))} free of ${bytes(total)}` : "Not reported");
  return (
    <li className="space-y-1.5 px-3 py-2.5">
      <div className="flex flex-wrap items-center justify-between gap-x-3">
        <span className="flex items-center gap-2 font-medium">
          {t.name}
          {recommended && <Badge tone="info">Recommended</Badge>}
        </span>
        <span className="text-xs text-neutral-500">
          {t.host.arch}
          {t.host.arch !== source.host.arch && " (image is rebuilt)"} · {add.length ? `+${add.length} worker${add.length === 1 ? "" : "s"}` : "nothing moving here"}
        </span>
      </div>
      <Capacity label="Memory" used={m.memory_used} add={mem} total={m.memory_total} text={free(m.memory_total, m.memory_used + mem)} />
      <Capacity label="Disk" used={m.disk_used} add={disk} total={m.disk_total} text={free(m.disk_total, m.disk_used + disk)} />
      <Capacity label="CPU" used={m.cpu_percent} add={cpu} total={100} text={`${Math.max(0, 100 - m.cpu_percent - cpu).toFixed(0)}% idle${t.host.cpus ? ` · ${t.host.cpus} core${t.host.cpus === 1 ? "" : "s"}` : ""}`} />
    </li>
  );
}

// Rough position of each server stage along the bar. The agent does not report bytes copied.
const stages: [number, string][] = [
  [5, "Starting"],
  [15, "Backing up"],
  [45, "Deploying"],
  [75, "Copying data"],
  [92, "Switching over"],
];

// While data is copied, the bytes sent place the bar between this stage and the next.
function movePercent(s: Migration) {
  if (s.status !== "running") return 100;
  const i = s.stage ?? 0;
  const at = stages[i][0];
  if (!s.total_bytes || !s.bytes) return at;
  return Math.round(at + (stages[i + 1][0] - at) * Math.min(1, s.bytes / s.total_bytes));
}

const duration = (ms: number) => {
  const s = Math.max(0, Math.floor(ms / 1000));
  return s < 60 ? `${s}s` : s < 3600 ? `${Math.floor(s / 60)}m ${s % 60}s` : `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`;
};

// An agent checks in every few seconds, even while busy.
const SILENT_AFTER = 60_000;

/** What shows that a running move is alive: time in this step, data moved and the device's last check-in. */
function activity(s: Migration, now: number) {
  const parts: string[] = [];
  const started = Date.parse(s.stage_started_at ?? "");
  if (started > 0) parts.push(`${duration(now - started)} in this step`);
  if (s.bytes) parts.push(s.total_bytes ? `${bytes(s.bytes)} of ${bytes(s.total_bytes)} sent` : `${bytes(s.bytes)} received`);
  const seen = Date.parse(s.worker_seen_at ?? "");
  const silent = seen > 0 && now - seen > SILENT_AFTER;
  if (seen > 0 && !silent) parts.push(`${s.worker} is responding`);
  return { text: parts.join(" · "), silent: silent ? `${s.worker} has not checked in for ${duration(now - seen)}. Check it has power and network.` : "" };
}

function Bar({ value, tone = "bg-primary", label }: { value: number; tone?: string; label: string }) {
  return (
    <div className="h-2 overflow-hidden rounded-full bg-neutral-200" role="progressbar" aria-label={label} aria-valuenow={value} aria-valuemin={0} aria-valuemax={100}>
      <div className={`h-full rounded-full transition-all duration-700 ${tone}`} style={{ width: `${value}%` }} />
    </div>
  );
}

/** Progress of one move, with what happened in plain words. */
export function MoveProgress({ s }: { s: Migration }) {
  const tone = s.status === "failed" ? "bg-bad" : s.status === "done" ? "bg-ok" : "bg-primary";
  // Ticks so elapsed time visibly advances between polls.
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (s.status !== "running") return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [s.status]);
  const live = activity(s, now);
  return (
    <div className="space-y-1">
      <Bar value={movePercent(s)} tone={tone} label="Move progress" />
      {s.status === "failed" ? (
        <p className="text-xs text-red-600">Not moved. {s.error}</p>
      ) : s.status === "done" ? (
        <p className="text-xs text-green-700">Moved successfully</p>
      ) : (
        <div className="text-xs text-neutral-500">
          <p>
            {s.stage ? `Step ${s.stage} of 4: ` : ""}
            {s.queued ? `Waiting in line: ${s.worker} is busy with another job` : s.step}
          </p>
          {live.text && <p className="tabular-nums">{live.text}</p>}
          {live.silent && <p className="text-amber-700">{live.silent}</p>}
        </div>
      )}
    </div>
  );
}

function Overall({ moves }: { moves: Migration[] }) {
  const finished = moves.filter((m) => m.status !== "running").length;
  const moved = moves.filter((m) => m.status === "done").length;
  const percent = Math.round(moves.reduce((s, m) => s + movePercent(m), 0) / moves.length);
  return (
    <div className="space-y-1">
      <div className="flex justify-between text-sm font-medium">
        <span>
          {finished < moves.length ? "Moving workers" : "Finished"}: {moved} of {moves.length} moved
        </span>
        <span className="tabular-nums">{percent}%</span>
      </div>
      <Bar value={percent} label="Overall progress" />
    </div>
  );
}

/** Moves away from this device that are running, failed, or finished in the last day, so progress survives closing the dialog. */
export function MovesFrom({ d }: { d: Device }) {
  const moves = usePoll(
    async () => {
      const all = await api.projects();
      const found = await Promise.all(
        all.map(async (p) => {
          try {
            const m = await api.migration(p.id);
            const recent = m.status !== "done" || Date.now() - Date.parse(m.finished_at ?? "") < 86400000;
            return m.from_id === d.id && recent ? { p, m } : null;
          } catch {
            return null; // never moved
          }
        }),
      );
      return found.filter((x) => x !== null);
    },
    4000,
    [d.id],
  );
  if (!moves.data?.length) return null;
  return (
    <div className="space-y-3 border-t border-neutral-100 px-5 py-4 text-sm">
      <Overall moves={moves.data.map((x) => x.m)} />
      <ul className="space-y-2">
        {moves.data.map(({ p, m }) => (
          <li key={p.id} className="space-y-1">
            <div>
              {p.name} <span className="text-xs text-neutral-500">to {m.to}</span>
            </div>
            <MoveProgress s={m} />
          </li>
        ))}
      </ul>
    </div>
  );
}

function Choice({ checked, onSelect, title, text, recommended }: { checked: boolean; onSelect: () => void; title: string; text: string; recommended?: boolean }) {
  return (
    <label className={`flex cursor-pointer gap-3 rounded-lg border p-3 ${checked ? "border-primary ring-1 ring-primary" : "border-neutral-200"}`}>
      <input type="radio" name="maintenance-workers" className="mt-1 accent-primary" checked={checked} onChange={onSelect} />
      <span>
        <span className="flex flex-wrap items-center gap-2 font-medium">
          {title}
          {recommended && <Badge tone="info">Recommended</Badge>}
        </span>
        <span className="block text-xs text-neutral-500">{text}</span>
      </span>
    </label>
  );
}

// Containers Orchestrator runs for its own purposes, which aren't the person's workers.
const SYSTEM_CONTAINERS = /^orchestrator(-agent|-proxy|-tunnel|-cloudflared)?$/;

/**
 * What runs on the device but isn't moved from this dialog: extra copies (replicas) of workers
 * that live elsewhere, and containers no worker manages. Listed so that nothing goes down unannounced.
 */
function useOthers(d: Device, mine: Project[], all: Project[]) {
  const [replicas, setReplicas] = useState<{ id: string; name: string; main: string }[] | null>(null);
  // The devices that already run a copy of each worker, by project ID.
  const [copies, setCopies] = useState<Record<string, string[]>>({});
  useEffect(() => {
    api
      .cluster()
      .then((c) => {
        setCopies(Object.fromEntries(c.workers.map((w) => [w.project_id, w.policy.replicas ?? []])));
        setReplicas(c.workers.filter((w) => w.device_id !== d.id && w.policy.replicas?.includes(d.id)).map((w) => ({ id: w.project_id, name: w.name, main: w.device })));
      })
      .catch(() => setReplicas([]));
  }, [d.id]);
  const known = new Set([...mine, ...all.filter((p) => replicas?.some((r) => r.id === p.id))].map(containerName));
  const containers = d.containers.filter(
    (c) => (c.state === "running" || c.state === "restarting") && !known.has(c.name) && !(c.compose_project && known.has(c.compose_project)) && !SYSTEM_CONTAINERS.test(c.name),
  );
  return { replicas, containers, copies };
}

function Others({ d, replicas, containers }: { d: Device; replicas: { id: string; name: string; main: string }[]; containers: Device["containers"] }) {
  if (!replicas.length && !containers.length) return null;
  return (
    <div className="rounded-md border border-neutral-200">
      <div className="border-b border-neutral-100 px-3 py-2">
        <p className="font-medium">Also running on {d.name}</p>
        <p className="text-xs text-neutral-500">These stay on {d.name} and are down only while it is off.</p>
      </div>
      <ul className="divide-y divide-neutral-100">
        {replicas.map((r) => (
          <li key={r.id} className="px-3 py-2">
            {r.name}
            <span className="block text-xs text-neutral-500">
              One of its copies. Another keeps running on {r.main || "another device"}. Manage copies on the <Link className="underline" to="/cluster">Cluster page</Link>.
            </span>
          </li>
        ))}
        {containers.map((c) => (
          <li key={c.id} className="px-3 py-2">
            {c.name}
            <span className="block truncate text-xs text-neutral-500">Container not managed by a worker · {c.image}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

export function MaintenanceModal({ d, onClose, onDone }: { d: Device; onClose: () => void; onDone: () => void }) {
  const projects = usePoll(api.projects, 0);
  const devices = usePoll(api.devices, 0);
  const mine = (projects.data ?? []).filter((p: Project) => p.device_id === d.id);
  const targets = (devices.data ?? []).filter((t) => t.id !== d.id && !t.maintenance && t.status === "online" && !t.host.monitor_only);
  const needs = useNeeds(d, mine);
  const others = useOthers(d, mine, projects.data ?? []);
  const [note, setNote] = useState("");
  const [hours, setHours] = useState(0);
  const [choice, setChoice] = useState<"move" | "stay">("move");
  // Destinations the person picked; anything not picked follows the recommendation. "" means stay.
  const [picked, setPicked] = useState<Record<string, string>>({});
  const [changes, setChanges] = useState<Record<string, Record<string, string>>>({});
  const [started, setStarted] = useState<Record<string, Migration | string>>({});
  const [moving, setMoving] = useState<Project[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // A device that already runs a copy of a worker isn't a destination for it: moving there would overwrite that copy.
  const canTake = (project: string, device: string) => !others.copies[project]?.includes(device);
  const best = recommend(needs ?? [], targets.map(roomOf), d.host.arch, canTake);
  const dest = (p: Project) => picked[p.id] ?? best[p.id] ?? "";
  const loaded = !!projects.data && !!devices.data && others.replicas !== null && (mine.length === 0 || needs !== null);
  const canMove = mine.length > 0 && targets.length > 0;
  const move = canMove && choice === "move";
  const chosen = move ? mine.filter((p) => dest(p)) : [];
  const staying = mine.length - chosen.length;
  // Ports that workers listed earlier will take on the same device.
  const ahead = (p: Project) =>
    chosen
      .slice(0, Math.max(chosen.indexOf(p), 0))
      .filter((o) => dest(o) === dest(p))
      .map((o) => ({ name: o.name, ports: portsNeeded(o).map((k) => changed(k, changes[o.id])) }));
  const clashesFor = (p: Project) => {
    const t = targets.find((x) => x.id === dest(p));
    return t ? clashes(p, t, changes[p.id], ahead(p)) : [];
  };
  const blocked = chosen.filter((p) => clashesFor(p).length > 0).length;

  const running = Object.entries(started).filter(([, v]) => typeof v !== "string" && v.status === "running").map(([id]) => id);
  useEffect(() => {
    if (running.length === 0) return;
    const t = setInterval(async () => {
      for (const id of running) {
        try {
          const m = await api.migration(id);
          setStarted((s) => ({ ...s, [id]: m }));
        } catch {}
      }
    }, 2000);
    return () => clearInterval(t);
  }, [running.join(",")]);

  const enter = async () => {
    setBusy(true);
    setError(null);
    const going = chosen.map((p) => ({ p, to: dest(p), port_changes: neededChanges(p, targets.find((t) => t.id === dest(p))!, changes[p.id], ahead(p)) }));
    try {
      await api.updateDevice(d.id, { maintenance: true, maintenance_note: note, maintenance_hours: hours });
      onDone();
      if (going.length === 0) {
        onClose();
        return;
      }
      // Moved projects leave this device's list, so remember what was here.
      setMoving(mine);
      for (const { p, to, port_changes } of going) {
        try {
          const m = await api.migrateProject(p.id, { device_id: to, with_data: p.source.type !== "compose", stop_source: true, remove_source: true, port_changes });
          setStarted((s) => ({ ...s, [p.id]: m }));
        } catch (err) {
          setStarted((s) => ({ ...s, [p.id]: err instanceof Error ? err.message : String(err) }));
        }
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const moves = Object.values(started).filter((v) => typeof v !== "string");
  return (
    <Modal title={moving.length ? `Maintenance mode: ${d.name}` : `Put ${d.name} into maintenance mode?`} onClose={onClose}>
      <div className="space-y-4 p-5 text-sm">
        {moving.length > 0 ? (
          <>
            {moves.length > 0 && <Overall moves={moves} />}
            <ul className="divide-y divide-neutral-100 rounded-md border border-neutral-200">
              {moving.map((p) => {
                const s = started[p.id];
                return (
                  <li key={p.id} className="space-y-1 px-3 py-2">
                    <div className="truncate">
                      {p.name}
                      {typeof s === "object" && <span className="ml-2 text-xs text-neutral-500">to {s.to}</span>}
                    </div>
                    {typeof s === "object" ? (
                      <MoveProgress s={s} />
                    ) : (
                      <p className={`text-xs ${s ? "text-red-600" : "text-neutral-500"}`}>{s ? `Could not start the move: ${s}` : dest(p) ? "Waiting to start…" : `Staying on ${d.name}`}</p>
                    )}
                  </li>
                );
              })}
            </ul>
            <p className="text-xs text-neutral-500">You can close this. Moves carry on, and their progress stays on this page. Leave {d.name} powered on until they finish.</p>
          </>
        ) : !loaded ? (
          <p className="text-neutral-500">Checking workers and devices…</p>
        ) : mine.length === 0 ? (
          <p>{others.replicas?.length || others.containers.length ? "There are no workers to move." : "No workers are running on this device."} New workers will be placed on other devices.</p>
        ) : (
          <>
            <p>
              {mine.length} worker{mine.length === 1 ? " runs" : "s run"} on {d.name}. What should happen to {mine.length === 1 ? "it" : "them"}?
            </p>
            {canMove ? (
              <div className="space-y-2" role="radiogroup" aria-label="What happens to the workers">
                <Choice checked={move} onSelect={() => setChoice("move")} recommended title="Move to another device first" text="They keep running. Each takes its new device's IP address." />
                <Choice checked={!move} onSelect={() => setChoice("stay")} title={`Leave on ${d.name}`} text={`They go offline whenever ${d.name} is shut down or restarted.`} />
              </div>
            ) : (
              <p className="text-neutral-600">No other device is online to take them, so they stay on {d.name} and go offline if it is shut down.</p>
            )}
            {move && (
              <>
                <ul className="divide-y divide-neutral-100 rounded-md border border-neutral-200">
                  {mine.map((p) => {
                    const n = needs?.find((x) => x.id === p.id);
                    const uses = [n?.memory && `${bytes(n.memory)} memory`, n?.disk && `${bytes(n.disk)} data`].filter(Boolean).join(", ");
                    return (
                      <li key={p.id} className="grid grid-cols-1 items-center gap-2 px-3 py-2 sm:grid-cols-[minmax(0,1fr)_16rem]">
                        <span className="min-w-0">
                          <span className="block truncate">{p.name}</span>
                          <span className="block text-xs text-neutral-500">
                            {p.source.type === "compose" ? "Stack: redeployed, volumes not copied" : uses ? `Uses ${uses}` : "Usage not reported"}
                          </span>
                        </span>
                        <select className={`${inputClass} w-full`} value={dest(p)} onChange={(e) => setPicked({ ...picked, [p.id]: e.target.value })} aria-label={`Move ${p.name} to`}>
                          <option value="">Stay on {d.name}</option>
                          {targets.filter((t) => canTake(p.id, t.id)).map((t) => (
                            <option key={t.id} value={t.id}>
                              {t.name}
                              {best[p.id] === t.id ? " (recommended)" : ""}
                              {clashes(p, t).length ? " (port in use)" : ""}
                            </option>
                          ))}
                        </select>
                        {(() => {
                          const t = targets.find((x) => x.id === dest(p));
                          if (!t) return null;
                          return clashes(p, t, {}, ahead(p)).map((c) => {
                            const port = c.key.split("/")[0];
                            return (
                              <div key={c.key} className="sm:col-span-2">
                                <PortFix
                                  p={p}
                                  t={t}
                                  clash={c}
                                  value={changes[p.id]?.[port]}
                                  resolved={!clashesFor(p).some((x) => x.key === c.key)}
                                  onChange={(next) => setChanges({ ...changes, [p.id]: { ...changes[p.id], [port]: next } })}
                                  others={targets.filter((o) => canTake(p.id, o.id))}
                                />
                              </div>
                            );
                          });
                        })()}
                      </li>
                    );
                  })}
                </ul>
                <div className="rounded-md border border-neutral-200">
                  <div className="border-b border-neutral-100 px-3 py-2 text-xs font-medium uppercase tracking-wide text-neutral-500">Capacity after the move</div>
                  <ul className="divide-y divide-neutral-100">
                    {targets.map((t) => (
                      <TargetCard key={t.id} t={t} source={d} recommended={Object.values(best).includes(t.id)} add={(needs ?? []).filter((n) => chosen.some((p) => p.id === n.id && dest(p) === t.id))} />
                    ))}
                  </ul>
                </div>
                <p className="text-xs text-neutral-500">
                  Update anything that points at {d.name}'s IP address. Cloudflare Tunnel routes and Cloudflare-managed DNS records update automatically.
                  {staying > 0 && ` ${staying} worker${staying === 1 ? "" : "s"} will stay on ${d.name}.`}
                </p>
              </>
            )}
          </>
        )}
        {moving.length === 0 && loaded && <Others d={d} replicas={others.replicas ?? []} containers={others.containers} />}
        {moving.length === 0 && (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field label="Reason (optional)">
              <input className={inputClass} value={note} maxLength={300} onChange={(e) => setNote(e.target.value)} placeholder="e.g. Replacing the SD card" />
            </Field>
            <Field label="Ends">
              <select className={inputClass} value={hours} onChange={(e) => setHours(Number(e.target.value))}>
                {hourOptions.map(([h, l]) => (
                  <option key={h} value={h}>
                    {l}
                  </option>
                ))}
              </select>
            </Field>
          </div>
        )}
        {error && <ErrorNote>{error}</ErrorNote>}
        <div className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
          <Button onClick={onClose}>{moving.length ? "Close" : "Cancel"}</Button>
          {moving.length === 0 && (
            <Button variant={!move && mine.length ? "danger" : "primary"} disabled={busy || !loaded || (move && (chosen.length === 0 || blocked > 0))} onClick={enter}>
              {move ? (blocked ? `Fix ${blocked} port conflict${blocked === 1 ? "" : "s"} to continue` : chosen.length ? `Move ${chosen.length} and enter maintenance` : "Choose a destination") : mine.length ? "Enter without moving" : "Enter maintenance mode"}
            </Button>
          )}
        </div>
      </div>
    </Modal>
  );
}
