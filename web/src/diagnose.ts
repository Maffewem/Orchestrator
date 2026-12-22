// Turns a failed deployment's error and log into a plain explanation and the fixes worth offering.
// The messages matched here come from the agent (internal/agent) and from Docker itself, so an
// unknown one falls back to showing the original error.

export type Fix =
  | { kind: "port"; port: number; label: string; detail: string }
  | { kind: "stop-other"; container: string; label: string; detail: string }
  | { kind: "memory"; memory: number; label: string; detail: string }
  | { kind: "no-memory-limit"; label: string; detail: string }
  | { kind: "image"; label: string; detail: string }
  | { kind: "env"; key: string; value: string; label: string; detail: string }
  | { kind: "app-port"; port: number; label: string; detail: string }
  | { kind: "retry"; label: string; detail: string };

export type Diagnosis = { title: string; why: string; fixes: Fix[]; known: boolean };

export type FailedDeployment = {
  error?: string;
  /** Log text of every step, without timestamps. */
  log: string[];
  service: string;
  device: string;
  /** Where the settings to change live; a fix that edits the project is only offered when it can work. */
  source: "github" | "image" | "compose" | "cloudflare";
  image?: string;
  ports: string[];
  /** Names of the environment variables that have a value. */
  env: string[];
  memoryMB: number;
  /** Previews get their port and settings from the server, so only a retry applies. */
  preview: boolean;
};

const retry = (label = "Try again", detail = "Deploys the same version with the project's current settings."): Fix => ({ kind: "retry", label, detail });

/** Host port and protocol of a mapping such as 8080:80, 53:53/udp or 192.168.0.2:8080:80. */
export function mappingHostPort(m: string): { port: number; proto: "tcp" | "udp" } | null {
  const [base, proto = "tcp"] = m.trim().split("/");
  const parts = base.split(":");
  if (parts.length < 2) return null;
  const port = Number(parts[parts.length - 2]);
  return Number.isInteger(port) && port > 0 && port < 65536 ? { port, proto: proto === "udp" ? "udp" : "tcp" } : null;
}

/** Moves every mapping of host port `from` to `to`; the address, container port and protocol stay. */
export function moveHostPort(ports: string[], from: number, to: number): string[] {
  return ports.map((m) => {
    if (mappingHostPort(m)?.port !== from) return m;
    const [base, proto] = m.trim().split("/");
    const parts = base.split(":");
    parts[parts.length - 2] = String(to);
    return parts.join(":") + (proto ? `/${proto}` : "");
  });
}

/** Changes the container side of every TCP mapping that points at `from`. */
export function moveContainerPort(ports: string[], from: number, to: number): string[] {
  return ports.map((m) => {
    const [base, proto] = m.trim().split("/");
    const parts = base.split(":");
    if (parts.length < 2 || proto === "udp" || Number(parts[parts.length - 1]) !== from) return m;
    parts[parts.length - 1] = String(to);
    return parts.join(":") + (proto ? `/${proto}` : "");
  });
}

/** The first port at or after `from` that is not taken. */
export function nextFreePort(taken: Iterable<number>, from: number): number {
  const used = new Set(taken);
  let p = Math.max(1, from);
  while (p < 65535 && used.has(p)) p++;
  return p;
}

/** The variable an app says it is missing, read from its own last output. */
export function missingVariable(log: string[], has: string[]): string | null {
  const name = "([A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+)";
  const patterns = [
    new RegExp(`(?:[Mm]issing|[Rr]equired|[Mm]ust set|[Pp]lease set|[Yy]ou need to (?:set|specify))\\b[^A-Z]*${name}`),
    new RegExp(`${name}["'\`]?\\s+(?:environment variable |env(?:ironment)? var )?(?:(?:is |was )?(?:not (?:set|defined|provided|configured)|required|missing|unset|undefined)|must be (?:set|defined|provided))`),
  ];
  const known = new Set(has);
  for (const line of log) {
    for (const re of patterns) {
      const m = re.exec(line);
      if (m && !known.has(m[1])) return m[1];
    }
  }
  return null;
}

