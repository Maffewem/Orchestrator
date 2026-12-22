import { stopWarning } from "../apps";
import { confirmDialog } from "./dialogs";

/** Asks before stopping a worker and says what goes down with it, as far as that is known. */
export function confirmStop(c: { name: string; image?: string }): Promise<boolean> {
  const known = c.image ? stopWarning(c.image) : null;
  return confirmDialog({
    title: `Stop ${c.name}?`,
    message: `${known ?? "Anyone using it is disconnected, and other workers that rely on it may stop working."} Its data is kept, and it stays off until you start it again.`,
    confirmLabel: `Stop ${c.name}`,
    danger: true,
  });
}
