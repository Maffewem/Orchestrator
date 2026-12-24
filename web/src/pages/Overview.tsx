import { Link } from "react-router";
import { Boxes, Rocket, Server, Wrench } from "lucide-react";
import { useState } from "react";
import { api, type Device, type Event } from "../api";
import { Section, useCrumbs } from "../components/Layout";
import { Card, Empty, HealthBadge, Loading, Meter, PageHeader, StatusDot } from "../components/ui";
import { DeploymentRow } from "./Projects";
import { EventList } from "./Activity";
import { pct, usePoll } from "../lib";
import { useTechnical } from "../technical";
import { cx } from "../lib";
import { SetupBanner } from "./Setup";
import Attention from "../components/Attention";
import { isNotable } from "../attention";
import { MaintenanceDetail, MaintenanceStatus } from "../components/MaintenanceStatus";

function Stat({ label, value, sub, tone }: { label: string; value: number | string; sub?: string; tone?: "ok" | "warn" | "bad" }) {
  return (
    <Card className="p-4">
      <p className="text-xs font-medium text-neutral-500">{label}</p>
      <p className={cx("mt-1 text-2xl font-semibold tabular-nums", tone === "bad" && "text-bad", tone === "warn" && "text-warn")}>{value}</p>
      {sub && <p className="mt-0.5 text-xs text-neutral-500">{sub}</p>}
    </Card>
  );
}

export default function OverviewPage() {
  useCrumbs([{ label: "Overview" }]);
  const overview = usePoll(api.overview, 5000);
  const devices = usePoll(api.devices, 5000);
  const deployments = usePoll(() => api.deployments({ limit: 6 }), 4000);
  const projects = usePoll(api.projects, 15000);

  const o = overview.data;
  if (!o || !devices.data) return <Loading />;
  const projectName = (id: string) => projects.data?.find((p) => p.id === id)?.name ?? "project";

  // A device being worked on is expected to be offline, so it doesn't turn the count red.
  const inMaint = devices.data.filter((d) => d.maintenance).length;
  // Nor does being offline for maintenance count as needing attention.
  const critical = o.devices.critical - devices.data.filter((d) => d.maintenance && d.status === "offline" && d.health === "critical").length;
  const unexpectedOffline = devices.data.some((d) => d.status === "offline" && !d.maintenance);

  return (
    <>
      <PageHeader title="Overview" description="Health of all your devices, containers and deployments." />

      <SetupBanner />

      {devices.data.length > 0 && projects.data && <Attention devices={devices.data} projects={projects.data} onChanged={() => { devices.reload(); projects.reload(); }} />}

      <div className="mb-8 grid grid-cols-2 gap-3 md:grid-cols-4">
        <Stat label="Devices online" value={`${o.devices.online}/${o.devices.total}`} sub={[o.devices.offline ? `${o.devices.offline} offline` : inMaint ? "" : "All responding", inMaint ? `${inMaint} in maintenance` : ""].filter(Boolean).join(", ")} tone={unexpectedOffline ? "bad" : inMaint ? "warn" : undefined} />
        <Stat label="Needs attention" value={o.devices.warning + critical} sub={`${critical} critical, ${o.devices.warning} warning`} tone={critical ? "bad" : o.devices.warning ? "warn" : undefined} />
        <Stat label="Containers running" value={`${o.containers.running}/${o.containers.total}`} sub={`${o.containers.stopped} stopped`} />
        <Stat label="Projects" value={projects.data?.length ?? "—"} sub={`${deployments.data?.filter((d) => d.status === "running" || d.status === "queued").length ?? 0} deploying now`} />
      </div>

      {o.cloudflare.projects > 0 && (
        <Section title="Cloudflare" action={<Link to="/projects" className="text-sm text-primary hover:underline">View projects</Link>}>
          <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
            <Stat label="Pages and Workers" value={o.cloudflare.projects} sub={`${o.cloudflare.live} live`} />
            <Stat label="Failing" value={o.cloudflare.failing} sub={o.cloudflare.failing ? "Latest deployment failed or Cloudflare unreachable" : "All healthy"} tone={o.cloudflare.failing ? "bad" : undefined} />
            <Stat label="Worker requests, 24h" value={o.cloudflare.requests.toLocaleString()} />
            <Stat label="Worker errors, 24h" value={o.cloudflare.errors.toLocaleString()} sub={o.cloudflare.requests ? `${((o.cloudflare.errors / o.cloudflare.requests) * 100).toFixed(1)}% of requests` : undefined} tone={o.cloudflare.requests && o.cloudflare.errors / o.cloudflare.requests > 0.05 ? "bad" : undefined} />
          </div>
        </Section>
      )}

      <Section title="Devices" action={<Link to="/devices" className="text-sm text-primary hover:underline">View all</Link>}>
        {devices.data.length === 0 ? (
          <Card>
            <Empty icon={<Server className="size-8" />} title="No devices yet">
              Add your first Raspberry Pi or VM from <Link className="text-primary" to="/devices">Devices</Link>.
            </Empty>
          </Card>
        ) : (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3">
            {devices.data.map((d) => (
              <Link key={d.id} to={`/devices/${d.id}`}>
                <Card className={cx("h-full overflow-hidden transition-shadow hover:shadow-md", d.maintenance && "border-amber-500 bg-amber-50/70")}>
                  <div className={cx("h-1", d.maintenance ? "bg-amber-500" : d.status === "offline" || d.health === "critical" ? "bg-bad" : d.health === "warning" ? "bg-warn" : "bg-ok")} />
                  <div className="p-4">
                    <div className="mb-3 flex items-start justify-between gap-2">
                      <div className="min-w-0">
                        <p className="flex items-center gap-2 truncate font-medium">
                          {d.maintenance ? <Wrench className="size-4 shrink-0 text-amber-600" aria-hidden /> : <StatusDot status={d.status} />}
                          {d.name}
                        </p>
                        <p className="mt-0.5 truncate text-xs text-neutral-500">{d.host.model || d.host.platform || d.host.os} · {d.host.arch}</p>
                      </div>
                      {!d.maintenance && <HealthBadge health={d.health} status={d.status} />}
                    </div>
                    {d.maintenance && (
                      <div className="mb-3">
                        <div className="flex flex-wrap gap-2">
                          <MaintenanceStatus d={d} />
                        </div>
                        <MaintenanceDetail d={d} />
                      </div>
                    )}
                    {d.issues.length > 0 && !(d.maintenance && d.status === "offline") && <p className="mb-3 truncate text-xs text-warn">{d.issues.join(" · ")}</p>}
                    <div className="grid grid-cols-3 gap-3">
                      <Meter label="CPU" value={d.metrics.cpu_percent} />
                      <Meter label="Memory" value={pct(d.metrics.memory_used, d.metrics.memory_total)} />
                      <Meter label="Disk" value={pct(d.metrics.disk_used, d.metrics.disk_total)} />
                    </div>
                    <CpuSpark id={d.id} />
                    <p className="mt-3 flex items-center gap-1.5 text-xs text-neutral-500">
                      <Boxes className="size-3.5" />
                      {d.containers.filter((c) => c.state === "running").length} of {d.containers.length} containers running
                    </p>
                  </div>
                </Card>
              </Link>
            ))}
          </div>
        )}
      </Section>

      <div className="grid grid-cols-1 gap-8 lg:grid-cols-5">
        <div className="lg:col-span-3">
          <Section title="Recent deployments">
            <Card>
              {deployments.data?.length ? (
                <div className="divide-y divide-neutral-100">
                  {deployments.data.map((d) => (
                    <DeploymentRow key={d.id} d={d} title={projectName(d.project_id)} />
                  ))}
                </div>
              ) : (
                <Empty icon={<Rocket className="size-8" />} title="No deployments yet">
                  Create a project to deploy from GitHub or a container image.
                </Empty>
              )}
            </Card>
          </Section>
        </div>
        <div className="min-w-0 lg:col-span-2">
          <Section title="Activity" action={<Link to="/activity" className="text-sm text-primary hover:underline">View all</Link>}>
            <Card>
              <RecentEvents events={o.recent_events} devices={devices.data} />
            </Card>
          </Section>
        </div>
      </div>
    </>
  );
}

