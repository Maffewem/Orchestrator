import { useState } from "react";
import { Link } from "react-router";
import { CircleCheck } from "lucide-react";
import { api, type Device, type Project } from "../api";
import { clearSnoozes, isSnoozed, needs, readSnoozes, snooze, snoozeHours, type Action, type Need } from "../attention";
import { cx, usePoll } from "../lib";
import { pruneSummary } from "../prune";
import { useCan } from "./auth";
import { confirmDialog } from "./dialogs";
import { waitFor } from "./ContainerTable";
import { Button, Card, ErrorNote } from "./ui";

/** Everything that needs a person, each with its most useful next step. */
export default function Attention({ devices, projects, onChanged }: { devices: Device[]; projects: Project[]; onChanged: () => void }) {
  const isAdmin = useCan("admin");
  const canOperate = useCan("operator");
  const backups = usePoll(() => (isAdmin ? api.serverBackups().catch(() => null) : Promise.resolve(null)), 60000, [isAdmin]);
  const [snoozed, setSnoozed] = useState(() => readSnoozes());
  const [busy, setBusy] = useState<string | null>(null);
  const [said, setSaid] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  // A fixed problem can stay in the data until the device reports again; hide it meanwhile.
  const [fixed, setFixed] = useState<Record<string, number>>({});

  const all = needs({ devices, projects, isAdmin, canOperate, serverBackup: backups.data ? backups.data.policy.mode !== "off" : undefined });
  const open = all.filter((n) => !isSnoozed(n, snoozed) && !(fixed[n.id] > Date.now()));
  const later = all.filter((n) => isSnoozed(n, snoozed)).length;
  const running = devices.flatMap((d) => d.containers).filter((c) => c.state === "running").length;

  const act = async (n: Need, a: Exclude<Action, { do: "open" }>) => {
    const dev = devices.find((d) => d.id === a.device)?.name ?? "the device";
    if (a.do === "prune" && !(await confirmDialog({ title: `Clear old images on ${dev}?`, message: "Removes older versions of your workers beyond the number kept in Settings, leftovers from downloads, and build files older than 7 days. Running workers and their data aren't touched. Rolling back to a removed version has to build or download it again.", confirmLabel: "Clear them", danger: true }))) return;
    if (a.do === "memory" && !(await confirmDialog({ title: `Raise the memory limit to ${a.mb} MiB?`, message: "It is saved to the project and applied straight away. The worker is started if it isn't running.", confirmLabel: "Raise limit" }))) return;
    setBusy(n.id);
    setError(null);
    setSaid(null);
    const run = async (id: string) => {
      const r = await waitFor(id);
      if (r.status === "failed") throw new Error(r.error ?? "It failed.");
      return r;
    };
    try {
      if (a.do === "prune") {
        const r = await run((await api.dockerPrune(a.device, { trim: true, dangling: true, unused: false, build_cache: true, cache_days: 7 })).id);
        const out = JSON.parse(r.output || "{}") as { reclaimed?: number; cache_held?: number };
        const freed = out.reclaimed ?? 0;
        const nothing = freed <= 0 && !out.cache_held;
        setSaid(nothing ? `There was nothing old to clear on ${dev}, so something else is using the space.` : `${dev}: ${pruneSummary(r.output)}`);
        if (nothing) return;
      } else if (a.do === "memory") {
        await api.patchProject(a.project, { runtime: { memory_mb: a.mb } });
        if (devices.find((d) => d.id === a.device)?.containers.find((c) => c.id === a.container)?.state !== "running") await run((await api.command(a.device, "container.start", a.container)).id);
        setSaid(`The limit is ${a.mb} MiB now.`);
      } else if (a.do === "start") {
        await run((await api.command(a.device, "container.start", a.container)).id);
        setSaid("It was started.");
      } else await api.ackNetworkNotice(a.device);
      setFixed((f) => ({ ...f, [n.id]: Date.now() + 60000 }));
      onChanged();
    } catch (e) {
      setError(`${n.title}: ${e instanceof Error ? e.message : String(e)}`);
    } finally {
      setBusy(null);
    }
  };

  return (
    <section className="mb-8" aria-label="What needs you">
      <h2 className="text-xl font-semibold tracking-tight">{open.length ? `${open.length} ${open.length === 1 ? "thing needs" : "things need"} you` : "Nothing needs you right now"}</h2>
      <p className="mb-3 mt-0.5 text-sm text-neutral-500">
        {running} {running === 1 ? "container is" : "containers are"} running on {devices.length} {devices.length === 1 ? "device" : "devices"}.
        {later > 0 && <> {later} put off until later. <button className="min-h-8 font-medium underline" onClick={() => setSnoozed(clearSnoozes())}>Show {later === 1 ? "it" : "them"}</button></>}
      </p>
      {said && <p className="mb-3 flex items-start gap-2 rounded-lg bg-emerald-50 px-4 py-2.5 text-sm text-emerald-900" role="status"><CircleCheck className="mt-0.5 size-4 shrink-0" />{said}</p>}
      {error && <div className="mb-3"><ErrorNote>{error}</ErrorNote></div>}
      {open.length > 0 && (
        <Card>
          <ul className="divide-y divide-neutral-200">
            {open.map((n) => (
              <li key={n.id} className="flex flex-col gap-3 p-4 sm:flex-row sm:items-center">
                <div className="flex min-w-0 flex-1 items-start gap-3">
                  <span className={cx("mt-1.5 size-2.5 shrink-0 rounded-full", n.level === "critical" ? "bg-bad" : "bg-warn")} role="img" aria-label={n.level === "critical" ? "Serious" : "Warning"} />
                  <div className="min-w-0">
                    <p className="font-medium">{n.title}</p>
                    <p className="mt-0.5 line-clamp-3 break-words text-sm text-neutral-600">{n.why} {n.more && <Link to={n.more.to} className="whitespace-nowrap underline">{n.more.label}</Link>}</p>
                  </div>
                </div>
                <div className="flex flex-wrap items-center gap-2 pl-5.5 sm:pl-0">
                  {n.action.do === "open" ? (
                    <Link to={n.action.to} className="inline-flex h-11 items-center rounded-lg bg-primary px-3.5 text-sm font-medium text-white hover:bg-primary-hover sm:h-9">{n.action.label}</Link>
                  ) : (
                    <Button variant="primary" loading={busy === n.id} disabled={busy !== null} onClick={() => act(n, n.action as Exclude<Action, { do: "open" }>)}>{n.action.label}</Button>
                  )}
                  <Button variant="ghost" onClick={() => setSnoozed(snooze(n))}>{snoozeHours(n) < 24 ? `Remind me in ${snoozeHours(n)} hours` : "Remind me tomorrow"}</Button>
                </div>
              </li>
            ))}
          </ul>
        </Card>
      )}
    </section>
  );
}
