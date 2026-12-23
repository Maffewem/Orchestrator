import { useState } from "react";
import { ChevronRight, Eye, Rocket, SlidersHorizontal } from "lucide-react";
import { api, type ApiKey, type KeyAccess, type KeyPermission, type Role } from "../api";
import { cx, usePoll } from "../lib";
import { Button, ChipInput, CodeBlock, ErrorNote, Field, Modal, inputClass } from "./ui";

const roleHelp: Record<Role, string> = {
  viewer: "Read-only.",
  operator: "Deploy, restart, back up, manage domains and projects.",
  admin: "Everything except managing keys, webhooks and accounts.",
};

export const permissions: { id: KeyPermission; label: string }[] = [
  { id: "view", label: "View" },
  { id: "logs", label: "Logs" },
  { id: "deploy", label: "Deploy and roll back" },
  { id: "control", label: "Start and stop" },
  { id: "backups", label: "Backups" },
  { id: "env", label: "Variables" },
  { id: "settings", label: "Project settings" },
];

/** Ready-made sets of permissions, so most keys need one choice instead of seven. */
const presets: { id: string; label: string; hint: string; perms: KeyPermission[] }[] = [
  { id: "view", label: "View only", hint: "Sees projects and their status. Variables show names only.", perms: ["view"] },
  { id: "deploy", label: "Deploy", hint: "Deploy, roll back, start, stop and read logs.", perms: ["view", "logs", "deploy", "control"] },
];

const samePerms = (a: KeyPermission[], b: KeyPermission[]) => a.length === b.length && a.every((p) => b.includes(p));

/** A limited key's permissions in a few words. */
export function whatFor(a: KeyAccess): string {
  const preset = presets.find((p) => samePerms(p.perms, a.permissions));
  return preset?.label ?? permissions.filter((p) => a.permissions.includes(p.id)).map((p) => p.label).join(", ");
}

const count = (n: number, one: string) => `${n} ${one}${n === 1 ? "" : "s"}`;

/** What a limited key covers, in a few words. */
export function where(a: KeyAccess): string {
  const parts = [a.projects?.length && count(a.projects.length, "project"), a.devices?.length && count(a.devices.length, "device")].filter(Boolean);
  return (parts.join(" on ") || "All projects and devices") + (a.addresses?.length ? `, from ${a.addresses.length === 1 ? a.addresses[0] : `${a.addresses.length} addresses`}` : "");
}

type Purpose = "deploy" | "view" | "other";

const purposes: { id: Purpose; icon: typeof Rocket; title: string; sub: string }[] = [
  { id: "deploy", icon: Rocket, title: "Deploy a project", sub: "For GitHub Actions or a script. Works on one project." },
  { id: "view", icon: Eye, title: "See what's running", sub: "For a status page or Home Assistant. Can't change anything." },
  { id: "other", icon: SlidersHorizontal, title: "Something else", sub: "Choose the permissions, projects, devices and addresses." },
];

/** What NewKey shows once a key exists: the secret, and the project it deploys when it is a key for one. */
export interface CreatedKey {
  token: string;
  deploys?: { id: string; name: string };
}

/**
 * Asks what a key is for and fills in the rest. Given a project, it goes straight to a key that
 * deploys it. "Something else" opens the form with every option.
 */
