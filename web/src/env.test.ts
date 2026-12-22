import test from "node:test";
import assert from "node:assert/strict";
import { dropEnv, envText, setEnvVar, mergeEnv, normalizeEnv, parseEnv, parseEnvDoc, serializeDoc, serializeEnv } from "./env.ts";

test("parses comments, export and quotes", () => {
  const rows = parseEnv('# c\nexport A=1\nB="two words"\nC=\'x\'\nD=v # note\n\nE\n');
  assert.deepEqual(rows, [
    { key: "A", value: "1" },
    { key: "B", value: "two words" },
    { key: "C", value: "x" },
    { key: "D", value: "v" },
    { key: "E", value: "" },
  ]);
});

test("keeps = inside values and round-trips", () => {
  const rows = parseEnv("URL=postgres://u:p@h/db?a=b");
  assert.equal(rows[0].value, "postgres://u:p@h/db?a=b");
  assert.deepEqual(serializeEnv(rows), ["URL=postgres://u:p@h/db?a=b"]);
});

test("merge overrides and appends", () => {
  const m = mergeEnv([{ key: "A", value: "1" }], [{ key: "A", value: "2" }, { key: "B", value: "3" }]);
  assert.deepEqual(m, [{ key: "A", value: "2" }, { key: "B", value: "3" }]);
});

test("comment-only lines never become rows", () => {
  const rows = parseEnv("# Phone push alerts (treat it like a password)\nNTFY_TOPIC=\n\n# Or Claude instead:\nANTHROPIC_API_KEY=");
  assert.deepEqual(serializeEnv(rows), ["NTFY_TOPIC=", "ANTHROPIC_API_KEY="]);
});

test("comments and blank lines survive a document round trip", () => {
  const text = "# db\nA=1\n\n# api\nB=2\n# end";
  assert.deepEqual(serializeDoc(parseEnvDoc(text)), ["# db", "A=1", "", "# api", "B=2", "# end"]);
});

test("normalizeEnv tidies assignments and keeps comments", () => {
  assert.deepEqual(normalizeEnv('\n# c\nexport A="x y"\n\n\nB=v # n\n'), ["# c", "A=x y", "", "", "B=v"]);
});

test("values that .env text would cut short or trim survive editing", () => {
  for (const v of ["pass #1", "My ", '"quoted"', "it's #1", 'say "it\'s"', "a\nb", "'x'", "plain", "", "a=b"]) {
    assert.deepEqual(normalizeEnv(envText([`K=${v}`])), [`K=${v}`]);
    assert.equal(parseEnv(setEnvVar("A=1", "K", v))[1].value, v);
  }
  assert.equal(envText(["# note=1", "", "A=1"]), "# note=1\n\nA=1");
});

test("variables filled in for an app go away with it unless they were edited", () => {
  assert.equal(dropEnv("A=1\nB=mine\nC=3", { A: "1", B: "2" }), "B=mine\nC=3");
});
