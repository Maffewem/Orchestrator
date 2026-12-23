import { useState } from "react";
import { Link } from "react-router";
import { api, type Project } from "../api";
import { listNames, mayEditEnv } from "../attention";
import { useCan } from "./auth";
import { Button, Card, CardHeader, ErrorNote, inputClass, SecretInput } from "./ui";

/** Variables a push added that have no value yet, with a box for each. One card however many there are. */
export function NewEnvCard({ p }: { p: Project }) {
  const isAdmin = useCan("admin");
  const canEdit = useCan("operator") && mayEditEnv(p, isAdmin);
  // Only what the person has typed; everything else shows the example's default.
  const [typed, setTyped] = useState<Record<string, string>>({});
  // Saved or dismissed here: hidden straight away, not at the next refresh.
  const [done, setDone] = useState<string[]>([]);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const info = p.new_env;
  const vars = info?.vars.filter((v) => !done.includes(`${info.sha}:${v.key}`)) ?? [];
  if (!info || !canEdit || !vars.length) return null;

  const valueOf = (v: (typeof vars)[number]) => typed[v.key] ?? v.value ?? "";
  const filled = vars.filter((v) => valueOf(v) !== "");
  const run = async (what: string, keys: string[], work: () => Promise<unknown>) => {
    setBusy(what);
    setError(null);
    try {
      await work();
      setDone((d) => [...d, ...keys.map((k) => `${info.sha}:${k}`)]);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(null);
    }
  };
  const save = (redeploy: boolean) =>
    run(redeploy ? "redeploy" : "save", filled.map((v) => v.key), async () => {
      await api.setProjectEnv(p.id, Object.fromEntries(filled.map((v) => [v.key, valueOf(v)])));
      if (redeploy) await api.deployProject(p.id);
    });

  return (
    <Card className="border-amber-300">
      <CardHeader
        title={`${vars.length} new ${vars.length === 1 ? "setting" : "settings"} with no value`}
        subtitle={`Added to ${info.file} by a push (${info.sha.slice(0, 7)}${info.message ? `, “${info.message}”` : ""}).`}
      />
      <ul className="divide-y divide-neutral-200">
        {vars.map((v) => {
          const Input = v.secret ? SecretInput : "input";
          return (
            <li key={v.key} className="flex flex-col gap-2 px-5 py-3 md:flex-row md:items-center">
              <div className="min-w-0 md:w-64">
                <p className="break-all font-mono text-sm font-medium">{v.key}</p>
                {v.hint && <p className="text-xs text-neutral-500">{v.hint}</p>}
              </div>
              <div className="min-w-0 md:flex-1">
                <Input className={inputClass} aria-label={v.key} autoComplete="off" spellCheck={false} placeholder="Enter value" value={valueOf(v)} onChange={(e) => setTyped((t) => ({ ...t, [v.key]: e.target.value }))} />
              </div>
              <Button variant="ghost" disabled={busy !== null} loading={busy === v.key} onClick={() => run(v.key, [v.key], () => api.dismissNewEnv(p.id, [v.key]))}>Not needed</Button>
            </li>
          );
        })}
      </ul>
      <div className="flex flex-wrap items-center gap-3 border-t border-neutral-200 px-5 py-3">
        <Button variant="primary" disabled={!filled.length || busy !== null} loading={busy === "redeploy"} onClick={() => save(true)}>Save and redeploy</Button>
        <Button disabled={!filled.length || busy !== null} loading={busy === "save"} onClick={() => save(false)}>Save only</Button>
        {vars.length > 1 && (
          <Button variant="ghost" disabled={busy !== null} loading={busy === "all"} onClick={() => run("all", vars.map((v) => v.key), () => api.dismissNewEnv(p.id, vars.map((v) => v.key)))}>None are needed</Button>
        )}
        <span className="text-xs text-neutral-500">Values are encrypted when saved.</span>
      </div>
      {error && <div className="px-5 pb-3"><ErrorNote>{error}</ErrorNote></div>}
    </Card>
  );
}

/** The same news on the latest deployment, in one line. */
export function NewEnvNote({ p }: { p: Project }) {
  const isAdmin = useCan("admin");
  const canEdit = useCan("operator") && mayEditEnv(p, isAdmin);
  const vars = p.new_env?.vars;
  if (!canEdit || !vars?.length) return null;
  return (
    <div className="mt-4 flex flex-col gap-2 rounded-lg border border-amber-300 bg-amber-50 px-4 py-3 text-sm sm:flex-row sm:items-center sm:justify-between">
      <p className="break-words">
        <span className="font-medium">Deployed, but {vars.length === 1 ? "a new setting has" : `${vars.length} new settings have`} no value:</span> {listNames(vars.map((v) => v.key))}.
      </p>
      <Link to={`/projects/${p.id}`} className="whitespace-nowrap font-medium underline">{vars.length === 1 ? "Fill it in" : "Fill them in"}</Link>
    </div>
  );
}
