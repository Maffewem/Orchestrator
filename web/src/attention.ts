// What on the Overview needs a person, most serious first. Built from data the page already has.
import type { ContainerIssue, Deployment, Device, Project } from "./api";

export type Action =
  | { do: "open"; to: string; label: string }
  | { do: "prune"; device: string; label: string }
  | { do: "memory"; device: string; project: string; container: string; mb: number; label: string }
  | { do: "start"; device: string; container: string; label: string }
  | { do: "ack-network"; device: string; label: string };

export type Need = { id: string; level: "critical" | "warning"; title: string; why: string; action: Action; more?: { to: string; label: string } };

type Input = {
  devices: Device[];
  projects: Project[];
  isAdmin: boolean;
  canOperate: boolean;
  /** False when server backups are known to be off. */
  serverBackup?: boolean;
};

const CONTAINER_ISSUE = /^Containers (killed|restarting repeatedly|dead)/;

export function needs({ devices, projects, isAdmin, canOperate, serverBackup }: Input): Need[] {
  const out: Need[] = [];
  for (const d of devices) {
    const page = `/devices/${d.id}`;
    // Maintenance is a deliberate choice, and the page already says which devices are in it.
    if (d.maintenance) continue;
    if (d.status === "offline") {
      const n = d.containers.length;
      out.push({ id: `offline:${d.id}`, level: "critical", title: `${d.name} is offline`, why: `It stopped answering${n ? `, so its ${n} ${n === 1 ? "worker" : "workers"} may be down too` : ""}. Check its power and network.`, action: { do: "open", to: page, label: "See what to check" } });
      continue;
    }
    if (d.network_notice) out.push({ id: `net:${d.id}:${d.network_notice.at}`, level: "warning", title: `${d.name}'s network changed`, why: d.network_notice.message, action: canOperate ? { do: "ack-network", device: d.id, label: "That's fine" } : { do: "open", to: page, label: "Open device" }, more: { to: page, label: "Open device" } });
    for (const i of d.container_issues ?? []) if (!i.acked) out.push(containerNeed(d, i, projects, canOperate));
    for (const text of d.issues) {
      if (text === d.network_notice?.message || (d.container_issues?.length && CONTAINER_ISSUE.test(text))) continue;
      out.push(deviceNeed(d, text, isAdmin));
    }
  }
  for (const p of projects) {
    const l = p.latest_deployment;
    if (l?.status !== "failed" || l.preview_id || /^cancelled\b/i.test(l.error ?? "")) continue;
    out.push({ id: `deploy:${l.id}`, level: "critical", title: `${p.name} didn't update`, why: firstLine(l), action: { do: "open", to: `/deployments/${l.id}`, label: canOperate ? "See how to fix it" : "See why" } });
  }
  // One line per project however many variables there are, and only for people who can fill them in.
  for (const p of projects) {
    const vars = p.new_env?.vars;
    if (!canOperate || !mayEditEnv(p, isAdmin) || !vars?.length) continue;
    const one = vars.length === 1;
    out.push({ id: `newenv:${p.id}`, level: "warning", title: `${p.name} has ${one ? "a new setting" : `${vars.length} new settings`} with no value`, why: `A push added ${listNames(vars.map((v) => v.key))} to ${p.new_env?.file}.`, action: { do: "open", to: `/projects/${p.id}`, label: one ? "Fill it in" : "Fill them in" } });
  }
  if (isAdmin && serverBackup === false) out.push({ id: "server-backup", level: "warning", title: "This server has no backup", why: "If its disk fails, your projects, users and settings go with it.", action: { do: "open", to: "/settings#serverbackup", label: "Set up backups" } });
  return out.sort((a, b) => Number(b.level === "critical") - Number(a.level === "critical"));
}

/** Variables of a project with access to its device are an administrator's to change; the server enforces it. */
export function mayEditEnv(p: Project, isAdmin: boolean): boolean {
  return isAdmin || !p.host_access?.length;
}

/** "A", "A and B", or "A, B and 3 more": short however many there are. */
export function listNames(names: string[]): string {
  if (names.length < 3) return names.join(" and ");
  return `${names[0]}, ${names[1]} and ${names.length - 2} more`;
}

function firstLine(l: Deployment): string {
  const e = (l.error ?? "").split("\n")[0].trim();
  return e ? e.charAt(0).toUpperCase() + e.slice(1) + (/[.!?]$/.test(e) ? "" : ".") : "The latest deployment failed.";
}