/** The app's own last output, which the agent logs indented by two spaces. */
function appOutput(log: string[]): string[] {
  const at = log.map((l) => l.startsWith("Last output from")).lastIndexOf(true);
  return at < 0 ? [] : log.slice(at + 1).filter((l) => l.startsWith("  ")).map((l) => l.trim());
}

export function diagnose(d: FailedDeployment): Diagnosis {
  const err = d.error ?? "";
  const all = [err, ...d.log].join("\n");
  const app = appOutput(d.log);
  const editable = !d.preview && (d.source === "github" || d.source === "image");
  const on = d.device || "the device";
  const known = (title: string, why: string, fixes: Fix[]): Diagnosis => ({ title, why, fixes, known: true });

  if (/^cancelled\b/i.test(err)) return known("This deployment was cancelled", "Someone stopped it before it finished.", [retry()]);

  // Ports
  const held = /port (\d+)\/(tcp|udp) is already published by container "([^"]+)"/.exec(all);
  const busy = /port (\d+)\/(tcp|udp) is already in use by another process/.exec(all);
  const bind = /(?:Bind for [^\s]*:(\d+) failed|listen (?:tcp|udp)\d? [^\s]*:(\d+): bind)/.exec(all);
  const port = Number(held?.[1] ?? busy?.[1] ?? bind?.[1] ?? bind?.[2] ?? 0);
  if (port) {
    const mine = d.ports.some((m) => mappingHostPort(m)?.port === port);
    const owner = held?.[3];
    const fixes: Fix[] = [];
    if (editable && mine) fixes.push({ kind: "port", port, label: "Use a different port", detail: `${d.service} moves to a free port on ${on}. What runs on ${port} now stays as it is.` });
    if (owner) fixes.push({ kind: "stop-other", container: owner, label: `Stop ${owner} and use ${port}`, detail: `${owner} goes offline until you start it again.` });
    fixes.push(retry("Try again without changing anything", `Only helps if port ${port} has been freed since.`));
    return known(
      `Port ${port} is already taken`,
      owner ? `${owner} on ${on} is using port ${port}, and two workers can't share one.` : `Something else on ${on} is using port ${port}, and it isn't a container Orchestrator can see.`,
      fixes,
    );
  }

  // The device
  if (/no space left on device/i.test(all))
    return known(`${on} is out of disk space`, "There was no room left for the new version. Clear unused images on the device's page, or free some space, then try again.", [retry()]);
  if (/docker engine unavailable/.test(err))
    return known(`Docker isn't running on ${on}`, "The device is online, but its Docker engine didn't answer.", [retry("Try again", "Once Docker is running on the device.")]);
  if (/timed out waiting for agent/.test(err))
    return known(`${on} didn't answer`, "It may be switched off, restarting or disconnected from the network.", [retry("Try again", "Once the device shows as online.")]);

  // Getting the image
  if (/^pull failed/.test(err)) {
    const image: Fix[] = editable && d.source === "image" ? [{ kind: "image", label: "Change the image", detail: "Check the spelling and the version after the colon." }] : [];
    if (/toomanyrequests|rate limit/i.test(all))
      return known("The registry is limiting downloads", "Too many images were downloaded from this address recently. The limit clears by itself, usually within a few hours.", [retry("Try again", "Best left for a while first.")]);
    if (/no matching manifest|does not match the (?:specified|detected host) platform/i.test(all))
      return known("The image doesn't support this device", `${d.image ?? "This image"} has no version for ${on}'s processor. Look for a tag or another publisher that supports it.`, [...image, retry()]);
    if (/manifest unknown|not found|pull access denied|repository does not exist|unauthorized/i.test(all))
      return known("The image couldn't be found", `${d.image ?? "The image"} doesn't exist under that name and version, or it is private.`, [...image, retry()]);
    if (/no such host|i\/o timeout|connection refused|network is unreachable|TLS handshake/i.test(all))
      return known(`${on} couldn't reach the registry`, "The device's internet connection or DNS isn't working, or the registry is down.", [retry()]);
    return known("The image couldn't be downloaded", err.replace(/^pull failed: /, ""), [...image, retry()]);
  }

  // Building
  if (/^build failed/.test(err)) {
    const what = err.replace(/^build failed: /, "");
    if (/needs git installed|git is not installed/.test(err)) return known(`${on} needs Git`, "Git has to be installed on the device before it can build from a repository.", [retry("Try again", "Once Git is installed.")]);
    return known("The build failed", `Your code didn't build: ${what}`, [retry("Build again", "Uses the same commit. To build a fix, push it first.")]);
  }

  // Starting
  const deaf = /nothing is listening on container port (\d+)/.exec(all);
  if (deaf && err.includes("nothing is listening")) {
    const p = Number(deaf[1]);
    const fixes: Fix[] = [];
    if (editable) {
      fixes.push({ kind: "app-port", port: p, label: "The app uses a different port", detail: "Enter the port your app listens on." });
      if (!d.env.includes("HOST")) fixes.push({ kind: "env", key: "HOST", value: "0.0.0.0", label: "Ask the app to accept outside connections", detail: "Sets HOST to 0.0.0.0. Many apps read it, but not all." });
    }
    fixes.push(retry("Try again without changing anything", "Helps if the app was only slow to start."));
    return known("The app started but doesn't answer", `Nothing answered on port ${p} inside the container. The app may use another port, or only accept connections from inside its own container.`, fixes);
  }

  const exit = /exit(?:ed with)? code (\d+)/.exec(err);
  if (exit) {
    const code = Number(exit[1]);
    const missing = missingVariable(app, d.env);
    if (missing) {
      const fixes: Fix[] = editable ? [{ kind: "env", key: missing, value: "", label: `Add ${missing}`, detail: "Saved to the project's environment and encrypted." }] : [];
      return known("The app is missing a setting", `It stopped because ${missing} has no value.`, [...fixes, retry()]);
    }
    if (code === 137) {
      if (d.memoryMB > 0) {
        const fixes: Fix[] = editable
          ? [
              { kind: "memory", memory: d.memoryMB * 2, label: "Give it more memory", detail: `The limit is ${d.memoryMB} MB now.` },
              { kind: "no-memory-limit", label: "Remove the limit", detail: "It can then use all the memory on the device, which may affect other workers." },
            ]
          : [];
        return known("The app was probably out of memory", `It was forced to stop. That usually means it needed more than its ${d.memoryMB} MB limit, though something else can stop it the same way.`, [...fixes, retry()]);
      }
      return known("The app was forced to stop", `The usual reason is that ${on} ran out of memory. Stop something else on it, or move this worker to a device with more room.`, [retry()]);
    }
    if (/exec format error/i.test(all)) return known("The image doesn't support this device", `It was built for a different processor than ${on}'s.`, [retry()]);
    if (code === 126 || code === 127) return known("The start command doesn't work", "The container couldn't find or run the command it was told to start.", [retry()]);
    const said = app.filter((l) => /error|exception|fatal|panic|cannot|failed/i.test(l)).pop();
    return known("The app stopped right after starting", said ? `Its last error was: ${said}` : `It ended with code ${code}. Its last output is in the log below.`, [retry()]);
  }

  return { title: "The deployment failed", why: err || "The log below has the details.", fixes: [retry()], known: false };
}

/** What happened to the version that was running before, when the log makes it certain. */
export function previousVersion(log: string[], source: FailedDeployment["source"]): "kept" | "lost" | null {
  if (source === "compose" || source === "cloudflare") return null;
  if (log.some((l) => l.startsWith("Rollback failed"))) return "lost";
  if (log.some((l) => l.startsWith("Rolled back: previous version is running again"))) return "kept";
  return null;
}