export function CreateKey({ project, onClose, onDone }: { project?: { id: string; name: string }; onClose: () => void; onDone: (k: CreatedKey) => void }) {
  const projects = usePoll(() => (project ? Promise.resolve([]) : api.projects()), 0, [project?.id]);
  const [purpose, setPurpose] = useState<Purpose | null>(project ? "deploy" : null);
  const [picked, setPicked] = useState(project?.id ?? "");
  const [days, setDays] = useState(90);
  const [changing, setChanging] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const target = project ?? projects.data?.find((p) => p.id === picked);

  if (purpose === "other") return <KeyForm onClose={onClose} onDone={(token) => token && onDone({ token })} />;
  if (!purpose)
    return (
      <Modal title="What is the key for?" onClose={onClose}>
        <div className="space-y-3">
          {purposes.map((p) => (
            <button key={p.id} type="button" onClick={() => setPurpose(p.id)} className="flex w-full items-center gap-4 rounded-xl border border-neutral-200 bg-white p-4 text-left transition-colors hover:border-primary hover:bg-blue-50/50">
              <p.icon className="size-5 shrink-0 text-neutral-600" />
              <span className="min-w-0 flex-1">
                <span className="block text-sm font-medium">{p.title}</span>
                <span className="mt-0.5 block text-xs text-neutral-500">{p.sub}</span>
              </span>
              <ChevronRight className="size-4 shrink-0 text-neutral-400" />
            </button>
          ))}
        </div>
      </Modal>
    );

  const deploy = purpose === "deploy";
  const name = deploy ? `Deploy ${target?.name ?? ""}`.trim() : "View only";
  return (
    <Modal title={deploy ? (project ? `Deploy key for ${project.name}` : "Deploy a project") : "See what's running"} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setError(null);
          const permissions = presets.find((p) => p.id === purpose)!.perms;
          try {
            const r = await api.createApiKey({ name: name.slice(0, 60), access: { permissions, projects: deploy ? [target!.id] : [] }, expiry_days: days });
            onDone({ token: r.token, deploys: deploy ? { id: target!.id, name: target!.name } : undefined });
          } catch (err) {
            setError(err instanceof Error ? err.message : String(err));
            setBusy(false);
          }
        }}
      >
        {deploy && !project && (
          <Field label="Project">
            <select className={inputClass} autoFocus value={picked} onChange={(e) => setPicked(e.target.value)}>
              <option value="">Choose a project…</option>
              {projects.data?.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
            </select>
          </Field>
        )}
        <p className="text-sm text-neutral-600">
          {deploy ? `Can deploy, roll back, start and stop ${target?.name ?? "it"}, and read its logs. Nothing else.` : "Can see every project and its status. Variables show names only."}
        </p>
        {changing ? (
          <Expiry value={days} onChange={setDays} />
        ) : (
          <p className="text-sm text-neutral-600">Expires in {days} days. <button type="button" className="underline" onClick={() => setChanging(true)}>Change</button></p>
        )}
        {error && <ErrorNote>{error}</ErrorNote>}
        <div className="flex justify-end gap-2">
          {project ? <Button type="button" onClick={onClose}>Cancel</Button> : <Button type="button" onClick={() => setPurpose(null)}>Back</Button>}
          <Button variant="primary" loading={busy} disabled={deploy && !target}>Create key</Button>
        </div>
      </form>
    </Modal>
  );
}

function Expiry({ value, onChange }: { value: number; onChange: (v: number) => void }) {
  return (
    <Field label="Expires">
      <select className={inputClass} value={value} onChange={(e) => onChange(Number(e.target.value))}>
        <option value={30}>In 30 days</option>
        <option value={90}>In 90 days</option>
        <option value={365}>In a year</option>
        <option value={0}>Never</option>
      </select>
    </Field>
  );
}

