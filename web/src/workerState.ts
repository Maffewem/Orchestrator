// Docker's state and exit code, in words. The code alone often doesn't say who or what stopped a
// container, so anything unproven is reported as unknown instead of guessed.

export type StoppedContainer = { state: string; status: string; oom_killed?: boolean; stop_requested?: boolean; exit_inspected?: boolean; unstable?: boolean };

/** Why a container isn't running; null while it is running normally. */
export function whyStopped(c: StoppedContainer): { text: string; bad: boolean } | null {
  if (c.unstable) return { text: c.oom_killed ? "Keeps restarting: it runs out of memory" : "Keeps stopping and restarting", bad: true };
  if (c.state === "running") return null;
  if (c.state === "restarting") return { text: "Stopped, and Docker is starting it again", bad: true };
  if (c.state === "paused") return { text: "Paused", bad: false };
  if (c.state === "created") return { text: "Created but never started", bad: false };
  if (c.state === "dead") return { text: "Docker couldn't remove or restart it", bad: true };
  const m = /Exited \((\d+)\)\s*(.*)/.exec(c.status);
  const when = m?.[2] ? ` ${m[2].replace(/^About /, "about ").replace(/^Less /, "less ")}` : "";
  const code = m ? Number(m[1]) : -1;
  if (c.oom_killed) return { text: `Ran out of memory${when}`, bad: true };
  if (c.stop_requested) return { text: `Stopped by someone${when}`, bad: false };
  switch (code) {
    case -1:
      return { text: "Not running, reason unknown", bad: false };
    case 0:
      return { text: `Finished without an error${when}`, bad: false };
    case 143:
      return { text: `Stopped when asked to${when}`, bad: false };
    case 137:
      return { text: `Forced to stop${when}, reason unknown`, bad: false };
    case 126:
    case 127:
      return { text: `Its start command doesn't work, stopped${when}`, bad: true };
    case 139:
      return { text: `The app crashed${when}`, bad: true };
  }
  return { text: `The app stopped with an error${when} (code ${code})`, bad: true };
}
