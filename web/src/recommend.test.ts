import { test } from "node:test";
import assert from "node:assert/strict";
import { freePort, hostPortKeys, recommend, type Room } from "./recommend.ts";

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

test("avoids a device where the port is taken, unless it is taken everywhere", () => {
  const rooms = [room("big", { memoryUsed: GB, usedPorts: ["8080/tcp"] }), room("small")];
  assert.equal(recommend([{ id: "a", ports: ["8080/tcp"] }], rooms, "arm64").a, "small");
  assert.equal(recommend([{ id: "a", ports: ["8080/tcp"] }], [rooms[0]], "arm64").a, "big");
});

test("reads host ports and suggests a free one", () => {
  assert.deepEqual(hostPortKeys(["8080:80", "127.0.0.1:53:53/udp", "90"]), ["8080/tcp", "53/udp"]);
  assert.equal(freePort("8080/tcp", ["8080/tcp", "8081/tcp"]), "8082");
});
