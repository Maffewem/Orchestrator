import { useEffect, useRef, useState } from "react";
import { ArrowLeft, ArrowRight, Database, FolderOpen, HardDrive, Lock, Plus, Trash2 } from "lucide-react";
import { Button, Field, Modal, inputClass } from "./ui";
import { cx } from "../lib";
import { useCan } from "./auth";
import { api, type EncryptedMount } from "../api";

/** A parsed volume line: `source:/path[:ro]`. */
export interface VolumeSpec {
  source: string;
  path: string;
  readOnly: boolean;
}

const NAMED = /^[A-Za-z0-9][A-Za-z0-9_.-]*$/;

export function parseVolume(line: string): VolumeSpec {
  const parts = line.split(":");
  const readOnly = parts[parts.length - 1] === "ro" && parts.length > 2;
  if (readOnly) parts.pop();
  return { source: parts[0] ?? "", path: parts.slice(1).join(":"), readOnly };
}

export const isNamedVolume = (line: string) => NAMED.test(parseVolume(line).source);

export function formatVolume(v: VolumeSpec): string {
  return `${v.source}:${v.path}${v.readOnly ? ":ro" : ""}`;
}

const PRESETS = [
  { label: "App data", path: "/data", hint: "Files the app writes" },
  { label: "PostgreSQL 18+", path: "/var/lib/postgresql", hint: "postgres:18 and newer images" },
  { label: "PostgreSQL 17 and older", path: "/var/lib/postgresql/data", hint: "postgres:17 and older images" },
  { label: "MySQL / MariaDB", path: "/var/lib/mysql", hint: "MySQL data" },
  { label: "Uploads", path: "/app/uploads", hint: "User uploads" },
  { label: "Config", path: "/config", hint: "Settings files" },
];

/** Friendly step-by-step creation of one volume. Named volumes are the portable choice: they are what "Copy volumes and data" and backups move between devices. */
/** The encrypted disk a volume line lives on, if any. */
export function encryptedDisk(line: string, disks: EncryptedMount[] = []) {
  const { source } = parseVolume(line);
  return disks.find((e) => source === e.mountpoint || source.startsWith(`${e.mountpoint}/`));
}

/** The encrypted disks a worker's volumes live on where it runs now (src). */
export function encryptedNeeds(volumes: string[] = [], src: EncryptedMount[] = []) {
  return [...new Set(volumes.map((v) => encryptedDisk(v, src)?.mountpoint).filter((m): m is string => !!m))];
}

/** The ones dst has no unlocked encrypted disk for, so the worker can't move there. */
export function missingEncrypted(needs: string[], dst: EncryptedMount[] = []) {
  return needs.filter((mp) => !dst.some((e) => e.mountpoint === mp && e.unlocked));
}

