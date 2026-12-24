import { useState } from "react";
import { CircleCheck, Clock, Loader2, RotateCcw, Server, TriangleAlert, Undo2, UserRoundX } from "lucide-react";
import { api, type Backup, type RestoreRun } from "../api";
import { ago, bytes, usePoll } from "../lib";
import { useCan } from "./auth";
import { Choice, StepBar } from "./Choice";
import { confirmDialog, notify } from "./dialogs";
import { Button, Card, ErrorNote, Modal, WarnNote } from "./ui";

/** "Today at 03:00", "Yesterday at 03:00" or "Fri 18 Dec at 03:00", in the reader's own time zone. */
export function moment(iso: string, now = new Date()): string {
  const d = new Date(iso);
  const time = d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  const day = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const days = Math.round((day(now) - day(d)) / 86400000);
  const date = days === 0 ? "Today" : days === 1 ? "Yesterday" : d.toLocaleDateString(undefined, { weekday: "short", day: "numeric", month: "short", ...(d.getFullYear() === now.getFullYear() ? {} : { year: "numeric" }) });
  return `${date} at ${time}`;
}

const lower = (s: string) => s.replace(/^(Today|Yesterday)/, (m) => m.toLowerCase());
const kind = (b: Backup) => (b.source === "scheduled" ? "Automatic" : b.source === "before-restore" ? "Copy made before a restore" : b.source === "before-move" ? "Copy made before a move" : "Made by hand");

