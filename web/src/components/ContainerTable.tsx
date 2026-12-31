import { useMemo, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { Archive, ChevronRight, ExternalLink, FileText, Loader2, PackagePlus, Play, MoreHorizontal, RotateCw, Trash2, Square, SquareTerminal } from "lucide-react";
import { api, type Container, type FleetContainer } from "../api";
import { Button, Empty, PopMenu, StatusDot, Table, Td } from "./ui";
import { cx } from "../lib";
import { useCan } from "./auth";
import { LiveLogs, Shell } from "./Streams";
import { AdoptDialog, adoptable, isSystem, isUnowned } from "./Adopt";
import { confirmWithOption } from "./dialogs";
import { Pager, usePaged } from "./Pager";
import { confirmStop } from "./confirmStop";
import { stopWarning } from "../apps";
import { whyStopped } from "../workerState";
import { useTechnical } from "../technical";

/** Reachable URLs for a container's published ports on its device. */
export function endpoints(c: Container, addresses: string[]): string[] {
  const host = addresses[0];
  const out = new Set<string>();
  // A worker with its own address serves its ports there; nothing is published on the device.
  const own = c.networks?.find((n) => n.name.startsWith("orch-lan-") && n.ip);
  if (own) {
    for (const p of c.ports ?? []) if (p.type === "tcp") out.add(`${own.ip}:${p.private_port}`);
    return [...out];
  }
  for (const p of c.ports ?? []) {
    if (!p.public_port || p.type !== "tcp") continue;
    const ip = p.ip && p.ip !== "0.0.0.0" && p.ip !== "::" ? p.ip : host;
    if (ip) out.add(`${ip.includes(":") ? `[${ip}]` : ip}:${p.public_port}`);
  }
  return [...out];
}

function ports(c: Container) {
  const seen = new Set<string>();
  for (const p of c.ports ?? []) {
    seen.add(p.public_port ? `${p.public_port}→${p.private_port}/${p.type}` : `${p.private_port}/${p.type}`);
  }
  return [...seen].join(", ");
}

export async function waitFor(id: string) {
  for (let i = 0; i < 120; i++) {
    const c = await api.getCommand(id);
    if (c.status === "succeeded" || c.status === "failed") return c;
    await new Promise((r) => setTimeout(r, 1000));
  }
  throw new Error("The device did not answer in time");
}

export default function ContainerTable({
  containers,
  deviceId,
  showDevice,
  onChanged,
  addresses,
}: {
  containers: (Container | FleetContainer)[];
  deviceId?: string;
  /** Device addresses, for per-device tables. */
  addresses?: string[];
  showDevice?: boolean;
  onChanged?: () => void;
}) {
  const [busy, setBusy] = useState<string | null>(null);
  const [logs, setLogs] = useState<{ deviceId: string; c: Container } | null>(null);
  const [shell, setShell] = useState<{ deviceId: string; c: Container } | null>(null);
  const isAdmin = useCan("admin");
  const technical = useTechnical();
  const canOperate = useCan("operator");
  const [sort, setSort] = useState<{ key: "name" | "device" | "image" | "status"; dir: 1 | -1 }>({ key: "name", dir: 1 });
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const keyOf = (c: Container | FleetContainer) => ("device_id" in c ? c.device_id : deviceId!) + "/" + c.id;
  const sorted = useMemo(() => {
    const val = (c: Container | FleetContainer) => (sort.key === "name" ? c.name : sort.key === "device" ? ("device_name" in c ? c.device_name : "") : sort.key === "image" ? c.image : c.state);
    return [...containers].sort((a, b) => val(a).localeCompare(val(b)) * sort.dir);
  }, [containers, sort]);
  const [adopting, setAdopting] = useState<{ deviceId: string; deviceName: string; id: string } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<ReactNode>(null);

  if (containers.length === 0) return <Empty title="No containers">Containers on this device will show up here.</Empty>;

  const run = async (dev: string, c: Container, action: string, args?: Record<string, string>) => {
    setBusy(c.id + action);
    setError(null);
    try {
      const r = await waitFor((await api.command(dev, action, c.id, args)).id);
      if (r.status === "failed") setError(`${c.name}: ${r.error}`);
      else if (r.output && action === "container.remove") setNotice(`${c.name}: ${r.output}`);
      onChanged?.();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(null);
    }
  };

  const stop = async (dev: string, c: Container) => {
    if (await confirmStop(c)) run(dev, c, "container.stop");
  };

  const backup = async (dev: string, c: Container) => {
    setBusy(c.id + "backup");
    setError(null);
    try {
      await api.createBackup(dev, c.id);
      setNotice(
        <>
          Backup of {c.name} started. Follow it on the <Link to="/backups" className="font-medium underline">Backups</Link> page.
        </>,
      );
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(null);
    }
  };

  const paged = usePaged(sorted, "containers");
  const selectable = sorted.filter((c) => !isSystem(c));
  const togglePick = (c: Container | FleetContainer) =>
    setPicked((p) => {
      const n = new Set(p);
      if (!n.delete(keyOf(c))) n.add(keyOf(c));
      return n;
    });
  const sortHead = (key: typeof sort.key, label: string) => (
    <button key={key} className="inline-flex items-center gap-1 font-medium hover:text-neutral-900" onClick={() => setSort({ key, dir: sort.key === key ? (-sort.dir as 1 | -1) : 1 })}>
      {label}
      {sort.key === key && <span aria-hidden>{sort.dir === 1 ? "▲" : "▼"}</span>}
    </button>
  );
  const bulk = async (action: string, done: string) => {
    const targets = sorted.filter((c) => picked.has(keyOf(c)));
    if (action === "container.stop" && !(await confirmStop(targets.length === 1 ? targets[0] : { name: `${targets.length} workers`, image: targets.find((c) => stopWarning(c.image))?.image }))) return;
    setError(null);
    let failed = 0;
    for (const c of targets) {
      const dev = "device_id" in c ? c.device_id : deviceId!;
      try {
        if (action === "backup") await api.createBackup(dev, c.id);
        else if ((await waitFor((await api.command(dev, action, c.id)).id)).status === "failed") failed++;
      } catch {
        failed++;
      }
    }
    setPicked(new Set());
    setNotice(`${done} ${targets.length - failed} of ${targets.length} workers.`);
    if (failed) setError(`${failed} could not be changed.`);
    onChanged?.();
  };

  const endpointLinks = (c: Container | FleetContainer) =>
    endpoints(c, addresses ?? ("device_addresses" in c ? c.device_addresses : [])).map((e) => (
      <a key={e} href={`http://${e}`} target="_blank" rel="noreferrer" className="block font-mono text-primary hover:underline">
        {e}
      </a>
    ));

  const nameCell = (c: Container | FleetContainer, dev: string) => (
    <>
      <Link to={`/workers/${dev}/${encodeURIComponent(c.name)}`} className="flex items-center gap-2 font-medium text-neutral-900 hover:text-primary hover:underline">
        <StatusDot status={c.unstable ? "restarting" : c.state} />
        {c.name}
        {c.unstable && <span className="rounded bg-amber-50 px-1.5 py-0.5 text-xs font-normal text-amber-700" title="Docker has restarted this container several times in the last 15 minutes">restart loop</span>}
        {c.name === "orchestrator-previous" && <span className="rounded bg-neutral-100 px-1.5 py-0.5 text-xs font-normal text-neutral-600" title="Kept by the last server update so it can be rolled back">rollback copy</span>}
      </Link>
      {"project_name" in c && c.project_name ? (
        <Link to={`/projects/${c.project_id}`} className="ml-4 text-xs text-primary hover:underline">
          project: {c.project_name}
        </Link>
      ) : "old_copy_of" in c && c.old_copy_of ? (
        <span
          className="ml-4 inline-block rounded bg-neutral-100 px-1.5 py-0.5 text-xs text-neutral-600"
          title="The project now runs on another device. Remove this copy once you no longer need it; volumes are kept unless you choose otherwise."
        >
          old copy of {c.old_copy_of}
        </span>
      ) : (c.compose_project || isUnowned(c)) && (
        <span className="ml-4 inline-flex flex-wrap items-center gap-1.5 align-middle">
          {c.compose_project && <span className="text-xs text-neutral-500">stack: {c.compose_project}</span>}
          {isUnowned(c) && (
            <span
              className="rounded bg-neutral-100 px-1.5 py-0.5 text-xs text-neutral-600"
              title="Labelled by Orchestrator, but no existing project owns it (its project may have been deleted, or it was created separately)"
            >
              Orchestrator
            </span>
          )}
        </span>
      )}
    </>
  );

  /** Docker's own words while it runs, and the reason in plain words when it doesn't. */
  const statusText = (c: Container) => {
    const why = whyStopped(c);
    if (!why) return c.status;
    return <span className={cx("inline-block md:min-w-36", why.bad && "text-bad")} title={c.status}>{why.text}</span>;
  };

  const deviceCell = (c: FleetContainer | Container) =>
    "device_name" in c && (
      <>
        <Link to={`/devices/${c.device_id}`} className="flex items-center gap-1.5 text-primary hover:underline">
          <StatusDot status={c.device_status} />
          {c.device_name}
        </Link>
        <span className="mt-0.5 block font-mono text-xs text-neutral-500">{c.device_addresses.join(", ") || "no address reported"}</span>
      </>
    );

  const menuItems = (c: Container | FleetContainer, dev: string) => {
    const system = isSystem(c);
    return (
      <>
              {canOperate && c.unstable && !system && (
                <button
                  className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left hover:bg-neutral-100"
                  title="Sets the restart policy to Never and stops the container, so Docker stops restarting it. Start it again or redeploy to bring it back."
                  onClick={() => run(dev, c, "container.update", { restart: "no", stop: "1" })}
                >
                  <Square className="size-3.5" /> Stop restarting
                </button>
              )}
              {canOperate && (
                <button className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left hover:bg-neutral-100" onClick={() => backup(dev, c)}>
                  <Archive className="size-3.5" /> Back up
                </button>
              )}
              {isAdmin && adoptable(c) && (
                <button className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left hover:bg-neutral-100" onClick={() => setAdopting({ deviceId: dev, deviceName: "device_name" in c ? c.device_name : "this device", id: c.id })}>
                  <PackagePlus className="size-3.5" /> Adopt as a project
                </button>
              )}
              {isAdmin && adoptable(c) && (
                <button
                  className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-bad hover:bg-red-50"
                  onClick={async () => {
                    const vols = c.volumes ?? [];
                    const del = await confirmWithOption({
                      title: `Remove ${c.name}?`,
                      message: `The container is stopped and deleted from the device.${vols.length ? " Its volumes are kept unless you tick the box below." : ""}`,
                      confirmLabel: "Remove",
                      danger: true,
                      option: vols.length ? { label: `Also delete its volumes (permanent): ${vols.join(", ")}`, checked: false } : undefined,
                    });
                    if (del !== null) run(dev, c, "container.remove", del && vols.length ? { volumes: "delete" } : undefined);
                  }}
                >
                  <Trash2 className="size-3.5" /> Remove
                </button>
              )}
      </>
    );
  };

  const actionButtons = (c: Container | FleetContainer, dev: string) => {
    const running = c.state === "running";
    const system = isSystem(c);
    return (
      <>
        {canOperate && !system && (running ? (
          <Button size="sm" variant="ghost" title="Stop" loading={busy === c.id + "container.stop"} icon={<Square className="size-3.5" />} onClick={() => stop(dev, c)} />
        ) : (
          <Button size="sm" variant="ghost" title="Start" loading={busy === c.id + "container.start"} icon={<Play className="size-3.5" />} onClick={() => run(dev, c, "container.start")} />
        ))}
        {canOperate && <Button size="sm" variant="ghost" title="Restart" loading={busy === c.id + "container.restart"} icon={<RotateCw className="size-3.5" />} onClick={() => run(dev, c, "container.restart")} />}
        {canOperate && <Button size="sm" variant="ghost" title="Logs" icon={<FileText className="size-3.5" />} onClick={() => setLogs({ deviceId: dev, c })} />}
        {isAdmin && running && !system && <Button size="sm" variant="ghost" title="Shell" icon={<SquareTerminal className="size-3.5" />} onClick={() => setShell({ deviceId: dev, c })} />}
        {(canOperate || (isAdmin && adoptable(c))) && (
          <PopMenu title="More actions" triggerClassName="flex size-7 cursor-pointer items-center justify-center rounded-lg text-neutral-600 hover:bg-neutral-100" trigger={<MoreHorizontal className="size-4" />}>
              {menuItems(c, dev)}
            </PopMenu>
        )}
      </>
    );
  };

  return (
    <>
      {notice && <p className="border-b border-neutral-200 bg-blue-50 px-5 py-2 text-sm text-neutral-800">{notice}</p>}
      {error && <p className="border-b border-neutral-200 bg-red-50 px-5 py-2 text-sm text-bad">{error}</p>}
      <div className="hidden items-center gap-2 border-b border-neutral-200 px-5 py-2 text-sm md:flex">
        {picked.size > 0 ? (
          <>
            <span className="font-medium">{picked.size} selected</span>
            <Button size="sm" onClick={() => bulk("container.restart", "Restarted")}>Restart</Button>
            <Button size="sm" onClick={() => bulk("backup", "Backup started for")}>Back up</Button>
            <Button size="sm" onClick={() => bulk("container.stop", "Stopped")}>Stop</Button>
            <Button size="sm" variant="ghost" onClick={() => setPicked(new Set())}>Clear</Button>
          </>
        ) : (
          <span className="text-neutral-500">{canOperate ? "Select rows to act on several workers at once." : ""}</span>
        )}
      </div>
      <div className="hidden md:block">
        <Table
          compact
          head={[
            canOperate ? (
              <input
                key="all"
                type="checkbox"
                aria-label="Select all"
                checked={picked.size > 0 && picked.size === selectable.length}
                onChange={(e) => setPicked(new Set(e.target.checked ? selectable.map(keyOf) : []))}
              />
            ) : null,
            sortHead("name", "Name"),
            ...(showDevice ? [sortHead("device", "Device")] : []),
            sortHead("image", "Image"),
            sortHead("status", "Status"),
            "Ports",
            "Endpoints",
            "",
          ].filter((h) => h !== null)}
        >
          {paged.items.map((c) => {
            const dev = "device_id" in c ? c.device_id : deviceId!;
            const running = c.state === "running";
            return (
              <tr key={dev + c.id} className={cx("hover:bg-neutral-50", picked.has(keyOf(c)) && "bg-blue-50/60")}>
                {canOperate && (
                  <Td className="w-8">
                    {!isSystem(c) && <input type="checkbox" aria-label={`Select ${c.name}`} checked={picked.has(keyOf(c))} onChange={() => togglePick(c)} />}
                  </Td>
                )}
                <Td>{nameCell(c, dev)}</Td>
                {showDevice && "device_name" in c && <Td>{deviceCell(c)}</Td>}
                <Td className="max-w-36 truncate font-mono text-xs">
                  <span title={c.image}>{c.image}</span>
                </Td>
                <Td className="min-w-24 text-neutral-600">{statusText(c)}</Td>
                <Td className="font-mono text-xs text-neutral-600">{ports(c) || "—"}</Td>
                <Td className="text-xs whitespace-nowrap">{running && endpointLinks(c)}</Td>
                <Td>
                  <div className="flex items-center justify-end gap-0.5 whitespace-nowrap">{actionButtons(c, dev)}</div>
                </Td>
              </tr>
            );
          })}
        </Table>
      </div>
      <ul className="divide-y divide-neutral-100 md:hidden">
        {paged.items.map((c) => {
          const dev = "device_id" in c ? c.device_id : deviceId!;
          const running = c.state === "running";
          const system = isSystem(c);
          const url = running ? endpoints(c, addresses ?? ("device_addresses" in c ? c.device_addresses : []))[0] : undefined;
          const item = "flex min-h-11 w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left hover:bg-neutral-100";
          return (
            <li key={dev + c.id} className="px-4 py-4">
              <div className="min-w-0">{nameCell(c, dev)}</div>
              <p className="ml-4 mt-1 text-sm text-neutral-600">
                {statusText(c)}
                {showDevice && "device_name" in c && <span className="text-neutral-500"> on {c.device_name}</span>}
              </p>
              <div className="mt-3 flex flex-wrap items-center gap-2">
                {url && !system && <a href={`http://${url}`} target="_blank" rel="noreferrer" className="inline-flex h-11 items-center gap-2 rounded-lg border border-neutral-300 bg-white px-3 text-sm font-medium hover:bg-neutral-100"><ExternalLink className="size-4" /> Open</a>}
                {canOperate && !running && !system && <Button size="sm" variant="secondary" loading={busy === c.id + "container.start"} icon={<Play className="size-4" />} onClick={() => run(dev, c, "container.start")}>Start</Button>}
                {canOperate && <Button size="sm" icon={<FileText className="size-4" />} onClick={() => setLogs({ deviceId: dev, c })}>Logs</Button>}
                {(canOperate || (isAdmin && adoptable(c))) && (
                  <PopMenu title={`More for ${c.name}`} width={220} triggerClassName="inline-flex h-11 cursor-pointer items-center gap-2 rounded-lg border border-neutral-300 px-3 text-sm font-medium hover:bg-neutral-100" trigger={<>{busy?.startsWith(c.id) ? <Loader2 className="size-4 animate-spin" /> : <MoreHorizontal className="size-4" />} More</>}>
                    {canOperate && running && <button className={item} onClick={() => run(dev, c, "container.restart")}><RotateCw className="size-3.5" /> Restart</button>}
                    {canOperate && running && !system && <button className={item} onClick={() => stop(dev, c)}><Square className="size-3.5" /> Stop</button>}
                    {isAdmin && running && !system && <button className={item} onClick={() => setShell({ deviceId: dev, c })}><SquareTerminal className="size-3.5" /> Open a shell</button>}
                    {menuItems(c, dev)}
                  </PopMenu>
                )}
              </div>
              <details className="group mt-2" open={technical || undefined}>
                <summary className="flex min-h-11 cursor-pointer list-none items-center gap-1 text-sm font-medium text-neutral-600 [&::-webkit-details-marker]:hidden"><ChevronRight className="size-4 transition-transform group-open:rotate-90" /> Details</summary>
                <dl className="grid grid-cols-[4.5rem_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-sm">
                  {showDevice && "device_name" in c && <><dt className="text-neutral-500">Device</dt><dd>{deviceCell(c)}</dd></>}
                  {running && <><dt className="text-neutral-500">Address</dt><dd className="break-all text-xs leading-5">{endpointLinks(c).length ? endpointLinks(c) : "None"}</dd></>}
                  <dt className="text-neutral-500">Image</dt>
                  <dd className="break-all font-mono text-xs leading-5">{c.image}</dd>
                  <dt className="text-neutral-500">Ports</dt>
                  <dd className="font-mono text-xs leading-5 text-neutral-700">{ports(c) || "None"}</dd>
                  <dt className="text-neutral-500">Docker says</dt>
                  <dd className="text-xs leading-5">{c.status}</dd>
                </dl>
              </details>
            </li>
          );
        })}
      </ul>
      <Pager paged={paged} noun="Containers" />
      {logs && <LiveLogs deviceId={logs.deviceId} container={logs.c.id} name={logs.c.name} onClose={() => setLogs(null)} />}
      {adopting && (
        <AdoptDialog
          deviceId={adopting.deviceId}
          deviceName={adopting.deviceName}
          containers={containers.filter((c) => ("device_id" in c ? c.device_id : deviceId) === adopting.deviceId)}
          selected={[adopting.id]}
          onClose={() => setAdopting(null)}
          onDone={() => onChanged?.()}
        />
      )}
      {shell && <Shell deviceId={shell.deviceId} container={shell.c.id} name={shell.c.name} onClose={() => setShell(null)} />}
    </>
  );
}
