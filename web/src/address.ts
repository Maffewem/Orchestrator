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
  needsTunnel?: boolean;
  note?: string;
};

export function planAddress(who: Who, d: { lanOnly: boolean; tunnelReady: boolean; tunnelVia: "" | "proxy"; baseDomain: boolean }, override: Method | null): Plan {
  const tunnelLogin = d.tunnelVia === "proxy";
  // The tunnel needs no router changes, so it is the better way in from outside. It is passed over
  // only when sign-in is wanted, the tunnel can't provide it and the device has a public address.
  const auto: Method = who === "network" ? "direct" : d.tunnelReady && !(who === "people" && !tunnelLogin && !d.lanOnly) ? "tunnel" : "direct";
  const method = override === "tunnel" && !d.tunnelReady ? "direct" : (override ?? auto);
  const plan: Plan = { method, public: method === "tunnel" || !d.lanOnly, canLogin: method === "direct" || tunnelLogin };
  if (who === "network") {
    if (method === "tunnel") plan.note = "A Cloudflare Tunnel can be reached from anywhere, so this address won't be limited to your network.";
    else if (!d.lanOnly) plan.note = "This device has a public address, so people outside your network can open it too. Ask visitors to sign in if that matters.";
    return plan;
  }
  if (method === "direct" && d.lanOnly) {
    // A device behind a router can be reached with port forwarding, but only the DNS record
    // someone adds by hand can hold the router's public address.
    plan.blocker = d.tunnelReady ? "This device only has a private address, so it can't be reached from outside that way. Use the Cloudflare Tunnel." : "This device only has a private address. To reach it from outside, set up a Cloudflare Tunnel in the device's settings first.";
    plan.needsTunnel = !d.tunnelReady;
  } else if (who === "people" && !plan.canLogin) {
    plan.blocker = "This device's tunnel goes straight to the worker, so Orchestrator can't ask people to sign in. Send the tunnel through the device proxy in the device's settings, or protect the address with Cloudflare Access.";
    plan.needsTunnel = true;
  }
  return plan;
}
