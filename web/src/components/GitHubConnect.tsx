import { useState, type ReactNode } from "react";
import { CircleCheck, ExternalLink } from "lucide-react";
import { api, type Settings } from "../api";
import { usePoll } from "../lib";
import { StepBar } from "./Choice";
import { confirmDialog } from "./dialogs";
import { Button, CodeBlock, ErrorNote, Field, SecretInput, WarnNote, inputClass } from "./ui";

// GitHub fills the form in from these. If it ever stops, the written steps still work on their own.
const NEW_KEY = "https://github.com/settings/personal-access-tokens/new?name=Orchestrator&description=Read-only+access+for+deploying&contents=read&metadata=read";

/** Connects GitHub step by step: get a key, test it, see what it can reach. */
export default function GitHubConnect({ s, onChanged, secretBlock }: { s: Settings; onChanged: () => void; secretBlock: (v: string) => ReactNode }) {
  const connected = s.github.connected;
  const [step, setStep] = useState<number | null>(null);
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [login, setLogin] = useState<string | null>(null);
  const [saves, setSaves] = useState(0);
  const [hooks, setHooks] = useState(false);
  const repos = usePoll(() => (connected ? api.githubRepos().then((list) => ({ list, error: "" }), (e) => ({ list: [], error: e instanceof Error ? e.message : String(e) })) : Promise.resolve(null)), 0, [connected, saves]);
  const webhook = `${window.location.origin}${s.github.webhook_path}`;

  const save = async (value: string) => {
    setBusy(true);
    setError(null);
    try {
      const r = await api.setGitHubToken(value);
      setLogin(r.login ?? null);
      setToken("");
      setSaves((n) => n + 1);
      setStep(value ? 2 : null);
      onChanged();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  if (step === 0 || step === 1)
    return (
      <div className="space-y-5 p-5">
        <StepBar names={["Get a key from GitHub", "Paste the key", "Done"]} at={step} onGo={setStep} />
        {step === 0 ? (
          <>
            <p className="text-sm text-neutral-600">Orchestrator uses the key to read your code. It can't change anything.</p>
            <ol className="list-decimal space-y-2 pl-5 text-sm">
              <li>Open GitHub's page for a new key with the button below. The name and permissions should be filled in already.</li>
              <li>Under <b>Expiration</b>, pick how long it should work. Deployments from private repositories stop when it runs out.</li>
              <li>Under <b>Repository access</b>, choose the repositories you want to deploy.</li>
              <li>Under <b>Permissions</b>, check that <b>Contents</b> and <b>Metadata</b> say read-only.</li>
              <li>Press <b>Generate token</b> and copy it. GitHub shows it only once.</li>
            </ol>
            <a href={NEW_KEY} target="_blank" rel="noreferrer" className="inline-flex h-11 items-center gap-2 rounded-lg border border-neutral-300 bg-white px-3.5 text-sm font-medium hover:bg-neutral-100 sm:h-9"><ExternalLink className="size-4" /> Open GitHub</a>
          </>
        ) : (
          <form id="gh-key" onSubmit={(e) => { e.preventDefault(); if (token.trim()) save(token.trim()); }}>
            <Field label="GitHub key" hint="Starts with github_pat_. It is stored encrypted on this server.">
              <SecretInput className={inputClass} placeholder="github_pat_…" autoComplete="off" value={token} onChange={(e) => setToken(e.target.value)} />
            </Field>
            {token.trim() && !/^(github_pat_|gh[pous]_)/.test(token.trim()) && <div className="mt-3"><WarnNote>GitHub's keys start with github_pat_ or ghp_. Check that you copied all of it.</WarnNote></div>}
            {error && <div className="mt-3"><ErrorNote>{error}</ErrorNote></div>}
          </form>
        )}
        <div className="flex justify-between gap-2">
          {step === 0 ? <Button onClick={() => setStep(null)}>Cancel</Button> : <Button onClick={() => setStep(0)}>Back</Button>}
          {step === 0 ? <Button variant="primary" onClick={() => setStep(1)}>I've copied it</Button> : <Button variant="primary" form="gh-key" type="submit" loading={busy} disabled={!token.trim()}>Test and connect</Button>}
        </div>
      </div>
    );

  return (
    <div className="space-y-5 p-5">
      {step === 2 && <StepBar names={["Get a key from GitHub", "Paste the key", "Done"]} at={2} />}
      {connected ? (
        <ul className="space-y-3 text-sm">
          <Line title="The key works" text={login ? `Signed in as ${login}.` : "GitHub is connected."} />
          {repos.data && (repos.data.error ? <li><ErrorNote>The repositories couldn't be listed: {repos.data.error}. The key may have expired; replace it below.</ErrorNote></li>
            : repos.data.list.length ? <Line title={`${repos.data.list.length} ${repos.data.list.length === 1 ? "repository" : "repositories"} visible`} text={repos.data.list.slice(0, 4).map((r) => r.full_name).join(", ") + (repos.data.list.length > 4 ? ` and ${repos.data.list.length - 4} more` : "")} />
            : <li><WarnNote>The key works, but it can't see any repositories. Edit it on GitHub and choose some under Repository access.</WarnNote></li>)}
          <Line title="Updates when you push" text="Checked regularly. Add a webhook to have pushes picked up at once." />
        </ul>
      ) : (
        <p className="text-sm text-neutral-600">Connect GitHub to deploy private repositories and pick them from a list. Public ones work without it.</p>
      )}
      {error && <ErrorNote>{error}</ErrorNote>}
      <div className="flex flex-wrap gap-2">
        {step === 2 && <Button variant="primary" onClick={() => setStep(null)}>Done</Button>}
        {step !== 2 && <Button variant={connected ? "secondary" : "primary"} onClick={() => { setError(null); setStep(0); }}>{connected ? "Replace the key" : "Connect GitHub"}</Button>}
        <Button aria-expanded={hooks} onClick={() => setHooks(!hooks)}>{hooks ? "Hide webhook" : "Make updates instant"}</Button>
        {connected && step !== 2 && <Button variant="danger" loading={busy} onClick={async () => (await confirmDialog({ title: "Disconnect GitHub?", message: "Private repositories can't be deployed until you connect it again. Workers that are running keep running.", confirmLabel: "Disconnect", danger: true })) && save("")}>Disconnect</Button>}
      </div>
      {hooks && (
        <div className="space-y-3 rounded-xl border border-neutral-200 p-4">
          <p className="text-sm text-neutral-600">For each repository, open <b>Settings</b>, <b>Webhooks</b>, <b>Add webhook</b> on GitHub. Paste both values, set the content type to <code>application/json</code>, and choose <b>Just the push event</b>. GitHub must be able to reach this dashboard from the internet.</p>
          <Field label="Payload URL" as="div"><CodeBlock code={webhook} /></Field>
          <Field label="Secret" as="div">{secretBlock(s.github.webhook_secret)}</Field>
        </div>
      )}
    </div>
  );
}

function Line({ title, text }: { title: string; text: string }) {
  return <li className="flex gap-3"><CircleCheck className="mt-0.5 size-4 shrink-0 text-ok" /><span className="min-w-0"><span className="block font-medium">{title}</span><span className="block break-words text-neutral-500">{text}</span></span></li>;
}
