import { useState } from "react";
import type { Protections } from "../api";
import { Field, Toggle, inputClass } from "./ui";

/** What new projects start with; the server uses the same values. */
export const newProtections: Protections = { own_network: true, no_new_privileges: true, pids_limit: 1024 };
/** How projects from before these settings existed run until someone changes them. */
export const legacyProtections: Protections = { own_network: false, no_new_privileges: false, pids_limit: 0 };

type Choice = "own" | "named" | "default" | "host";

/** Settings that keep a container apart from the device and from other containers. */
export default function ContainerProtections({ network, setNetwork, value, onChange, ownAddress, existing }: {
  network: string;
  setNetwork: (v: string) => void;
  value: Protections;
  onChange: (v: Protections) => void;
  /** The worker has its own address on the network, which replaces these networks. */
  ownAddress: boolean;
  existing: boolean;
}) {
  const special = network === "host" || network.startsWith("container:");
  const [naming, setNaming] = useState(!!network && !special);
  const choice: Choice = special ? "host" : naming ? "named" : value.own_network ? "own" : "default";
  const pick = (c: Choice) => {
    setNaming(c === "named");
    if (c !== "host") setNetwork("");
    onChange({ ...value, own_network: c === "own" });
  };
  const hint: Record<Choice, string> = {
    own: "Other containers on the device can't reach it. Published ports, domains and tunnels work as usual.",
    named: "Projects on the same device with the same network name can reach each other by container name. It's created if it doesn't exist.",
    default: "Every container on Docker's default network can reach every port of this one, published or not.",
    host: "Set by an administrator. The container uses the device's or another container's network directly.",
  };
  return (
    <div className="rounded-xl border border-neutral-200 bg-white p-5">
      <h4 className="text-sm font-semibold">Container protections</h4>
      <p className="mt-0.5 text-xs text-neutral-500">
        Limit what a container could do if someone broke into it.{existing && " Changes apply at the next deployment."}
      </p>
      <div className="mt-4 space-y-4">
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Field label="Network" hint={ownAddress ? "Not used while the worker has its own address on the network." : hint[choice]}>
            <select className={inputClass} value={choice} disabled={ownAddress} onChange={(e) => pick(e.target.value as Choice)}>
              <option value="own">Its own network (recommended)</option>
              <option value="named">With projects I choose</option>
              <option value="default">Docker's default network</option>
              {special && <option value="host">{network}</option>}
            </select>
          </Field>
          {choice === "named" && !ownAddress && (
            <Field label="Network name" hint="Use the same name in each project that should connect.">
              <input className={inputClass} placeholder="my-apps" required value={network} onChange={(e) => setNetwork(e.target.value)} />
            </Field>
          )}
          <Field label="Process limit" hint="The most processes and threads at once, so one container can't use up the device. 0 means no limit.">
            <input className={inputClass} type="number" inputMode="numeric" min={0} value={value.pids_limit} onChange={(e) => onChange({ ...value, pids_limit: Math.max(0, Math.floor(Number(e.target.value)) || 0) })} />
          </Field>
        </div>
        <div className="flex items-center justify-between gap-6">
          <div>
            <p className="text-sm font-semibold">No extra privileges</p>
            <p className="mt-0.5 text-xs text-neutral-500">Programs can't gain more rights than they started with. Turn this off if the app needs sudo.</p>
          </div>
          <Toggle label="No extra privileges" checked={value.no_new_privileges} onChange={(v) => onChange({ ...value, no_new_privileges: v })} />
        </div>
      </div>
    </div>
  );
}