/** What matters first; routine events are one tap away, and the Activity page always has everything. */
function RecentEvents({ events, devices }: { events: Event[]; devices: Device[] }) {
  const technical = useTechnical();
  const [pick, setPick] = useState<boolean | null>(null);
  const all = pick ?? technical;
  const notable = events.filter(isNotable);
  const routine = events.length - notable.length;
  return (
    <>
      {all || notable.length > 0 ? <EventList events={(all ? events : notable).slice(0, 10)} devices={devices} compact /> : <p className="px-5 py-4 text-sm text-neutral-500">{routine ? "Only routine events lately." : "No activity yet."}</p>}
      {routine > 0 && <button type="button" aria-expanded={all} onClick={() => setPick(!all)} className="min-h-11 w-full border-t border-neutral-100 px-5 text-left text-sm font-medium text-neutral-600 hover:bg-neutral-50">{all ? "Hide routine events" : `Show ${routine} routine ${routine === 1 ? "event" : "events"}`}</button>}
    </>
  );
}

/** Recent CPU history for a device card, so a busy device stands out before it raises an alert. */
function CpuSpark({ id }: { id: string }) {
  const { data } = usePoll(() => api.deviceMetrics(id).catch(() => []), 60000, [id]);
  const v = (data ?? []).slice(-30).map((m) => m.cpu);
  if (v.length < 2) return null;
  const max = Math.max(20, ...v);
  const pts = v.map((x, i) => `${(i / (v.length - 1)) * 100},${22 - (x / max) * 20}`).join(" ");
  return (
    <svg viewBox="0 0 100 24" preserveAspectRatio="none" className="mt-3 h-6 w-full" role="img" aria-label="CPU over the last samples">
      <polyline points={pts} fill="none" stroke="var(--color-primary)" strokeWidth={1.5} vectorEffect="non-scaling-stroke" strokeLinejoin="round" />
    </svg>
  );
}
