import { useState } from "react";
import { api, type Device, type MeshView } from "../api";
import { useCan } from "./auth";
import { Button, FoldCard } from "./ui";
import { usePoll } from "../lib";

/** Joins the device to Cloudflare Mesh, so devices on different networks can reach each other. */
export default function MeshCard({ d }: { d: Device }) {
  const isAdmin = useCan("admin");
  const mesh = usePoll(() => api.mesh(d.id), 5000, [d.id]);
  const m = mesh.data;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const set = async (enabled: boolean) => {
    setBusy(true);
    setError(null);
    try {
      await api.setMesh(d.id, enabled);
      mesh.reload();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };
  if (!isAdmin || !m) return null;
  const status = (v: MeshView) => (v.ip ? "Connected" : v.error ? "Could not join" : "Joining…");
  return (
    <FoldCard title="Private network" subtitle="Reach other devices and their workers from any network, through Cloudflare Mesh.">
      <div className="space-y-3 p-5 text-sm">
        {m.unsupported && !m.enabled ? (
          <p className="text-neutral-500">{m.unsupported}</p>
        ) : !m.cloudflare_connected && !m.enabled ? (
          <p className="text-neutral-500">Connect Cloudflare in Settings first.</p>
        ) : (
          <>
            {m.enabled && (
              <p>
                <span className="font-medium">{status(m)}</span>
                {m.ip && <span className="ml-2 font-mono">{m.ip}</span>}
              </p>
            )}
            {m.enabled && m.error && <p className="text-bad">{m.error}</p>}
            {!m.enabled && (
              <p className="text-neutral-500">
                Runs Cloudflare's client on this device. Only traffic to other joined devices (100.96.x.x) goes through it, and the join is undone if the device can no longer reach this server. The first join also adds a device profile to your Zero Trust account and turns on its Gateway proxy and device-to-device traffic. The Cloudflare token needs Zero Trust Edit, Cloudflare One Connector: WARP Edit, and Access: Organizations, Identity Providers, and Groups Read.
              </p>
            )}
            <div className="flex gap-2">
              {(!m.enabled || m.error) && (
                <Button variant="primary" disabled={busy || d.status !== "online"} onClick={() => set(true)}>
                  {m.enabled ? "Try again" : "Join private network"}
                </Button>
              )}
              {m.enabled && (
                <Button disabled={busy || d.status !== "online"} onClick={() => set(false)}>
                  Leave
                </Button>
              )}
            </div>
          </>
        )}
        {error && <p className="text-bad">{error}</p>}
        {m.enabled && m.peers.length > 0 && (
          <div>
            <p className="font-medium">Reachable from this device</p>
            <p className="text-neutral-500">Use these addresses with a worker's published port.</p>
            <ul className="mt-1 space-y-1">
              {m.peers.map((p) => (
                <li key={p.id} className="flex justify-between gap-3">
                  <span>{p.name}{!p.online && <span className="text-neutral-500"> (offline)</span>}</span>
                  <span className="font-mono">{p.ip}</span>
                </li>
              ))}
            </ul>
          </div>
        )}
      </div>
    </FoldCard>
  );
}
