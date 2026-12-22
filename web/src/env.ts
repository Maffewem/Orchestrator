export type EnvRow = { key: string; value: string; /** Comment and blank lines that sat directly above this variable. */ before?: string[] };

/** Parses one .env line; null for blank and comment lines. */
function parseLine(raw: string): EnvRow | null {
  let line = raw.trim();
  if (!line || line.startsWith("#")) return null;
  if (line.startsWith("export ")) line = line.slice(7).trim();
  const eq = line.indexOf("=");
  if (eq < 0) return line ? { key: line, value: "" } : null;
  const key = line.slice(0, eq).trim();
  let value = line.slice(eq + 1).trim();
  const q = value[0];
  if ((q === '"' || q === "'") && value.length > 1) {
    // An escaped quote doesn't end a double-quoted value.
    const whole = q === '"' ? /^"((?:\\.|[^"\\])*)"/.exec(value) : null;
    const end = whole ? whole[0].length - 1 : value.indexOf(q, 1);
    if (end > 0) {
      value = value.slice(1, end);
      if (q === '"') value = value.replace(/\\n/g, "\n").replace(/\\"/g, '"');
    }
  } else {
    const hash = value.search(/\s#/);
    if (hash >= 0) value = value.slice(0, hash).trimEnd();
  }
  return key ? { key, value } : null;
}

/** A value as .env text, in quotes only when it wouldn't be read back the same without them. */
function quoteValue(v: string): string {
  if (!v.includes("\n") && parseLine(`K=${v}`)?.value === v) return v;
  if (!/['\n]/.test(v)) return `'${v}'`;
  return `"${v.replace(/\n/g, "\\n").replace(/"/g, '\\"')}"`;
}

/** Stored lines hold plain values. This is their .env text, so a value such as "a #b" survives editing. */
export function envText(stored: string[]): string {
  return stored
    .map((l) => {
      const eq = l.indexOf("=");
      return eq < 0 || l.trimStart().startsWith("#") ? l : `${l.slice(0, eq)}=${quoteValue(l.slice(eq + 1))}`;
    })
    .join("\n");
}

/** Parses .env-style text into variables: comments, blank lines, `export KEY=v` and quoted values. */
export function parseEnv(text: string): EnvRow[] {
  const rows: EnvRow[] = [];
  for (const raw of text.split(/\r?\n/)) {
    const r = parseLine(raw);
    if (r) rows.push(r);
  }
  return rows;
}

export type EnvDoc = { rows: EnvRow[]; tail: string[] };

/** Like parseEnv, but keeps comments and blank lines: each rides along with the variable below it. */
export function parseEnvDoc(text: string): EnvDoc {
  const rows: EnvRow[] = [];
  let pending: string[] = [];
  for (const raw of text.split(/\r?\n/)) {
    const r = parseLine(raw);
    if (r) {
      rows.push(pending.length ? { ...r, before: pending } : r);
      pending = [];
    } else pending.push(raw.trim() === "" ? "" : raw.trimEnd());
  }
  while (pending.length && pending[pending.length - 1] === "") pending.pop();
  return { rows, tail: pending };
}

/** The lines to store for a document, comments and blank lines included. */
export function serializeDoc(doc: EnvDoc): string[] {
  const out: string[] = [];
  let carry: string[] = [];
  for (const r of doc.rows) {
    carry = carry.concat(r.before ?? []);
    if (!r.key.trim()) continue;
    out.push(...carry, `${r.key.trim()}=${quoteValue(r.value)}`);
    carry = [];
  }
  return out.concat(carry, doc.tail);
}

/** Normalises raw text to storable lines: assignments tidied to KEY=value, comments and blank lines kept. */
export function normalizeEnv(text: string): string[] {
  const out: string[] = [];
  for (const raw of text.split(/\r?\n/)) {
    const t = raw.trim();
    const r = parseLine(raw);
    if (r) out.push(`${r.key}=${r.value}`);
    else if (t.startsWith("#")) out.push(raw.trimEnd());
    else if (!t) out.push("");
  }
  while (out.length && out[0] === "") out.shift();
  while (out.length && out[out.length - 1] === "") out.pop();
  return out;
}

/** Serialises rows to the KEY=value lines the API stores (no quoting). */
export function serializeEnv(rows: EnvRow[]): string[] {
  return rows.filter((r) => r.key.trim()).map((r) => `${r.key.trim()}=${r.value}`);
}

/** Merges imported rows into existing ones; imported keys win. */
export function mergeEnv(existing: EnvRow[], incoming: EnvRow[]): EnvRow[] {
  const out = existing.map((r) => ({ ...r }));
  for (const r of incoming) {
    const i = out.findIndex((o) => o.key === r.key);
    if (i >= 0) out[i].value = r.value;
    else out.push({ ...r });
  }
  return out;
}

export const SECRET_RE = /(pass|secret|token|key|credential|private)/i;

/** Sets one variable in .env text, leaving comments and the other lines as they are. */
export function setEnvVar(text: string, key: string, value: string): string {
  const doc = parseEnvDoc(text);
  const row = doc.rows.find((r) => r.key === key);
  if (row) row.value = value;
  else doc.rows.push({ key, value });
  return serializeDoc(doc).join("\n");
}

/** Removes the variables that still have the given values, so edited ones stay. */
export function dropEnv(text: string, values: Record<string, string>): string {
  const doc = parseEnvDoc(text);
  return serializeDoc({ ...doc, rows: doc.rows.filter((r) => values[r.key] !== r.value) }).join("\n");
}

/** A random value for a secret nobody has to remember: 32 letters and digits. */
export function randomSecret(): string {
  const abc = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789";
  let out = "";
  while (out.length < 32) {
    // Bytes past the last full multiple are thrown away so every character is equally likely.
    for (const b of crypto.getRandomValues(new Uint8Array(48))) if (b < 256 - (256 % abc.length) && out.length < 32) out += abc[b % abc.length];
  }
  return out;
}
