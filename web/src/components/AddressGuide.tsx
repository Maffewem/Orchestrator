import { useEffect, useRef, useState } from "react";
import { Link } from "react-router";
import { CircleCheck, CircleDashed, ExternalLink, Globe, House, Loader2, Lock, TriangleAlert } from "lucide-react";
import { api, type DnsRecord, type DomainCheck, type DomainsView, type UrlRow } from "../api";
import { planAddress, type Method, type Who } from "../address";
import { Button, Card, CopyButton, ErrorNote, Field, Modal, WarnNote, inputClass } from "./ui";
import { Choice, StepBar } from "./Choice";
import { useCan } from "./auth";
import { ago, cx } from "../lib";

/** Asks who should be able to open the worker, then works out how to connect it. */
export function AddressGuide({ projectId, name, v, onClose, onDone, onRefresh }: { projectId: string; name: string; v: DomainsView; onClose: () => void; onDone: (v: DomainsView, host: string) => void; onRefresh: () => Promise<void> }) {
  const isAdmin = useCan("admin");
  const [step, setStep] = useState(0);
  const [who, setWho] = useState<Who>(() => {
    // Start from how it is served now, so changing one thing doesn't quietly change another.
    const now = addresses(v)[0];
    if (now) return now.tunnel || !v.lan_only ? (v.protected ? "people" : "anyone") : "network";
    return v.lan_only && !v.tunnel_ready ? "network" : "anyone";
  });
  const [method, setMethod] = useState<Method | null>(null);
  const [own, setOwn] = useState(!v.production);
  const [host, setHost] = useState("");
  const [login, setLogin] = useState<boolean | null>(null);
  const [sure, setSure] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const plan = planAddress(who, { lanOnly: v.lan_only, tunnelReady: v.tunnel_ready, tunnelVia: v.tunnel_via, baseDomain: !own, tunnelSetup: v.tunnel_setup }, method);
  const signIn = plan.canLogin && (login ?? (who === "people" || v.protected));
  const open = plan.public && !signIn;
  const full = own ? host.trim().toLowerCase().replace(/^https?:\/\//, "").replace(/\/.*$/, "") : (v.production?.hostname ?? "");
  const valid = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$/.test(full);

  async function sendThroughProxy() {
    setBusy(true);
    setError(null);
    try {
      await api.setTunnelVia(v.device_id, "proxy");
      await onRefresh();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  }

  async function apply() {
    setBusy(true);
    setError(null);
    try {
      // Sign-in goes on before the address is opened, so it is never public for a moment.
      if (isAdmin && signIn && !v.protected) await api.setAccess(projectId, true);
      let r: DomainsView;
      if (plan.createsTunnel) await api.createTunnel(v.device_id, { hostname: full, via: "proxy" });
      const existing = v.domains.find((d) => d.hostname === full && !d.path);
      if (own && !existing) r = await api.addDomain(projectId, { hostname: full, type: "domain", access: plan.method === "tunnel" ? "tunnel" : undefined });
      else if (own) r = await api.setDomainAccess(projectId, existing!.id!, plan.method === "tunnel" ? "tunnel" : "");
      else r = await api.setProjectUrls(projectId, { production: true, preview: v.preview?.enabled ?? false, tunnel: plan.method === "tunnel", preview_tunnel: v.preview?.tunnel });
      if (isAdmin && plan.canLogin && !signIn && v.protected) {
        await api.setAccess(projectId, false);
        r = await api.projectDomains(projectId);
      }
      onDone(r, full);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  }

  return (
    <Modal title="Give it a web address" onClose={onClose}>
      <div className="space-y-5">
        <StepBar names={["Who can open it", "The address", "Check"]} at={step} onGo={setStep} />
        {step === 0 && (
          <>
            <h3 className="font-semibold">Who should be able to open {name}?</h3>
            <div role="radiogroup" aria-label="Who can open it" className="space-y-2">
              <Choice on={who === "network"} onPick={() => { setWho("network"); setMethod(null); setLogin(null); }} icon={<House className="size-5" />} title="Only people on my network" sub="At home, or connected through your VPN." />
              <Choice on={who === "people"} onPick={() => { setWho("people"); setMethod(null); setLogin(null); }} icon={<Lock className="size-5" />} title="People I choose, from anywhere" sub="They sign in with an Orchestrator account first." />
              <Choice on={who === "anyone"} onPick={() => { setWho("anyone"); setMethod(null); setLogin(null); }} icon={<Globe className="size-5" />} title="Anyone, from anywhere" sub="Open to the whole internet." />
            </div>
            {plan.blocker && (
              <WarnNote>
                {plan.blocker}{" "}
                {plan.needsProxyTunnel && isAdmin && <button type="button" className="font-medium underline" disabled={busy} onClick={sendThroughProxy}>Send it through the proxy</button>}
                {!plan.needsProxyTunnel && !v.tunnel_ready && v.tunnel_setup !== "" && <Link to={v.tunnel_setup === "agent_too_old" ? "/updates" : "/settings"} className="font-medium underline">{v.tunnel_setup === "agent_too_old" ? "Open Updates" : "Open Settings"}</Link>}
              </WarnNote>
            )}
            {!plan.blocker && plan.note && <WarnNote>{plan.note}</WarnNote>}
            <details className="rounded-lg border border-neutral-200 text-sm">
              <summary className="cursor-pointer px-3 py-2.5 font-medium">How it connects: {LABEL[plan.method]}</summary>
              <div role="radiogroup" aria-label="How it connects" className="space-y-2 border-t border-neutral-200 p-3">
                <Choice on={plan.method === "direct"} onPick={() => setMethod("direct")} title={LABEL.direct} sub="A DNS A record points at the device's own address. The device answers on ports 80 and 443." />
                {v.tunnel_ready || plan.createsTunnel ? <Choice on={plan.method === "tunnel"} onPick={() => setMethod("tunnel")} title={LABEL.tunnel} sub="A DNS CNAME record points at the tunnel. No router changes, and it works from outside your network." /> : <p className="text-xs text-neutral-500">This device has no Cloudflare Tunnel yet.</p>}
              </div>
            </details>
          </>
        )}
        {step === 1 && (
          <>
            {v.production && (
              <div role="radiogroup" aria-label="Which address" className="space-y-2">
                <Choice on={!own} onPick={() => setOwn(false)} title={<span className="break-all">{v.production.hostname}</span>} sub="On your base domain. The simplest choice." />
                <Choice on={own} onPick={() => setOwn(true)} title="A different address" sub="On any domain you own." />
              </div>
            )}
            {own && <Field label="Address" hint={v.dns === "cloudflare" ? "If the domain is in your connected Cloudflare account, its record is added for you." : "You'll be shown the record to add where you manage the domain."}><input className={inputClass} autoFocus autoCapitalize="none" autoCorrect="off" inputMode="url" placeholder="photos.example.com" value={host} onChange={(e) => setHost(e.target.value)} /></Field>}
            {!v.production && <p className="text-sm text-neutral-500">Set a base domain in <Link to="/settings#domains" className="underline">Settings</Link> and every worker gets an address of its own.</p>}
          </>
        )}
        {step === 2 && (
          <>
            <div className="rounded-xl border border-neutral-200 p-4 text-sm">
              <p className="text-neutral-500">People will open</p>
              <p className="break-all text-lg font-semibold">{full}</p>
              <p className="mt-1 text-neutral-600">{plan.createsTunnel ? "Through a Cloudflare Tunnel, which is created for this device now. No router changes needed." : plan.method === "tunnel" ? "Through your Cloudflare Tunnel." : who === "network" ? "On your network only, straight to the device." : "Straight to the device."}</p>
              {plan.method === "direct" && v.lan_only && v.dns === "cloudflare" && <p className="mt-1 text-neutral-500">Cloudflare gets a DNS record holding the device's private address. The name can be looked up publicly, but only opens on your network.</p>}
            </div>
            {plan.canLogin ? (
              <label className="flex cursor-pointer items-start gap-3 text-sm">
                <input type="checkbox" className="mt-1" checked={signIn} disabled={!isAdmin} onChange={(e) => { setLogin(e.target.checked); setSure(false); }} />
                <span><span className="font-medium">Ask visitors to sign in</span><span className="block text-neutral-500">With an Orchestrator account. It applies to every address of this project.{!isAdmin && " Only administrators can change it."}</span></span>
              </label>
            ) : (
              <p className="text-sm text-neutral-500">This tunnel goes straight to the worker, so Orchestrator can't ask visitors to sign in.</p>
            )}
            {open && (
              <div className="rounded-xl border border-amber-300 bg-amber-50 p-4 text-sm text-amber-900">
                <p className="flex items-center gap-2 font-medium"><TriangleAlert className="size-4 shrink-0" /> This opens {name} to the whole internet</p>
                <p className="mt-1">Automated scans find new addresses within hours. Only do this if the app is meant to be public or has its own sign-in with a strong password.</p>
                <label className="mt-3 flex cursor-pointer items-start gap-2"><input type="checkbox" className="mt-1" checked={sure} onChange={(e) => setSure(e.target.checked)} /> I want anyone to be able to open it</label>
              </div>
            )}
          </>
        )}
        {error && <ErrorNote>{error}</ErrorNote>}
        <div className="flex justify-between gap-2">
          {step ? <Button onClick={() => setStep(step - 1)}>Back</Button> : <Button onClick={onClose}>Cancel</Button>}
          {step < 2 ? (
            <Button variant="primary" disabled={(step === 0 && !!plan.blocker) || (step === 1 && !valid)} onClick={() => setStep(step + 1)}>Continue</Button>
          ) : (
            <Button variant="primary" loading={busy} disabled={open && !sure} onClick={apply}>{open ? "Open it to everyone" : "Set it up"}</Button>
          )}
        </div>
      </div>
    </Modal>
  );
}

const LABEL: Record<Method, string> = { tunnel: "Cloudflare Tunnel", direct: "Straight to the device" };

type Address = { hostname: string; status: UrlRow["status"]; detail?: string; records?: DnsRecord[]; tunnel: boolean };

function addresses(v: DomainsView): Address[] {
  const out: Address[] = [];
  if (v.production?.enabled) out.push({ ...v.production, status: v.production.status, tunnel: !!v.production.tunnel });
  for (const d of v.domains) if (!out.some((o) => o.hostname === d.hostname)) out.push({ hostname: d.hostname, status: d.status, detail: d.detail, records: d.records, tunnel: d.access === "tunnel" });
  return out;
}

/**
 * Where each address has got to. It is worked out from the server's view every time, so it is still
 * right after leaving the page and coming back.
 */
export function AddressChecks({ projectId, v, focus }: { projectId: string; v: DomainsView; /** Open this one first. */ focus?: string | null }) {
  const list = addresses(v);
  if (!list.length) return null;
  return (
    <Card>
      <ul className="divide-y divide-neutral-200">
        {list.map((a) => <AddressCheck key={a.hostname + a.tunnel} projectId={projectId} a={a} v={v} startOpen={list.length === 1 || focus === a.hostname} fresh={focus === a.hostname} />)}
      </ul>
    </Card>
  );
}

type Mark = "done" | "wait" | "todo" | "problem";

function AddressCheck({ projectId, a, v, startOpen, fresh }: { projectId: string; a: Address; v: DomainsView; startOpen: boolean; /** Just set up, so not answering yet is expected. */ fresh: boolean }) {
  const canOperate = useCan("operator");
  const [check, setCheck] = useState<(DomainCheck & { at: string }) | null>(null);
  const [busy, setBusy] = useState(false);
  const [open, setOpen] = useState(startOpen);
  useEffect(() => { if (startOpen) setOpen(true); }, [startOpen]);
  const pointed = a.status === "active" || a.status === "lan" || a.status === "tunnel";
  const tries = useRef(0);

  const run = async () => {
    setBusy(true);
    try {
      setCheck({ ...(await api.checkDomain(projectId, a.hostname)), at: new Date().toISOString() });
    } catch (e) {
      setCheck({ hostname: a.hostname, url: "", ok: false, detail: e instanceof Error ? e.message : String(e), at: new Date().toISOString() });
    } finally {
      setBusy(false);
    }
  };
  // Keep trying while it is being set up, less often as time goes on, and stop once it answers.
  useEffect(() => {
    if (!canOperate || check?.ok) return;
    const t = setTimeout(() => { tries.current++; run(); }, tries.current === 0 ? 300 : Math.min(15000 * tries.current, 120000));
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [canOperate, check, pointed]);

  const answers = !!check?.ok;
  const auto = v.dns === "cloudflare" || a.tunnel;
  const secure = answers && check!.url.startsWith("https:");
  const steps: { mark: Mark; title: string; text: string }[] = [
    { mark: "done", title: "Saved", text: a.tunnel ? "Uses the device's Cloudflare Tunnel." : "The device is told to serve this address." },
    pointed || answers
      ? { mark: "done", title: "The address points here", text: a.status === "lan" ? "To a private address, so it works on your network only." : a.tunnel ? "Through the tunnel." : "DNS is set up." }
      : { mark: a.status === "mismatch" ? "problem" : "wait", title: a.status === "mismatch" ? "The address points somewhere else" : auto ? "Waiting for DNS" : "Waiting for you to add a DNS record", text: a.status === "mismatch" ? (a.detail ?? "") : auto ? "Orchestrator adds the record. This usually takes a minute or two." : "Add the record below where you manage the domain. It can take a few minutes to be noticed." },
    answers
      ? { mark: "done", title: secure ? "It answers, with a valid certificate" : "It answers, without HTTPS", text: `${check!.detail} Checked ${ago(check!.at)}.` }
      : { mark: check && pointed && (!fresh || tries.current > 4) ? "problem" : "wait", title: "Check that it answers", text: !canOperate ? "Only operators can run this check." : check ? `${check.detail} Checked ${ago(check.at)}, and checked again by itself.` : "Checking…" },
  ];
  const state = answers ? (a.status === "lan" ? "Working on your network" : "Working") : steps.some((s) => s.mark === "problem") ? "Needs a look" : "Being set up";
  return (
    <li>
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex min-h-12 w-full items-center gap-3 px-5 py-3 text-left hover:bg-neutral-50">
        <Icon mark={answers ? "done" : state === "Needs a look" ? "problem" : "wait"} />
        <span className="min-w-0 flex-1 break-all text-sm font-medium">{a.hostname}</span>
        <span className={cx("shrink-0 text-sm", answers ? "text-ok" : state === "Needs a look" ? "text-warn" : "text-neutral-500")}>{state}</span>
      </button>
      {open && (
        <div className="space-y-4 px-5 pb-5">
          <ol className="space-y-3">
            {steps.map((s) => (
              <li key={s.title} className="flex gap-3 text-sm">
                <Icon mark={s.mark} />
                <span className="min-w-0"><span className="block font-medium">{s.title}</span><span className="block break-words text-neutral-500">{s.text}</span></span>
              </li>
            ))}
          </ol>
          {!pointed && !answers && !auto && (a.records ?? []).map((r) => (
            <dl key={r.type + r.value} className="grid grid-cols-[4rem_1fr] items-center gap-y-2 rounded-lg bg-neutral-50 p-3 text-sm">
              <dt className="text-neutral-500">Type</dt><dd className="font-mono">{r.type}</dd>
              <dt className="text-neutral-500">Name</dt><dd className="flex items-center gap-2 break-all font-mono">{r.name}<CopyButton text={r.name} /></dd>
              <dt className="text-neutral-500">Value</dt><dd className="flex items-center gap-2 break-all font-mono">{r.value}<CopyButton text={r.value} /></dd>
            </dl>
          ))}
          <div className="flex flex-wrap items-center gap-2">
            {answers && <a href={check!.url} target="_blank" rel="noreferrer" className="inline-flex h-11 items-center gap-2 rounded-lg bg-primary px-3.5 text-sm font-medium text-white hover:bg-primary-hover sm:h-9"><ExternalLink className="size-4" /> Open it</a>}
            {canOperate && <Button loading={busy} onClick={run}>Check now</Button>}
          </div>
          <p className="text-xs text-neutral-500">The check runs from this server.{a.tunnel || v.lan_only ? "" : " If the server is on the same network as the device, it can pass while your router still blocks people outside. Try it once on mobile data."}</p>
        </div>
      )}
    </li>
  );
}

function Icon({ mark }: { mark: Mark }) {
  if (mark === "done") return <CircleCheck className="mt-0.5 size-4 shrink-0 text-ok" aria-label="Done" />;
  if (mark === "problem") return <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warn" aria-label="Problem" />;
  if (mark === "wait") return <Loader2 className="mt-0.5 size-4 shrink-0 text-neutral-400 motion-safe:animate-spin" aria-label="Waiting" />;
  return <CircleDashed className="mt-0.5 size-4 shrink-0 text-neutral-400" aria-label="Not started" />;
}
