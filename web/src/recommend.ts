// Picks which device each worker should move to when its device goes into maintenance.

/** What a worker uses now. Anything unknown is left out and counts as zero. */
export interface Need {
  id: string;
  memory?: number;
  disk?: number;
  /** Percent of one core. */
  cpu?: number;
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
}

// Spare capacity to keep after a move, as a fraction of the total.
const MIN_FREE = 0.05;

const freeFraction = (total: number, used: number) => (total ? (total - used) / total : 0.25);

/**
 * Places the biggest workers first, each on the device that keeps the most headroom in its
 * scarcest resource. A device with a different CPU architecture is chosen only when clearly
 * roomier, because images have to be rebuilt or may not exist for it. A worker that fits
 * nowhere gets no entry.
 */
export function recommend(needs: Need[], rooms: Room[], sourceArch: string, allowed: (worker: string, device: string) => boolean = () => true): Record<string, string> {
  const left = rooms.map((r) => ({ ...r }));
  const out: Record<string, string> = {};
  for (const n of [...needs].sort((a, b) => (b.memory ?? 0) - (a.memory ?? 0))) {
    let best: { r: Room; score: number } | undefined;
    for (const r of left) {
      if (!allowed(n.id, r.id)) continue;
      const mem = freeFraction(r.memoryTotal, r.memoryUsed + (n.memory ?? 0));
      const disk = freeFraction(r.diskTotal, r.diskUsed + (n.disk ?? 0));
      if (mem < MIN_FREE || disk < MIN_FREE) continue;
      const cpu = 1 - (r.cpuPercent + (n.cpu ?? 0) / (r.cpus || 1)) / 100;
      const score = Math.min(mem, disk, cpu) + (mem + disk + cpu) / 10 - (r.arch === sourceArch ? 0 : 0.25);
      if (!best || score > best.score) best = { r, score };
    }
    if (!best) continue;
    out[n.id] = best.r.id;
    best.r.memoryUsed += n.memory ?? 0;
    best.r.diskUsed += n.disk ?? 0;
    best.r.cpuPercent += (n.cpu ?? 0) / (best.r.cpus || 1);
  }
  return out;
}
