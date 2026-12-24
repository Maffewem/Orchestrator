import { useEffect, useState } from "react";
import { Link, Route, Routes, useParams } from "react-router";
import { Archive, Download, FileText, GitBranch, RefreshCw, RotateCcw, SquareTerminal, Trash2 } from "lucide-react";
import { api, type Backup, type BackupPolicy, type Deployment, type FleetContainer } from "../api";
import { useCrumbs } from "../components/Layout";
import RestoreDialog, { RestoreRuns } from "../components/Restore";
import { whyStopped } from "../workerState";
import DomainsPanel from "../components/Domains";
import PowerControls from "../components/PowerControls";
import { LiveLogs, Shell } from "../components/Streams";
import { useCan } from "../components/auth";
import PreviewsPanel from "../components/Previews";
import { WorkerMetricsTab } from "../components/WorkerMetrics";
import { Badge, Button, Card, CardHeader, Empty, ErrorNote, Field, Loading, PageHeader, StatusDot, Table, Tabs, Td, inputClass } from "../components/ui";
import { ago, bytes, pct, usePoll, useTick } from "../lib";
import WorkerOverview from "./WorkerOverview";
import { DeploymentLine, Sparkline, versionId } from "../components/DeploymentLine";
import { confirmDialog } from "../components/dialogs";
import { AdoptDialog, adoptable } from "../components/Adopt";
import { PackagePlus } from "lucide-react";
import { Pager, usePaged } from "../components/Pager";

const days = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

export default function WorkerPage() {
  const { deviceId = "", name = "" } = useParams();
  const fleet = usePoll(api.containers, 5000);
  const device = usePoll(() => api.device(deviceId), 10000, [deviceId]);
  const w = fleet.data?.find((c) => c.device_id === deviceId && c.name === name);
  useCrumbs([{ label: "Workers", to: "/containers" }, { label: name }]);

  if (fleet.error && !fleet.data) return <ErrorNote>{fleet.error}</ErrorNote>;
  if (!fleet.data) return <Loading />;
  if (!w) return <Empty title="Worker not found">No worker named {name} is reported by that device right now.</Empty>;

  const base = `/workers/${deviceId}/${encodeURIComponent(name)}`;
  return (
    <>
      <PageHeader
        back={{ to: "/containers", label: "Workers" }}
        title={
          <span className="flex items-center gap-3">
            <StatusDot status={w.state} />
            {w.name}
          </span>
        }
        description={
          <>
            on <Link to={`/devices/${w.device_id}`} className="text-primary hover:underline">{w.device_name}</Link> · {whyStopped(w)?.text ?? w.status}
          </>
        }
        actions={<WorkerActions w={w} onDone={fleet.reload} />}
      />
      <div className="mb-6">
        <Tabs
          items={[
            { to: base, label: "Overview", end: true },
            { to: `${base}/deployments`, label: "Deployments" },
            { to: `${base}/metrics`, label: "Metrics" },
            { to: `${base}/domains`, label: "Domains" },
            ...(w.project_id ? [{ to: `${base}/previews`, label: "Previews" }] : []),
            { to: `${base}/backups`, label: "Backups" },
          ]}
        />
      </div>
      <Routes>
        <Route index element={<WorkerOverview w={w} addresses={device.data?.host.addresses ?? w.device_addresses} canBackup={!!device.data?.host.capabilities?.includes("backup")} />} />
        <Route path="deployments" element={<Deployments w={w} />} />
        <Route path="metrics" element={<WorkerMetricsTab deviceId={w.device_id} name={w.name} projectId={w.project_id || undefined} />} />
        <Route
          path="domains"
          element={
            w.project_id ? (
              <DomainsPanel projectId={w.project_id} name={w.name} />
            ) : (
              <Card>
                <Empty icon={<GitBranch className="size-8" />} title="Not deployed by Orchestrator">
                  Domains are available for workers created from a project.
                </Empty>
              </Card>
            )
          }
        />
        <Route path="previews" element={w.project_id ? <PreviewsPanel projectId={w.project_id} /> : null} />
        <Route path="backups" element={<Backups w={w} canBackup={!!device.data?.host.capabilities?.includes("backup")} deviceLoaded={!!device.data} />} />
      </Routes>
    </>
  );
}

