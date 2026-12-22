import { useState } from "react";
import { Link } from "react-router";
import { Archive, Check, Github, Globe, Rocket, Server, Users as UsersIcon, X } from "lucide-react";
import { AddDeviceModal } from "./Devices";
import { api } from "../api";
import { useCrumbs } from "../components/Layout";
import { Button, Card, Loading, PageHeader } from "../components/ui";
import { cx, usePoll } from "../lib";
import { useCan } from "../components/auth";

const DISMISS_KEY = "orch.setup.dismissed";
export const setupDismissed = () => localStorage.getItem(DISMISS_KEY) === "1";

/** Progress through first-run setup, worked out from what already exists, so it is right even for someone who did the steps by hand. */
export function useSetupProgress() {
  const devices = usePoll(api.devices, 8000);
  const projects = usePoll(api.projects, 8000);
  const settings = usePoll(api.settings, 15000);
  const backups = usePoll(api.serverBackups, 15000);
  const users = usePoll(api.users, 15000);
  const loaded = !!(devices.data && projects.data);
  // Admin-only calls stay empty for other roles, which only see the first two steps anyway.
  const checked = loaded && !!(settings.data && backups.data && users.data);
  const steps = [
    { id: "device", done: (devices.data?.length ?? 0) > 0 },
    { id: "project", done: (projects.data?.length ?? 0) > 0 },
    { id: "github", done: !!settings.data?.github.connected },
    { id: "domain", done: !!settings.data?.base_domain },
    { id: "backup", done: !!backups.data && backups.data.policy.mode !== "off" },
    { id: "users", done: (users.data?.length ?? 0) > 1 },
  ];
  return { loaded, checked, steps, deviceCount: devices.data?.length ?? 0, doneCount: steps.filter((s) => s.done).length };
}

type Step = { id: string; icon: typeof Server; title: string; /** One line for the short list in Settings. */ short: string; body: string; to: string; label: string; optional?: boolean; adminOnly?: boolean };

/** Everything worth setting up once. The setup guide and the list in Settings both come from here. */
const STEPS: Step[] = [
  { id: "device", icon: Server, title: "Add your first device", short: "Nothing can run until there is one.", body: "A device is any Raspberry Pi or VM that will run your workers. The wizard gives you one command to paste on it; the agent connects back to this dashboard.", to: "/devices", label: "Add a device" },
  { id: "project", icon: Rocket, title: "Create a project", short: "Run an app or your own code.", body: "Deploy from a GitHub repository, a Docker image or a compose file. The guide takes you through ports, settings and the folders to keep.", to: "/projects/new", label: "Create a project" },
  { id: "backup", icon: Archive, title: "Protect the server with backups", short: "If its disk fails, your projects and settings go with it.", body: "Schedule backups of this server's data and send a copy somewhere else, such as another device or S3.", to: "/settings#serverbackup", label: "Set up backups", adminOnly: true },
  { id: "github", icon: Github, title: "Connect GitHub", short: "Deploy private repositories and pick them from a list.", body: "A read-only key lets Orchestrator list your repositories and deploy private ones. Public ones work without it.", to: "/settings#github", label: "Connect GitHub", optional: true, adminOnly: true },
  { id: "domain", icon: Globe, title: "Give workers web addresses", short: "Each one gets name.yourdomain instead of a number.", body: "Set a base domain so each project gets name.yourdomain, or skip this and use device IP and port.", to: "/settings#domains", label: "Set your domain", optional: true, adminOnly: true },
  { id: "users", icon: UsersIcon, title: "Invite your team", short: "Everyone signs in with their own account.", body: "Add viewers, operators or admins. Everyone else signs in with their own account.", to: "/users", label: "Manage users", optional: true, adminOnly: true },
];

const SKIP_KEY = "orch.setup.skipped";
const skippedSteps = (): string[] => {
  try {
    return JSON.parse(localStorage.getItem(SKIP_KEY) ?? "[]") as string[];
  } catch {
    return [];
  }
};

