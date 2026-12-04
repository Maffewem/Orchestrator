import { useEffect, useState } from "react";
import { Link } from "react-router";
import { Button, ErrorNote, Toggle } from "../../components/ui";
import { confirmDialog } from "../../components/dialogs";
import { usePoll } from "../../lib";
import { aiApi } from "./api";

const AI_CHANGED = "orch:ai-workspace-changed";

/** True once an administrator has switched AI workspaces on; the sidebar shows the entry only then. */
export function useAIWorkspaceEnabled(): boolean {
  const { data, reload } = usePoll(() => aiApi.status().catch(() => null), 60000);
  // Re-read straight away when the Settings switch changes, so the sidebar updates without a page refresh.
  useEffect(() => {
    window.addEventListener(AI_CHANGED, reload);
    return () => window.removeEventListener(AI_CHANGED, reload);
  }, [reload]);
  return !!data?.enabled;
}

/** The on/off switch, shown inside the Settings section. */
export function AIWorkspaceSetting() {
  const { data, reload } = usePoll(() => aiApi.status(), 0);
  const [error, setError] = useState<string | null>(null);
  if (!data) return null;
  const change = async (on: boolean) => {
    if (on && !(await confirmDialog({ title: "Turn on AI workspaces (Beta)?", message: "This adds a worker type that runs Claude Code in a container and can create other workers through a scoped API key. Nothing runs until you create a workspace, and you can turn it off again at any time.", confirmLabel: "Turn on" }))) return;
    if (!on && !(await confirmDialog({ title: "Turn off AI workspaces?", message: "Workspace keys stop working immediately. Existing workspace containers keep running until you delete them, and everything they created stays as ordinary workers.", confirmLabel: "Turn off", danger: true }))) return;
    try {
      setError(null);
      await aiApi.setEnabled(on);
      reload();
      window.dispatchEvent(new Event(AI_CHANGED));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };
  return (
    <div className="space-y-3 p-5 text-sm">
      <div className="flex items-center gap-3"><Toggle checked={data.enabled} onChange={change} label="Enable AI workspaces" /><span>Enable AI workspaces</span></div>
      {data.locked_by_env && <p className="text-xs text-neutral-500">This is set by the ORCH_AI_WORKSPACE environment variable on the server, which overrides the switch.</p>}
      {data.enabled && <Link to="/ai-workspaces"><Button>Open AI workspaces{data.workspaces > 0 ? ` (${data.workspaces})` : ""}</Button></Link>}
      {error && <ErrorNote>{error}</ErrorNote>}
    </div>
  );
}
