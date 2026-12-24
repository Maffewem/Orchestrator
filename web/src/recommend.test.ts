import { test } from "node:test";
import assert from "node:assert/strict";
import { recommend, type Room } from "./recommend.ts";

const GB = 1024 ** 3;
const room = (id: string, over: Partial<Room> = {}): Room => ({ id, arch: "arm64", cpus: 4, cpuPercent: 10, memoryTotal: 8 * GB, memoryUsed: 2 * GB, diskTotal: 100 * GB, diskUsed: 20 * GB, ...over });

test("picks the roomier device", () => {
  assert.deepEqual(recommend([{ id: "a" }], [room("full", { memoryUsed: 7 * GB }), room("free")], "arm64"), { a: "free" });
});

test("spreads workers once one device fills up", () => {
  const got = recommend([{ id: "a", memory: 3 * GB }, { id: "b", memory: 3 * GB }], [room("x"), room("y")], "arm64");
  assert.notEqual(got.a, got.b);
});

test("prefers the same architecture unless the other is much roomier", () => {
  const rooms = [room("x86", { arch: "amd64", memoryUsed: GB }), room("pi")];
  assert.equal(recommend([{ id: "a" }], rooms, "arm64").a, "pi");
});

test("recommends nothing when the worker fits nowhere or is not allowed", () => {
  assert.deepEqual(recommend([{ id: "a", memory: 7 * GB }], [room("x")], "arm64"), {});
  assert.deepEqual(recommend([{ id: "a" }], [room("x")], "arm64", () => false), {});
});
