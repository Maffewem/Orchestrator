import { Box, ShieldAlert, ShieldCheck, Lock } from "lucide-react";
import type { WSMode } from "./api";

export const MODES: { id: WSMode; icon: typeof Box; title: string; tag: string; tone: "ok" | "info" | "warn" | "bad"; sub: string; can: string[]; cannot: string[] }[] = [
  {
    id: "api", icon: Lock, title: "Orchestrator only", tag: "Default", tone: "ok",
    sub: "No Docker access. Claude creates and manages workers through its own Orchestrator key, so routing, backups and logs work as usual.",
    can: ["Create, configure and deploy projects on this device", "Set environment variables on projects it created", "Ask you to approve host mounts, privileged mode or host networking"],
    cannot: ["Touch projects it did not create", "Mount host folders or the Docker socket", "Run docker commands"],
  },
  {
    id: "proxy", icon: ShieldCheck, title: "Docker socket proxy", tag: "Read-only", tone: "info",
    sub: "A filtered Docker API in a sidecar. By default it can list and inspect containers, images, networks and volumes, and read logs, and nothing else.",
    can: ["docker ps, inspect, logs, images", "Optionally create and change containers (turn on writes)"],
    cannot: ["Exec into containers, use swarm or secrets", "Anything beyond read-only, unless you turn on writes"],
  },
  {
    id: "dind", icon: Box, title: "Sandboxed Docker-in-Docker", tag: "Sandbox", tone: "warn",
    sub: "A private Docker daemon runs in a privileged sidecar. Claude has full control of it, but it never sees the host's containers. The sidecar itself is privileged.",
    can: ["Anything Docker can do inside the sandbox", "Build and test images without touching real workers"],
    cannot: ["See or change other workers on the device", "Use the host's Docker socket"],
  },
  {
    id: "sock", icon: ShieldAlert, title: "Full Docker socket", tag: "Dangerous", tone: "bad",
    sub: "The host's Docker socket is mounted into the workspace. This is the same as root on the device.",
    can: ["Everything, on every container of this device", "Mount any host path, start privileged containers"],
    cannot: [],
  },
];
