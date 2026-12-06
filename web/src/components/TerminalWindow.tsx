import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { ExternalLink, Maximize2, Minimize2, Minus, X } from "lucide-react";
import { aiApi } from "../pages/aiworkspace/api";
import { ShellView } from "./Streams";

/**
 * A floating, movable, resizable window for a workspace's terminal that stays open while you
 * navigate the dashboard. Opened from anywhere with openWorkspaceTerminal(). Position and size
 * are remembered in this browser, per signed-in user.
 */
type Win = { id: string; name: string; device_id: string; container: string; mode: "float" | "full" | "min" };
type Geo = { x: number; y: number; w: number; h: number };

let win: Win | null = null;
const subs = new Set<() => void>();
const set = (w: Win | null) => { win = w; subs.forEach((f) => f()); };
const subscribe = (f: () => void) => { subs.add(f); return () => { subs.delete(f); }; };

export async function openWorkspaceTerminal(w: { id: string; name: string }): Promise<void> {
  if (win && win.id === w.id) { set({ ...win, mode: win.mode === "min" ? "float" : win.mode }); return; }
  const t = await aiApi.terminal(w.id); // throws with the server's message (not admin, not running…)
  set({ id: w.id, name: w.name, device_id: t.device_id, container: t.container, mode: "float" });
}

const MIN_W = 360, MIN_H = 200, TOP = 56;
const keyFor = (user: string) => `orch.terminalWindow.${user || "anon"}`;
const clampGeo = (g: Geo): Geo => {
  const w = Math.min(Math.max(g.w, MIN_W), window.innerWidth), h = Math.min(Math.max(g.h, MIN_H), window.innerHeight - TOP);
  return { w, h, x: Math.min(Math.max(g.x, 80 - w), window.innerWidth - 80), y: Math.min(Math.max(g.y, TOP), window.innerHeight - 40) };
};
const defaultGeo = (): Geo => {
  const w = Math.min(760, window.innerWidth - 40), h = Math.min(460, window.innerHeight - 120);
  return clampGeo({ w, h, x: window.innerWidth - w - 24, y: window.innerHeight - h - 24 });
};

