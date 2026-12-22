import test from "node:test";
import assert from "node:assert/strict";
import { diagnose, mappingHostPort, missingVariable, moveContainerPort, moveHostPort, nextFreePort, previousVersion, type FailedDeployment } from "./diagnose.ts";

const base: FailedDeployment = { error: "", log: [], service: "photos", device: "pi", source: "image", image: "nginx:1", ports: ["8080:80"], env: [], memoryMB: 0, preview: false };
const run = (p: Partial<FailedDeployment>) => diagnose({ ...base, ...p });
const kinds = (p: Partial<FailedDeployment>) => run(p).fixes.map((f) => f.kind);

test("port mappings", () => {
  assert.deepEqual(mappingHostPort("8080:80"), { port: 8080, proto: "tcp" });
  assert.deepEqual(mappingHostPort("192.168.0.2:53:53/udp"), { port: 53, proto: "udp" });
  assert.equal(mappingHostPort("80"), null);
  assert.deepEqual(moveHostPort(["53:53", "53:53/udp", "10.0.0.1:53:5353", "8080:53"], 53, 54), ["54:53", "54:53/udp", "10.0.0.1:54:5353", "8080:53"]);
  assert.deepEqual(moveContainerPort(["8080:80", "81:80/udp", "82:81"], 80, 3000), ["8080:3000", "81:80/udp", "82:81"]);
  assert.equal(nextFreePort([8081, 8082], 8081), 8083);
});

test("port held by a container offers a new port or stopping it", () => {
  const r = run({ error: 'port conflict: port 8080/tcp is already published by container "grafana"; pick a different host port or stop that container' });
  assert.equal(r.title, "Port 8080 is already taken");
  assert.deepEqual(r.fixes.map((f) => f.kind), ["port", "stop-other", "retry"]);
});

test("port held by another process, and Docker's own bind errors", () => {
  assert.deepEqual(kinds({ error: "port conflict: port 8080/tcp is already in use by another process on this device; pick a different host port" }), ["port", "retry"]);
  assert.equal(run({ error: "start container: a host port is already in use: Bind for 0.0.0.0:8080 failed: port is already allocated" }).title, "Port 8080 is already taken");
});

test("settings are not edited for stacks, previews or a port the project no longer uses", () => {
  const error = 'port conflict: port 8080/tcp is already published by container "x"';
  assert.ok(!kinds({ error, source: "compose" }).includes("port"));
  assert.ok(!kinds({ error, preview: true }).includes("port"));
  assert.ok(!kinds({ error, ports: ["9000:80"] }).includes("port"));
});

test("exit 137 only blames the limit when there is one", () => {
  const error = "container is exited (exit code 137)";
  assert.deepEqual(kinds({ error, memoryMB: 256 }), ["memory", "no-memory-limit", "retry"]);
  assert.deepEqual(kinds({ error }), ["retry"]);
  assert.match(run({ error, memoryMB: 256 }).title, /probably/);
});

test("missing variable is read from the app's own output", () => {
  const log = ["Last output from the container:", "  Error: DATABASE_URL is not set"];
  const r = run({ error: "container is exited (exit code 1)", log });
  assert.deepEqual(r.fixes[0], { kind: "env", key: "DATABASE_URL", value: "", label: "Add DATABASE_URL", detail: "Saved to the project's environment and encrypted." });
  assert.equal(missingVariable(["Missing required environment variable: API_KEY"], []), "API_KEY");
  assert.equal(missingVariable(["DATABASE_URL is not set"], ["DATABASE_URL"]), null);
  assert.equal(missingVariable(["LISTEN_PORT set to 80"], []), null);
});

test("crash quotes the app's last error", () => {
  assert.match(run({ error: "container is restarting (exit code 1)", log: ["Last output from the container:", "  starting", "  TypeError: x is undefined"] }).why, /TypeError: x is undefined/);
});

test("image and registry failures", () => {
  assert.deepEqual(kinds({ error: "pull failed: manifest unknown" }), ["image", "retry"]);
  assert.match(run({ error: "pull failed: toomanyrequests: You have reached your pull rate limit" }).title, /limiting/);
  assert.match(run({ error: "pull failed: no matching manifest for linux/arm/v7 in the manifest list entries" }).title, /doesn't support/);
});

test("not answering, disk, device and unknown errors", () => {
  assert.deepEqual(kinds({ error: "nothing is listening on container port 80 (the app must listen on 0.0.0.0:80, not 127.0.0.1 or another port)" }), ["app-port", "env", "retry"]);
  assert.match(run({ error: "build failed: write /x: no space left on device" }).title, /out of disk space/);
  assert.match(run({ error: "timed out waiting for agent" }).title, /didn't answer/);
  const odd = run({ error: "something new" });
  assert.equal(odd.known, false);
  assert.equal(odd.why, "something new");
});

test("previous version is only reported when the log says so", () => {
  assert.equal(previousVersion(["Rolled back: previous version is running again"], "image"), "kept");
  assert.equal(previousVersion(["Rollback failed: x"], "image"), "lost");
  assert.equal(previousVersion([], "image"), null);
});