/** The one time a key is shown, with something ready to paste that uses it. */
export function NewKey({ made, onClose }: { made: CreatedKey; onClose: () => void }) {
  const [how, setHow] = useState<"command" | "github">("command");
  const base = window.location.origin;
  const url = made.deploys ? `${base}/api/projects/${made.deploys.id}/deployments` : `${base}/api/projects`;
  const call = (key: string) => `curl --fail ${made.deploys ? "-X POST " : ""}-H "Authorization: Bearer ${key}" \\\n  ${url}`;
  const step = `- name: Deploy ${made.deploys?.name}\n  run: |\n    ${call("${{ secrets.ORCHESTRATOR_KEY }}").replace("\n", "\n    ")}`;
  return (
    <Modal title="Your new API key" onClose={onClose}>
      <div className="space-y-4">
        <p className="text-sm text-neutral-600">Copy it now. It isn't shown again.</p>
        <CodeBlock code={made.token} />
        <div>
          <div className="mb-2 flex items-center justify-between gap-3">
            <p className="text-sm font-medium">Use it</p>
            {made.deploys && (
              <div className="inline-flex rounded-lg bg-neutral-100 p-0.5 text-sm" role="tablist">
                {([["command", "Command"], ["github", "GitHub Actions"]] as const).map(([id, label]) => (
                  <button key={id} type="button" role="tab" aria-selected={how === id} onClick={() => setHow(id)} className={cx("whitespace-nowrap rounded-md px-3 py-1 font-medium transition-colors", how === id ? "bg-white shadow-sm" : "text-neutral-500 hover:text-neutral-800")}>{label}</button>
                ))}
              </div>
            )}
          </div>
          <CodeBlock code={how === "github" ? step : call(made.token)} />
          {how === "github" && <p className="mt-1 text-xs text-neutral-500">Save the key in the repository as a secret called ORCHESTRATOR_KEY. GitHub has to be able to reach {base}.</p>}
        </div>
        <div className="flex justify-end"><Button variant="primary" onClick={onClose}>I've copied it</Button></div>
      </div>
    </Modal>
  );
}

/** A tick list that starts as "all" and becomes a list of picks. Ids that no longer exist stay visible so they can be removed. */
function Scope({ label, all, options, value, onChange }: { label: string; all: string; options?: { id: string; name: string }[]; value: string[] | null; onChange: (v: string[] | null) => void }) {
  const known = options ?? [];
  const rows = [...known, ...(options ? (value ?? []).filter((id) => !known.some((o) => o.id === id)).map((id) => ({ id, name: `${id} (deleted)` })) : [])];
  return (
    <Field as="div" label={label}>
      <select className={inputClass} aria-label={label} value={value ? "some" : "all"} onChange={(e) => onChange(e.target.value === "all" ? null : [])}>
        <option value="all">{all}</option>
        <option value="some">Only the ones I choose</option>
      </select>
      {value && (
        <div className="mt-2 max-h-40 space-y-1 overflow-y-auto rounded-lg border border-neutral-200 p-2">
          {!options ? <p className="px-1 text-sm text-neutral-500">Loading…</p> : rows.length === 0 ? <p className="px-1 text-sm text-neutral-500">None yet.</p> : rows.map((o) => (
            <label key={o.id} className="flex min-h-8 items-center gap-2 px-1 text-sm">
              <input type="checkbox" checked={value.includes(o.id)} onChange={(e) => onChange(e.target.checked ? [...value, o.id] : value.filter((x) => x !== o.id))} />
              <span className="min-w-0 truncate">{o.name}</span>
            </label>
          ))}
        </div>
      )}
    </Field>
  );
}