export default function TerminalWindowHost({ user }: { user: string }) {
  const cur = useSyncExternalStore(subscribe, () => win);
  const [geo, setGeo] = useState<Geo>(() => {
    try { const s = localStorage.getItem(keyFor(user)); if (s) return clampGeo(JSON.parse(s) as Geo); } catch { /* ignore */ }
    return defaultGeo();
  });
  const [state, setState] = useState<"connecting" | "live" | "ended">("connecting");
  const geoRef = useRef(geo);
  geoRef.current = geo;
  const mobile = typeof window !== "undefined" && window.innerWidth < 640;

  useEffect(() => {
    const onResize = () => setGeo((g) => clampGeo(g));
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);
  if (!cur) return null;

  const save = (g: Geo) => { setGeo(g); try { localStorage.setItem(keyFor(user), JSON.stringify(g)); } catch { /* ignore */ } };
  // Start a drag or resize; `fn` turns the pointer's travel into a new geometry.
  const begin = (fn: (g: Geo, dx: number, dy: number) => Geo) => (e: React.PointerEvent) => {
    if (cur.mode !== "float" || mobile || (e.target as HTMLElement).closest("button")) return;
    e.preventDefault();
    const sx = e.clientX, sy = e.clientY, g0 = geoRef.current;
    const move = (ev: PointerEvent) => setGeo(clampGeo(fn(g0, ev.clientX - sx, ev.clientY - sy)));
    const up = () => { window.removeEventListener("pointermove", move); window.removeEventListener("pointerup", up); save(geoRef.current); };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
  };

  const title = `Claude Code · ${cur.name}`;
  if (cur.mode === "min") {
    return (
      <button onClick={() => set({ ...cur, mode: "float" })} className="fixed bottom-20 right-4 z-50 flex items-center gap-2 rounded-full bg-neutral-900 px-4 py-2.5 text-sm text-white shadow-xl lg:bottom-4">
        <span className={`size-2 rounded-full ${state === "live" ? "bg-ok" : "bg-neutral-500"}`} />{title}
      </button>
    );
  }
  const full = cur.mode === "full";
  const style: React.CSSProperties = full ? {} : mobile ? {} : { left: geo.x, top: geo.y, width: geo.w, height: geo.h };
  const cls = full
    ? "inset-0"
    : mobile ? "inset-x-0 bottom-0 top-12 rounded-t-2xl" : "rounded-xl";
  const btn = "grid size-7 place-items-center rounded-md bg-neutral-700 text-neutral-200 hover:bg-neutral-600";
  const edge = "absolute z-10";
  const grab = !full && !mobile;
  return (
    <div role="dialog" aria-label={title} style={style} className={`fixed z-50 flex flex-col overflow-hidden border border-neutral-700 bg-neutral-900 shadow-2xl ${cls}`}>
      <div onPointerDown={begin((g, dx, dy) => ({ ...g, x: g.x + dx, y: g.y + dy }))} onDoubleClick={() => grab && save(defaultGeo())}
        className={`flex select-none items-center gap-2 bg-neutral-800 px-3 py-2 text-sm text-neutral-200 ${grab ? "cursor-grab active:cursor-grabbing" : ""}`}>
        <span className={`size-2 rounded-full ${state === "live" ? "bg-ok" : "bg-neutral-500"}`} />
        <span className="flex-1 truncate font-medium">{title}{state === "connecting" && <span className="font-normal text-neutral-400"> connecting…</span>}</span>
        <a className={btn} title="Open as a page" aria-label="Open as a page" href={`/ai-workspaces/${cur.id}?tab=terminal`} onClick={() => set(null)}><ExternalLink className="size-4" /></a>
        <button className={btn} title="Minimise (session keeps running)" aria-label="Minimise" onClick={() => set({ ...cur, mode: "min" })}><Minus className="size-4" /></button>
        {!mobile && <button className={btn} title={full ? "Restore" : "Expand"} aria-label={full ? "Restore" : "Expand"} onClick={() => set({ ...cur, mode: full ? "float" : "full" })}>{full ? <Minimize2 className="size-4" /> : <Maximize2 className="size-4" />}</button>}
        <button className={btn} title="Close (the tmux session keeps running)" aria-label="Close terminal" onClick={() => set(null)}><X className="size-4" /></button>
      </div>
      <div className="min-h-0 flex-1">
        <ShellView key={`${cur.device_id}/${cur.container}`} bare deviceId={cur.device_id} container={cur.container} name={cur.name} onClose={() => set(null)} onState={setState} />
      </div>
      {grab && <>
        <div className={`${edge} inset-x-2 top-0 h-1.5 cursor-ns-resize`} onPointerDown={begin((g, _x, dy) => ({ ...g, y: g.y + dy, h: g.h - dy }))} />
        <div className={`${edge} inset-x-2 bottom-0 h-1.5 cursor-ns-resize`} onPointerDown={begin((g, _x, dy) => ({ ...g, h: g.h + dy }))} />
        <div className={`${edge} inset-y-2 left-0 w-1.5 cursor-ew-resize`} onPointerDown={begin((g, dx) => ({ ...g, x: g.x + dx, w: g.w - dx }))} />
        <div className={`${edge} inset-y-2 right-0 w-1.5 cursor-ew-resize`} onPointerDown={begin((g, dx) => ({ ...g, w: g.w + dx }))} />
        <div className={`${edge} bottom-0 right-0 size-3.5 cursor-nwse-resize`} onPointerDown={begin((g, dx, dy) => ({ ...g, w: g.w + dx, h: g.h + dy }))} />
        <div className={`${edge} left-0 top-0 size-3.5 cursor-nwse-resize`} onPointerDown={begin((g, dx, dy) => ({ ...g, x: g.x + dx, y: g.y + dy, w: g.w - dx, h: g.h - dy }))} />
        <div className={`${edge} right-0 top-0 size-3.5 cursor-nesw-resize`} onPointerDown={begin((g, dx, dy) => ({ ...g, y: g.y + dy, w: g.w + dx, h: g.h - dy }))} />
        <div className={`${edge} bottom-0 left-0 size-3.5 cursor-nesw-resize`} onPointerDown={begin((g, dx, dy) => ({ ...g, x: g.x + dx, w: g.w - dx, h: g.h + dy }))} />
      </>}
    </div>
  );
}
