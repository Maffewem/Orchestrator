import { useEffect, useMemo, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { AlertTriangle, CircleCheck, Copy, Rocket, XCircle } from "lucide-react";
import { api, type Deployment, type Device, type Project, type Runtime, type Source } from "../api";
import { diagnose, mappingHostPort, moveContainerPort, moveHostPort, nextFreePort, previousVersion, type Fix } from "../diagnose";
import { SECRET_RE, envText, parseEnv } from "../env";
import { helpDetails } from "../helpDetails";
import { copyText } from "../clipboard";
import { portUsers } from "../ports";
import { cx, usePoll } from "../lib";
import { Button, Card, ErrorNote, Field, SecretInput, WarnNote, inputClass } from "./ui";
import { isSystem } from "./Adopt";
import { waitFor } from "./ContainerTable";
import { useCan } from "./auth";

const validPort = (s: string) => /^\d+$/.test(s) && Number(s) > 0 && Number(s) < 65536;

/** Explains a failed deployment in plain words and offers fixes that are saved and deployed together. */
export default function DeploymentFix({ d, project, device, newer, onStarted }: { d: Deployment; project: Project | null; device: Device | null; /** ID of a later deployment of this project; fixing this old one would undo it. */ newer?: string; onStarted: (n: Deployment) => void }) {
  const can = useCan("operator");
  const devices = usePoll(api.devices, 0, [d.id]);
  const projects = usePoll(api.projects, 0, [d.id]);
  const tunnel = usePoll(() => (d.spec.cloudflare ? Promise.resolve(null) : api.projectTunnel(d.project_id).catch(() => null)), 0, [d.project_id]);
  const log = useMemo(() => (d.steps ?? []).flatMap((s) => s.log.split("\n").filter(Boolean).map((l) => l.slice(l.indexOf(" ") + 1))), [d.steps]);

  // Every device this worker runs on: a new port has to be free on all of them.
  const homes = useMemo(() => new Set([d.device_id, project?.device_id, ...(project?.replicas ?? []).map((r) => r.device_id)].filter(Boolean)), [d.device_id, project]);
  // Host port to what uses it, from running containers and from what other projects are set to use.
  const taken = useMemo(() => {
    const m = new Map<number, string>();
    for (const [k, who] of portUsers(homes as Set<string>, devices.data ?? [], projects.data ?? [], { project: d.project_id, container: d.spec.service })) m.set(Number(k.split("/")[0]), who);
    for (const x of project?.runtime.ports ?? []) {
      const hp = mappingHostPort(x);
      if (hp && !m.has(hp.port)) m.set(hp.port, "this worker");
    }
    return m;
  }, [projects.data, devices.data, project, homes, d.project_id, d.spec.service]);

  const result = useMemo(() => {
    const rows = parseEnv(envText(project?.runtime.env ?? []));
    return diagnose({
      error: d.error,
      log,
      service: d.spec.service,
      device: device?.name ?? "",
      source: d.spec.cloudflare ? "cloudflare" : d.spec.compose ? "compose" : project?.source.type ?? (d.spec.build ? "github" : "image"),
      image: d.spec.image,
      ports: project?.runtime.ports ?? [],
      env: rows.filter((r) => r.value !== "").map((r) => r.key),
      memoryMB: project?.runtime.memory_mb ?? 0,
      preview: !!d.preview_id || !project,
    });
  }, [d, project, device, log]);
  const owner = (name: string) => device?.containers.find((c) => c.name === name && c.state === "running");
  const fixes = result.fixes.filter((f) => {
    if (f.kind !== "stop-other") return true;
    const c = owner(f.container);
    return !!c && !isSystem(c); // the proxy and tunnel keep other workers reachable
  });

  const [pick, setPick] = useState(0);
  const [value, setValue] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const fix: Fix = fixes[Math.min(pick, fixes.length - 1)];
  const ready = !!devices.data && !!projects.data;

  // Start each choice from a sensible value.
  useEffect(() => {
    if (fix.kind === "port") setValue(ready ? String(nextFreePort(taken.keys(), fix.port + 1)) : "");
    else if (fix.kind === "memory") setValue(String(fix.memory));
    else if (fix.kind === "image") setValue(project?.source.image ?? "");
    else if (fix.kind === "env") setValue(fix.value);
    else setValue("");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [fix.kind, fix.label, ready, project?.id]);

  const portTaken = fix.kind === "port" && validPort(value) ? taken.get(Number(value)) : undefined;
  const oldPortHosts = fix.kind === "port" ? (tunnel.data?.routes ?? []).filter((r) => r.project === d.project_id && !r.managed && r.service.endsWith(`:${fix.port}`)).map((r) => r.hostname) : [];
  const valid =
    fix.kind === "port" ? validPort(value) && !portTaken
    : fix.kind === "app-port" ? validPort(value) && Number(value) !== fix.port
    : fix.kind === "memory" ? /^\d+$/.test(value) && Number(value) >= 6
    : fix.kind === "image" || fix.kind === "env" ? !!value.trim()
    : true;

  async function run() {
    setBusy(true);
    setError(null);
    try {
      if (fix.kind === "stop-other") {
        const c = owner(fix.container);
        if (c) {
          const r = await waitFor((await api.command(d.device_id, "container.stop", c.id)).id);
          if (r.status === "failed") throw new Error(`Couldn't stop ${fix.container}: ${r.error}`);
        }
      } else if (fix.kind !== "retry") {
        // Read the project again so an edit made elsewhere since this page opened isn't undone.
        const p = await api.project(d.project_id);
        const rt: Partial<Runtime> = {};
        let source: Partial<Source> | undefined;
        if (fix.kind === "port") {
          rt.ports = moveHostPort(p.runtime.ports, fix.port, Number(value));
          if (p.runtime.web_port === String(fix.port)) rt.web_port = value;
          const names = p.runtime.port_names;
          if (names?.[fix.port]) rt.port_names = { ...names, [value]: names[fix.port] };
        } else if (fix.kind === "app-port") rt.ports = moveContainerPort(p.runtime.ports, fix.port, Number(value));
        else if (fix.kind === "memory") rt.memory_mb = Number(value);
        else if (fix.kind === "no-memory-limit") rt.memory_mb = 0;
        else if (fix.kind === "env") rt.env = [...(p.runtime.env ?? []).filter((l) => !l.startsWith(fix.key + "=")), `${fix.key}=${value.trim()}`];
        else if (fix.kind === "image") source = { image: value.trim() };
        await api.patchProject(p.id, source ? { source } : { runtime: rt });
      }
      onStarted(await api.retryDeployment(d.id));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  // Previews and other people's failures can be asked about too, so this shows for everyone.
  const [copied, setCopied] = useState<string | null>(null);
  async function copyDetails() {
    const version = await api.settings().then((s) => s.version, () => undefined);
    const domains = await api.projectDomains(d.project_id).catch(() => null);
    const rt = project?.runtime;
    const text = helpDetails({
      title: result.title,
      error: d.error,
      source: d.spec.cloudflare ? "Cloudflare" : d.spec.compose ? "Docker Compose" : d.spec.build || project?.source.type === "github" ? "GitHub repository" : "Docker image",
      image: d.spec.build || d.spec.compose ? undefined : d.spec.image,
      commit: d.commit?.sha,
      device: device ? { os: device.host.platform || device.host.os, arch: device.host.arch, docker: device.host.docker?.version, agent: device.host.agent_version } : undefined,
      server: version,
      ports: rt?.ports ?? [],
      volumes: rt?.volumes ?? [],
      memoryMB: rt?.memory_mb ?? 0,
      restart: rt?.restart ?? "",
      env: rt?.env ?? [],
      log,
      hide: [d.commit?.repo, project?.source.repo?.trim(), domains?.base_domain, domains?.production?.hostname, ...(domains?.domains ?? []).map((x) => x.hostname)].filter((x): x is string => !!x),
    });
    setCopied((await copyText(text)) ? "" : text);
  }

  const previous = previousVersion(log, d.spec.cloudflare ? "cloudflare" : d.spec.compose ? "compose" : "image");
  return (
    <div className="mt-4 space-y-4">
      <Card className="p-4 sm:p-5">
        <div className="flex items-start gap-3">
          <XCircle className="mt-0.5 size-6 shrink-0 text-bad" />
          <div className="min-w-0">
            <h2 className="text-lg font-semibold tracking-tight">{result.title}</h2>
            <p className="mt-1 break-words text-sm text-neutral-600">{result.why}</p>
            {result.known && d.error && <p className="mt-2 break-words font-mono text-xs text-neutral-500">{d.error}</p>}
          </div>
        </div>
        {previous === "kept" && <Note icon={<CircleCheck className="mt-0.5 size-4 shrink-0 text-ok" />}>The previous version is running again.</Note>}
        {previous === "lost" && <Note icon={<AlertTriangle className="mt-0.5 size-4 shrink-0 text-bad" />}>The previous version couldn't be brought back, so this worker is offline.</Note>}
      </Card>

      {newer && (
        <p className="text-sm text-neutral-600">
          This worker has been deployed again since. <Link className="font-medium underline" to={`/deployments/${newer}`}>See the latest deployment</Link>
        </p>
      )}
      {can && !newer && (
        <Card className="p-4 sm:p-5">
          <h3 className="text-sm font-semibold">{fixes.length > 1 ? "How do you want to fix it?" : "What next?"}</h3>
          <div role="radiogroup" aria-label="Ways to fix it" className="mt-3 space-y-2">
            {fixes.map((f, i) => (
              <label key={f.label} className={cx("flex cursor-pointer items-start gap-3 rounded-xl border p-3.5", f === fix ? "border-primary bg-blue-50/50 ring-1 ring-primary" : "border-neutral-200 hover:bg-neutral-50")}>
                <input type="radio" name="fix" className="mt-1" checked={f === fix} onChange={() => setPick(i)} />
                <span className="min-w-0 text-sm">
                  <span className="font-medium">{f.label}</span>
                  {i === 0 && fixes.length > 1 && f.kind !== "retry" && <span className="ml-2 rounded-full bg-blue-50 px-2 py-0.5 text-xs font-medium text-primary">Suggested</span>}
                  <span className="mt-0.5 block text-neutral-500">{f.detail}</span>
                </span>
              </label>
            ))}
          </div>

          <div className="mt-4 space-y-3 empty:hidden">
            {fix.kind === "port" && (
              <>
                <Field label="New port"><input className={inputClass} inputMode="numeric" value={value} onChange={(e) => setValue(e.target.value.trim())} /></Field>
                {portTaken ? (
                  <WarnNote>Port {value} is used by {portTaken}. <button type="button" className="font-medium underline" onClick={() => setValue(String(nextFreePort(taken.keys(), Number(value) + 1)))}>Use {nextFreePort(taken.keys(), Number(value) + 1)}</button></WarnNote>
                ) : validPort(value) ? (
                  <p className="text-sm text-neutral-500">No worker uses port {value}. The device checks again before anything changes.</p>
                ) : null}
                {oldPortHosts.length > 0 && <WarnNote>{oldPortHosts.join(", ")} still points at port {fix.port}. Update it on the project's <Link className="underline" to={`/projects/${d.project_id}/domains`}>Domains</Link> tab afterwards.</WarnNote>}
              </>
            )}
            {fix.kind === "app-port" && <Field label="Port the app listens on"><input className={inputClass} inputMode="numeric" value={value} onChange={(e) => setValue(e.target.value.trim())} /></Field>}
            {fix.kind === "memory" && <Field label="Memory limit (MB)"><input className={inputClass} inputMode="numeric" value={value} onChange={(e) => setValue(e.target.value.trim())} /></Field>}
            {fix.kind === "image" && <Field label="Image"><input className={inputClass} value={value} onChange={(e) => setValue(e.target.value)} /></Field>}
            {fix.kind === "env" && (
              <Field label={fix.key}>
                {SECRET_RE.test(fix.key) || /_(URL|URI|DSN)$/.test(fix.key) ? <SecretInput value={value} onChange={(e) => setValue(e.target.value)} /> : <input className={inputClass} value={value} onChange={(e) => setValue(e.target.value)} />}
              </Field>
            )}
          </div>

          {error && <div className="mt-4"><ErrorNote>{error}</ErrorNote></div>}
          <div className="mt-4 flex flex-wrap items-center gap-3">
            <Button variant="primary" className="w-full sm:w-auto" loading={busy} disabled={!valid} icon={<Rocket className="size-4" />} onClick={run}>
              {fix.kind === "retry" ? "Deploy again" : fix.kind === "stop-other" ? `Stop ${fix.container} and deploy` : "Save and deploy again"}
            </Button>
            {fix.kind !== "retry" && fix.kind !== "stop-other" && <span className="text-xs text-neutral-500">Saved to the project, so later deployments use it too.</span>}
          </div>
        </Card>
      )}
      <div>
        <Button variant="ghost" icon={<Copy className="size-4" />} onClick={copyDetails}>{copied === "" ? "Copied" : "Copy details to ask for help"}</Button>
        <p className="mt-1 text-xs text-neutral-500">The error, versions, settings and last log lines. Values of settings, passwords and web addresses are left out. Read it through before you post it.</p>
        {copied && <textarea className={cx(inputClass, "mt-2 font-mono text-xs")} rows={8} readOnly aria-label="Details to copy" value={copied} onFocus={(e) => e.target.select()} />}
      </div>
    </div>
  );
}

function Note({ icon, children }: { icon: ReactNode; children: ReactNode }) {
  return <p className="mt-4 flex items-start gap-2 rounded-lg bg-neutral-50 px-3 py-2 text-sm text-neutral-700">{icon}<span>{children}</span></p>;
}
