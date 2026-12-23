import { useEffect, useMemo, useRef, useState, type Dispatch, type FormEvent, type MutableRefObject, type ReactNode, type SetStateAction } from "react";
import { Link } from "react-router";
import { ArrowLeft, ArrowRight, BadgeCheck, Box, Cloud, Github, Globe, Layers, Loader2, Package, Rocket, Search, Server } from "lucide-react";
import { api, type Device, type FoundImage, type GitHubRepo, type NodeBuild, type Project, type RepoInspection, type Source } from "../api";
import { APPS, imageName, searchApps, type AppSetting, type KnownApp } from "../apps";
import { SECRET_RE, dropEnv, parseEnv, randomSecret, setEnvVar } from "../env";
import { formatPortRows, parsePortRows, portProblem, portUsers, suggestHostPort, webPortFor, type PortNames, type PortRow } from "../ports";
import { cx } from "../lib";
import { Choice, StepBar } from "./Choice";
import EnvEditor from "./EnvEditor";
import PortRows from "./PortRows";
import VolumeWizard, { VolumeList, parseVolume } from "./VolumeWizard";
import { Button, ErrorNote, Field, SecretInput, WarnNote, inputClass } from "./ui";

export type SourceType = Source["type"];
/** What the guide filled in by itself. A value that no longer matches was edited and is left alone. */
export type Autofill = { ports?: string; volumes?: string; name?: string; repo?: string; env?: Record<string, string>; /** The image these came from. */ image?: string };

const lines = (s: string) => s.split("\n").map((l) => l.trim()).filter(Boolean);
const validName = (s: string) => /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/.test(s);
const toName = (s: string) => s.toLowerCase().replace(/[^a-z0-9-]+/g, "-").replace(/^-+|-+$/g, "");
const KINDS = { docker: "a Dockerfile", node: "a Node.js server", static: "a static site" } as const;

/**
 * The create form as short steps. It edits the same values as the All options page, so people can
 * switch between the two at any point without losing anything.
 */
