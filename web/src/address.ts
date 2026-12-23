// Turns "who should be able to open it?" into how the address is connected.

export type Who = "network" | "people" | "anyone";
export type Method = "tunnel" | "direct";

export type Plan = {
  method: Method;
  /** People outside the network can reach it. */
  public: boolean;
  /** Orchestrator's own sign-in can sit in front of it. */
  canLogin: boolean;
  /** Why this choice can't work yet. */
  blocker?: string;
  /** Setting this up creates the device's Cloudflare Tunnel. */
  createsTunnel?: boolean;
  /** The device's tunnel has to go through its proxy before people can be asked to sign in. */
  needsProxyTunnel?: boolean;
  note?: string;
};

/** Why a device without a tunnel can't be given one from here; "" when it can. */
export type TunnelSetup = "" | "no_cloudflare" | "agent_too_old";

export function planAddress(who: Who, device: { lanOnly: boolean; tunnelReady: boolean; tunnelVia: "" | "proxy"; baseDomain: boolean; tunnelSetup: TunnelSetup }, override: Method | null): Plan {
  // A device behind a router is given a tunnel as part of this, going through the proxy so that
  // visitors can be asked to sign in. One with a public address doesn't need one.
  const create = !device.tunnelReady && device.tunnelSetup === "" && device.lanOnly && who !== "network";
  const d = create ? { ...device, tunnelReady: true, tunnelVia: "proxy" as const } : device;
  const tunnelLogin = d.tunnelVia === "proxy";
  // The tunnel needs no router changes, so it is the better way in from outside. It is passed over
  // only when sign-in is wanted, the tunnel can't provide it and the device has a public address.
  const auto: Method = who === "network" ? "direct" : d.tunnelReady && !(who === "people" && !tunnelLogin && !d.lanOnly) ? "tunnel" : "direct";
  const method = override === "tunnel" && !d.tunnelReady ? "direct" : (override ?? auto);
  const plan: Plan = { method, public: method === "tunnel" || !d.lanOnly, canLogin: method === "direct" || tunnelLogin };
  if (create && method === "tunnel") plan.createsTunnel = true;
  if (who === "network") {
    if (method === "tunnel") plan.note = "A Cloudflare Tunnel can be reached from anywhere, so this address won't be limited to your network.";
    else if (!d.lanOnly) plan.note = "This device has a public address, so people outside your network can open it too. Ask visitors to sign in if that matters.";
    return plan;
  }
  if (method === "direct" && d.lanOnly) {
    // A device behind a router can be reached with port forwarding, but only the DNS record
    // someone adds by hand can hold the router's public address.
    const why = d.tunnelSetup === "agent_too_old" ? "update the agent on this device from the Updates page" : "connect Cloudflare in Settings";
    plan.blocker = d.tunnelReady ? "This device only has a private address, so it can't be reached from outside that way. Use the Cloudflare Tunnel." : `This device only has a private address. To reach it from outside, ${why}, then come back here.`;
  } else if (who === "people" && !plan.canLogin) {
    plan.blocker = "This device's tunnel goes straight to the worker, so Orchestrator can't ask people to sign in until it goes through the device proxy. That applies to every address on this tunnel.";
    plan.needsProxyTunnel = true;
  }
  return plan;
}
