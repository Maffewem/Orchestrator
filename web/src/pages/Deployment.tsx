import { useEffect, useMemo, useRef, useState } from "react";
import { copyText } from "../clipboard";
import { Link, useNavigate, useParams } from "react-router";
import { ChevronDown, ChevronUp, Copy, Download, Github, Globe, RotateCw, Server, Undo2, XCircle } from "lucide-react";
import { api, type Deployment, type Step } from "../api";
import { NewEnvNote } from "../components/NewEnv";
import { useCrumbs } from "../components/Layout";
import { Button, Card, ErrorNote, Loading, StatusIcon } from "../components/ui";
import { visitUrl } from "./Project";
import { useCan } from "../components/auth";
import { ago, clock, cx, duration, shortId, span, usePoll, useTick } from "../lib";
import { confirmDialog } from "../components/dialogs";
import DeploymentFix from "../components/DeploymentFix";
import { useTechnical } from "../technical";

type LogLine = { time: string; text: string; step: number };

function parseLog(steps: Step[]): LogLine[] {
  const out: LogLine[] = [];
  for (const s of steps) {
    for (const raw of s.log.split("\n")) {
      if (!raw) continue;
      const i = raw.indexOf(" ");
      out.push({ time: raw.slice(0, i), text: raw.slice(i + 1), step: s.index });
    }
  }
  return out;
}

