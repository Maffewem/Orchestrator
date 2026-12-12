# Orchestrator monitor for Home Assistant OS

Home Assistant OS owns the device, so Orchestrator cannot install Docker or a systemd service
there. This add-on runs the agent in **monitor-only** mode instead: the device shows up in the
Orchestrator dashboard with its health, CPU, memory, disk, temperature and (where the hardware
allows) LED identify, and nothing can be deployed to it.

## Install

1. In Orchestrator open **Devices → Add device**, choose **Monitor only** and copy the join token.
2. In Home Assistant open **Settings → Add-ons → Add-on store → ⋮ → Repositories** and add
   `https://github.com/Maffewem/Orchestrator`.
3. Install **Orchestrator monitor**, fill in the server address (for example
   `http://192.168.0.184:8080`) and the join token, switch on **Start on boot**, and start it.

The add-on asks for full hardware access (so it can reach the LEDs, fan and sensors) and the
Supervisor "manager" role (so Restart and Shut down in the dashboard work). Turn **Protection mode**
off for the add-on if the LEDs do not respond.

## What works and what does not

See `docs/MONITOR_ONLY.md`.
