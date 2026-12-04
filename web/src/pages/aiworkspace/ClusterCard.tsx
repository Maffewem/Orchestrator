// Clustering for AI workspaces: the settings card (Permissions tab) and the Cluster page section.
// Self-contained so removing the feature is deleting this file and two small hooks.
import { useState } from "react";
import { Link } from "react-router";
import { Badge, Button, Card, CardHeader, ErrorNote, Table, Td, Toggle } from "../../components/ui";
import { api } from "../../api";
import { usePoll } from "../../lib";
import { aiApi, type ClusterWorkspaces, type WSCluster, type Workspace } from "./api";

export function WorkspaceClusterSettings({ w, onChanged }: { w: Workspace; onChanged: () => void }) {
  const devices = usePoll(api.devices, 15000).data ?? [];
  const c = w.config.cluster ?? {};
  const [v, setV] = useState<WSCluster>({ ...c, allowed_devices: c.allowed_devices ?? [] });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const allowed = v.allowed_devices ?? [];
  const toggleDevice = (id: string) => setV({ ...v, allowed_devices: allowed.includes(id) ? allowed.filter((x) => x !== id) : [...allowed, id] });
  const save = async () => {
    setBusy(true);
    setError(null);
    try { await aiApi.setCluster(w.id, v); onChanged(); } catch (e) { setError(e instanceof Error ? e.message : String(e)); } finally { setBusy(false); }
  };
  return (
    <Card>
      <CardHeader title="Clustering" subtitle="Which devices the workspace and the projects it creates may use. Failover only runs while it is switched on for the whole server on the Cluster page." />
      <div className="space-y-4 p-5 text-sm">
        <div>
          <p className="mb-1 font-medium">Allowed devices</p>
          <p className="mb-2 text-neutral-500">The workspace may fail over to these, and its projects may be created on or copied to them. Empty means its own device for projects and any device for failover.</p>
          <div className="flex flex-wrap gap-3">
            {devices.map((d) => (
              <label key={d.id} className="flex items-center gap-1.5">
                <input type="checkbox" checked={allowed.includes(d.id)} onChange={() => toggleDevice(d.id)} />
                {d.name}{d.id === w.device_id && <span className="text-neutral-500"> (current)</span>}
              </label>
            ))}
          </div>
        </div>
        <label className="flex items-center gap-3"><Toggle checked={!!v.failover} onChange={(f) => setV({ ...v, failover: f })} label="Fail over" /> Move the workspace, and the projects it creates, to another allowed device when theirs stays offline</label>
        <label className="flex items-center gap-3"><Toggle checked={!!v.replicate} onChange={(f) => setV({ ...v, replicate: f })} label="Replicate projects" /> Run an independent copy of each project it creates on every other allowed device</label>
        <label className="flex items-center gap-2"><input type="checkbox" checked={!!v.start_empty} onChange={(e) => setV({ ...v, start_empty: e.target.checked })} /> Fail over even with no backup (Claude's sign-in and files are then lost and it starts fresh)</label>
        <div className="rounded-md border border-neutral-200 bg-neutral-50 p-3 text-neutral-600">
          A running Claude session cannot move. After a failover the workspace starts again on the new device from the newest backup on the server, so keep it backed up, and Claude resumes the last conversation if the files came with it. Docker access is per device: the socket or Docker-in-Docker sandbox on the new device is a different one. Copies of projects are independent and are not synced.
        </div>
        <Button disabled={busy} onClick={save}>Save</Button>
        {error && <ErrorNote>{error}</ErrorNote>}
      </div>
    </Card>
  );
}

/** The Cluster page section: where every workspace runs and what each reserves. */
export function ClusterWorkspacesSection({ data }: { data: ClusterWorkspaces }) {
  if (data.items.length === 0) return null;
  return (
    <Card>
      <CardHeader title="AI workspaces" subtitle="Where each workspace runs, its limits, and whether it can fail over. Change these on the workspace's Permissions tab." />
      <Table head={["Workspace", "Device", "Limits", "Cluster"]}>
          {data.items.map((w) => (
            <tr key={w.id} className="border-t border-neutral-100 align-top">
              <Td><Link to={`/ai-workspaces/${w.id}`} className="text-primary hover:underline">{w.name}</Link><span className="block text-xs text-neutral-500">{w.projects} project{w.projects === 1 ? "" : "s"}</span></Td>
              <Td>{w.device} <Badge tone={w.state === "running" ? "ok" : "warn"}>{w.state}</Badge>{w.last_failover && <span className="block text-xs text-neutral-500">moved from {w.last_failover.from_name}{w.last_failover.with_data ? "" : " with no data"}</span>}</Td>
              <Td>{w.cpus ? `${w.cpus} cores` : "no CPU limit"}, {w.memory_mb ? `${w.memory_mb} MB` : "no memory limit"}</Td>
              <Td>
                {w.cluster.failover ? <Badge tone="ok">fails over</Badge> : <Badge tone="neutral">stays put</Badge>}
                {w.cluster.replicate && <span className="ml-1"><Badge tone="info">copies projects</Badge></span>}
                {(w.notes ?? []).map((n) => <span key={n} className="mt-1 block text-xs text-neutral-500">{n}</span>)}
                {w.cluster.failover && (w.targets ?? []).some((t) => !t.fits) && <span className="mt-1 block text-xs text-amber-700">Does not fit on: {(w.targets ?? []).filter((t) => !t.fits).map((t) => t.device).join(", ")}</span>}
              </Td>
            </tr>
          ))}
      </Table>
      <div className="border-t border-neutral-100 px-4 py-3 text-xs text-neutral-500">
        Reserved per device: {data.devices.map((d) => `${d.device} ${d.workspaces} workspace${d.workspaces === 1 ? "" : "s"}, ${d.cpus || 0} cores, ${d.memory_mb || 0} MB${d.unlimited ? ` (${d.unlimited} unlimited)` : ""}`).join("; ")}
      </div>
    </Card>
  );
}