export default function DeploymentPage() {
  const { id = "" } = useParams();
  const nav = useNavigate();
  // Poll quickly while the deployment is live; stop once it finishes.
  const [live, setLive] = useState(true);
  const dep = usePoll(
    async () => {
      const d = await api.deployment(id);
      setLive(d.status === "queued" || d.status === "running");
      return d;
    },
    live ? 1500 : 0,
    [id],
  );
  const d = dep.data;
  const project = usePoll(() => (d ? api.project(d.project_id) : Promise.resolve(null)), 0, [d?.project_id]);
  const device = usePoll(() => (d ? api.device(d.device_id).catch(() => null) : Promise.resolve(null)), 0, [d?.device_id]);
  const domains = usePoll(() => (d ? api.projectDomains(d.project_id).catch(() => null) : Promise.resolve(null)), 0, [d?.project_id]);
  // A failed deployment is only worth fixing while nothing newer replaced it. Previews are separate from production.
  const history = usePoll(() => (d?.status === "failed" ? api.projectDeployments(d.project_id).catch(() => []) : Promise.resolve([])), 0, [d?.id, d?.status]);
  const newest = d && history.data?.filter((x) => (x.preview_id ?? "") === (d.preview_id ?? "") && x.device_id === d.device_id).reduce((a, b) => (b.created_at > a.created_at ? b : a), d);
  const newer = d && newest && newest.id !== d.id ? newest.id : undefined;
  const technical = useTechnical();
  const [details, setDetails] = useState<boolean | null>(null);
  const can = useCan("operator");
  const isAdmin = useCan("admin");
  const [retrying, setRetrying] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useTick(live ? 500 : 60000);

  const projectName = project.data?.name ?? "…";
  useCrumbs([
    { label: "Projects", to: "/projects" },
    { label: projectName, to: d ? `/projects/${d.project_id}` : undefined },
    { label: "Deployments", to: d ? `/projects/${d.project_id}/deployments` : undefined },
    { label: `#${shortId(id)}` },
  ]);

  if (dep.error && !d) return <ErrorNote>{dep.error}</ErrorNote>;
  if (!d) return <Loading />;
  const total = span(d.started_at ?? d.created_at, d.finished_at);
  // A failure leads with its explanation; the raw steps and log are one tap away.
  const showDetails = d.status !== "failed" || (details ?? technical);
  const prod = domains.data?.production;
  const url = d.url ? d.url : prod?.enabled ? `https://${prod.hostname}` : project.data && d.spec.cloudflare ? null : project.data ? visitUrl(project.data, device.data) : null;

  return (
    <>
      <Link to={`/projects/${d.project_id}/deployments`} className="mb-4 inline-flex items-center gap-1.5 text-sm text-neutral-500 hover:text-neutral-900">
        ← Back to deployments
      </Link>
      <div className="mb-6 flex flex-wrap items-center justify-between gap-4">
        <h1 className="flex items-center gap-3 text-2xl font-semibold tracking-tight sm:text-3xl">
          <StatusIcon status={d.status} size="lg" />
          Deployment <span className="font-mono font-normal text-neutral-400">#{shortId(d.id)}</span>
        </h1>
        <div className="flex items-center gap-4">
          <span className="text-neutral-500 tabular-nums">{d.status === "queued" ? (d.spec.cloudflare ? "Waiting to start…" : "Waiting for device…") : duration(total)}</span>
          {isAdmin && (d.status === "queued" || d.status === "running") && (
            <Button
              variant="danger"
              icon={<XCircle className="size-4" />}
              onClick={async () => {
                if (!(await confirmDialog({ title: "Cancel this deployment?", message: d.spec.cloudflare ? "It is marked failed and the build is stopped. What is live on Cloudflare stays as it is." : "It is marked failed and the device is told to stop. The current version keeps running unless the swap had already started, in which case it is rolled back.", confirmLabel: "Cancel deployment", danger: true }))) return;
                try {
                  await api.cancelDeployment(d.id);
                  await dep.reload();
                } catch (e) {
                  setError(e instanceof Error ? e.message : String(e));
                }
              }}
            >
              Cancel deployment
            </Button>
          )}
          {can && (d.status !== "failed" || newer) && <Button
            icon={<RotateCw className="size-4" />}
            loading={retrying}
            disabled={d.status === "queued" || d.status === "running"}
            onClick={async () => {
              setRetrying(true);
              setError(null);
              try {
                const n = await api.retryDeployment(d.id);
                nav(`/deployments/${n.id}`);
                setLive(true);
              } catch (e) {
                setError(e instanceof Error ? e.message : String(e));
              } finally {
                setRetrying(false);
              }
            }}
          >
            Retry deployment
          </Button>}
          {can && d.status === "succeeded" && !d.preview_id && (
            <Button
              icon={<Undo2 className="size-4" />}
              onClick={async () => {
                if (!(await confirmDialog({ title: "Roll back to this version?", message: "It becomes the live version. If its image was cleaned up, it is rebuilt from the commit (or pulled by its recorded digest).", confirmLabel: "Roll back" }))) return;
                try {
                  const n = await api.rollbackDeployment(d.id);
                  nav(`/deployments/${n.id}`);
                  setLive(true);
                } catch (e) {
                  setError(e instanceof Error ? e.message : String(e));
                }
              }}
            >
              Roll back to this
            </Button>
          )}
        </div>
      </div>
      {error && (
        <div className="mb-4">
          <ErrorNote>{error}</ErrorNote>
        </div>
      )}

      <SourceCard d={d} deviceName={device.data?.name} url={url} />
      {d.status === "succeeded" && !d.preview_id && project.data?.latest_deployment?.id === d.id && <NewEnvNote p={project.data} />}

      {d.status === "failed" ? (
        history.data && (project.data || project.error) && (
          <DeploymentFix
            key={d.id}
            d={d}
            project={project.data}
            device={device.data}
            newer={newer}
            onStarted={(n) => {
              setDetails(null);
              nav(`/deployments/${n.id}`);
              setLive(true);
            }}
          />
        )
      ) : (
        d.error && (
          <div className="mt-4">
            <ErrorNote>{d.error}</ErrorNote>
          </div>
        )
      )}

      {d.status === "failed" && (
        <button
          type="button"
          aria-expanded={showDetails}
          onClick={() => setDetails(!showDetails)}
          className="mt-6 inline-flex min-h-11 items-center gap-1.5 text-sm font-medium text-neutral-700 hover:text-neutral-900"
        >
          {showDetails ? <ChevronUp className="size-4" /> : <ChevronDown className="size-4" />} {showDetails ? "Hide" : "Show"} the steps and full log
        </button>
      )}
      {showDetails && (
        <div className={cx("-mx-4 border-y border-neutral-200 bg-white sm:-mx-8", d.status === "failed" ? "mt-2" : "mt-8")}>
          <Timeline steps={d.steps ?? []} />
          <LogView d={d} projectName={projectName} />
        </div>
      )}
    </>
  );
}