export default function VolumeWizard({ workerName, image, existing, encrypted = [], onAdd, onClose }: { workerName: string; encrypted?: EncryptedMount[]; /** The ready-made image being deployed, when there is one. */ image?: string; existing: string[]; onAdd: (line: string) => void; onClose: () => void }) {
  const isAdmin = useCan("admin");
  const [step, setStep] = useState(0);
  const [kind, setKind] = useState<"named" | "folder">("named");
  const [name, setName] = useState(() => {
    const base = `${(workerName || "app").toLowerCase().replace(/[^a-z0-9_.-]+/g, "-").replace(/^-+/, "") || "app"}-data`;
    const used = new Set(existing.map((e) => parseVolume(e).source));
    let n = base;
    for (let i = 2; used.has(n); i++) n = `${base}-${i}`;
    return n;
  });
  const [folder, setFolder] = useState("");
  const [path, setPath] = useState("/data");
  const [readOnly, setReadOnly] = useState(false);
  const [declared, setDeclared] = useState<{ volumes: string[]; error?: string } | null>(null);
  const [examples, setExamples] = useState(false);
  const pathTouched = useRef(false);
  const choosePath = (p: string) => {
    pathTouched.current = true;
    setPath(p);
  };
  const attached = existing.map((e) => parseVolume(e).path);

  useEffect(() => {
    if (!image) return;
    let live = true;
    api.imageVolumes(image).then(
      (r) => {
        if (!live) return;
        setDeclared(r);
        // Preselect the image's own path unless the person has already chosen one.
        const first = r.volumes.find((v) => !attached.includes(v));
        if (first && !pathTouched.current) setPath(first);
      },
      (e: Error) => live && setDeclared({ volumes: [], error: e.message }),
    );
    return () => {
      live = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [image]);
  const found = declared?.volumes ?? [];
  const showExamples = !image || examples || (declared !== null && found.length === 0);

  const source = kind === "named" ? name.trim() : folder.trim();
  const problem =
    step === 1
      ? kind === "named"
        ? !NAMED.test(source)
          ? "Use letters, numbers, dots, dashes and underscores, starting with a letter or number."
          : existing.some((e) => parseVolume(e).source === source)
            ? "A volume with this name is already attached to this worker."
            : ""
        : !source.startsWith("/")
          ? "Enter the full folder path on the device, starting with /."
          : ""
      : step === 2 && !path.trim().startsWith("/")
        ? "The location inside the container must start with /."
        : step === 2 && attached.includes(path.trim())
          ? "Another volume already keeps this folder."
          : "";
  const line = formatVolume({ source, path: path.trim(), readOnly });
  const steps = ["Type", "Name", "Location", "Review"];

  return (
    <Modal title="Add a persistent volume" onClose={onClose}>
      <ol className="mb-5 flex items-center gap-2 text-xs">
        {steps.map((s, i) => (
          <li key={s} className={cx("flex items-center gap-1.5", i === step ? "font-semibold text-neutral-900" : i < step ? "text-neutral-600" : "text-neutral-400")}>
            <span className={cx("grid size-5 place-items-center rounded-full border text-[11px]", i <= step ? "border-primary bg-primary text-white" : "border-neutral-300")}>{i + 1}</span>
            <span className="hidden sm:inline">{s}</span>
          </li>
        ))}
      </ol>

      {step === 0 && (
        <div className="space-y-3">
          <p className="text-sm text-neutral-600">Containers lose their files when they are recreated. A volume keeps the data you choose across redeploys.</p>
          <button type="button" onClick={() => setKind("named")} className={cx("flex w-full items-start gap-3 rounded-lg border p-3 text-left", kind === "named" ? "border-primary bg-primary/5" : "border-neutral-200 hover:bg-neutral-50")}>
            <Database className="mt-0.5 size-5 shrink-0 text-primary" />
            <span>
              <span className="block text-sm font-medium">Managed volume <span className="ml-1 rounded bg-emerald-100 px-1.5 py-0.5 text-[11px] font-medium text-emerald-800">Recommended</span></span>
              <span className="mt-0.5 block text-xs text-neutral-500">Stored by Docker and tied to a name, not to a device path. This is the kind that can be backed up, copied when you move the worker to another device or cluster node, and restored elsewhere.</span>
            </span>
          </button>
          <button type="button" disabled={!isAdmin} onClick={() => setKind("folder")} className={cx("flex w-full items-start gap-3 rounded-lg border p-3 text-left disabled:cursor-not-allowed disabled:opacity-50", kind === "folder" ? "border-primary bg-primary/5" : "border-neutral-200 hover:bg-neutral-50")}>
            <FolderOpen className="mt-0.5 size-5 shrink-0 text-neutral-500" />
            <span>
              <span className="block text-sm font-medium">Folder on the device</span>
              <span className="mt-0.5 block text-xs text-neutral-500">Mounts an existing path such as a USB drive or NAS mount. It stays on that device and is not copied when the worker moves. {isAdmin ? "" : "Administrators only."}</span>
            </span>
          </button>
        </div>
      )}

      {step === 1 && (
        <div className="space-y-4">
          {kind === "named" ? (
            <Field label="Volume name" hint="Pick a name you will recognise. If a volume with this name already exists on the device it is reused with its data, which is how a moved worker finds its files again.">
              <input className={inputClass} value={name} onChange={(e) => setName(e.target.value)} autoFocus />
            </Field>
          ) : (
            <>
            {encrypted.map((e) => (
              <button key={e.uuid} type="button" onClick={() => setFolder(`${e.mountpoint}/${name}`)} className="flex w-full items-center gap-2 rounded-lg border border-neutral-200 p-3 text-left text-sm hover:bg-neutral-50">
                <Lock className="size-4 shrink-0 text-ok" />
                <span className="min-w-0">Use encrypted disk <span className="font-mono break-all">{e.mountpoint}</span></span>
              </button>
            ))}
            <Field label="Folder on the device" hint="Full path, for example /mnt/usb/photos. The device must already have it.">
              <input className={cx(inputClass, "font-mono")} value={folder} onChange={(e) => setFolder(e.target.value)} placeholder="/mnt/usb/data" autoFocus />
            </Field>
            </>
          )}
          {problem && <p className="text-sm text-bad">{problem}</p>}
        </div>
      )}

      {step === 2 && (
        <div className="space-y-4">
          <Field label="Where the app reads and writes it" hint="The path inside the container. Pick a common one or type your own.">
            <input className={cx(inputClass, "font-mono")} value={path} onChange={(e) => choosePath(e.target.value)} autoFocus />
          </Field>
          {image && declared === null && <p className="text-xs text-neutral-500">Checking where <span className="font-mono break-all">{image}</span> keeps its data…</p>}
          {found.length > 0 && (
            <div className="rounded-lg border border-primary/40 bg-primary/5 p-3">
              <p className="text-xs font-medium">Declared by <span className="font-mono break-all">{image}</span></p>
              {found.map((v) => (
                <button key={v} type="button" aria-pressed={path === v} onClick={() => choosePath(v)} className="mt-1.5 flex w-full flex-wrap items-center gap-2 text-left text-sm">
                  <span className={cx("size-3 shrink-0 rounded-full border", path === v ? "border-4 border-primary" : "border-neutral-400")} />
                  <span className="min-w-0 font-mono break-all">{v}</span>
                  {attached.includes(v) && <span className="rounded bg-neutral-100 px-1.5 py-0.5 text-[11px] text-neutral-600">Already added</span>}
                </button>
              ))}
              <p className="mt-2 text-xs text-neutral-500">The image says it keeps data here. It may write elsewhere too, so check its documentation.</p>
            </div>
          )}
          {image && declared && found.length === 0 && (
            <p className="text-xs text-neutral-500">
              {declared.error ? <>Could not check <span className="font-mono break-all">{image}</span>: {declared.error}.</> : <><span className="font-mono break-all">{image}</span> does not say where it keeps data.</>} Check its documentation, or pick an example.
            </p>
          )}
          {found.length > 0 && (
            <button type="button" className="text-xs text-neutral-500 underline" onClick={() => setExamples(!examples)}>{examples ? "Hide common examples" : "Show common examples"}</button>
          )}
          {showExamples && <div className="flex flex-wrap gap-2">
            {PRESETS.map((p) => (
              <button key={p.path} type="button" title={p.hint} onClick={() => choosePath(p.path)} className={cx("rounded-full border px-2.5 py-1 text-xs", path === p.path ? "border-primary bg-primary/5" : "border-neutral-300 hover:bg-neutral-100")}>
                {p.label} <span className="font-mono text-neutral-500">{p.path}</span>
              </button>
            ))}
          </div>}
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={readOnly} onChange={(e) => setReadOnly(e.target.checked)} />
            Read-only (the app can read but not change it)
          </label>
          {problem && <p className="text-sm text-bad">{problem}</p>}
        </div>
      )}

      {step === 3 && (
        <div className="space-y-4">
          <div className="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-sm">
            <p className="flex items-center gap-2 font-medium"><HardDrive className="size-4" /> {kind === "named" ? "Managed volume" : "Device folder"}</p>
            <p className="mt-2 font-mono text-xs break-all">{line}</p>
          </div>
          {kind === "named" ? (
            <ul className="list-disc space-y-1.5 pl-5 text-sm text-neutral-600">
              <li><b>Moving to another device or node:</b> use Move on the worker and tick “Copy volumes and data”. The volume is recreated on the destination under the same name.</li>
              <li><b>Another cluster:</b> take a backup from the Backups page and restore it on a worker there that uses the same volume name.</li>
              <li><b>Deleting the worker</b> keeps the volume unless you choose to delete it too.</li>
            </ul>
          ) : (
            <p className="text-sm text-amber-800">This folder stays on one device. To move the worker, copy the files yourself or switch to a managed volume.</p>
          )}
          <p className="text-xs text-neutral-500">The volume is attached when the project is next deployed.</p>
        </div>
      )}

      <div className="mt-6 flex justify-between">
        <Button type="button" variant="ghost" icon={<ArrowLeft className="size-4" />} onClick={() => (step === 0 ? onClose() : setStep(step - 1))}>{step === 0 ? "Cancel" : "Back"}</Button>
        {step < 3 ? (
          <Button type="button" variant="primary" disabled={!!problem || (step === 1 && !source)} onClick={() => setStep(step + 1)}>Next <ArrowRight className="size-4" /></Button>
        ) : (
          <Button type="button" variant="primary" icon={<Plus className="size-4" />} onClick={() => { onAdd(line); onClose(); }}>Add volume</Button>
        )}
      </div>
    </Modal>
  );
}

/** Compact list of the volumes already attached, with a button to open the wizard. */
export function VolumeList({ lines, encrypted, onRemove, onAdd }: { lines: string[]; encrypted?: EncryptedMount[]; onRemove: (i: number) => void; onAdd: () => void }) {
  return (
    <div className="space-y-2">
      {lines.length === 0 && <p className="text-sm text-neutral-500">No persistent volumes. Files written inside the container are lost when it is recreated.</p>}
      {lines.map((l, i) => {
        const v = parseVolume(l);
        const named = isNamedVolume(l);
        return (
          <div key={i} className="flex items-center gap-3 rounded-lg border border-neutral-200 px-3 py-2">
            {named ? <Database className="size-4 shrink-0 text-primary" /> : <FolderOpen className="size-4 shrink-0 text-neutral-500" />}
            <div className="min-w-0 flex-1">
              <p className="truncate font-mono text-xs">{v.source} <span className="text-neutral-400">→</span> {v.path}{v.readOnly ? " (read-only)" : ""}</p>
              <p className="flex flex-wrap items-center gap-x-1.5 text-[11px] text-neutral-500">
                {encryptedDisk(l, encrypted) && <span className="inline-flex items-center gap-1 font-medium text-ok"><Lock className="size-3" />Encrypted</span>}
                {named ? "Managed volume: can move with the worker" : encryptedDisk(l, encrypted) ? "Moves only to a matching encrypted disk" : "Device folder: stays on this device"}
              </p>
            </div>
            <button type="button" aria-label={`Remove ${v.source}`} onClick={() => onRemove(i)} className="rounded p-1.5 text-neutral-500 hover:bg-neutral-100"><Trash2 className="size-4" /></button>
          </div>
        );
      })}
      <Button type="button" icon={<Plus className="size-4" />} onClick={onAdd}>Add volume</Button>
    </div>
  );
}
