import { useEffect, useRef, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { webPortFor, formatPortRows, parsePortRows, portProblem, suggestHostPort, type PortNames, type PortRow, type PortUsers } from "../ports";
import { Button, WarnNote, inputClass } from "./ui";
import { cx } from "../lib";

/** One named row per port, checked against what already runs on the device. `lines` stays the stored value. */
export default function PortRows({ lines, names, web, used, device, onChange, onProblem }: { lines: string[]; names: PortNames; /** Host port of the main web page. */ web: string; used: PortUsers; device: string; onChange: (lines: string[], names: PortNames, web: string) => void; /** What is unfinished, because unfinished rows are not stored. */ onProblem?: (problem: string) => void }) {
  // Rows are local so half-typed ones survive; only complete rows reach the stored value.
  const [rows, setRows] = useState<PortRow[]>(() => parsePortRows(lines, names));
  const sent = useRef(lines.join("\n"));
  useEffect(() => {
    const now = lines.join("\n");
    if (now === sent.current) return;
    sent.current = now;
    setRows(parsePortRows(lines, names));
  }, [lines, names]);

  const unfinished = rows.some((r) => !r.raw && portProblem([r], 0, new Map())) ? "Fill in or remove the unfinished port." : "";
  useEffect(() => {
    onProblem?.(unfinished);
    return () => onProblem?.("");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [unfinished]);

  const webRow = rows.find((r) => r.host && r.host === web) ?? rows.find((r) => !r.raw && r.proto === "tcp");
  const update = (next: PortRow[], nextWeb = webRow) => {
    setRows(next);
    const out = formatPortRows(next);
    sent.current = out.ports.join("\n");
    const tcp = next.filter((r) => !r.raw && r.proto === "tcp");
    const pick = tcp.find((r) => r === nextWeb) ?? tcp[0];
    onChange(out.ports, out.names, webPortFor(next, pick));
  };
  const edit = (i: number, patch: Partial<PortRow>) => {
    const changed = { ...rows[i], ...patch };
    update(rows.map((r, j) => (j === i ? changed : r)), rows[i] === webRow ? changed : webRow);
  };
  const tcpCount = rows.filter((r) => !r.raw && r.proto === "tcp").length;

  return (
    <div className="space-y-3">
      {rows.map((r, i) => {
        const problem = portProblem(rows, i, used);
        const taken = problem?.includes(" is used by ") || problem?.includes("list twice");
        if (r.raw)
          return (
            <div key={i} className="flex items-center justify-between gap-3 rounded-xl border border-neutral-200 bg-white p-3.5 text-sm">
              <span className="min-w-0"><code className="break-all">{r.raw}</code><span className="mt-0.5 block text-xs text-neutral-500">Kept as it is. Edit it as text in All options.</span></span>
              <Remove onClick={() => update(rows.filter((_, j) => j !== i))} label={r.raw} />
            </div>
          );
        return (
          <div key={i} className={cx("rounded-xl border bg-white p-3.5", problem ? "border-amber-300" : "border-neutral-200")}>
            <div className="flex items-start gap-2">
              <label className="min-w-0 flex-1 text-xs font-medium text-neutral-600">What it's for
                <input className={cx(inputClass, "mt-1")} placeholder={i === 0 ? "Web page" : "For example admin page"} value={r.name} maxLength={40} onChange={(e) => edit(i, { name: e.target.value })} />
              </label>
              <div className="pt-5"><Remove onClick={() => update(rows.filter((_, j) => j !== i))} label={r.name || `port ${r.host}`} /></div>
            </div>
            <div className="mt-3 grid grid-cols-3 gap-2">
              <label className="text-xs font-medium text-neutral-600">On the device
                <input className={cx(inputClass, "mt-1")} inputMode="numeric" value={r.host} onChange={(e) => edit(i, { host: e.target.value.trim() })} />
              </label>
              <label className="text-xs font-medium text-neutral-600">In the app
                <input className={cx(inputClass, "mt-1")} inputMode="numeric" value={r.container} onChange={(e) => edit(i, { container: e.target.value.trim() })} />
              </label>
              <label className="text-xs font-medium text-neutral-600">Type
                <select className={cx(inputClass, "mt-1")} value={r.proto} onChange={(e) => edit(i, { proto: e.target.value as PortRow["proto"] })}>
                  <option value="tcp">TCP</option>
                  <option value="udp">UDP</option>
                  <option value="both">Both</option>
                </select>
              </label>
            </div>
            {tcpCount > 1 && r.proto === "tcp" && (
              <label className="mt-3 flex items-center gap-2 text-sm"><input type="radio" name="web-port" checked={r === webRow} onChange={() => update(rows, r)} /> Main web page, used for its web address</label>
            )}
            {problem ? (
              <div className="mt-3"><WarnNote>{problem} {taken && Number(r.host) > 0 && <button type="button" className="font-medium underline" onClick={() => edit(i, { host: String(suggestHostPort(Number(r.host) + 1, used, rows)) })}>Use {suggestHostPort(Number(r.host) + 1, used, rows)}</button>}</WarnNote></div>
            ) : r.host && r.container ? (
              <p className="mt-2 text-xs text-ok">Nothing Orchestrator can see on {device || "the device"} uses port {r.host}.</p>
            ) : null}
          </div>
        );
      })}
      {rows.length === 0 && <p className="rounded-xl border border-dashed border-neutral-300 p-4 text-sm text-neutral-500">No ports. That's right for an app that only works in the background. Add one if people or other devices connect to it.</p>}
      <Button type="button" icon={<Plus className="size-4" />} onClick={() => update([...rows, { name: rows.length ? "" : "Web page", host: "", container: "", proto: "tcp" }])}>Add a port</Button>
    </div>
  );
}

function Remove({ onClick, label }: { onClick: () => void; label: string }) {
  return <button type="button" onClick={onClick} aria-label={`Remove ${label}`} className="rounded p-2.5 text-neutral-500 hover:bg-neutral-100 hover:text-bad"><Trash2 className="size-4" /></button>;
}
