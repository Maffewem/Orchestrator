// The text behind "Copy details to ask for help". It may be pasted somewhere public, so it is
// built from a short list of safe fields, and everything that could hold a secret is scrubbed.
import { SECRET_RE, envText, parseEnv } from "./env.ts";

export type HelpInput = {
  title: string;
  error?: string;
  source: string;
  image?: string;
  commit?: string;
  device?: { os?: string; arch?: string; docker?: string; agent?: string };
  server?: string;
  ports: string[];
  volumes: string[];
  memoryMB: number;
  restart: string;
  env: string[];
  log: string[];
  /** Names that identify this network or its owner: domains, repository, addresses. */
  hide: string[];
};

const LOG_LINES = 40;

/** Removes known values and anything shaped like a credential or a public address. */
export function scrub(text: string, secrets: string[], hide: string[] = []): string {
  // Longest first, so a value that contains another one goes as a whole.
  for (const v of [...new Set(secrets)].filter((v) => v.length >= 4).sort((a, b) => b.length - a.length)) text = text.split(v).join("[hidden]");
  for (const v of [...new Set(hide)].filter((v) => v.length >= 3).sort((a, b) => b.length - a.length)) text = text.split(v).join("[private name]");
  return text
    .replace(/-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z ]*PRIVATE KEY-----|$)/g, "[hidden key]")
    .replace(/\b([a-z][a-z0-9+.-]*:\/\/)[^\s/@]+@/gi, "$1[hidden]@")
    .replace(/\b(gh[pousr]_[A-Za-z0-9]{8,}|github_pat_\w{8,}|glpat-[\w-]{8,}|xox[a-z]-[\w-]{8,}|sk-[\w-]{12,}|AKIA[A-Z0-9]{12,}|eyJ[\w-]+\.[\w-]+(?:\.[\w-]*)?)/g, "[hidden]")
    .replace(/\b(bearer|basic)\s+[\w.~+/=-]{8,}/gi, "$1 [hidden]")
    .replace(/((?:pass(?:word|wd|phrase)?|secret|token|api[-_]?key|credential|private[-_]?key|authorization)[\w-]*["']?\s*(?:[=:]|\bis\b)\s*)(?!\[hidden)("[^"]*"|'[^']*'|[^\s,;}]+)/gi, "$1[hidden]")
    .replace(/([?&](?:sig|signature|key|code|auth|access)[\w-]*=)[^&\s]+/gi, "$1[hidden]")
    .replace(/\b[A-Fa-f0-9]{32,}\b/g, (m) => m.slice(0, 7) + "…")
    .replace(/\b[\w.+-]+@[\w-]+\.[\w.-]+\b/g, "[email]")
    .replace(/\b(?!(?:0|10|127)\.|192\.168\.|172\.(?:1[6-9]|2\d|3[01])\.|169\.254\.)\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b/g, "[public address]");
}

export function helpDetails(d: HelpInput): string {
  const env = parseEnv(envText(d.env));
  // Any value may be sensitive, whatever its name. Very common short ones would only garble the text.
  const plain = /^(true|false|yes|no|on|off|none|null|debug|info|warn|error|production|development|\d{1,5}|0\.0\.0\.0|localhost|[A-Z][a-z]+\/[A-Z][A-Za-z_]+)$/i;
  const secrets = env.filter((r) => SECRET_RE.test(r.key) || !plain.test(r.value)).map((r) => r.value);
  const list = (v: string[]) => (v.length ? v.join(", ") : "none");
  const dev = d.device ?? {};
  const out = [
    `Problem: ${d.title}`,
    d.error && `Error: ${d.error}`,
    "",
    `Source: ${d.source}${d.image ? `, image ${d.image}` : ""}${d.commit ? `, commit ${d.commit.slice(0, 7)}` : ""}`,
    `Device: ${[dev.os, dev.arch].filter(Boolean).join(", ") || "unknown"}; Docker ${dev.docker || "unknown"}; agent ${dev.agent || "unknown"}; server ${d.server || "unknown"}`,
    `Ports: ${list(d.ports)}`,
    `Volumes: ${list(d.volumes)}`,
    `Memory limit: ${d.memoryMB ? `${d.memoryMB} MB` : "none"}; restart: ${d.restart || "default"}`,
    `Settings (names only): ${list(env.map((r) => (r.value ? r.key : `${r.key} (empty)`)))}`,
    "",
    d.log.length > LOG_LINES ? `Last ${LOG_LINES} log lines:` : "Log:",
    ...(d.log.length ? d.log.slice(-LOG_LINES).map((l) => (l.length > 400 ? l.slice(0, 400) + "…" : l)) : ["(empty)"]),
  ]
    .filter((l): l is string => typeof l === "string")
    .join("\n");
  return scrub(out, secrets, d.hide);
}
