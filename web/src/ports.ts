// Port mappings as named rows ("Web page: 8080 on the device, 80 in the app") instead of the
// text form Docker uses. The text form stays the stored value, so both editors share it.
import { mappingHostPort } from "./diagnose.ts";

export type PortRow = {
  /** What the port is for; only shown to people. */
  name: string;
  /** Port on the device and in the app, as typed. */
  host: string;
  container: string;
  proto: "tcp" | "udp" | "both";
  /** Device address the port is limited to, when there is one. */
  ip?: string;
  /** A mapping this form can't show as a row, such as a range. It is kept as it is. */
  raw?: string;
};

export type PortNames = Record<string, string>;

const isPort = (s: string) => /^\d{1,5}$/.test(s) && Number(s) > 0 && Number(s) < 65536;

export function parsePortRows(lines: string[], names: PortNames = {}): PortRow[] {
  const rows: PortRow[] = [];
  for (const line of lines) {
    const m = /^(?:(\[[^\]]+\]|[\d.]+):)?(\d+):(\d+)(?:\/(tcp|udp))?$/.exec(line.trim());
    if (!m || !isPort(m[2]) || !isPort(m[3])) {
      if (line.trim()) rows.push({ name: "", host: "", container: "", proto: "tcp", raw: line.trim() });
      continue;
    }
    const proto = m[4] === "udp" ? "udp" : "tcp";
    // The same port on TCP and UDP, as DNS needs, reads as one row.
    const twin = rows.find((r) => !r.raw && r.ip === m[1] && r.host === m[2] && r.container === m[3] && r.proto !== proto && r.proto !== "both");
    if (twin) twin.proto = "both";
    else rows.push({ name: names[m[2]] ?? "", host: m[2], container: m[3], proto, ip: m[1] });
  }
  return rows;
}

/** The mappings and names to store. Rows that aren't filled in yet are left out. */
export function formatPortRows(rows: PortRow[]): { ports: string[]; names: PortNames } {
  const ports: string[] = [];
  const names: PortNames = {};
  for (const r of rows) {
    if (r.raw) {
      ports.push(r.raw);
      continue;
    }
    if (!isPort(r.host) || !isPort(r.container)) continue;
    const base = `${r.ip ? r.ip + ":" : ""}${r.host}:${r.container}`;
    if (r.proto !== "udp") ports.push(base);
    if (r.proto !== "tcp") ports.push(base + "/udp");
    if (r.name.trim()) names[r.host] = r.name.trim();
  }
  return { ports, names };
}

/** The web port to store. Empty when only one port could be it, because the server then finds it by itself. */
export function webPortFor(rows: PortRow[], pick?: PortRow): string {
  return pick && rows.filter((r) => r.raw || r.proto !== "udp").length > 1 ? pick.host : "";
}

const protos = (p: PortRow["proto"]) => (p === "both" ? (["tcp", "udp"] as const) : [p]);

export type PortUsers = Map<string, string>;

type UsesDevice = { id: string; containers?: { name: string; ports?: { public_port?: number; type: string }[] }[] };
type UsesProject = { id: string; name: string; device_id: string; runtime: { ports?: string[] } };

/** What uses each port ("8080/tcp") on the given devices: running containers and other projects' settings. */
export function portUsers(homes: Set<string>, devices: UsesDevice[], projects: UsesProject[], ignore: { project?: string; container?: string }): PortUsers {
  const m: PortUsers = new Map();
  for (const p of projects) {
    if (p.id === ignore.project || !homes.has(p.device_id)) continue;
    for (const line of p.runtime.ports ?? []) {
      const hp = mappingHostPort(line);
      if (hp) m.set(`${hp.port}/${hp.proto}`, p.name);
    }
  }
  for (const d of devices) {
    if (!homes.has(d.id)) continue;
    for (const c of d.containers ?? []) {
      if (c.name === ignore.container) continue;
      for (const x of c.ports ?? []) if (x.public_port) m.set(`${x.public_port}/${x.type}`, c.name);
    }
  }
  return m;
}

/** What is wrong with a row, in words; null when it is fine or simply not filled in yet. */
export function portProblem(rows: PortRow[], i: number, used: PortUsers): string | null {
  const r = rows[i];
  if (r.raw) return null;
  if (r.host && !isPort(r.host)) return "The port on the device must be a number from 1 to 65535.";
  if (r.container && !isPort(r.container)) return "The port in the app must be a number from 1 to 65535.";
  if (!r.host || !r.container) return r.host || r.container || r.name.trim() ? "Fill in both port numbers." : null;
  const mine = protos(r.proto);
  if (rows.some((o, j) => j < i && !o.raw && o.host === r.host && (o.ip ?? "") === (r.ip ?? "") && protos(o.proto).some((p) => (mine as readonly string[]).includes(p)))) return `Port ${r.host} is on this list twice.`;
  for (const p of mine) {
    const who = used.get(`${r.host}/${p}`);
    if (who) return `Port ${r.host} is used by ${who}.`;
  }
  return null;
}

/** A free port on the device for a port in the app: the same number, or 8080 upwards for low ones. */
export function suggestHostPort(container: number, used: PortUsers, rows: PortRow[] = []): number {
  const busy = new Set([...used.keys()].map((k) => Number(k.split("/")[0])));
  for (const r of rows) if (isPort(r.host)) busy.add(Number(r.host));
  let p = container === 80 || container === 443 ? 8080 : container;
  while (p < 65535 && busy.has(p)) p++;
  return p;
}