/** Creates a key, or changes what an existing one may do. onDone gets the new key's secret when there is one. */
export function KeyForm({ initial, onClose, onDone }: { initial?: ApiKey; onClose: () => void; onDone: (token?: string) => void }) {
  const projects = usePoll(api.projects, 0);
  const devices = usePoll(api.devices, 0);
  const had = initial?.access;
  const [name, setName] = useState(initial?.name ?? "");
  // A preset's id, "custom" for hand-picked permissions, or a whole role as "role:<name>".
  const [can, setCan] = useState(had ? (presets.find((p) => samePerms(p.perms, had.permissions))?.id ?? "custom") : initial ? `role:${initial.role}` : "view");
  const [perms, setPerms] = useState<KeyPermission[]>(had?.permissions ?? ["view"]);
  const [forProjects, setForProjects] = useState<string[] | null>(had?.projects?.length ? had.projects : null);
  const [forDevices, setForDevices] = useState<string[] | null>(had?.devices?.length ? had.devices : null);
  const [addresses, setAddresses] = useState<string[]>(had?.addresses ?? []);
  const [days, setDays] = useState(90);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const role = can.startsWith("role:") ? (can.slice(5) as Role) : null;
  const preset = presets.find((p) => p.id === can);
  const nothingPicked = !role && (forProjects?.length === 0 || forDevices?.length === 0);
  const hint = role ? `${roleHelp[role]} On every project and device.` : preset ? preset.hint : undefined;
  return (
    <Modal title={initial ? `Edit ${initial.name}` : "Create API key"} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setError(null);
          const what = role ? { role } : { access: { permissions: preset?.perms ?? perms, projects: forProjects ?? [], devices: forDevices ?? [], addresses } };
          try {
            if (initial) {
              await api.updateApiKey(initial.id, { name, ...what });
              onDone();
            } else onDone((await api.createApiKey({ name, ...what, expiry_days: days })).token);
          } catch (err) {
            setError(err instanceof Error ? err.message : String(err));
            setBusy(false);
          }
        }}
      >
        <Field label="Name">
          <input className={inputClass} autoFocus={!initial} placeholder="e.g. GitHub Actions" value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label="It can" hint={hint}>
          <select
            className={inputClass}
            value={can}
            onChange={(e) => {
              if (e.target.value === "custom" && preset) setPerms(preset.perms); // start from what was chosen
              setCan(e.target.value);
            }}
          >
            {presets.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
            <option value="custom">Choose permissions…</option>
            <optgroup label="Whole role, no limits">
              {(initial?.role === "viewer") && <option value="role:viewer">Viewer</option>}
              <option value="role:operator">Operator</option>
              <option value="role:admin">Admin</option>
            </optgroup>
          </select>
        </Field>
        {can === "custom" && (
          <div>
            <div className="grid grid-cols-2 gap-x-4 rounded-lg border border-neutral-200 p-2" role="group" aria-label="Permissions">
              {permissions.filter((p) => p.id !== "view").map((p) => (
                <label key={p.id} className="flex min-h-9 items-center gap-2 px-1 text-sm">
                  <input type="checkbox" checked={perms.includes(p.id)} onChange={(e) => setPerms((v) => (e.target.checked ? [...v, p.id] : v.filter((x) => x !== p.id)))} />
                  {p.label}
                </label>
              ))}
            </div>
            {(perms.includes("settings") || perms.includes("env")) && (
              <p className="mt-1 text-xs text-neutral-500">{perms.includes("env") ? "Variables include secret values." : "Changing what a project runs can expose its variables."}</p>
            )}
          </div>
        )}
        {!role && <Scope label="Projects" all="All projects" options={projects.data ?? undefined} value={forProjects} onChange={setForProjects} />}
        {!initial && (
          <Expiry value={days} onChange={setDays} />
        )}
        {!role && (
          <details open={!!(had?.devices?.length || had?.addresses?.length)}>
            <summary className="cursor-pointer select-none py-1 text-sm font-medium text-neutral-600">More limits</summary>
            <div className="mt-2 space-y-4">
              <Scope label="Devices" all="All devices" options={devices.data ?? undefined} value={forDevices} onChange={setForDevices} />
              <Field as="div" label="IP addresses" hint="Where the key works from. Press Enter after each one, such as 192.168.0.0/24.">
                <ChipInput value={addresses} onChange={setAddresses} placeholder="Anywhere" />
              </Field>
            </div>
          </details>
        )}
        {error && <ErrorNote>{error}</ErrorNote>}
        <div className="flex items-center justify-end gap-2">
          {nothingPicked && <p className="mr-auto text-sm text-neutral-500">Tick at least one {forProjects?.length === 0 ? "project" : "device"}.</p>}
          <Button type="button" onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={busy} disabled={!name.trim() || nothingPicked}>{initial ? "Save" : "Create key"}</Button>
        </div>
      </form>
    </Modal>
  );
}