function deviceNeed(d: Device, text: string, isAdmin: boolean): Need {
  const page = `/devices/${d.id}`;
  const pct = /^(Memory|Disk) usage is (\d+)%/.exec(text);
  const critical = pct ? Number(pct[2]) >= 97 : /critical at|overloaded/.test(text);
  // Numbers change with every reading; without them a snoozed problem stays snoozed.
  const base = { id: `device:${d.id}:${text.replace(/[\d.]+/g, "#")}`, level: critical ? ("critical" as const) : ("warning" as const) };
  const open: Action = { do: "open", to: page, label: "Open device" };
  if (pct?.[1] === "Disk")
    return isAdmin && d.host.capabilities?.includes("docker-gc")
      ? { ...base, title: `${d.name} is running out of space`, why: `Its disk is ${pct[2]}% full. Old images that nothing uses are often the reason.`, action: { do: "prune", device: d.id, label: "Clear old images" }, more: { to: page, label: "Open device" } }
      : { ...base, title: `${d.name} is running out of space`, why: `Its disk is ${pct[2]}% full.`, action: open };
  if (pct) return { ...base, title: `${d.name} is running out of memory`, why: `${pct[2]}% is in use. Stop something on it, or move a worker to another device.`, action: { do: "open", to: page, label: "See what uses it" } };
  if (/^Temperature|°C/.test(text)) return { ...base, title: `${d.name} is running hot`, why: text + ".", action: open };
  if (/^Under-voltage/.test(text)) return { ...base, title: `${d.name} isn't getting enough power`, why: text + ".", action: open };
  if (/^CPU is /.test(text)) return { ...base, title: `${d.name} is very busy`, why: text + ".", action: { do: "open", to: page, label: "See what uses it" } };
  if (/^Docker engine/.test(text)) return { ...base, title: `Docker isn't answering on ${d.name}`, why: "Nothing can be deployed to it until Docker is running again.", action: open };
  return { ...base, title: `${d.name} needs a look`, why: text + (/[.!?]$/.test(text) ? "" : "."), action: open };
}

function containerNeed(d: Device, i: ContainerIssue, projects: Project[], canOperate: boolean): Need {
  const id = `container:${d.id}:${i.name}:${i.kind}`;
  const page = { to: `/workers/${d.id}/${encodeURIComponent(i.name)}`, label: "Open worker" };
  const open: Action = { do: "open", ...page };
  const project = projects.find((p) => p.id === i.project_id);
  if (i.kind === "oom") {
    // The reading is missing on agents that don't report statistics; the project's own setting is the same number.
    const limit = i.mem_limit ? Math.round(i.mem_limit / 1048576) : (project?.runtime.memory_mb ?? 0);
    const mb = Math.max(i.suggest_mb ?? 0, limit * 2);
    const why = limit ? `It ran out of memory. Its limit is ${limit} MiB.` : `It has no memory limit, so ${d.name} itself ran out of memory.`;
    const fix = canOperate && project && limit > 0 && (project.source.type === "github" || project.source.type === "image");
    return { id, level: "critical", title: `${i.name} ran out of memory`, why, action: fix ? { do: "memory", device: d.id, project: project.id, container: i.id, mb, label: `Raise limit to ${mb} MiB` } : open, more: fix ? page : undefined };
  }
  if (i.kind === "loop") return { id, level: "critical", title: `${i.name} keeps stopping`, why: "Docker starts it again each time, and it stops again. Its log, on the worker's page, usually says why.", action: open };
  if (i.kind === "dead") return { id, level: "critical", title: `${i.name} is stuck`, why: "Docker couldn't stop or remove it cleanly. Restarting the device usually clears it.", action: { do: "open", to: `/devices/${d.id}`, label: "Open device" }, more: page };
  return { id, level: "warning", title: `${i.name} was forced to stop`, why: "The reason isn't known. It stays off until it is started again.", action: canOperate ? { do: "start", device: d.id, container: i.id, label: "Start it" } : open, more: canOperate ? page : undefined };
}

// "Remind me tomorrow" is kept per browser: putting something off is a personal choice, and the
// alerts bell and the device's own page still show it to everyone.
const KEY = "orch.overview.snoozed";
const HOUR = 3600_000;
/** Critical problems come back sooner, so a serious one can't be forgotten for a whole day. */
export const snoozeHours = (n: Pick<Need, "level">) => (n.level === "critical" ? 4 : 24);

type Snoozes = Record<string, { until: number; level: Need["level"] }>;

export function readSnoozes(now = Date.now()): Snoozes {
  try {
    const all = JSON.parse(localStorage.getItem(KEY) ?? "{}") as Snoozes;
    return Object.fromEntries(Object.entries(all).filter(([, v]) => v?.until > now));
  } catch {
    return {};
  }
}

export function snooze(n: Need, now = Date.now()): Snoozes {
  const all = { ...readSnoozes(now), [n.id]: { until: now + snoozeHours(n) * HOUR, level: n.level } };
  try {
    localStorage.setItem(KEY, JSON.stringify(all));
  } catch {
    /* private browsing: it lasts until the page is closed */
  }
  return all;
}

export function clearSnoozes(): Snoozes {
  try {
    localStorage.removeItem(KEY);
  } catch {
    /* nothing stored */
  }
  return {};
}

/** Still put off, unless it has become more serious since. */
export const isSnoozed = (n: Need, s: Snoozes, now = Date.now()) => !!s[n.id] && s[n.id].until > now && !(n.level === "critical" && s[n.id].level === "warning");

/** Events worth a line of their own; the rest are folded away. */
export const isNotable = (e: { level: string; kind: string }) => e.level !== "info" || e.kind === "deployment.succeeded";
