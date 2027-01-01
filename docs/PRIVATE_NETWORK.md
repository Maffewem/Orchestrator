# Private network between devices (Beta)

Devices on different networks can reach each other, and each other's published worker ports, through
[Cloudflare Mesh](https://developers.cloudflare.com/mesh/get-started/). Each joined device gets an
address in `100.96.0.0/12`. Traffic between devices passes through Cloudflare.

## Requirements

- 64-bit Linux (amd64 or arm64). Cloudflare publishes no Mesh client for 32-bit ARM.
- Docker on the device, with `/dev/net/tun`.
- Zero Trust set up on the Cloudflare account (the Free plan is enough).
- The token in Settings needs the Account permissions **Zero Trust: Edit**,
  **Cloudflare One Connector: WARP: Edit** and
  **Access: Organizations, Identity Providers, and Groups: Read**. If one is missing, the join error
  names the step that was refused.

## Joining

Open a device, expand **Private network** and choose **Join private network**. To reach a worker on
another joined device, use that device's Mesh address and the worker's published port.

## What the join changes

In the Cloudflare account:

- A device profile, "Orchestrator Mesh nodes", that applies only to Mesh nodes and sends only
  `100.96.0.0/12` through Cloudflare. An existing profile for Mesh nodes that sends other traffic is
  reported and left unchanged, and the join is refused.
- The Gateway proxy (TCP and UDP), unique device addresses, device-to-device traffic and ICMP are
  turned on. These are account-wide settings and affect other Cloudflare One users of the account.
  Leaving the network does not turn them off.
- One Mesh node per device.

On the device, an `orchestrator-mesh` container runs Cloudflare's client on the host network. No LAN
subnets are advertised, so two sites that use the same private range do not conflict.

## Safety

After joining, the agent keeps the container only if a Mesh address appears and the server still
answers over new connections. Otherwise it removes the container.

## Removing

**Leave** removes the container and deletes the Mesh node. Deleting a device deletes its node, but the
agent is no longer told to stop the container: remove it on the device with
`docker rm -f orchestrator-mesh`.

## Limitations

- Cloudflare documents the container with Docker's default networking; running it on the host network
  has not been verified on real hardware.
- A device that already runs the Cloudflare One client cannot be joined.
- Tailscale also uses addresses in this range. Avoid running both on one device.
- Devices that run a firewall must allow traffic from `100.96.0.0/12`.