function SourceCard({ d, deviceName, url }: { d: Deployment; deviceName?: string; url?: string | null }) {
  const [open, setOpen] = useState(false);
  const c = d.commit;
  const cf = d.spec.cloudflare;
  const settings: [string, string][] = cf
    ? [
        ["Target", cf.kind === "worker" ? "Cloudflare Worker" : "Cloudflare Pages"],
        ["Name", cf.name],
        ["Branch", cf.kind === "pages" && cf.branch !== cf.production_branch ? `${cf.branch} (preview)` : cf.branch],
        ["Output", cf.output || "Detected"],
        ["Cloudflare deployment", d.remote_id || "None yet"],
        ["Environment", d.spec.env?.length ? d.spec.env.map((e) => e.split("=")[0]).join(", ") : "None"],
      ]
    : [
    ["Service", d.spec.service],
    ...(d.spec.compose ? [] : ([["Image", d.spec.image]] as [string, string][])),
    ...(d.spec.compose ? ([["Compose file", `${d.spec.compose.yaml.split("\n").length} lines`]] as [string, string][]) : []),
    ...(d.spec.build ? ([["Build context", d.spec.build.remote.replace(/^https:\/\/github\.com\//, "")], ["Dockerfile", d.spec.build.dockerfile || "Dockerfile"]] as [string, string][]) : []),
    ["Ports", d.spec.ports?.join(", ") || "None"],
    ["Environment", d.spec.env?.length ? d.spec.env.map((e) => e.split("=")[0]).join(", ") : "None"],
    ["Restart policy", d.spec.restart || "—"],
      ];
  return (
    <Card>
      <div className="flex flex-wrap items-center gap-3 px-4 py-4 sm:px-5">
        {url && (
          <a href={url} target="_blank" rel="noreferrer" className="inline-flex items-center gap-2 text-sm font-medium underline decoration-neutral-300 underline-offset-2 hover:decoration-neutral-900">
            <Globe className="size-4 text-neutral-500" />
            {url.replace(/^https?:\/\//, "")}
          </a>
        )}
        {c ? (
          <>
            <span className="inline-flex items-center overflow-hidden rounded-full border border-neutral-200 text-sm">
              <span className="px-2.5 py-0.5">{c.branch}</span>
              <span className="border-l border-neutral-200 px-2.5 py-0.5 font-mono text-neutral-500">{c.sha.slice(0, 7)}</span>
            </span>
            <a href={c.url} target="_blank" rel="noreferrer" className="min-w-0 flex-1 truncate hover:underline">
              {c.message.split("\n")[0]}
            </a>
            <span className="text-sm text-neutral-500">
              by {c.author} · {ago(d.created_at)}
            </span>
          </>
        ) : (
          <>
            <span className="rounded-full border border-neutral-200 px-2.5 py-0.5 font-mono text-sm">{d.spec.compose ? "compose stack" : d.spec.image}</span>
            <span className="min-w-0 flex-1 basis-full truncate sm:basis-0">Deploy {d.spec.compose ? `stack ${d.spec.service}` : d.spec.image}</span>
            <span className="text-sm text-neutral-500">
              {d.trigger} · {ago(d.created_at)}
            </span>
          </>
        )}
      </div>
      <button
        onClick={() => setOpen(!open)}
        className="flex w-full items-center justify-between border-t border-neutral-200 px-5 py-2.5 text-sm text-neutral-600 hover:bg-neutral-50"
      >
        <span className="inline-flex items-center gap-1.5">
          Deployment settings {open ? <ChevronUp className="size-4" /> : <ChevronDown className="size-4" />}
        </span>
        <span className="inline-flex items-center gap-1.5 text-neutral-900">
          {c ? <Github className="size-4" /> : <Server className="size-4" />}
          {c ? c.repo : cf ? "Cloudflare" : deviceName}
        </span>
      </button>
      {open && (
        <dl className="grid grid-cols-1 gap-x-8 gap-y-3 border-t border-neutral-200 px-5 py-4 text-sm sm:grid-cols-[180px_1fr]">
          <dt className="font-medium">{cf ? "Runs on" : "Device"}</dt>
          <dd>{cf ? "Cloudflare" : deviceName ?? d.device_id}</dd>
          {settings.map(([k, v]) => (
            <div key={k} className="contents">
              <dt className="font-medium">{k}</dt>
              <dd className={cx("break-all", v === "None" ? "text-neutral-500" : "font-mono text-[13px]")}>{v}</dd>
            </div>
          ))}
        </dl>
      )}
    </Card>
  );
}

/** Horizontal step bar; each segment's width follows how long the step took. */
function Timeline({ steps }: { steps: Step[] }) {
  const times = steps.map((s) => (s.started_at ? Math.max(span(s.started_at, s.finished_at), 1000) : 0));
  const known = times.filter(Boolean);
  const avg = known.length ? known.reduce((a, b) => a + b, 0) / known.length : 1000;
  return (
    <div className="grid grid-cols-2 gap-2 px-4 py-5 sm:flex sm:gap-1.5 sm:overflow-x-auto sm:px-8">
      {steps.map((s, i) => (
        <div key={s.index} className="min-w-0 sm:min-w-28" style={{ flexGrow: times[i] || avg * 0.6, flexBasis: 0 }}>
          <p className={cx("mb-1.5 truncate text-sm", s.status === "pending" || s.status === "skipped" ? "text-neutral-400" : "text-neutral-700")}>{s.name}</p>
          <div
            className={cx(
              "flex h-10 items-center justify-end gap-2 rounded-lg border px-2.5",
              s.status === "running" && "progress-stripes border-primary/40",
              s.status === "failed" && "border-red-300 bg-red-50",
              (s.status === "succeeded" || s.status === "pending" || s.status === "skipped") && "border-neutral-200",
            )}
          >
            {s.started_at && <span className="text-sm text-neutral-600 tabular-nums">{duration(span(s.started_at, s.finished_at))}</span>}
            <StatusIcon status={s.status} size="sm" />
          </div>
          <p className="mt-1.5 font-mono text-xs text-neutral-500">{s.started_at ? clock(s.started_at) : " "}</p>
        </div>
      ))}
    </div>
  );
}

function LogView({ d, projectName }: { d: Deployment; projectName: string }) {
  const lines = useMemo(() => parseLog(d.steps ?? []), [d.steps]);
  const text = lines.map((l) => `${l.time} ${l.text}`).join("\n");
  const [copied, setCopied] = useState(false);
  const [find, setFind] = useState("");
  const [onlyErrors, setOnlyErrors] = useState(false);
  const live = d.status === "queued" || d.status === "running";
  const [follow, setFollowState] = useState(() => {
    try {
      return localStorage.getItem("orch.autoscroll") !== "off";
    } catch {
      return true;
    }
  });
  const setFollow = (on: boolean, remember = false) => {
    setFollowState(on);
    if (!remember) return;
    try {
      localStorage.setItem("orch.autoscroll", on ? "on" : "off");
    } catch {}
  };
  const box = useRef<HTMLDivElement>(null);
  const isError = (t: string) => /^(Error|Rollback failed)/.test(t);
  const needle = find.trim().toLowerCase();
  const shown = lines.filter((l) => (!onlyErrors || isError(l.text)) && (!needle || l.text.toLowerCase().includes(needle)));

  // Keep the newest line in view while the deployment runs, until the reader scrolls up.
  useEffect(() => {
    const el = box.current;
    if (live && follow && el) el.scrollTop = el.scrollHeight;
  }, [lines.length, live, follow]);
  useEffect(() => {
    if (!live) return;
    const el = box.current;
    if (!el) return;
    const up = (e: WheelEvent) => e.deltaY < 0 && setFollow(false);
    const touch = () => setFollow(false);
    el.addEventListener("wheel", up, { passive: true });
    el.addEventListener("touchmove", touch, { passive: true });
    return () => {
      el.removeEventListener("wheel", up);
      el.removeEventListener("touchmove", touch);
    };
  }, [live]);

  return (
    <div className="relative border-t border-neutral-200 bg-neutral-50">
      <div className="sticky top-14 z-10 flex flex-wrap items-center justify-end gap-2 bg-neutral-50 px-4 pb-2 pt-3 sm:px-8">
        <input
          type="search"
          value={find}
          onChange={(e) => setFind(e.target.value)}
          placeholder="Search log"
          aria-label="Search log"
          className="h-9 w-40 rounded-lg border border-neutral-300 bg-white px-3 text-sm shadow-sm sm:w-52"
        />
        <button
          aria-pressed={onlyErrors}
          onClick={() => setOnlyErrors(!onlyErrors)}
          className={cx("h-9 rounded-lg border px-3 text-sm shadow-sm", onlyErrors ? "border-neutral-900 bg-neutral-900 text-white" : "border-neutral-300 bg-white hover:bg-neutral-100")}
        >
          Errors only
        </button>
        <button
          aria-pressed={follow}
          onClick={() => setFollow(!follow, true)}
          className={cx("h-9 rounded-lg border px-3 text-sm shadow-sm", follow ? "border-neutral-900 bg-neutral-900 text-white" : "border-neutral-300 bg-white hover:bg-neutral-100")}
        >
          Auto-scroll {follow ? "on" : "off"}
        </button>
        <div className="inline-flex overflow-hidden rounded-lg border border-neutral-300 bg-white text-sm shadow-sm">
          <button
            className="inline-flex items-center gap-1.5 px-3 py-1.5 hover:bg-neutral-100"
            onClick={() => {
              const a = document.createElement("a");
              a.href = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
              a.download = `${projectName}-${shortId(d.id)}.log`;
              a.click();
              URL.revokeObjectURL(a.href);
            }}
          >
            <Download className="size-4" /> Download log
          </button>
          <button
            className="inline-flex items-center gap-1.5 border-l border-neutral-300 px-3 py-1.5 hover:bg-neutral-100"
            onClick={async () => {
              if (await copyText(text)) {
                setCopied(true);
                setTimeout(() => setCopied(false), 1500);
              }
            }}
          >
            <Copy className="size-4" /> {copied ? "Copied" : "Copy log"}
          </button>
        </div>
      </div>
      <div ref={box} className="mt-2 max-h-[70vh] overflow-auto px-4 pb-4 font-mono text-[13px] leading-7 sm:px-8">
        {lines.length === 0 ? (
          <p className="pt-2 text-neutral-500">{d.status === "queued" ? (d.spec.cloudflare ? "Waiting for the build to start…" : "Waiting for the device to pick up this deployment…") : "No output yet."}</p>
        ) : (
          shown.map((l, i) => (
            <div key={i} className={cx("flex gap-3 whitespace-pre-wrap sm:gap-6", isError(l.text) && "text-bad", l.text.startsWith("Success") && "text-ok")}>
              <span className="shrink-0 text-neutral-500 select-none">{clock(l.time)}</span>
              <span className="min-w-0 break-words">{l.text}</span>
            </div>
          ))
        )}
        {lines.length > 0 && shown.length === 0 && <p className="pt-2 text-neutral-500">No lines match.</p>}
      </div>
    </div>
  );
}
