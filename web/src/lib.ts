import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";

export function cx(...parts: (string | false | null | undefined)[]) {
  return parts.filter(Boolean).join(" ");
}

export function bytes(n: number): string {
  if (!n) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  const i = Math.min(units.length - 1, Math.floor(Math.log(n) / Math.log(1024)));
  return `${(n / 1024 ** i).toFixed(i >= 3 ? 1 : 0)} ${units[i]}`;
}

/** Like bytes(), but a dash when the agent does not report the value. */
export function bytesOrDash(n?: number): string {
  return n ? bytes(n) : "—";
}

export function pct(used: number, total: number): number {
  return total ? (used / total) * 100 : 0;
}

export function ago(iso: string | null | undefined): string {
  if (!iso) return "never";
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (s < 10) return "just now";
  if (s < 60) return `${Math.floor(s)}s ago`;
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  return `${Math.floor(s / 86400)}d ago`;
}

export function duration(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`;
  return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`;
}

export function span(start: string | null, end: string | null): number {
  if (!start) return 0;
  return (end ? new Date(end).getTime() : Date.now()) - new Date(start).getTime();
}

export function uptime(seconds: number): string {
  if (!seconds) return "—";
  const d = Math.floor(seconds / 86400);
  const h = Math.floor((seconds % 86400) / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  return d ? `${d}d ${h}h` : h ? `${h}h ${m}m` : `${m}m`;
}

export function clock(iso: string | null): string {
  if (!iso) return "";
  const d = new Date(iso);
  const p = (n: number, w = 2) => String(n).padStart(w, "0");
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`;
}

export function shortId(id: string): string {
  return id.replace(/^[a-z]+_/, "").slice(0, 8);
}

// Polls that already showed data but have since failed. The layout reads this to warn that what is on screen may be stale.
const failing = new Set<symbol>();
const failListeners = new Set<() => void>();
let failSnapshot = 0;
function setFailing(id: symbol, bad: boolean) {
  if (bad === failing.has(id)) return;
  if (bad) failing.add(id);
  else failing.delete(id);
  failSnapshot++;
  failListeners.forEach((f) => f());
}
/** True while any on-screen poll is failing after having loaded successfully. */
export function useStaleData(): boolean {
  useSyncExternalStore(
    (f) => (failListeners.add(f), () => void failListeners.delete(f)),
    () => failSnapshot,
  );
  return failing.size > 0;
}

/** Loads data and refreshes it every `interval` ms (0 = once). Pauses while the tab is hidden and refreshes when it returns. */
export function usePoll<T>(load: () => Promise<T>, interval: number, deps: unknown[] = []) {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  const loadRef = useRef(load);
  loadRef.current = load;
  const id = useRef(Symbol("poll")).current;
  const loaded = useRef(false);

  const reload = useCallback(async () => {
    try {
      setData(await loadRef.current());
      setError(null);
      loaded.current = true;
      setFailing(id, false);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      if (loaded.current) setFailing(id, true);
    }
  }, [id]);

  useEffect(() => () => setFailing(id, false), [id]);

  useEffect(() => {
    setData(null);
    loaded.current = false;
    setFailing(id, false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);

  useEffect(() => {
    reload();
    if (!interval) return;
    const t = setInterval(() => {
      if (!document.hidden) reload();
    }, interval);
    const onVisible = () => {
      if (!document.hidden) reload();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      clearInterval(t);
      document.removeEventListener("visibilitychange", onVisible);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [interval, reload, ...deps]);

  return { data, error, reload, setData };
}

/** Re-renders every `ms` so relative times stay fresh. */
export function useTick(ms = 1000) {
  const [, set] = useState(0);
  useEffect(() => {
    const t = setInterval(() => set((n) => n + 1), ms);
    return () => clearInterval(t);
  }, [ms]);
}

/** "1.2 GB RAM, 20 GB disk free" for a device picker, so you can see whether a worker will fit. */
export function freeSpace(d: { metrics: { memory_total: number; memory_used: number; disk_total: number; disk_used: number } }): string {
  const m = d.metrics;
  if (!m.memory_total && !m.disk_total) return "";
  const free = (total: number, used: number) => (total ? bytes(Math.max(total - used, 0)) : "?");
  return `${free(m.memory_total, m.memory_used)} RAM, ${free(m.disk_total, m.disk_used)} disk free`;
}

/** The reason given for maintenance, hiding the automatic ones older versions stored when a device was added. */
export function maintenanceReason(note?: string): string {
  return note && note !== "Set up in maintenance mode" && note !== "Added in maintenance mode" ? note : "";
}
