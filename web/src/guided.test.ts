import test from "node:test";
import assert from "node:assert/strict";
import { formatPortRows, parsePortRows, portProblem, portUsers, suggestHostPort, webPortFor } from "./ports.ts";
import { APPS, imageName, searchApps, stopWarning } from "./apps.ts";
import { parseEnv, randomSecret, setEnvVar } from "./env.ts";
import { whyStopped } from "./workerState.ts";
import { helpDetails, scrub } from "./helpDetails.ts";
import { planAddress } from "./address.ts";
import { matchesSetting, settingsGroups, settingsWords, type SettingsId } from "./settingsIndex.ts";
import { isSnoozed, needs, type Need } from "./attention.ts";

test("port rows go to text and back without losing anything", () => {
  const lines = ["8080:80", "192.168.0.2:53:53", "192.168.0.2:53:53/udp", "9000-9010:9000-9010", "5000:5000/udp"];
  const rows = parsePortRows(lines, { "8080": "Web page" });
  assert.deepEqual(rows.map((r) => [r.name, r.host, r.proto, r.raw]), [["Web page", "8080", "tcp", undefined], ["", "53", "both", undefined], ["", "", "tcp", "9000-9010:9000-9010"], ["", "5000", "udp", undefined]]);
  assert.deepEqual(formatPortRows(rows), { ports: lines, names: { "8080": "Web page" } });
  assert.deepEqual(formatPortRows([{ name: "x", host: "80", container: "", proto: "tcp" }]).ports, []);
});

test("the web port is stored whenever another port could be taken for it", () => {
  const [dns, web] = parsePortRows(["53:53", "53:53/udp", "8081:80"]);
  assert.equal(webPortFor([web], web), "");
  assert.equal(webPortFor([dns, web], web), "8081");
  assert.equal(webPortFor([dns], undefined), "");
});

test("port problems", () => {
  const used = portUsers(new Set(["a"]), [{ id: "a", containers: [{ name: "grafana", ports: [{ public_port: 3000, type: "tcp" }] }] }, { id: "b", containers: [{ name: "x", ports: [{ public_port: 1, type: "tcp" }] }] }], [{ id: "p", name: "dns", device_id: "a", runtime: { ports: ["53:53/udp"] } }], {});
  assert.deepEqual([...used], [["53/udp", "dns"], ["3000/tcp", "grafana"]]);
  const row = (host: string, proto: "tcp" | "udp" | "both" = "tcp") => ({ name: "", host, container: "80", proto });
  assert.match(portProblem([row("3000")], 0, used)!, /used by grafana/);
  assert.equal(portProblem([row("3000", "udp")], 0, used), null);
  assert.match(portProblem([row("53", "both")], 0, used)!, /used by dns/);
  assert.match(portProblem([row("81"), row("81")], 1, used)!, /twice/);
  assert.match(portProblem([row("70000")], 0, used)!, /65535/);
  assert.equal(suggestHostPort(80, used), 8080);
  assert.equal(suggestHostPort(3000, used), 3001);
});

test("known apps are complete and can be found", () => {
  assert.equal(new Set(APPS.map((a) => a.id)).size, APPS.length);
  for (const a of APPS) {
    assert.match(a.id, /^[a-z0-9]+$/, a.name);
    for (const [, path] of a.data) assert.ok(path.startsWith("/"), a.name);
  }
  assert.deepEqual(searchApps("ads").map((a) => a.id), ["pihole", "adguard"]);
  assert.equal(imageName("docker.io/library/nginx:1.27@sha256:abc"), "nginx");
  assert.equal(imageName("localhost:5000/team/app"), "localhost:5000/team/app");
  assert.match(stopWarning("pihole/pihole:latest")!, /DNS/);
  assert.match(stopWarning("cloudflare/cloudflared")!, /tunnel/);
  assert.equal(stopWarning("me/my-dns-notes"), null);
});

test("environment helpers", () => {
  assert.equal(setEnvVar("# why\nA=1\nB=2", "A", "3"), "# why\nA=3\nB=2");
  assert.equal(setEnvVar("A=1", "C", "x"), "A=1\nC=x");
  assert.match(randomSecret(), /^[A-Za-z0-9]{32}$/);
  assert.notEqual(randomSecret(), randomSecret());
});

test("why a worker stopped", () => {
  const text = (status: string, more = {}) => whyStopped({ state: "exited", status, ...more })!.text;
  assert.equal(whyStopped({ state: "running", status: "Up 2 hours" }), null);
  assert.match(text("Exited (137) 2 hours ago", { oom_killed: true }), /^Ran out of memory 2 hours ago$/);
  assert.match(text("Exited (137) 2 hours ago"), /reason unknown/);
  assert.match(text("Exited (137) 2 hours ago", { stop_requested: true }), /^Stopped by someone/);
  assert.match(text("Exited (1) About a minute ago"), /error about a minute ago \(code 1\)/);
  assert.match(text("something else"), /reason unknown/);
});

