import { Fragment, useEffect, useMemo, useRef, useState } from "react";
import { ChevronDown, ChevronRight, Pause, Play } from "lucide-react";
import { Link } from "react-router";
import { api, type Device, type TunnelLogEntry } from "../api";
import { Badge, Button, Card, inputClass } from "./ui";

const MAX_ROWS = 1000;
const levels = ["", "debug", "info", "warn", "error"];
const events = ["", "http", "tcp", "udp", "cloudflared"];

const tone = (l: string) => (l === "error" || l === "fatal" ? "bad" : l === "warn" ? "warn" : "neutral");

function fmtTime(t: string) {
  const d = new Date(t);
  return isNaN(d.getTime()) ? t : d.toISOString().replace("T", " ").replace("Z", "") + " GMT";
}

/**
 * Cloudflare's own request log for the device's tunnel (the feed behind `cloudflared tail`). The
 * server holds the stream; this page only polls the server, so no Cloudflare token reaches the browser.
 */
export default function TunnelLogs({ d }: { d: Device }) {
  const [rows, setRows] = useState<TunnelLogEntry[]>([]);
  const [status, setStatus] = useState<"connecting" | "streaming" | "error">("connecting");
  const [error, setError] = useState<string | null>(null);
  const [hint, setHint] = useState<string | undefined>();
  const [level, setLevel] = useState("");
  const [event, setEvent] = useState("");
  const [host, setHost] = useState("");
  const [paused, setPaused] = useState(false);
  const [open, setOpen] = useState<Set<number>>(new Set());
  const held = useRef<TunnelLogEntry[]>([]);
  const pausedRef = useRef(false);
  pausedRef.current = paused;

  // Filters apply on the server, so changing one restarts the feed from the buffered history.
  useEffect(() => {
    let stop = false;
    let after = 0;
    let fails = 0;
    setRows([]);
    held.current = [];
    (async () => {
      while (!stop) {
        try {
          const p = await api.tunnelLogs(d.id, { after, level, event, host });
          if (stop) return;
          fails = 0;
          if (p.next < after) {
            after = 0; // the server restarted; start again
            setRows([]);
            continue;
          }
          after = p.next;
          setStatus(p.status);
          setError(p.error ?? null);
          setHint(p.hint);
          if (p.entries.length) {
            if (pausedRef.current) held.current.push(...p.entries);
            else setRows((r) => [...r, ...p.entries].slice(-MAX_ROWS));
          }
          if (p.status === "error") await new Promise((r) => setTimeout(r, 5000));
          else if (!p.entries.length) await new Promise((r) => setTimeout(r, 1000));
        } catch (e) {
          if (stop) return;
          setStatus("error");
          setError(e instanceof Error ? e.message : String(e));
          if (++fails > 5) return;
          await new Promise((r) => setTimeout(r, 3000));
        }
      }
    })();
    return () => {
      stop = true;
    };
  }, [d.id, level, event, host]);

  const resume = () => {
    setPaused(false);
    if (held.current.length) {
      const h = held.current;
      held.current = [];
      setRows((r) => [...r, ...h].slice(-MAX_ROWS));
    }
  };
  const shown = useMemo(() => [...rows].reverse(), [rows]);
  const toggle = (seq: number) => setOpen((o) => { const n = new Set(o); n.has(seq) ? n.delete(seq) : n.add(seq); return n; });

  return (
    <Card>
      <div className="flex flex-wrap items-center gap-3 border-b border-neutral-200 p-3 text-sm dark:border-neutral-800">
        <span className="inline-flex items-center gap-1.5">
          <span className={`size-2 rounded-full ${status === "streaming" ? "bg-emerald-500" : status === "error" ? "bg-red-500" : "bg-amber-400"}`} />
          {status === "streaming" ? "Live" : status === "error" ? "Not streaming" : "Connecting"}
        </span>
        <Button size="sm" variant="ghost" icon={paused ? <Play className="size-3.5" /> : <Pause className="size-3.5" />} onClick={() => (paused ? resume() : setPaused(true))}>
          {paused ? `Resume${held.current.length ? ` (${held.current.length} new)` : ""}` : "Pause"}
        </Button>
        <select className={inputClass + " !w-auto"} value={level} onChange={(e) => setLevel(e.target.value)} aria-label="Level">
          {levels.map((l) => <option key={l} value={l}>{l ? `Level: ${l}+` : "All levels"}</option>)}
        </select>
        <select className={inputClass + " !w-auto"} value={event} onChange={(e) => setEvent(e.target.value)} aria-label="Event">
          {events.map((l) => <option key={l} value={l}>{l ? `Event: ${l}` : "All events"}</option>)}
        </select>
        <input className={inputClass + " !w-48"} placeholder="Filter hostname" value={host} onChange={(e) => setHost(e.target.value)} />
      </div>
      {status === "error" && (
        <div className="space-y-1 border-b border-neutral-200 p-3 text-sm text-amber-700 dark:border-neutral-800 dark:text-amber-400">
          <p>Couldn't read Cloudflare's tunnel log: {error}</p>
          {hint === "token" && <p>Check that the Cloudflare API token in Settings has Account &gt; Cloudflare Tunnel &gt; Edit.</p>}
          <p>
            The connector's own output is still available under <Link className="underline" to={`/devices/${d.id}/containers`}>Containers</Link> (Logs on <code>orchestrator-tunnel</code>).
          </p>
        </div>
      )}
      <div className="overflow-x-auto">
        <table className="w-full text-left text-sm">
          <thead className="text-xs text-neutral-500">
            <tr>
              <th className="w-8" />
              <th className="px-3 py-2 font-medium">Time</th>
              <th className="px-3 py-2 font-medium">Level</th>
              <th className="px-3 py-2 font-medium">Hostname</th>
              <th className="px-3 py-2 font-medium">Event</th>
              <th className="px-3 py-2 font-medium">Message</th>
            </tr>
          </thead>
          <tbody>
            {shown.map((e) => (
              <Fragment key={e.seq}>
                <tr className="cursor-pointer border-t border-neutral-100 hover:bg-neutral-50 dark:border-neutral-800 dark:hover:bg-neutral-900" onClick={() => toggle(e.seq)}>
                  <td className="pl-3">{open.has(e.seq) ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}</td>
                  <td className="whitespace-nowrap px-3 py-2 font-mono text-xs">{fmtTime(e.time)}</td>
                  <td className="px-3 py-2"><Badge tone={tone(e.level)}>{e.level}</Badge></td>
                  <td className="px-3 py-2 font-mono text-xs">{e.host ?? ""}</td>
                  <td className="px-3 py-2 uppercase">{e.event}</td>
                  <td className="break-all px-3 py-2">{e.message}</td>
                </tr>
                {open.has(e.seq) && (
                  <tr>
                    <td />
                    <td colSpan={5} className="px-3 pb-3">
                      <pre className="max-h-72 overflow-auto rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-xs dark:border-neutral-800 dark:bg-neutral-900">{JSON.stringify(e.raw, null, 2)}</pre>
                      <Button size="sm" variant="ghost" onClick={() => navigator.clipboard?.writeText(JSON.stringify(e.raw, null, 2))}>Copy</Button>
                    </td>
                  </tr>
                )}
              </Fragment>
            ))}
          </tbody>
        </table>
        {!shown.length && status !== "error" && (
          <p className="p-6 text-center text-sm text-neutral-500">
            {status === "streaming" ? "Waiting for requests through the tunnel. Entries appear here as they happen; history isn't kept." : "Connecting to Cloudflare..."}
          </p>
        )}
      </div>
    </Card>
  );
}
