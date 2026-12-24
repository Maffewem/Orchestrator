// How a device in maintenance looks wherever devices are listed: amber, with a wrench and the reason.
import { type Device } from "../api";
import { maintenanceReason } from "../lib";
import { HealthBadge } from "./ui";

/** An amber stripe and tint that pick the device out when scanning a list. */
export const maintenanceRow = "bg-amber-50/70 shadow-[inset_4px_0_0_#f59e0b] hover:bg-amber-50";

// Maintenance takes the place of the usual health badge: a device being worked on is expected to
// be unplugged, so it isn't shown as a red "Offline". Real problems while it is up still show.
export function MaintenanceStatus({ d }: { d: Device }) {
  return (
    <>
      <span className="inline-flex shrink-0 items-center rounded-md bg-amber-500 px-2 py-0.5 text-xs font-semibold text-black">
        In maintenance{d.status === "offline" ? " · offline" : ""}
      </span>
      {d.status === "online" && d.health !== "ok" && <HealthBadge health={d.health} status={d.status} />}
    </>
  );
}

export function MaintenanceDetail({ d }: { d: Device }) {
  const reason = maintenanceReason(d.maintenance_note);
  const until = d.maintenance_until ? `until ${new Date(d.maintenance_until).toLocaleString([], { weekday: "short", hour: "2-digit", minute: "2-digit" })}` : "";
  const text = [reason, until].filter(Boolean).join(" · ");
  return text ? <p className="mt-1 text-xs font-medium text-amber-700">{text}</p> : null;
}