test("copied details never hold secrets", () => {
  const out = helpDetails({
    title: "The app stopped", error: "login failed for hunter2!!", source: "GitHub repository", ports: ["8080:80"], volumes: [], memoryMB: 0, restart: "",
    env: ["DB_PASSWORD=hunter2!!", "PLAIN_NAME=Rosalind Franklin", "NODE_ENV=production", "PORT=3000", "EMPTY="],
    log: ["connecting to postgres://app:hunter2!!@db:5432/x", "Authorization: Bearer abcdef1234567890", "token ghp_abcdefghijklmnop1234 used", 'config {"password": "p@ss w0rd", "a": 1}', "hello Rosalind Franklin at rf@example.org", "GET /cb?code=zzz&x=1", "from 81.2.69.142 to 192.168.0.4", "serving photos.home.example", "NODE_ENV production on 3000"],
    hide: ["home.example", "me/private-repo"],
  });
  for (const bad of ["hunter2", "Rosalind", "abcdef1234567890", "ghp_", "p@ss", "rf@example", "code=zzz", "81.2.69.142", "home.example"]) assert.ok(!out.includes(bad), `${bad} leaked:\n${out}`);
  for (const good of ["DB_PASSWORD", "EMPTY (empty)", "production", "3000", "192.168.0.4", "8080:80"]) assert.ok(out.includes(good), `${good} missing:\n${out}`);
  assert.equal(scrub("https://user:pw@host/x", []), "https://[hidden]@host/x");
});

test("how an address is connected", () => {
  const home = { lanOnly: true, tunnelReady: true, tunnelVia: "proxy" as const, baseDomain: true, tunnelSetup: "" as const };
  assert.deepEqual([planAddress("network", home, null).method, planAddress("anyone", home, null).method, planAddress("people", home, null).method], ["direct", "tunnel", "tunnel"]);
  assert.equal(planAddress("network", home, null).public, false);
  assert.ok(planAddress("network", home, "tunnel").note);
  const bare = { ...home, tunnelReady: false, tunnelVia: "" as const };
  for (const who of ["anyone", "people"] as const) {
    const made = planAddress(who, bare, null);
    assert.deepEqual([made.method, made.createsTunnel, made.canLogin, made.blocker], ["tunnel", true, true, undefined], "a tunnel is made as part of this");
  }
  assert.equal(planAddress("network", bare, null).createsTunnel, undefined);
  assert.equal(planAddress("anyone", { ...bare, lanOnly: false }, null).method, "direct", "a public device doesn't need one");
  assert.match(planAddress("anyone", { ...bare, tunnelSetup: "no_cloudflare" }, null).blocker!, /connect Cloudflare/);
  assert.match(planAddress("anyone", { ...bare, tunnelSetup: "agent_too_old" }, null).blocker!, /update the agent/);
  const straight = { ...home, tunnelVia: "" as const };
  assert.ok(planAddress("people", straight, null).blocker, "sign-in can't sit in front of a direct tunnel");
  assert.equal(planAddress("people", straight, null).needsProxyTunnel, true);
  assert.equal(planAddress("people", { ...straight, lanOnly: false }, null).method, "direct");
});

test("every setting is in one group and can be found in everyday words", () => {
  const placed = settingsGroups.flatMap((g) => g.sections);
  assert.deepEqual([...placed].sort(), Object.keys(settingsWords).sort());
  assert.equal(settingsGroups.length, 8);
  const find = (q: string) => (Object.keys(settingsWords) as SettingsId[]).filter((id) => matchesSetting(id, q));
  assert.deepEqual(find("hot"), ["temperature"]);
  assert.deepEqual(find("dark"), ["appearance"]);
  assert.ok(find("how do I change my password").includes("security"));
  assert.ok(find("disk space").includes("images"));
  assert.ok(find("add a device").includes("join"));
  assert.deepEqual(find("zebra"), []);
});

test("what needs attention", () => {
  const dev = { id: "d", name: "pi", status: "online", maintenance: false, issues: [], containers: [], host: { capabilities: ["docker-gc"] } };
  const list = (d: object, projects: object[] = [], more = {}) => needs({ devices: [{ ...dev, ...d }] as never, projects: projects as never, isAdmin: true, canOperate: true, ...more });
  assert.deepEqual(list({}), []);
  const [disk] = list({ issues: ["Disk usage is 92%"] });
  assert.deepEqual([disk.action.do, disk.level, disk.id], ["prune", "warning", "device:d:Disk usage is #%"]);
  assert.equal(list({ issues: ["Disk usage is 98%"] })[0].level, "critical");
  assert.equal(list({ status: "offline", issues: ["Agent is not responding"] }).length, 1);
  assert.deepEqual(list({ status: "offline", maintenance: true }), []);
  const oom = { name: "photos", id: "c", kind: "oom", cause: "", project_id: "p", mem_limit: 512 * 1048576, suggest_mb: 1024 };
  const project = { id: "p", name: "photos", source: { type: "image" }, runtime: { memory_mb: 512 }, latest_deployment: null };
  assert.equal(list({ container_issues: [oom], issues: ["Containers killed for running out of memory: photos"] }, [project])[0].action.do, "memory");
  assert.equal(list({ container_issues: [oom] }, [{ ...project, source: { type: "compose" } }])[0].action.do, "open");
  assert.deepEqual(list({ container_issues: [{ ...oom, acked: true }] }, [project]), []);
  const failed = (error: string) => ({ ...project, latest_deployment: { id: "x", status: "failed", error } });
  assert.equal(list({}, [failed("port 80 is taken")]).length, 1);
  assert.equal(list({}, [failed("cancelled by admin")]).length, 0);
  assert.equal(list({}, [], { serverBackup: false }).length, 1);
});

test("a snoozed problem comes back when it is due or gets worse", () => {
  const n = (level: Need["level"]): Need => ({ id: "a", level, title: "", why: "", action: { do: "open", to: "/", label: "" } });
  const s = { a: { until: 100, level: "warning" as const } };
  assert.equal(isSnoozed(n("warning"), s, 50), true);
  assert.equal(isSnoozed(n("warning"), s, 100), false);
  assert.equal(isSnoozed(n("critical"), s, 50), false);
  assert.equal(parseEnv("").length, 0);
});