/** The setup steps still open, for the top of Settings. */
export function WorthDoing() {
  const p = useSetupProgress();
  const [skipped, setSkipped] = useState(skippedSteps);
  if (!p.checked) return null;
  const open = STEPS.filter((s) => !p.steps.find((x) => x.id === s.id)!.done && !skipped.includes(s.id));
  if (!open.length) return null;
  const skip = (id: string) => {
    const next = [...skipped, id];
    localStorage.setItem(SKIP_KEY, JSON.stringify(next));
    setSkipped(next);
  };
  return (
    <Card className="mb-6">
      <h2 className="px-5 pt-4 text-sm font-semibold">Worth doing</h2>
      <ul className="divide-y divide-neutral-200">
        {open.slice(0, 3).map((s) => (
          <li key={s.id} className="flex flex-col gap-3 px-5 py-4 sm:flex-row sm:items-center">
            <span className="flex min-w-0 flex-1 gap-3"><s.icon className="mt-0.5 size-4 shrink-0 text-neutral-500" /><span><span className="block text-sm font-medium">{s.title}</span><span className="block text-sm text-neutral-500">{s.short}</span></span></span>
            <span className="flex gap-2 pl-7 sm:pl-0">
              <Link to={s.to} className="inline-flex h-11 items-center rounded-lg border border-neutral-300 bg-white px-3.5 text-sm font-medium hover:bg-neutral-100 sm:h-9">{s.label}</Link>
              <Button variant="ghost" onClick={() => skip(s.id)}>Not for me</Button>
            </span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

export default function SetupPage() {
  useCrumbs([{ label: "Setup guide" }]);
  const isAdmin = useCan("admin");
  const p = useSetupProgress();
  const [adding, setAdding] = useState(false);
  if (!p.loaded) return <Loading />;
  const done = (id: string) => p.steps.find((s) => s.id === id)!.done;
  const cards = STEPS.filter((c) => isAdmin || !c.adminOnly).map((c) => ({
    ...c,
    hint: c.id === "project" && !done("device") ? "Add a device first." : undefined,
    action: c.id === "device" ? <Button variant="primary" onClick={() => setAdding(true)}>{c.label}</Button> : c.id === "project" && !done("device") ? <Button variant="primary" disabled>{c.label}</Button> : <Link to={c.to}><Button variant={c.id === "project" ? "primary" : "secondary"}>{c.label}</Button></Link>,
  }));
  const next = cards.find((c) => !done(c.id) && !c.optional);

  return (
    <>
      <PageHeader title="Setup guide" description="A few steps to get from a fresh install to a running worker. Steps tick themselves off as you complete them." />
      <div className="mb-5 h-2 overflow-hidden rounded-full bg-neutral-200" role="progressbar" aria-valuenow={p.doneCount} aria-valuemax={p.steps.length}>
        <div className="h-full bg-primary transition-all" style={{ width: `${(p.doneCount / p.steps.length) * 100}%` }} />
      </div>
      <div className="space-y-3">
        {cards.map((c, i) => {
          const d = done(c.id);
          return (
            <Card key={c.id} className={cx("p-4", next?.id === c.id && "ring-2 ring-primary/40")}>
              <div className="flex items-start gap-4">
                <span className={cx("mt-0.5 grid size-8 shrink-0 place-items-center rounded-full border text-sm", d ? "border-emerald-600 bg-emerald-600 text-white" : "border-neutral-300 text-neutral-500")}>{d ? <Check className="size-4" /> : i + 1}</span>
                <div className="min-w-0 flex-1">
                  <h3 className="flex flex-wrap items-center gap-2 text-sm font-semibold"><c.icon className="size-4 text-neutral-500" />{c.title}{c.optional && <span className="rounded bg-neutral-100 px-1.5 py-0.5 text-[11px] font-normal text-neutral-500">Optional</span>}</h3>
                  <p className="mt-1 text-sm text-neutral-600">{c.body}</p>
                  {c.hint && !d && <p className="mt-1 text-xs text-amber-700">{c.hint}</p>}
                  <div className="mt-3">{d ? <span className="text-sm text-emerald-700">Done</span> : c.action}</div>
                </div>
              </div>
            </Card>
          );
        })}
      </div>
      <div className="mt-6">
        <Button variant="ghost" onClick={() => { localStorage.setItem(DISMISS_KEY, "1"); window.location.assign("/"); }}>Hide the guide from the Overview</Button>
      </div>
      {adding && <AddDeviceModal onClose={() => setAdding(false)} />}
    </>
  );
}

/** Banner for the Overview until setup is complete or dismissed. */
export function SetupBanner() {
  const p = useSetupProgress();
  const [hidden, setHidden] = useState(setupDismissed());
  if (hidden || !p.loaded || p.steps.slice(0, 2).every((s) => s.done)) return null;
  return (
    <div className="mb-6 flex flex-wrap items-center gap-3 rounded-lg border border-primary/30 bg-primary/5 px-4 py-3 text-sm">
      <Rocket className="size-4 text-primary" />
      <span className="min-w-0 flex-1"><b>Welcome.</b> {p.deviceCount === 0 ? "Let's connect your first device and deploy something." : "Your device is connected. Create your first project."} ({p.doneCount} of {p.steps.length} steps done)</span>
      <Link to="/setup"><Button variant="primary" size="sm">Open setup guide</Button></Link>
      <button aria-label="Dismiss" className="rounded p-1 text-neutral-500 hover:bg-neutral-100" onClick={() => { localStorage.setItem(DISMISS_KEY, "1"); setHidden(true); }}><X className="size-4" /></button>
    </div>
  );
}
