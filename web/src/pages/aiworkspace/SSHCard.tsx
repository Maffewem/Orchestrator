import { useState } from "react";
import { Badge, Button, Card, CardHeader, ErrorNote, Field, Toggle, inputClass } from "../../components/ui";
import { confirmDialog } from "../../components/dialogs";
import { aiApi, type Workspace } from "./api";

// Optional SSH into a workspace (see docs/AI_WORKSPACE.md). Off by default, key-only, localhost-bound
// unless LAN is chosen. Self-contained so it can be removed with the rest of the feature.
export default function SSHCard({ w, onChanged }: { w: Workspace; onChanged: () => void }) {
  const cur = w.config.ssh;
  const [keys, setKeys] = useState((cur?.keys ?? []).join("\n"));
  const [port, setPort] = useState(String(cur?.port || 2222));
  const [lan, setLan] = useState(!!cur?.lan);
  const [host, setHost] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const on = !!cur?.enabled;
  const save = async (enabled: boolean) => {
    if (enabled && !(await confirmDialog({
      title: on ? "Save SSH settings?" : "Turn on SSH for this workspace?",
      message: `Anyone holding a listed key can open a shell as the workspace user and see everything Claude does. ${lan ? "The port is published on every network interface of the device." : "The port is only reachable from the device itself, for example through a tunnel."} The workspace restarts to apply this.`,
      confirmLabel: on ? "Save" : "Turn on", danger: lan,
    }))) return;
    setBusy(true); setError(null);
    try {
      await aiApi.setSSH(w.id, { enabled, port: Number(port), lan, keys: keys.split("\n").map((k) => k.trim()).filter(Boolean), confirm_lan: lan });
      onChanged();
    } catch (e) { setError(e instanceof Error ? e.message : String(e)); } finally { setBusy(false); }
  };
  const name = host.trim() || "ssh.example.com";
  return (
    <Card>
      <CardHeader title="SSH (optional)" subtitle="Key-only SSH that opens the same tmux session as the dashboard terminal. Off by default. Changing it restarts the workspace." />
      <div className="space-y-4 p-5 text-sm">
        <div className="flex flex-wrap items-center gap-3">
          <Badge tone={on ? "warn" : "neutral"}>{on ? "On" : "Off"}</Badge>
          {on && <span className="text-neutral-600">{cur?.lan ? "Published on the network" : "Localhost only"}, host port {cur?.port}</span>}
        </div>
        <p className="text-neutral-600">A shell on this device as the workspace user: no passwords, no port forwarding, every login forced into the tmux session and written to the container's logs. Changes here are in the audit trail.</p>
        <Field label="Public keys (one per line)"><textarea className={inputClass + " h-24 font-mono text-xs"} value={keys} onChange={(e) => setKeys(e.target.value)} placeholder="ssh-ed25519 AAAA… you@laptop" spellCheck={false} /></Field>
        <div className="flex flex-wrap items-end gap-4">
          <Field label="Host port"><input className={inputClass + " w-28"} inputMode="numeric" value={port} onChange={(e) => setPort(e.target.value)} /></Field>
          <div className="flex items-center gap-2 pb-2"><Toggle checked={lan} label="Publish on the network" onChange={setLan} /><span>Publish on the network <span className="text-neutral-500">(otherwise localhost only, for a tunnel)</span></span></div>
        </div>
        {error && <ErrorNote>{error}</ErrorNote>}
        <div className="flex gap-2">
          <Button variant="primary" disabled={busy} onClick={() => save(true)}>{on ? "Save" : "Turn on SSH"}</Button>
          {on && <Button disabled={busy} onClick={() => save(false)}>Turn off</Button>}
        </div>
        <div className="rounded-lg border border-neutral-200 p-4">
          <p className="font-semibold">Behind a Cloudflare Tunnel with Access</p>
          <ol className="mt-2 list-decimal space-y-1 pl-5 text-neutral-700">
            <li>Keep SSH on localhost only. In Cloudflare Zero Trust, add a public hostname to the device's tunnel with service <code>ssh://localhost:{port || "2222"}</code>.</li>
            <li>Add an Access application of type SSH (or self-hosted) for that hostname with your SSO policy.</li>
            <li>On your computer, install <code>cloudflared</code> and add this to <code>~/.ssh/config</code>:</li>
          </ol>
          <Field label="Hostname"><input className={inputClass + " w-64"} value={host} onChange={(e) => setHost(e.target.value)} placeholder="ssh.example.com" /></Field>
          <pre className="mt-2 overflow-x-auto rounded bg-neutral-100 p-3 text-xs">{`Host ${w.name}\n  HostName ${name}\n  User claude\n  ProxyCommand cloudflared access ssh --hostname %h`}</pre>
          <p className="mt-2 text-neutral-500">Then <code>ssh {w.name}</code>. If the tunnel runs in a container, point the service at the device's address instead of localhost. The browser terminal needs none of this: put the Access application on the dashboard hostname.</p>
        </div>
      </div>
    </Card>
  );
}