/** Restores a worker's data: choose a time, see what changes, and keep a copy of the current data first. */
export default function RestoreDialog({ backups, initial, onClose, onStarted }: { /** Finished backups of one worker, newest first. */ backups: Backup[]; /** Selected at first. */ initial?: string; onClose: () => void; onStarted: () => void }) {
  const [step, setStep] = useState(backups.length > 1 ? 0 : 1);
  const [id, setId] = useState(initial ?? backups[0]?.id ?? "");
  const [safety, setSafety] = useState(true);
  const [showAll, setShowAll] = useState(() => backups.findIndex((x) => x.id === initial) >= 6);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const b = backups.find((x) => x.id === id);
  const name = backups[0]?.container_name ?? "this worker";

  async function start() {
    setBusy(true);
    setError(null);
    try {
      if (safety) await api.safeRestore(id);
      else await api.restoreBackup(id);
      onStarted();
      onClose();
      if (!safety) notify(`Restoring ${name}. The Activity page says when it is done.`, "success");
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  }

  return (
    <Modal title={`Restore ${name}`} onClose={onClose}>
      <div className="space-y-5">
        <StepBar names={["Choose a time", "What will change"]} at={step} onGo={setStep} />
        {step === 0 && (
          <>
            <div>
              <h3 className="font-semibold">Go back to when?</h3>
              <p className="mt-0.5 text-sm text-neutral-500">Pick a time {name} was working.</p>
            </div>
            <div role="radiogroup" aria-label="Backups" className="max-h-[50vh] space-y-2 overflow-y-auto p-px">
              {(showAll ? backups : backups.slice(0, 6)).map((x) => (
                <Choice key={x.id} on={x.id === id} onPick={() => setId(x.id)} icon={<Clock className="size-5" />} title={moment(x.created_at)} sub={`${kind(x)} · ${bytes(x.size)}`} />
              ))}
              {!showAll && backups.length > 6 && <Button variant="ghost" onClick={() => setShowAll(true)}>Show {backups.length - 6} older</Button>}
            </div>
          </>
        )}
        {step === 1 && b && (
          <>
            <div>
              <h3 className="font-semibold">What will change</h3>
              <p className="mt-0.5 text-sm text-neutral-500">{name} on {b.device_name} goes back to {lower(moment(b.created_at))}.</p>
            </div>
            <ul className="divide-y divide-neutral-200 rounded-xl border border-neutral-200 text-sm">
              <Point icon={<RotateCcw className="size-4" />} title="Files in the backup are put back" text="Changes made to them since then are replaced. Files created since then stay." />
              <Point icon={<UserRoundX className="size-4" />} title="It goes offline for a short while" text="Usually a minute or two, longer with a lot of data. Anyone using it is disconnected." />
              <Point icon={<CircleCheck className="size-4" />} title="Its version and settings stay the same" text="Only data is restored. To go back to an older version, use Roll back on one of its deployments." />
              <Point icon={<Server className="size-4" />} title="Other workers aren't touched" text={`Only ${name} on ${b.device_name}.`} />
            </ul>
            <label className="flex cursor-pointer items-start gap-3 rounded-xl border border-neutral-200 p-4 text-sm">
              <input type="checkbox" className="mt-1" checked={safety} onChange={(e) => setSafety(e.target.checked)} />
              <span><span className="font-medium">Save a copy of how it is now</span><span className="block text-neutral-500">Lets you undo this. If the server doesn't have room for the copy, nothing is changed.</span></span>
            </label>
            {!safety && <WarnNote>Without a copy, the data as it is now is lost for good.</WarnNote>}
          </>
        )}
        {error && <ErrorNote>{error}</ErrorNote>}
        <div className="flex justify-between gap-2">
          {step ? <Button onClick={() => setStep(0)}>Back</Button> : <Button onClick={onClose}>Cancel</Button>}
          {step === 0 ? <Button variant="primary" disabled={!b} onClick={() => setStep(1)}>Continue</Button> : <Button variant={safety ? "primary" : "danger"} loading={busy} disabled={!b} onClick={start}>{safety ? "Save a copy and restore" : "Restore without a copy"}</Button>}
        </div>
      </div>
    </Modal>
  );
}

function Point({ icon, title, text }: { icon: React.ReactNode; title: string; text: string }) {
  return (
    <li className="flex gap-3 px-4 py-3">
      <span className="mt-0.5 shrink-0 text-neutral-500">{icon}</span>
      <span><span className="block font-medium">{title}</span><span className="block text-neutral-500">{text}</span></span>
    </li>
  );
}

const WEEK = 7 * 86400000;

/** Restores under way or recently finished, with Undo. The server drives them, so this survives a reload. */
export function RestoreRuns({ deviceId, container, version }: { deviceId?: string; container?: string; /** Changes when a restore was just started, to look again at once. */ version?: number }) {
  const can = useCan("operator");
  const [fast, setFast] = useState(false);
  const runs = usePoll(async () => {
    const r = await api.restores();
    setFast(r.some((x) => x.status === "copying" || x.status === "restoring"));
    return r;
  }, fast ? 2000 : 15000, [version]);
  const [busy, setBusy] = useState(false);
  const list = (runs.data ?? []).filter((r) => (!container || (r.container_name === container && r.device_id === deviceId)) && Date.now() - Date.parse(r.updated_at) < WEEK).sort((a, b) => b.updated_at.localeCompare(a.updated_at));
  if (!list.length) return null;

  const undo = async (r: RestoreRun) => {
    if (!(await confirmDialog({ title: `Undo the restore of ${r.container_name}?`, message: "It goes offline briefly, and its files go back to how they were just before the restore. Changes made since then are replaced. A file that only the older backup had stays in place.", confirmLabel: "Undo the restore" }))) return;
    setBusy(true);
    try {
      await api.safeRestore(r.safety_id);
      setFast(true);
      runs.reload();
    } catch (e) {
      notify(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="mb-6 divide-y divide-neutral-200">
      {list.map((r) => {
        const active = r.status === "copying" || r.status === "restoring";
        const title =
          r.status === "failed" ? `${r.undo ? "Undoing the restore" : "Restoring"} ${r.undo ? `of ${r.container_name}` : r.container_name} didn't finish`
          : active ? (r.undo ? `Undoing the restore of ${r.container_name}` : `Restoring ${r.container_name}`)
          : r.undo ? `The restore of ${r.container_name} was undone` : `${r.container_name} was restored`;
        const text =
          r.status === "copying" ? "Step 1 of 2: saving a copy of how it is now. It is still running."
          : r.status === "restoring" ? "Step 2 of 2: putting the files back. It is offline until this finishes. You can leave this page."
          : r.status === "failed" ? r.error
          : r.undo ? `Its files are back to how they were ${lower(moment(r.backup_taken))}.` : `It has its data from ${lower(moment(r.backup_taken))}. Restored ${ago(r.updated_at)}.`;
        return (
          <div key={r.device_id + r.container_name} className="flex flex-col gap-3 p-4 text-sm sm:flex-row sm:items-center" role={active ? "status" : undefined}>
            <span className="flex min-w-0 flex-1 items-start gap-3">
              {active ? <Loader2 className="mt-0.5 size-5 shrink-0 animate-spin text-primary" /> : r.status === "failed" ? <TriangleAlert className="mt-0.5 size-5 shrink-0 text-bad" /> : <CircleCheck className="mt-0.5 size-5 shrink-0 text-ok" />}
              <span className="min-w-0"><span className="block font-medium">{title}</span><span className="block break-words text-neutral-600">{text}</span></span>
            </span>
            {can && r.can_undo && <Button loading={busy} icon={<Undo2 className="size-4" />} onClick={() => undo(r)}>{r.undo ? "Restore it again" : "Undo this restore"}</Button>}
          </div>
        );
      })}
    </Card>
  );
}
