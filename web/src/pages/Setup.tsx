import { useState } from "react";
import { Link } from "react-router";
import { Archive, Check, Globe, Rocket, Server, Users as UsersIcon, X } from "lucide-react";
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
  const steps = [
    { id: "device", done: (devices.data?.length ?? 0) > 0 },
    { id: "project", done: (projects.data?.length ?? 0) > 0 },
    { id: "domain", done: !!settings.data?.base_domain },
    { id: "backup", done: !!backups.data && backups.data.policy.mode !== "off" },
    { id: "users", done: (users.data?.length ?? 0) > 1 },
  ];
  return { loaded, steps, deviceCount: devices.data?.length ?? 0, doneCount: steps.filter((s) => s.done).length };
}

export default function SetupPage() {
  useCrumbs([{ label: "Setup guide" }]);
  const isAdmin = useCan("admin");
  const p = useSetupProgress();
  const [adding, setAdding] = useState(false);
  if (!p.loaded) return <Loading />;
  const done = (id: string) => p.steps.find((s) => s.id === id)!.done;
  const cards = [
    {
      id: "device",
      icon: Server,
      title: "Add your first device",
      body: "A device is any Raspberry Pi or VM that will run your workers. The wizard gives you one command to paste on it; the agent connects back to this dashboard.",
      action: <Button variant="primary" onClick={() => setAdding(true)}>Add a device</Button>,
    },
    {
      id: "project",
      icon: Rocket,
      title: "Create a project",
      body: "Deploy from a GitHub repository, a Docker image or a compose file. Each push builds on your device with a step-by-step timeline and logs. Use the volume step to keep data between deploys.",
      action: <Link to="/projects/new"><Button variant="primary" disabled={!done("device")}>Create a project</Button></Link>,
      hint: done("device") ? undefined : "Add a device first.",
    },
    {
      id: "domain",
      icon: Globe,
      title: "Give workers web addresses",
      body: "Set a base domain so each project gets name.yourdomain, or skip this and use device IP and port. Optional.",
      action: <Link to="/settings#domains"><Button>Open domain settings</Button></Link>,
      optional: true,
    },
    {
      id: "backup",
      icon: Archive,
      title: "Protect the server with backups",
      body: "Schedule backups of this server's data and send a copy somewhere else, such as another device or S3.",
      action: <Link to="/settings#serverbackup"><Button>Set up backups</Button></Link>,
    },
    {
      id: "users",
      icon: UsersIcon,
      title: "Invite your team",
      body: "Add viewers, operators or admins. Everyone else signs in with their own account.",
      action: <Link to="/users"><Button>Manage users</Button></Link>,
      optional: true,
    },
  ].filter((c) => isAdmin || c.id === "project" || c.id === "device");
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
