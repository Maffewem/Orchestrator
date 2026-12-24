// Picks which device each worker should move to when its device goes into maintenance.

/** What a worker uses now. Anything unknown is left out and counts as zero. */
export interface Need {
  id: string;
  memory?: number;
  disk?: number;
  /** Percent of one core. */
  cpu?: number;
  /** Host ports it publishes, as "8080/tcp". */
  ports?: string[];
}

export interface Room {
  id: string;
  arch: string;
  cpus: number;
  cpuPercent: number;
  memoryTotal: number;
  memoryUsed: number;
  diskTotal: number;
  diskUsed: number;
  /** Host ports running containers there already publish, as "8080/tcp". */
  usedPorts?: string[];
}

// Spare capacity to keep after a move, as a fraction of the total.
const MIN_FREE = 0.05;

const freeFraction = (total: number, used: number) => (total ? (total - used) / total : 0.25);

/**
 * Places the biggest workers first, each on the device that keeps the most headroom in its
 * scarcest resource. A device with a different CPU architecture is chosen only when clearly
 * roomier, because images have to be rebuilt or may not exist for it. A device where its ports
 * are free wins over one where they clash; if they clash everywhere it is still placed, for the
 * person to resolve. A worker that fits nowhere gets no entry.
 */
export function recommend(needs: Need[], rooms: Room[], sourceArch: string, allowed: (worker: string, device: string) => boolean = () => true): Record<string, string> {
  const left = rooms.map((r) => ({ ...r, usedPorts: [...(r.usedPorts ?? [])] }));
  const out: Record<string, string> = {};
  for (const n of [...needs].sort((a, b) => (b.memory ?? 0) - (a.memory ?? 0))) {
    let best: { r: (typeof left)[number]; score: number } | undefined;
    for (const r of left) {
      if (!allowed(n.id, r.id)) continue;
      const mem = freeFraction(r.memoryTotal, r.memoryUsed + (n.memory ?? 0));
      const disk = freeFraction(r.diskTotal, r.diskUsed + (n.disk ?? 0));
      if (mem < MIN_FREE || disk < MIN_FREE) continue;
      const cpu = 1 - (r.cpuPercent + (n.cpu ?? 0) / (r.cpus || 1)) / 100;
      const clash = n.ports?.some((x) => r.usedPorts.includes(x));
      const score = Math.min(mem, disk, cpu) + (mem + disk + cpu) / 10 - (r.arch === sourceArch ? 0 : 0.25) - (clash ? 10 : 0);
      if (!best || score > best.score) best = { r, score };
    }
    if (!best) continue;
    out[n.id] = best.r.id;
    best.r.usedPorts.push(...(n.ports ?? []));
    best.r.memoryUsed += n.memory ?? 0;
    best.r.diskUsed += n.disk ?? 0;
    best.r.cpuPercent += (n.cpu ?? 0) / (best.r.cpus || 1);
  }
  return out;
}

/** The host ports of Docker-style mappings such as "8080:80" or "127.0.0.1:53:53/udp", as "8080/tcp". */
export function hostPortKeys(mappings: string[] = []): string[] {
  return mappings.flatMap((m) => {
    const [base, proto = "tcp"] = m.split("/");
    const parts = base.split(":");
    const host = parts.length >= 2 ? Number(parts[parts.length - 2]) : 0;
    return host > 0 ? [`${host}/${proto}`] : [];
  });
}

/** The first port above the clashing one that is in none of the taken lists. */
export function freePort(key: string, taken: string[]): string {
  const [port, proto] = key.split("/");
  let n = Number(port) + 1;
  while (taken.includes(`${n}/${proto}`)) n++;
  return String(n);
}