function WorkerActions({ w, onDone }: { w: FleetContainer; onDone: () => void }) {
  const [error, setError] = useState<string | null>(null);
  const running = w.state === "running";
  const isAdmin = useCan("admin");
  const [view, setView] = useState<"logs" | "shell" | "adopt" | null>(null);
  const fleet = usePoll(api.containers, 5000);
  return (
    <>
      {isAdmin && adoptable(w) && (
        <Button variant="primary" icon={<PackagePlus className="size-4" />} onClick={() => setView("adopt")}>
          Adopt as project
        </Button>
      )}
      {view === "adopt" && (
        <AdoptDialog
          deviceId={w.device_id}
          deviceName={w.device_name}
          containers={(fleet.data ?? [w]).filter((c) => c.device_id === w.device_id)}
          selected={[w.id]}
          onClose={() => setView(null)}
          onDone={onDone}
        />
      )}
      {error && <span className="text-sm text-bad">{error}</span>}
      <Button icon={<FileText className="size-4" />} onClick={() => setView("logs")}>
        Logs
      </Button>
      {isAdmin && running && (
        <Button icon={<SquareTerminal className="size-4" />} onClick={() => setView("shell")}>
          Shell
        </Button>
      )}
      {view === "logs" && <LiveLogs deviceId={w.device_id} container={w.id} name={w.name} onClose={() => setView(null)} />}
      {view === "shell" && <Shell deviceId={w.device_id} container={w.id} name={w.name} onClose={() => setView(null)} />}
      <PowerControls deviceId={w.device_id} containerId={w.id} name={w.name} image={w.image} state={w.state} onDone={onDone} onError={setError} />
    </>
  );
}

// --- Deployments, laid out like Cloudflare's deployment list ---

function Deployments({ w }: { w: FleetContainer }) {
  const projectId = w.project_id;
  const deps = usePoll(() => (projectId ? api.projectDeployments(projectId) : Promise.resolve([] as Deployment[])), 4000, [projectId]);
  const pagedDeps = usePaged(deps.data ?? [], "worker-deployments", 10);
  const metrics = usePoll(() => api.deviceMetrics(w.device_id), 15000, [w.device_id]);
  const device = usePoll(() => api.device(w.device_id), 10000, [w.device_id]);
  useTick(1000);
  if (!projectId) {
    return (
      <Card>
        <Empty icon={<GitBranch className="size-8" />} title="Not deployed by Orchestrator">
          Deployments appear here for workers created from a project. This one was started outside Orchestrator; use Adopt as project at the top of the page to manage it here.
        </Empty>
      </Card>
    );
  }
  if (!deps.data) return <Loading />;
  const active = deps.data.find((d) => d.status === "succeeded");
  const samples = metrics.data ?? [];
  const m = device.data?.metrics;
  return (
    <div className="space-y-4">
      <Card>
        <div className="border-b border-neutral-200 px-5 py-3 text-sm font-medium text-neutral-600">Active deployment</div>
        {active ? (
          <dl className="grid grid-cols-1 gap-5 p-5 text-sm sm:grid-cols-2 lg:grid-cols-5">
            <div>
              <dt className="text-neutral-500">Version ID</dt>
              <dd className="mt-1 font-mono text-base">{versionId(active)}</dd>
            </div>
            <div>
              <dt className="text-neutral-500">Deployed</dt>
              <dd className="mt-1 text-base">{ago(active.finished_at ?? active.created_at)}</dd>
            </div>
            <div>
              <dt className="text-neutral-500">Status</dt>
              <dd className="mt-1 text-base">{w.state === "running" ? <span className="text-ok">Running</span> : <span className={whyStopped(w)?.bad ? "text-bad" : undefined}>{whyStopped(w)?.text ?? w.status}</span>}</dd>
              <p className="text-xs text-neutral-500">{w.state === "running" ? w.status : ""}</p>
            </div>
            <div>
              <dt className="text-neutral-500">Device CPU{m ? ` · ${m.cpu_percent.toFixed(0)}%` : ""}</dt>
              <dd className="mt-1"><Sparkline values={samples.map((s) => s.cpu)} /></dd>
            </div>
            <div>
              <dt className="text-neutral-500">Device memory{m ? ` · ${Math.round(pct(m.memory_used, m.memory_total))}% of ${bytes(m.memory_total)}` : ""}</dt>
              <dd className="mt-1"><Sparkline values={samples.map((s) => s.mem)} color="#f6821f" /></dd>
            </div>
          </dl>
        ) : (
          <p className="p-5 text-sm text-neutral-500">Nothing has deployed successfully yet.</p>
        )}
      </Card>

      <div className="flex items-center justify-between">
        <Link to={`/projects/${projectId}/deployments`}>
          <Button>View rollout history</Button>
        </Link>
        <Button aria-label="Refresh" icon={<RefreshCw className="size-4" />} onClick={deps.reload} />
      </div>

      <Card>
        {deps.data.length === 0 ? (
          <Empty title="No deployments yet" />
        ) : (
          <div className="divide-y divide-neutral-100">
            {pagedDeps.items.map((d) => (
              <DeploymentLine key={d.id} d={d} live={active?.id === d.id} onChanged={deps.reload} />
            ))}
          </div>
        )}
        <Pager paged={pagedDeps} noun="Deployments" />
      </Card>
    </div>
  );
}

