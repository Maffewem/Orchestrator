import { bytes } from "./lib";

/** What to tell the user after a prune, from the command's JSON output. */
export function pruneSummary(output: string | undefined): string {
  const out = JSON.parse(output || "{}") as { reclaimed?: number; cache_held?: number; steps?: string[] };
  let msg = `Freed about ${bytes(out.reclaimed ?? 0)}.`;
  if (out.cache_held) msg += ` Build cache still holds ${bytes(out.cache_held)} from the removed images. To free it, prune again with "All of it" under Build cache.`;
  const kept = (out.steps ?? []).filter((s) => s.startsWith("kept ")).length;
  if (kept) msg += ` Docker refused to remove ${kept} image${kept === 1 ? "" : "s"}.`;
  return msg;
}
