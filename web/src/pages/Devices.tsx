import { useCan } from "../components/auth";
import { IdentifyToggle } from "../components/DeviceHardware";
import { useMemo, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { ArrowDown, ArrowUp, LayoutGrid, List, Plus, Search, Server, Wrench } from "lucide-react";
import { api, type Device } from "../api";
import { useCrumbs } from "../components/Layout";
import { Badge, Button, Card, CodeBlock, Empty, Field, HealthBadge, Loading, Meter, Modal, PageHeader, StatusDot, Toggle, inputClass, SecretInput } from "../components/ui";
import { Pager, usePaged } from "../components/Pager";
import { ago, bytesOrDash, cx, pct, usePoll } from "../lib";
import { MaintenanceDetail, maintenanceRow, MaintenanceStatus } from "../components/MaintenanceStatus";

const STEPS = ["Basics", "Networking", "Options", "Install"] as const;

export function AddDeviceModal({ onClose }: { onClose: () => void }) {
  const settings = usePoll(api.settings, 0);
  const [step, setStep] = useState(0);
  const [name, setName] = useState("");
  const [labels, setLabels] = useState("");
  const [installDocker, setInstallDocker] = useState(true);
  const [monitor, setMonitor] = useState(false);
  const [proxy, setProxy] = useState(false);
  const [tunnel, setTunnel] = useState(false);
  const [tunnelToken, setTunnelToken] = useState("");
  const [tunnelVia, setTunnelVia] = useState<"" | "proxy">("");
  const [maintenance, setMaintenance] = useState(false);
  const [note, setNote] = useState("");
  const [tab, setTab] = useState<"script" | "docker" | "ha">("script");
  const [planId, setPlanId] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const origin = window.location.origin;
  // A device away from this network needs a different address from the one in the browser.
  const [address, setAddress] = useState(origin);
  const server = address.trim().replace(/\/+$/, "") || origin;
  // It goes into a shell command, so only a plain http(s)://host[:port] is accepted.
  const serverOk = /^https?:\/\/([A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\])(:\d{1,5})?$/.test(server);
  const addresses = [...new Set([origin, ...(settings.data?.agent_urls ?? [])])];
  const token = settings.data?.join_token ?? "…";
  const needsPlan = proxy || (tunnel && tunnelToken.trim() !== "") || maintenance;

  const next = async () => {
    setError("");
    if (monitor && step === 0) {
      setPlanId(null); // a monitor-only device has no proxy, tunnel or maintenance to set up
      setStep(3);
      return;
    }
    if (step === 2) {
      // Secrets stay on the server: the command only carries the plan's ID.
      setBusy(true);
      try {
        setPlanId(
          needsPlan
            ? (await api.createDeviceSetup({
                proxy: proxy || (tunnel && tunnelVia === "proxy"),
                tunnel_token: tunnel ? tunnelToken : undefined,
                tunnel_via: tunnel ? tunnelVia : "",
                maintenance,
                maintenance_note: note,
              })).id
            : null,
        );
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
        setBusy(false);
        return;
      }
      setBusy(false);
    }
    setStep(step + 1);
  };

  const q = (v: string) => `'${v.replace(/'/g, "'\\''")}'`;
  const flags = [
    `--token ${token}`,
    name.trim() && `--name ${q(name.trim())}`,
    labels.trim() && `--labels ${q(labels.trim().replace(/\s+/g, ""))}`,
    monitor && "--monitor-only",
    !monitor && !installDocker && "--no-docker-install",
    planId && `--setup ${planId}`,
  ].filter(Boolean);
  const script = `curl -fsSL ${server}/install.sh | sudo sh -s -- ${flags.join(" ")}`;
  const docker = [
    "docker run -d --name orchestrator-agent --restart unless-stopped \\",
    "  --network host \\",
    "  -v /var/run/docker.sock:/var/run/docker.sock \\",
    "  -v /:/host:ro -v orchestrator-agent:/data \\",
    `  -e ORCH_SERVER=${server} \\`,
    `  -e ORCH_JOIN_TOKEN=${token} \\`,
    name.trim() && `  -e ORCH_NAME=${q(name.trim())} \\`,
    labels.trim() && `  -e ORCH_LABELS=${q(labels.trim().replace(/\s+/g, ""))} \\`,
    planId && `  -e ORCH_SETUP=${planId} \\`,
    "  ghcr.io/maffewem/orchestrator-agent:latest",
  ].filter(Boolean).join("\n");

  const Choice = ({ on, set, title, children }: { on: boolean; set: (v: boolean) => void; title: string; children: ReactNode }) => (
    <div className="flex items-start justify-between gap-4 rounded-lg border border-neutral-200 p-3">
      <div className="min-w-0 text-sm">
        <p className="font-medium">{title}</p>
        <p className="mt-0.5 text-xs text-neutral-500">{children}</p>
      </div>
      <Toggle checked={on} onChange={set} label={title} />
    </div>
  );

  return (
    <Modal title="Add a device" onClose={onClose} wide>
      <ol className="mb-5 flex gap-2 text-xs">
        {STEPS.map((t, i) => (
          <li key={t} className={cx("flex-1 rounded-md px-2 py-1.5 text-center", i === step ? "bg-primary font-medium text-white" : i < step ? "bg-neutral-100 text-neutral-700" : "bg-neutral-50 text-neutral-400")}>
            {i + 1}. {t}
          </li>
        ))}
      </ol>
      {step === 0 && (
        <div className="space-y-4">
          <p className="text-sm text-neutral-600">
            Everything here is optional. The agent connects out to this dashboard, so the device needs no inbound ports.
          </p>
          <Field label="Device name" hint="Defaults to the hostname.">
            <input className={inputClass} value={name} onChange={(e) => setName(e.target.value)} placeholder="pi-kitchen" />
          </Field>
          <Field label="Labels" hint="Comma-separated roles, for example pi, edge.">
            <input className={inputClass} value={labels} onChange={(e) => setLabels(e.target.value)} placeholder="pi, edge" />
          </Field>
          <Choice on={monitor} set={setMonitor} title="Monitor only">
            Watch the device's health, temperature and LEDs without deploying anything to it. No Docker is installed or used. Use this for Home Assistant OS or any machine you do not want workers on.
          </Choice>
          {!monitor && (
            <Choice on={installDocker} set={setInstallDocker} title="Install Docker if it is missing">
              Turn off if Docker must already be installed; the script then stops instead of installing it.
            </Choice>
          )}
        </div>
      )}
      {step === 1 && (
        <div className="space-y-3">
          <p className="text-sm text-neutral-600">Does this device serve websites? You can change all of this later on its pages.</p>
          <Choice on={proxy || (tunnel && tunnelVia === "proxy")} set={setProxy} title="Web domains (Caddy proxy)">
            Runs a proxy container so workers get <code>name.your-domain</code> URLs, custom domains, HTTPS and optional login. Needs ports 80/443 free.
          </Choice>
          <Choice on={tunnel} set={setTunnel} title="Cloudflare Tunnel">
            Publishes workers through Cloudflare without opening ports; good behind CGNAT or a home router.
          </Choice>
          {tunnel && (
            <div className="space-y-3 rounded-lg bg-neutral-50 p-3">
              <Field label="Tunnel token" hint="Paste the token or the whole cloudflared command. Leave blank to add it later. It is stored on the server, not in the install command.">
                <SecretInput className={inputClass} autoComplete="off" value={tunnelToken} onChange={(e) => setTunnelToken(e.target.value)} placeholder="eyJhIjoi…" />
              </Field>
              <Field label="Send tunnel traffic" hint="Direct is lightest; through the proxy adds login, path routes and preview URLs.">
                <select className={inputClass} value={tunnelVia} onChange={(e) => setTunnelVia(e.target.value as "" | "proxy")}>
                  <option value="">Straight to the worker</option>
                  <option value="proxy">Through the device proxy</option>
                </select>
              </Field>
            </div>
          )}
          {!proxy && !tunnel && <p className="text-xs text-neutral-500">Neither: workers are reached by <code>http://device-ip:port</code> on your network.</p>}
        </div>
      )}
      {step === 2 && (
        <div className="space-y-3">
          <Choice on={maintenance} set={setMaintenance} title="Start in maintenance mode">
            No new workers will be scheduled on the device until you take it out of maintenance mode. Useful while you test or finish configuring it.
          </Choice>
          {maintenance && (
            <Field label="Note">
              <input className={inputClass} value={note} onChange={(e) => setNote(e.target.value)} placeholder="e.g. Burn-in testing until Friday" />
            </Field>
          )}
          <p className="text-xs text-neutral-500">Backups are set per worker once it exists, so there is nothing to choose here.</p>
          {error && <p className="text-sm text-red-600">{error}</p>}
        </div>
      )}
      {step === 3 && (
        <div>
          <p className="mb-3 text-sm text-neutral-600">
            Run this on the Raspberry Pi, VM or server. Builds exist for amd64, arm64 and 32-bit Raspberry Pi OS.
          </p>
          <div className="mb-3 inline-flex rounded-lg border border-neutral-200 bg-neutral-100 p-0.5 text-sm">
            {(monitor ? (["script", "ha"] as const) : (["script", "docker"] as const)).map((t) => (
              <button key={t} onClick={() => setTab(t)} className={cx("rounded-md px-3 py-2.5 sm:py-1", tab === t ? "bg-white font-medium shadow-sm" : "text-neutral-600")}>
                {t === "script" ? "Install script (systemd)" : t === "ha" ? "Home Assistant add-on" : "Docker container"}
              </button>
            ))}
          </div>
          <div className="mb-3">
            <Field label="Server address" hint="The address the device uses to reach this server. For a device on another network, enter the external address.">
              <input className={inputClass + " font-mono text-xs"} list="server-addresses" value={address} onChange={(e) => setAddress(e.target.value)} placeholder={origin} />
              <datalist id="server-addresses">
                {addresses.map((u) => (
                  <option key={u} value={u} />
                ))}
              </datalist>
            </Field>
          </div>
          {!serverOk ? (
            <p className="text-sm text-red-600">Enter an address such as https://orchestrator.example.com or http://192.168.0.10:8080.</p>
          ) : tab === "ha" && monitor ? (
            <div className="space-y-2 text-sm text-neutral-700">
              <p>Home Assistant OS has no installable services, so the agent runs as an add-on.</p>
              <ol className="list-decimal space-y-1 pl-5">
                <li>In Home Assistant: Settings, Add-ons, Add-on store, the menu at the top right, Repositories. Add this address:</li>
              </ol>
              <CodeBlock code="https://github.com/Maffewem/Orchestrator" />
              <ol start={2} className="list-decimal space-y-1 pl-5">
                <li>Install <b>Orchestrator monitor</b>. In its Configuration tab enter these two values, then Start (and turn on Start on boot):</li>
              </ol>
              <CodeBlock code={`server: ${server}\njoin_token: ${token}`} />
              <p className="text-xs text-neutral-500">Turn Protection mode off for the add-on if the LEDs do not respond. If you can reach the device over SSH as root (the Advanced SSH add-on works), the install script tab also works.</p>
            </div>
          ) : (
            <CodeBlock code={tab === "script" ? script : docker} />
          )}
          <p className="mt-4 text-xs text-neutral-500">
            {planId
              ? "The chosen setup is applied once, when the device first joins. "
              : ""}
            The device appears here within a few seconds. Rotate the join token in Settings if it leaks; registered devices keep working.
          </p>
        </div>
      )}
      <div className="mt-6 flex justify-between">
        <Button onClick={() => (step === 0 ? onClose() : setStep(monitor && step === 3 ? 0 : step - 1))}>{step === 0 ? "Cancel" : "Back"}</Button>
        {step < 3 ? (
          <Button variant="primary" loading={busy} onClick={next}>
            {step === 2 ? "Generate command" : "Next"}
          </Button>
        ) : (
          <Button variant="primary" onClick={onClose}>Done</Button>
        )}
      </div>
    </Modal>
  );
}

export function DeviceSummary({ d }: { d: Device }) {
  return (
    <span className="truncate">
      {[d.host.model || d.host.platform || d.host.os, d.host.arch, d.host.addresses?.[0]].filter(Boolean).join(" · ")}
    </span>
  );
}

type SortKey = "name" | "status" | "cpu" | "memory" | "disk" | "containers" | "seen";
const SORTS: { id: SortKey; label: string }[] = [
  { id: "name", label: "Name" },
  { id: "status", label: "Status" },
  { id: "cpu", label: "CPU" },
  { id: "memory", label: "Memory" },
  { id: "disk", label: "Disk" },
  { id: "containers", label: "Containers" },
  { id: "seen", label: "Last seen" },
];
const sortValue = (d: Device, k: SortKey): number | string => {
  switch (k) {
    case "name": return d.name.toLowerCase();
    case "status": return d.status === "online" ? (d.health === "ok" ? 2 : 1) : 0;
    case "cpu": return d.metrics.cpu_percent;
    case "memory": return pct(d.metrics.memory_used, d.metrics.memory_total);
    case "disk": return pct(d.metrics.disk_used, d.metrics.disk_total);
    case "containers": return d.containers.length;
    case "seen": return new Date(d.last_seen).getTime();
  }
};
const remember = (k: string, v: string) => { try { localStorage.setItem(k, v); } catch { /* ignore */ } };
const recall = (k: string, d: string) => { try { return localStorage.getItem(k) ?? d; } catch { return d; } };

function DeviceStats({ d }: { d: Device }) {
  const running = d.containers.filter((c) => c.state === "running").length;
  return (
    <div className="space-y-0.5 text-xs tabular-nums text-neutral-500 md:text-right">
      <p>{d.host.monitor_only ? "Monitor only" : `${running}/${d.containers.length} containers`}</p>
      <p>{d.metrics.temp_c ? `${d.metrics.temp_c.toFixed(0)}°C · ` : ""}Load {d.metrics.load5.toFixed(2)}</p>
      <p>Seen {ago(d.last_seen)}</p>
    </div>
  );
}

function DeviceMeters({ d }: { d: Device }) {
  return (
    <div className="grid grid-cols-3 gap-4">
      <Meter label={`CPU · ${d.host.cpus ? `${d.host.cpus} ${d.host.cpus === 1 ? "core" : "cores"}` : "—"}`} value={d.metrics.cpu_percent} />
      <Meter label={`Memory · ${bytesOrDash(d.metrics.memory_total)}`} value={pct(d.metrics.memory_used, d.metrics.memory_total)} />
      <Meter label={`Disk · ${bytesOrDash(d.metrics.disk_total)}`} value={pct(d.metrics.disk_used, d.metrics.disk_total)} />
    </div>
  );
}

function DeviceTitle({ d }: { d: Device }) {
  return (
    <div className="min-w-0">
      <p className="flex flex-wrap items-center gap-x-2 gap-y-1 font-medium">
        {d.maintenance ? <Wrench className="size-4 shrink-0 text-amber-600" aria-hidden /> : <StatusDot status={d.status} />}
        <span className="truncate">{d.name}</span>
        {d.maintenance ? <MaintenanceStatus d={d} /> : <HealthBadge health={d.health} status={d.status} />}
      </p>
      {d.maintenance && <MaintenanceDetail d={d} />}
      <p className="mt-1 flex text-xs text-neutral-500">
        <DeviceSummary d={d} />
      </p>
      <div className="mt-2 flex flex-wrap items-center gap-1">
        {d.labels.map((l) => (
          <Badge key={l}>{l}</Badge>
        ))}
        {d.host.agent_version && <span className="text-[11px] text-neutral-400">agent {d.host.agent_version}</span>}
      </div>
    </div>
  );
}

const identifying = (d: Device) => !!d.identifying_until && new Date(d.identifying_until) > new Date();

export default function DevicesPage() {
  useCrumbs([{ label: "Devices" }]);
  const { data, reload } = usePoll(api.devices, 5000);
  const [adding, setAdding] = useState(false);
  const isAdmin = useCan("admin");
  const [q, setQ] = useState("");
  const [status, setStatus] = useState("all");
  const [label, setLabel] = useState("all");
  const [sort, setSort] = useState<SortKey>(recall("devices.sort", "name") as SortKey);
  const [desc, setDesc] = useState(recall("devices.desc", "0") === "1");
  const [view, setView] = useState<"list" | "grid">(recall("devices.view", "list") === "grid" ? "grid" : "list");

  const labels = useMemo(() => [...new Set((data ?? []).flatMap((d) => d.labels))].sort(), [data]);
  const shown = useMemo(() => {
    const needle = q.trim().toLowerCase();
    const list = (data ?? []).filter((d) => {
      if (status === "online" && d.status !== "online") return false;
      if (status === "offline" && d.status !== "offline") return false;
      if (status === "maintenance" && !d.maintenance) return false;
      if (status === "attention" && (d.status !== "online" || d.health === "ok") && !d.maintenance) return false;
      if (label !== "all" && !d.labels.includes(label)) return false;
      if (!needle) return true;
      return [d.name, d.host.hostname, d.host.model, d.host.arch, ...(d.host.addresses ?? []), ...d.labels].some((v) => v?.toLowerCase().includes(needle));
    });
    list.sort((a, b) => {
      const x = sortValue(a, sort), y = sortValue(b, sort);
      const c = x < y ? -1 : x > y ? 1 : 0;
      return (desc ? -c : c) || a.name.localeCompare(b.name);
    });
    return list;
  }, [data, q, status, label, sort, desc]);

  const paged = usePaged(shown, "devices");
  const rowClass = (d: Device) => cx(d.maintenance ? maintenanceRow : "hover:bg-neutral-50", identifying(d) && "animate-pulse bg-amber-50 ring-2 ring-inset ring-amber-400");
  const pick = (k: SortKey) => {
    const nd = k === sort ? !desc : k !== "name";
    setSort(k);
    setDesc(nd);
    remember("devices.sort", k);
    remember("devices.desc", nd ? "1" : "0");
  };

  return (
    <>
      <PageHeader
        title="Devices"
        description="Raspberry Pis, VMs and servers running the Orchestrator agent."
        actions={
          isAdmin && (
            <Button variant="primary" icon={<Plus className="size-4" />} onClick={() => setAdding(true)}>
              Add device
            </Button>
          )
        }
      />
      {adding && <AddDeviceModal onClose={() => setAdding(false)} />}
      {!data ? (
        <Loading />
      ) : data.length === 0 ? (
        <Card>
          <Empty icon={<Server className="size-8" />} title="No devices yet">
            Install the agent on a device to start managing it.
            <div className="mt-4">
              <Button variant="primary" onClick={() => setAdding(true)}>
                Add device
              </Button>
            </div>
          </Empty>
        </Card>
      ) : (
        <>
          <div className="mb-3 flex flex-wrap items-center gap-2">
            <div className="relative min-w-0 flex-1 basis-48">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-neutral-400" />
              <input className={cx(inputClass, "pl-8")} placeholder="Search name, model, IP or label" value={q} onChange={(e) => setQ(e.target.value)} aria-label="Search devices" />
            </div>
            <select className={cx(inputClass, "w-auto")} value={status} onChange={(e) => setStatus(e.target.value)} aria-label="Filter by status">
              <option value="all">All statuses</option>
              <option value="online">Online</option>
              <option value="offline">Offline</option>
              <option value="attention">Needs attention</option>
              <option value="maintenance">In maintenance</option>
            </select>
            {labels.length > 0 && (
              <select className={cx(inputClass, "w-auto")} value={label} onChange={(e) => setLabel(e.target.value)} aria-label="Filter by label">
                <option value="all">All labels</option>
                {labels.map((l) => <option key={l} value={l}>{l}</option>)}
              </select>
            )}
            <select className={cx(inputClass, "w-auto md:hidden")} value={sort} onChange={(e) => pick(e.target.value as SortKey)} aria-label="Sort by">
              {SORTS.map((s) => <option key={s.id} value={s.id}>Sort: {s.label}</option>)}
            </select>
            <div className="inline-flex rounded-lg border border-neutral-200 bg-neutral-100 p-0.5">
              {([["list", <List key="l" className="size-4" />, "List view"], ["grid", <LayoutGrid key="g" className="size-4" />, "Grid view"]] as const).map(([v, icon, t]) => (
                <button key={v} title={t} aria-label={t} aria-pressed={view === v} onClick={() => { setView(v); remember("devices.view", v); }}
                  className={cx("rounded-md px-2.5 py-2 sm:py-1.5", view === v ? "bg-white shadow-sm" : "text-neutral-500")}>
                  {icon}
                </button>
              ))}
            </div>
          </div>
          {shown.length === 0 ? (
            <Card><Empty title="No devices match">Clear the search or filters to see all {data.length} devices.</Empty></Card>
          ) : view === "grid" ? (
            <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
              {paged.items.map((d) => (
                <Card key={d.id} className={rowClass(d)}>
                  <Link to={`/devices/${d.id}`} className="block space-y-4 p-4">
                    <div className="flex items-start justify-between gap-2">
                      <DeviceTitle d={d} />
                      <IdentifyToggle d={d} onChanged={reload} compact iconOnly />
                    </div>
                    <DeviceMeters d={d} />
                    <DeviceStats d={d} />
                  </Link>
                </Card>
              ))}
              <div className="sm:col-span-2 xl:col-span-3"><Card><Pager paged={paged} noun="Devices" /></Card></div>
            </div>
          ) : (
            <Card className="divide-y divide-neutral-100">
              <div className="hidden grid-cols-[minmax(0,2fr)_minmax(0,3fr)_9rem_2.5rem] gap-4 px-5 py-2 text-xs font-medium text-neutral-500 md:grid">
                {([["name", "Device"], ["cpu", "CPU · Memory · Disk"], ["seen", "Activity"]] as [SortKey, string][]).map(([k, t]) => (
                  <button key={k} onClick={() => pick(k)} className={cx("inline-flex items-center gap-1 text-left hover:text-neutral-900", k === "seen" && "justify-end")}>
                    {t}
                    {sort === k && (desc ? <ArrowDown className="size-3" /> : <ArrowUp className="size-3" />)}
                  </button>
                ))}
                <span />
              </div>
              {paged.items.map((d) => (
                <Link key={d.id} to={`/devices/${d.id}`} className={cx("grid grid-cols-1 items-center gap-4 px-5 py-4 md:grid-cols-[minmax(0,2fr)_minmax(0,3fr)_9rem_2.5rem]", rowClass(d))}>
                  <DeviceTitle d={d} />
                  <DeviceMeters d={d} />
                  <DeviceStats d={d} />
                  <div className="md:flex md:justify-end">
                    <IdentifyToggle d={d} onChanged={reload} compact iconOnly />
                  </div>
                </Link>
              ))}
              <Pager paged={paged} noun="Devices" />
            </Card>
          )}
          <p className="mt-3 text-xs text-neutral-500">
            Showing {shown.length} of {data.length}. Bars turn amber at 75% and red at 90%. Use the light-bulb button to flash a device's LEDs so you can find it.
          </p>
        </>
      )}
    </>
  );
}