// --- Backups ---

function Backups({ w, canBackup, deviceLoaded }: { w: FleetContainer; canBackup: boolean; deviceLoaded: boolean }) {
  const isAdmin = useCan("admin");
  const policy = usePoll(() => api.backupPolicy(w.device_id, w.name), 0, [w.device_id, w.name]);
  const backups = usePoll(() => api.backups().then((all) => all.filter((b) => b.device_id === w.device_id && b.container_name === w.name)), 3000, [w.device_id, w.name]);
  const pagedBackups = usePaged(backups.data ?? [], "worker-backups", 10);
  const [restoring, setRestoring] = useState<string | null>(null);
  const [started, setStarted] = useState(0);
  const [p, setP] = useState<BackupPolicy | null>(null);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  useEffect(() => {
    if (policy.data && !p) {
      const tz = policy.data.mode === "off" && policy.data.tz === "UTC" ? Intl.DateTimeFormat().resolvedOptions().timeZone : policy.data.tz;
      setP({ ...policy.data, tz });
    }
  }, [policy.data, p]);
  const set = (x: Partial<BackupPolicy>) => {
    setSaved(false);
    setP({ ...(p as BackupPolicy), ...x });
  };
  const fail = (e: unknown) => setError(e instanceof Error ? e.message : String(e));

  const save = async () => {
    if (!p) return;
    setError(null);
    try {
      const { next_run: _n, last_run: _l, ...rest } = p;
      void _n; void _l;
      setP(await api.setBackupPolicy(w.device_id, w.name, rest));
      setSaved(true);
    } catch (e) {
      fail(e);
    }
  };
  const act = async (b: Backup, kind: "download" | "delete") => {
    if (kind === "delete" && !(await confirmDialog({ title: "Delete this backup?", confirmLabel: "Delete", danger: true }))) return;
    setBusy(b.id + kind);
    setError(null);
    try {
      if (kind === "download") await api.downloadBackup(b);
      else await api.deleteBackup(b.id);
      backups.reload();
    } catch (e) {
      fail(e);
    } finally {
      setBusy(null);
    }
  };

  const usable = (backups.data ?? []).filter((b) => b.status === "complete").sort((a, b) => b.created_at.localeCompare(a.created_at));
  return (
    <div className="space-y-4">
      <RestoreRuns deviceId={w.device_id} container={w.name} version={started} />
      {restoring && usable.length > 0 && <RestoreDialog backups={usable} initial={restoring} onClose={() => setRestoring(null)} onStarted={() => { setStarted((n) => n + 1); backups.reload(); }} />}
      {deviceLoaded && !canBackup && (
        <p className="rounded-lg bg-amber-50 px-4 py-3 text-sm">
          The agent on {w.device_name} is older than this server and can't back up workers. Update it from the <Link to="/updates" className="font-medium underline">Updates page</Link>, or if it's too old for that, re-run the install command from Devices &gt; Add device on that device.
        </p>
      )}
      {error && <ErrorNote>{error}</ErrorNote>}
      <Card>
        <CardHeader title="Automatic backups" subtitle="Back this worker up on a schedule and keep the newest few. Manual backups are never deleted automatically." />
        {!p ? (
          <Loading />
        ) : (
          <div className="space-y-4 p-5">
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-5">
              <Field label="Back up">
                <select className={inputClass} value={p.mode} onChange={(e) => set({ mode: e.target.value as BackupPolicy["mode"] })}>
                  <option value="off">Never (manual only)</option>
                  <option value="daily">Every day</option>
                  <option value="weekly">Every week</option>
                </select>
              </Field>
              {p.mode === "weekly" && (
                <Field label="Day">
                  <select className={inputClass} value={p.weekday} onChange={(e) => set({ weekday: Number(e.target.value) })}>
                    {days.map((d, i) => <option key={d} value={i}>{d}</option>)}
                  </select>
                </Field>
              )}
              {p.mode !== "off" && (
                <>
                  <Field label="At">
                    <input type="time" className={inputClass} value={p.time} onChange={(e) => set({ time: e.target.value })} />
                  </Field>
                  <Field label="Time zone">
                    <input className={inputClass} value={p.tz} onChange={(e) => set({ tz: e.target.value })} />
                  </Field>
                  <Field label="Keep">
                    <input type="number" min={1} max={100} className={inputClass} value={p.keep} onChange={(e) => set({ keep: Number(e.target.value) })} />
                  </Field>
                </>
              )}
            </div>
            {p.mode === "daily" && (
              <div className="space-y-2">
                <label className="flex items-center gap-2 text-sm">
                  <input type="checkbox" checked={p.consolidate} onChange={(e) => set({ consolidate: e.target.checked, weekly_keep: p.weekly_keep || 4 })} />
                  Thin older daily backups to one per week
                </label>
                {p.consolidate && (
                  <div className="flex flex-wrap items-center gap-2 pl-6 text-sm text-neutral-600">
                    Keep the newest {p.keep} daily backups, then one per week for
                    <input type="number" min={1} max={52} className={`${inputClass} w-20`} aria-label="Weekly backups to keep" value={p.weekly_keep || 4} onChange={(e) => set({ weekly_keep: Number(e.target.value) })} />
                    weeks.
                  </div>
                )}
              </div>
            )}
            {p.mode !== "off" && (
              <p className="text-sm text-neutral-600">
                {p.estimated_size
                  ? `Estimated ${bytes(p.estimated_size)} per backup (from the latest backups), about ${bytes(p.estimated_size * (p.keep + (p.mode === "daily" && p.consolidate ? p.weekly_keep || 4 : 0)))} when ${p.keep + (p.mode === "daily" && p.consolidate ? p.weekly_keep || 4 : 0)} are kept.`
                  : "No size estimate yet: it appears after the first backup completes."}
              </p>
            )}
            {p.mode !== "off" && p.next_run && <p className="text-sm text-neutral-600">Next backup: {new Date(p.next_run).toLocaleString()}{p.last_run ? ` · last run ${ago(p.last_run)}` : ""}</p>}
            <div className="flex items-center gap-3">
              {isAdmin && <Button variant="primary" onClick={save}>Save</Button>}
              {saved && <span className="text-sm text-neutral-600">Saved</span>}
              {isAdmin && <Button
                className="ml-auto"
                icon={<Archive className="size-4" />}
                loading={busy === "now"}
                onClick={async () => {
                  setBusy("now");
                  setError(null);
                  try {
                    await api.createBackup(w.device_id, w.id);
                    backups.reload();
                  } catch (e) {
                    fail(e);
                  } finally {
                    setBusy(null);
                  }
                }}
              >
                Back up now
              </Button>}
            </div>
          </div>
        )}
      </Card>
      <Card>
        <CardHeader title="Backups of this worker" action={isAdmin && usable.length > 0 && <Button size="sm" icon={<RotateCcw className="size-3.5" />} onClick={() => setRestoring(usable[0].id)}>Restore</Button>} />
        {!backups.data ? (
          <Loading />
        ) : backups.data.length === 0 ? (
          <Empty icon={<Archive className="size-8" />} title="No backups yet" />
        ) : (
          <Table head={["Taken", "Type", "Status", "Size", ""]}>
            {pagedBackups.items.map((b) => (
              <tr key={b.id} className="hover:bg-neutral-50">
                <Td className="whitespace-nowrap">{ago(b.created_at)}</Td>
                <Td><Badge>{b.source === "scheduled" ? "Scheduled" : b.source === "before-restore" ? "Before a restore" : b.source === "before-move" ? "Before a move" : "Manual"}</Badge></Td>
                <Td>
                  <Badge tone={{ pending: "info", complete: "ok", failed: "bad" }[b.status] as "info" | "ok" | "bad"}>{b.status === "pending" ? "In progress" : b.status === "complete" ? "Complete" : "Failed"}</Badge>
                  {b.error && <span className="mt-1 block max-w-64 text-xs text-bad">{b.error}</span>}
                </Td>
                <Td className="whitespace-nowrap text-neutral-600">{b.status === "complete" ? bytes(b.size) : "—"}</Td>
                <Td>
                  <div className="flex justify-end gap-1">
                    {isAdmin && b.status === "complete" && (
                      <>
                        <Button size="sm" variant="ghost" title="Download" loading={busy === b.id + "download"} icon={<Download className="size-3.5" />} onClick={() => act(b, "download")} />
                        <Button size="sm" variant="ghost" title="Restore" icon={<RotateCcw className="size-3.5" />} onClick={() => setRestoring(b.id)} />
                      </>
                    )}
                    {isAdmin && <Button size="sm" variant="ghost" title="Delete" loading={busy === b.id + "delete"} icon={<Trash2 className="size-3.5" />} onClick={() => act(b, "delete")} />}
                  </div>
                </Td>
              </tr>
            ))}
          </Table>
        )}
        <Pager paged={pagedBackups} noun="Backups" />
      </Card>
    </div>
  );
}