export default function GuidedProject(p: {
  step: number;
  setStep: (n: number) => void;
  auto: MutableRefObject<Autofill>;
  source: Source;
  set: (patch: Partial<Source>) => void;
  setNode: (patch: Partial<NodeBuild>) => void;
  pickType: (t: SourceType) => void;
  name: string;
  setName: (s: string) => void;
  device: string;
  setDevice: (id: string) => void;
  devices: Device[] | null;
  projects: Project[] | null;
  ports: string;
  setPorts: (s: string) => void;
  portNames: PortNames;
  setPortNames: (n: PortNames) => void;
  webPort: string;
  setWebPort: (s: string) => void;
  env: string;
  setEnv: Dispatch<SetStateAction<string>>;
  volumes: string;
  setVolumes: (s: string) => void;
  connected: boolean;
  repos: GitHubRepo[] | null;
  isAdmin: boolean;
  /** Settings that only the All options page shows and that differ from the defaults. */
  extras: string[];
  blocked?: ReactNode;
  busy: boolean;
  error: string | null;
  onCreate: () => void;
  onAll: () => void;
}) {
  const { source, set, auto } = p;
  // Lookups finish later; they must see what is in the form by then, not when they started.
  const now = useRef(p);
  now.current = p;
  const isCF = source.type === "cloudflare";
  const isCompose = source.type === "compose";
  const repo = (source.repo ?? "").trim();
  const usesRepo = source.type === "github" || isCF || (isCompose && !!source.repo);
  const app = source.type === "image" ? APPS.find((a) => imageName(a.image) === imageName(source.image ?? "")) : undefined;
  const dev = p.devices?.find((d) => d.id === p.device);

  const steps = [
    { id: "what", name: "What to run" },
    ...(source.type === "image" ? [] : [{ id: "code", name: isCompose ? "Your compose file" : "Your code" }]),
    { id: "where", name: isCF ? "Name" : "Name and device" },
    ...(isCF || isCompose ? [] : [{ id: "ports", name: "Ports" }]),
    { id: "settings", name: isCF || isCompose ? "Settings" : "Settings and data" },
    { id: "check", name: "Check and create" },
  ];
  const at = Math.min(p.step, steps.length - 1);
  const step = steps[at].id;
  const top = useRef<HTMLDivElement>(null);
  const arrived = useRef(0);
  const go = (n: number) => {
    arrived.current = Date.now();
    p.setStep(n);
    requestAnimationFrame(() => {
      top.current?.scrollIntoView({ block: "start" });
      top.current?.querySelector<HTMLElement>("h3")?.focus({ preventScroll: true });
    });
  };

  const usedPorts = (x: Pick<typeof p, "device" | "devices" | "projects">) => portUsers(new Set([x.device]), x.devices ?? [], x.projects ?? [], {});
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const used = useMemo(() => usedPorts(p), [p.device, p.devices, p.projects]);
  const [portsUnfinished, setPortsUnfinished] = useState("");
  const portLines = useMemo(() => lines(p.ports), [p.ports]);

  // --- filling things in -------------------------------------------------------------------------
  const fillPorts = (rows: { name: string; host?: number; container: number; proto?: PortRow["proto"] }[]) => {
    const p = now.current;
    if (p.ports.trim() && p.ports !== auto.current.ports) return;
    const used = usedPorts(p);
    const out: PortRow[] = [];
    for (const r of rows) {
      const free = r.host && !used.has(`${r.host}/tcp`) && !used.has(`${r.host}/udp`) && !out.some((o) => o.host === String(r.host));
      // DNS only works on its own port, so a clash there is shown instead of quietly moved.
      const host = free || r.container === 53 ? (r.host ?? r.container) : suggestHostPort(r.host ?? r.container, used, out);
      out.push({ name: r.name, host: String(host), container: String(r.container), proto: r.proto ?? "tcp" });
    }
    const f = formatPortRows(out);
    auto.current.ports = f.ports.join("\n");
    p.setPorts(auto.current.ports);
    p.setPortNames(f.names);
    const web = out.filter((r) => r.proto === "tcp");
    p.setWebPort(webPortFor(out, web.find((r) => /^web/i.test(r.name)) ?? web[0]));
  };
  const fillVolumes = (v: string[]) => {
    const p = now.current;
    if (p.volumes.trim() && p.volumes !== auto.current.volumes) return;
    auto.current.volumes = v.join("\n");
    p.setVolumes(auto.current.volumes);
  };
  const fillName = (n: string) => {
    const p = now.current;
    if (p.name && p.name !== auto.current.name) return p.name;
    const taken = new Set(p.projects?.map((x) => x.name));
    let v = toName(n);
    for (let i = 2; taken.has(v); i++) v = `${toName(n)}-${i}`;
    auto.current.name = v;
    p.setName(v);
    return v;
  };

  /** Swaps the variables filled in for the previous pick; ones that were edited stay. */
  const fillEnv = (vars: AppSetting[]) => {
    const old = auto.current.env ?? {};
    const next = Object.fromEntries(vars.filter((v) => v.value).map((v) => [v.key, v.value!]));
    auto.current.env = next;
    p.setEnv((cur) => {
      const kept = dropEnv(cur, old);
      const has = new Set(parseEnv(kept).map((r) => r.key));
      return Object.entries(next).reduce((t, [k, v]) => (has.has(k) ? t : setEnvVar(t, k, v)), kept);
    });
  };
  const pickType = (t: SourceType) => {
    if (t === source.type) return;
    p.pickType(t);
    // What an app or repository filled in doesn't belong to the next kind of project.
    fillPorts([]);
    fillVolumes([]);
    fillEnv([]);
    if (p.name === auto.current.name) p.setName("");
    auto.current = {};
    defaulted.current = "";
    setImageNote("");
  };

  const pickApp = (a: KnownApp) => {
    set({ image: a.image });
    auto.current.image = a.image;
    setImageNote("");
    const n = fillName(a.id);
    fillPorts(a.ports);
    fillVolumes(a.data.map(([s, path]) => `${n}-${s}:${path}`));
    fillEnv(a.env ?? []);
  };
  const [imageNote, setImageNote] = useState("");
  const pickImage = async (image: string) => {
    const known = APPS.find((a) => imageName(a.image) === imageName(image));
    // Leaving the box again without a change must not bring back what was removed since.
    if (auto.current.image === image) return;
    if (known) {
      pickApp(known);
      set({ image });
      auto.current.image = image;
      return;
    }
    auto.current.image = image;
    set({ image });
    fillEnv([]);
    const n = fillName(imageName(image).split("/").pop() ?? "app");
    fillPorts([]);
    fillVolumes([]);
    setImageNote("Looking up its ports and folders…");
    const v = await api.imageVolumes(image).catch(() => null);
    if (auto.current.image !== image || now.current.source.type !== "image") return;
    if (v && !v.error) {
      fillPorts((v.ports ?? []).map((c, i) => ({ name: i === 0 ? "Web page" : "", container: c })));
      fillVolumes(v.volumes.map((path, i) => `${n}-data${i ? i + 1 : ""}:${path}`));
    }
    setImageNote(!v || v.error ? "Its ports and folders couldn't be looked up, so check the app's own page for them." : !v.ports?.length ? "This image doesn't say which port it uses. Check the app's own page and add it in the Ports step." : "");
  };

  // --- looking inside the repository -------------------------------------------------------------
  const branch = source.branch ?? "";
  const dir = source.context ?? "";
  const [found, setFound] = useState<RepoInspection | null>(null);
  const [looking, setLooking] = useState(false);
  useEffect(() => {
    if (!usesRepo || !/^[\w.-]+\/[\w.-]+$/.test(repo)) {
      setFound(null);
      setLooking(false);
      return;
    }
    let live = true;
    setLooking(true);
    const t = setTimeout(() => {
      api.inspectRepo(repo, branch, dir).then(
        (r) => {
          if (!live) return;
          setFound(r);
          setLooking(false);
          if (!r.error) applyFound(r);
        },
        (e) => live && (setFound({ repo, branch, kind: "", env: [], error: e instanceof Error ? e.message : String(e) }), setLooking(false)),
      );
    }, 500);
    return () => {
      live = false;
      clearTimeout(t);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [usesRepo, repo, branch, dir, source.type]);
  const applyFound = (r: RepoInspection) => {
    if (now.current.source.repo?.trim() !== repo) return;
    fillName(repo.split("/")[1]);
    if (isCompose && r.compose_file) set({ compose_file: r.compose_file });
    const key = `${repo}@${r.branch}/${dir}`;
    if (source.type !== "github" || auto.current.repo === key) return;
    auto.current.repo = key;
    // The commands found are only shown: the device detects the same ones, and leaving them unset
    // keeps them right when the repository changes.
    if (r.kind === "docker") set({ node: undefined });
    else if (r.kind === "node" || r.kind === "static") set({ node: { ...source.node, static: r.kind === "static" } });
    fillPorts(r.port ? [{ name: "Web page", container: r.port }] : []);
  };
  const kind = source.node ? (source.node.static ? "static" : "node") : "docker";

  // --- settings the app expects ------------------------------------------------------------------
  const expected: AppSetting[] = source.type === "image" ? (app?.env ?? []) : usesRepo && found && !found.error ? found.env.map((v) => ({ key: v.key, value: v.value, hint: v.hint ?? "", secret: v.secret, required: true })) : [];
  const values = new Map(parseEnv(p.env).map((r) => [r.key, r.value]));
  const missing = expected.filter((v) => v.required && !values.get(v.key));
  // Repository defaults are filled in once the list is first shown, so they can be seen and changed.
  const defaulted = useRef("");
  useEffect(() => {
    if (step !== "settings" || source.type === "image" || defaulted.current === repo || !expected.length) return;
    defaulted.current = repo;
    fillEnv(expected);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [step, expected.length, repo]);

  const [volWizard, setVolWizard] = useState(false);

  // --- what stops each step ----------------------------------------------------------------------
  const nameTaken = !!p.projects?.some((x) => x.name === p.name.trim());
  const problem =
    step === "what" ? (source.type === "image" && !source.image?.trim() ? "Pick an app or enter an image name." : "")
    : step === "code" ? (usesRepo ? (!/^[\w.-]+\/[\w.-]+$/.test(repo) ? "Choose a repository." : "") : !source.compose?.trim() ? "Paste your compose file." : "")
    : step === "where" ? (!validName(p.name.trim()) ? "Use lowercase letters, numbers and dashes for the name." : nameTaken ? `A project called ${p.name.trim()} already exists.` : !isCF && (!dev || dev.host.monitor_only || dev.maintenance) ? (p.devices?.some((d) => !d.host.monitor_only && !d.maintenance) ? "Choose a device." : "Add a device first.") : "")
    : step === "ports" ? portsUnfinished
    : "";
  const rows = parsePortRows(portLines, p.portNames);
  const portIssues = rows.map((_, i) => portProblem(rows, i, used)).filter((x): x is string => !!x);

  const last = at === steps.length - 1;
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    // Dialogs opened from here, such as the volume wizard, bubble their own submits.
    if (e.target !== e.currentTarget || problem) return;
    // The second press of a double tap on Continue lands on "Create and deploy".
    if (Date.now() - arrived.current < 400) return;
    // Enter can leave the image box before its lookup has started.
    if (step === "what" && source.type === "image" && source.image) pickImage(source.image);
    if (last) p.onCreate();
    else go(at + 1);
  };

  const address = dev?.host.addresses?.[0];
  const webHost = p.webPort || (rows.find((r) => !r.raw && r.proto === "tcp") ?? rows.find((r) => r.proto === "both"))?.host;

  return (
    <form onSubmit={onSubmit} className="space-y-6">
      <div ref={top} className="scroll-mt-20 space-y-5">
        <StepBar names={steps.map((s) => s.name)} at={at} onGo={go} />
        <h3 tabIndex={-1} className="text-lg font-semibold outline-none">
          {{ what: "What do you want to run?", code: isCompose ? "Where is your compose file?" : "Which repository?", where: isCF ? "What should it be called?" : "What should it be called, and where should it run?", ports: "How do people reach it?", settings: isCF || isCompose ? "Does it need any settings?" : "Settings and data", check: "Check it before it's created" }[step]}
        </h3>
      </div>

      {step === "what" && (
        <>
          <div role="radiogroup" aria-label="What to run" className="grid gap-2 sm:grid-cols-2">
            <Choice on={source.type === "github"} onPick={() => pickType("github")} icon={<Github className="size-5" />} title="GitHub repository" sub="Your own code. It is built on your device and updated when you push." />
            <Choice on={source.type === "image"} onPick={() => pickType("image")} icon={<Package className="size-5" />} title="Docker image" sub="An app someone has already packaged, such as Pi-hole or Jellyfin." />
            {(p.isAdmin || isCompose) && <Choice on={isCompose} onPick={() => pickType("compose")} icon={<Layers className="size-5" />} title="Docker Compose" sub="Several parts that run together, described in one compose file." />}
            {(p.isAdmin || isCF) && <Choice on={isCF} onPick={() => pickType("cloudflare")} icon={<Cloud className="size-5" />} title="Cloudflare Pages or Workers" sub="Hosted by Cloudflare instead of on your device." />}
          </div>
          {source.type === "image" && <AppPicker image={source.image ?? ""} onApp={pickApp} onImage={pickImage} onType={(image) => set({ image })} note={imageNote} app={app} />}
        </>
      )}

      {step === "code" && (
        <div className="space-y-4">
          {isCompose && (
            <div role="radiogroup" aria-label="Compose file" className="grid gap-2 sm:grid-cols-2">
              <Choice on={!source.repo} onPick={() => set({ repo: "", auto_deploy: false })} title="Paste it here" sub="You edit it in this dashboard." />
              <Choice on={!!source.repo} onPick={() => set({ repo: source.repo || " ", branch: source.branch || "main", compose_file: source.compose_file || "docker-compose.yml", auto_deploy: true })} title="It's in a GitHub repository" sub="Updated when you push." />
            </div>
          )}
          {usesRepo ? (
            <>
              <Field label="GitHub repository" hint={p.connected ? "The repositories your GitHub key can see." : <>Public repositories work straight away. For private ones, <Link to="/settings#github" className="underline">connect GitHub</Link> first.</>}>
                {p.connected && p.repos?.length ? (
                  <select className={inputClass} value={repo} onChange={(e) => set({ repo: e.target.value, branch: p.repos!.find((r) => r.full_name === e.target.value)?.default_branch ?? source.branch })}>
                    <option value="">Choose a repository…</option>
                    {p.repos.map((r) => <option key={r.full_name} value={r.full_name}>{r.full_name}{r.private ? " (private)" : ""}</option>)}
                  </select>
                ) : (
                  <input className={inputClass} placeholder="owner/repository" autoCapitalize="none" autoCorrect="off" value={repo} onChange={(e) => set({ repo: e.target.value.trim().replace(/^https?:\/\/github\.com\//, "").replace(/(\.git|\/)$/, "") || (isCompose ? " " : "") })} />
                )}
              </Field>
              {isCompose && <Field label="Compose file" hint="Its path in the repository."><input className={inputClass} value={source.compose_file ?? ""} onChange={(e) => set({ compose_file: e.target.value })} /></Field>}
              {isCF && (
                <div role="radiogroup" aria-label="Where on Cloudflare" className="grid gap-2 sm:grid-cols-2">
                  <Choice on={(source.cloudflare?.kind ?? "pages") === "pages"} onPick={() => set({ cloudflare: { ...source.cloudflare, kind: "pages" } })} icon={<Globe className="size-5" />} title="Cloudflare Pages" sub="A website or front end." />
                  <Choice on={source.cloudflare?.kind === "worker"} onPick={() => set({ cloudflare: { ...source.cloudflare, kind: "worker" } })} icon={<Server className="size-5" />} title="Cloudflare Worker" sub="Code that answers requests." />
                </div>
              )}
              {looking && <p className="flex items-center gap-2 text-sm text-neutral-500"><Loader2 className="size-4 animate-spin" /> Looking inside {repo}…</p>}
              {!looking && found?.error && <WarnNote>{found.error} You can carry on and fill things in yourself.</WarnNote>}
              {!looking && found && !found.error && source.type === "github" && (
                <div className="rounded-xl border border-neutral-200 bg-neutral-50 p-4 text-sm">
                  <p className="font-medium">
                    {found.kind === "compose" ? "This repository has a compose file and no Dockerfile" : found.kind ? `This looks like ${KINDS[found.kind]}` : "We couldn't tell how this is built"}
                  </p>
                  {found.kind === "compose" ? (
                    p.isAdmin ? <Button type="button" className="mt-3" onClick={() => { p.pickType("compose"); set({ repo, branch: source.branch || found.branch, compose_file: found.compose_file, auto_deploy: true }); }}>Use Docker Compose</Button> : <p className="mt-1 text-neutral-600">Only administrators can create Docker Compose projects.</p>
                  ) : (
                    <dl className="mt-2 grid grid-cols-[7rem_1fr] gap-y-1 text-neutral-600">
                      {found.build && kind !== "docker" && <><dt>Build</dt><dd className="break-all font-mono text-xs leading-5">{source.node?.build || found.build}</dd></>}
                      {found.start && kind === "node" && <><dt>Start</dt><dd className="break-all font-mono text-xs leading-5">{source.node?.start || found.start}</dd></>}
                      {!!found.port && <><dt>Port</dt><dd>{found.port}</dd></>}
                      {found.env.length > 0 && <><dt>Settings</dt><dd>{found.env.length} listed in {found.env_file}</dd></>}
                    </dl>
                  )}
                </div>
              )}
              <details className="rounded-xl border border-neutral-200" open={!looking && !!found && !found.error && !found.kind ? true : undefined}>
                <summary className="cursor-pointer select-none px-4 py-3 text-sm font-medium">{source.type === "github" ? "Change how it's built" : "Branch"}</summary>
                <div className="space-y-4 border-t border-neutral-200 p-4">
                  <Field label="Branch"><input className={inputClass} value={branch} placeholder={found?.branch || "main"} onChange={(e) => set({ branch: e.target.value.trim() })} /></Field>
                  {source.type === "github" && (
                    <>
                      <div role="radiogroup" aria-label="How it's built" className="space-y-2">
                        <Choice on={kind === "docker"} onPick={() => set({ node: undefined })} icon={<Box className="size-5" />} title="Dockerfile" sub="Uses the Dockerfile in the repository." />
                        <Choice on={kind === "node"} onPick={() => p.setNode({ static: false })} icon={<Server className="size-5" />} title="Node.js server" sub="No Dockerfile needed." />
                        <Choice on={kind === "static"} onPick={() => p.setNode({ static: true })} icon={<Globe className="size-5" />} title="Static site" sub="Built once, then served as plain files." />
                      </div>
                      {kind === "docker" ? (
                        <Field label="Dockerfile"><input className={inputClass} placeholder="Dockerfile" value={source.dockerfile ?? ""} onChange={(e) => set({ dockerfile: e.target.value })} /></Field>
                      ) : (
                        <Field label="Build command"><input className={inputClass} placeholder={found?.build || "Found automatically"} value={source.node?.build ?? ""} onChange={(e) => p.setNode({ build: e.target.value })} /></Field>
                      )}
                      {kind === "node" && <Field label="Start command"><input className={inputClass} placeholder={found?.start || "npm start"} value={source.node?.start ?? ""} onChange={(e) => p.setNode({ start: e.target.value })} /></Field>}
                      <Field label="Folder" hint="Only when the app isn't at the top of the repository."><input className={inputClass} placeholder="/" value={dir} onChange={(e) => set({ context: e.target.value.trim() })} /></Field>
                    </>
                  )}
                </div>
              </details>
            </>
          ) : (
            <Field label="Compose file" hint="Values written as ${NAME} are filled in from the Settings step. Use named volumes, not ./folders.">
              <textarea className={cx(inputClass, "font-mono text-xs")} rows={14} spellCheck={false} placeholder={'services:\n  app:\n    image: nginx:latest\n    ports: ["8080:80"]'} value={source.compose ?? ""} onChange={(e) => set({ compose: e.target.value })} />
            </Field>
          )}
        </div>
      )}

      {step === "where" && (
        <div className="space-y-4">
          <Field label="Name" hint={isCF ? "Lowercase letters, numbers and dashes." : "Lowercase letters, numbers and dashes. It is also the container's name."}>
            <input className={inputClass} placeholder="my-app" autoCapitalize="none" value={p.name} onChange={(e) => p.setName(e.target.value)} />
          </Field>
          {!isCF && (
            <div role="radiogroup" aria-label="Device" className="space-y-2">
              <p className="text-sm font-medium">Device</p>
              {p.devices?.length === 0 && <WarnNote>No devices yet. <Link to="/devices" className="underline">Add one</Link> first.</WarnNote>}
              {p.devices?.filter((d) => !d.host.monitor_only && !d.maintenance).map((d) => (
                <Choice key={d.id} on={d.id === p.device} onPick={() => p.setDevice(d.id)} icon={<Server className="size-5" />} title={d.name}
                  tag={d.status === "offline" ? <span className="rounded bg-red-50 px-1.5 py-0.5 text-xs text-bad">Offline</span> : undefined}
                  sub={`${d.host.addresses?.[0] ?? "No address yet"} · ${d.containers.filter((c) => c.state === "running").length} running${d.metrics.memory_total ? ` · ${Math.round((1 - d.metrics.memory_used / d.metrics.memory_total) * 100)}% memory free` : ""}`} />
              ))}
              {dev?.status === "offline" && <WarnNote>{dev.name} is offline. The project is saved, and deploys when the device is back.</WarnNote>}
            </div>
          )}
        </div>
      )}

      {step === "ports" && (
        <>
          <p className="text-sm text-neutral-600">Each port is one way in. The number on the device is what people type after its address; the number in the app is fixed by the app.</p>
          <PortRows lines={portLines} names={p.portNames} web={p.webPort} used={used} device={dev?.name ?? ""} onProblem={setPortsUnfinished} onChange={(l, n, w) => { p.setPorts(l.join("\n")); p.setPortNames(n); p.setWebPort(w); }} />
          {source.node && !portLines.length && <p className="text-sm text-neutral-500">Left empty, this gets {source.node.static ? "8080 on the device, 80 in the app" : "3000 for both"}.</p>}
        </>
      )}

      {step === "settings" && (
        <div className="space-y-6">
          {expected.length > 0 && (
            <div className="space-y-4 rounded-xl border border-neutral-200 bg-white p-4">
              <p className="text-sm"><b>{app ? `${app.name} reads these.` : `${repo.split("/")[1]} expects these.`}</b> <span className="text-neutral-500">{app ? "From the app's own documentation." : `From ${found?.env_file} in the repository.`}</span></p>
              {expected.map((v) => {
                const secret = v.secret || SECRET_RE.test(v.key);
                const val = values.get(v.key) ?? "";
                const change = (x: string) => p.setEnv((cur) => setEnvVar(cur, v.key, x));
                return (
                  <div key={v.key}>
                    <Field label={v.key} hint={v.hint || undefined}>
                      {secret ? <SecretInput value={val} onChange={(e) => change(e.target.value)} /> : <input className={inputClass} value={val} onChange={(e) => change(e.target.value)} />}
                    </Field>
                    {secret && !val && <button type="button" className="mt-1 min-h-8 text-sm font-medium text-primary hover:underline" onClick={() => change(randomSecret())}>Create one for me</button>}
                  </div>
                );
              })}
            </div>
          )}
          <details className="rounded-xl border border-neutral-200" open={expected.length === 0 ? true : undefined}>
            <summary className="cursor-pointer select-none px-4 py-3 text-sm font-medium">{expected.length ? "All settings, or paste a whole .env file" : "Settings (environment variables)"}</summary>
            <div className="border-t border-neutral-200 p-4">
              <p className="mb-3 text-xs text-neutral-500">{isCF ? "Used while the site is built." : isCompose ? "Fills the ${NAME} values in your compose file." : "Use Raw to paste a whole .env file. Leave this empty if the app doesn't need any."}</p>
              <EnvEditor value={p.env} onChange={p.setEnv} />
            </div>
          </details>
          {!isCF && !isCompose && (
            <div>
              <p className="text-sm font-medium">Data to keep</p>
              <p className="mb-3 text-xs text-neutral-500">Anything outside these folders is lost each time the app is updated.</p>
              <VolumeList lines={lines(p.volumes)} encrypted={p.devices?.find((d) => d.id === p.device)?.host.encrypted} onAdd={() => setVolWizard(true)} onRemove={(i) => p.setVolumes(lines(p.volumes).filter((_, j) => j !== i).join("\n"))} />
            </div>
          )}
        </div>
      )}

      {step === "check" && (
        <div className="space-y-4">
          <dl className="divide-y divide-neutral-200 rounded-xl border border-neutral-200 bg-white text-sm">
            <Row label="Runs" onEdit={() => go(steps.findIndex((s) => s.id === (source.type === "image" ? "what" : "code")))}>
              {isCF ? `${repo} on Cloudflare ${source.cloudflare?.kind === "worker" ? "Workers" : "Pages"}` : isCompose ? (repo ? `${source.compose_file} from ${repo}` : "The compose file you pasted") : source.type === "image" ? <>{app && <span className="block">{app.name}</span>}<code className="break-all text-xs">{source.image}</code></> : `${repo}, branch ${branch || found?.branch || "main"}, built as ${KINDS[kind]}`}
            </Row>
            <Row label="Name" onEdit={() => go(steps.findIndex((s) => s.id === "where"))}>{p.name}{!isCF && dev ? ` on ${dev.name}` : ""}</Row>
            {!isCF && !isCompose && (
              <Row label="Opens at" onEdit={() => go(steps.findIndex((s) => s.id === "ports"))}>
                {rows.length ? (
                  <ul className="space-y-0.5">{rows.map((r, i) => <li key={i}>{r.raw ? <code>{r.raw}</code> : <>{r.name || "Port"}: {address ?? "device"}:{r.host}{r.proto === "udp" ? " (UDP)" : r.proto === "both" ? " (TCP and UDP)" : ""}{rows.length > 1 && r.host === webHost ? ", main web page" : ""}</>}</li>)}</ul>
                ) : source.node ? `${address ?? "device"}:${source.node.static ? 8080 : 3000}` : "Nothing. No ports are open."}
              </Row>
            )}
            <Row label="Settings" onEdit={() => go(steps.findIndex((s) => s.id === "settings"))}>
              {[...values].filter(([, v]) => v).length ? [...values].filter(([, v]) => v).map(([k]) => k).join(", ") : "None"}
            </Row>
            {!isCF && !isCompose && <Row label="Keeps" onEdit={() => go(steps.findIndex((s) => s.id === "settings"))}>{lines(p.volumes).length ? lines(p.volumes).map((v) => parseVolume(v).path).join(", ") : "Nothing. Its files are lost on each update."}</Row>}
            {usesRepo && <Row label="Updates">{source.auto_deploy ? "By itself, when you push" : "Only when you press Deploy"}</Row>}
            {p.extras.length > 0 && <Row label="Also set" onEdit={p.onAll}>{p.extras.join(", ")} <span className="text-neutral-500">(in All options)</span></Row>}
          </dl>
          {missing.length > 0 && <WarnNote>{missing.map((m) => m.key).join(", ")} {missing.length === 1 ? "has" : "have"} no value. The app may not start without {missing.length === 1 ? "it" : "them"}.</WarnNote>}
          {portIssues.map((x) => <WarnNote key={x}>{x}</WarnNote>)}
          {app?.note && <p className="rounded-lg bg-blue-50 px-4 py-3 text-sm text-neutral-800">{app.note}</p>}
          {p.blocked}
          {p.error && <ErrorNote>{p.error}</ErrorNote>}
          <p className="text-sm text-neutral-500">Nothing has been created yet.</p>
        </div>
      )}

      <div className="flex items-center justify-between gap-3 border-t border-neutral-200 pt-5">
        {at > 0 ? <Button type="button" icon={<ArrowLeft className="size-4" />} onClick={() => go(at - 1)}>Back</Button> : <span />}
        <div className="flex min-w-0 items-center gap-3">
          {problem && <span className="hidden text-sm text-neutral-500 sm:block">{problem}</span>}
          <Button variant="primary" loading={p.busy} disabled={!!problem || (last && !!p.blocked)} icon={last ? <Rocket className="size-4" /> : undefined}>
            {last ? "Create and deploy" : <>Continue <ArrowRight className="size-4" /></>}
          </Button>
        </div>
      </div>
      {problem && <p className="text-right text-sm text-neutral-500 sm:hidden">{problem}</p>}
      {volWizard && <VolumeWizard encrypted={p.devices?.find((d) => d.id === p.device)?.host.encrypted} workerName={p.name} image={source.type === "image" ? source.image?.trim() || undefined : undefined} existing={lines(p.volumes)} onClose={() => setVolWizard(false)} onAdd={(l) => p.setVolumes([...lines(p.volumes), l].join("\n"))} />}
    </form>
  );
}

function Row({ label, children, onEdit }: { label: string; children: ReactNode; onEdit?: () => void }) {
  return (
    <div className="flex items-start gap-3 px-4 py-3">
      <div className="min-w-0 flex-1 sm:flex sm:gap-3">
        <dt className="shrink-0 text-neutral-500 sm:w-20">{label}</dt>
        <dd className="min-w-0 break-words">{children}</dd>
      </div>
      {onEdit && <button type="button" onClick={onEdit} className="-my-1 min-h-8 px-1 font-medium text-primary hover:underline" aria-label={`Change ${label}`}>Change</button>}
    </div>
  );
}

/** Common apps first, then Docker Hub, with who publishes each one in plain sight. */
function AppPicker({ image, onApp, onImage, onType, note, app }: { image: string; onApp: (a: KnownApp) => void; onImage: (image: string) => void; onType: (image: string) => void; note: string; app?: KnownApp }) {
  const [q, setQ] = useState("");
  const [hub, setHub] = useState<{ q: string; results: FoundImage[]; error?: string } | null>(null);
  const query = q.trim();
  useEffect(() => {
    if (query.length < 2) return setHub(null);
    let live = true;
    const t = setTimeout(() => {
      api.searchImages(query).then(
        (r) => live && setHub({ q: query, ...r }),
        (e) => live && setHub({ q: query, results: [], error: e instanceof Error ? e.message : String(e) }),
      );
    }, 400);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [query]);
  const known = searchApps(query);
  const shown = query ? known : known.slice(0, 8);
  const others = (hub?.results ?? []).filter((r) => !APPS.some((a) => imageName(a.image) === imageName(r.name)));
  return (
    <div className="space-y-4">
      <label className="relative block">
        <span className="mb-1.5 block text-sm font-medium">Find an app</span>
        <Search className="pointer-events-none absolute bottom-2.5 left-3 size-4 text-neutral-400" />
        <input className={cx(inputClass, "pl-9")} type="search" placeholder="Try ads, films or database" value={q} onChange={(e) => setQ(e.target.value)} onKeyDown={(e) => e.key === "Enter" && e.preventDefault()} />
      </label>
      {shown.length > 0 && (
        <div role="radiogroup" aria-label="Common apps" className="grid gap-2 sm:grid-cols-2">
          {shown.map((a) => <Choice key={a.id} on={app?.id === a.id} onPick={() => onApp(a)} title={a.name} sub={<>{a.about}<span className="mt-0.5 block">By {a.by}</span></>} />)}
        </div>
      )}
      {query.length >= 2 && (
        <div>
          <p className="mb-2 text-sm font-medium">On Docker Hub</p>
          {hub?.q !== query ? (
            <p className="flex items-center gap-2 text-sm text-neutral-500"><Loader2 className="size-4 animate-spin" /> Searching…</p>
          ) : hub.error ? (
            <WarnNote>{hub.error}</WarnNote>
          ) : others.length === 0 ? (
            <p className="text-sm text-neutral-500">Nothing else found.</p>
          ) : (
            <>
              <p className="mb-2 text-xs text-neutral-500">Anyone can publish here. Check the publisher is the one you expect.</p>
              <div role="radiogroup" aria-label="Docker Hub results" className="space-y-2">
                {others.slice(0, 10).map((r) => (
                  <Choice key={r.name} on={imageName(image) === imageName(r.name)} onPick={() => onImage(`${r.name}:latest`)} title={<span className="break-all">{r.name}</span>}
                    tag={r.official ? <span className="inline-flex items-center gap-1 rounded bg-emerald-50 px-1.5 py-0.5 text-xs font-medium text-emerald-800"><BadgeCheck className="size-3.5" /> Docker official image</span> : undefined}
                    sub={<><span className="line-clamp-2">{r.description || "No description."}</span><span className="mt-0.5 block">{r.official ? "" : `By ${r.name.split("/")[0]} · `}{Intl.NumberFormat(undefined, { notation: "compact" }).format(r.pulls)} downloads</span></>} />
                ))}
              </div>
            </>
          )}
        </div>
      )}
      <Field label="Image" hint="Filled in when you pick an app. You can also type one, such as ghcr.io/owner/app:1.2.">
        <input className={inputClass} placeholder="nginx:stable" autoCapitalize="none" autoCorrect="off" value={image} onChange={(e) => onType(e.target.value.trim())} onBlur={() => image && !app && onImage(image)} />
      </Field>
      {note && <p className="text-sm text-neutral-600" role="status">{note}</p>}
    </div>
  );
}
