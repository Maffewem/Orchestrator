# Monitor-only devices (Home Assistant OS and similar)

A monitor-only device shows up in the dashboard, with health, CPU, memory, disk, load,
temperature, uptime and LED identify, but nothing can be deployed to it. No Docker is installed,
used or required, and it is skipped by the cluster, migration and Docker clean-up features.

## Two ways to connect one

**Add-on (Home Assistant OS).** Devices, Add device, switch on *Monitor only*, then follow the
"Home Assistant add-on" tab: add `https://github.com/Maffewem/Orchestrator` as an add-on repository,
install *Orchestrator monitor*, enter the server address and join token, start it. See
`homeassistant/README.md`. The add-on downloads the agent from your server and checks it against the
checksum the server publishes.

**Install script (any normal Linux).** The same wizard prints
`curl -fsSL <server>/install.sh | sudo sh -s -- --token <token> --monitor-only`. This installs the agent
as a systemd service without Docker or git. Use it where you can get a root shell on the host
(for a Home Assistant OS box that is the developer SSH on port 22222).

## What the agent does in this mode

`--monitor-only` (or `ORCH_MONITOR_ONLY=1`) makes the agent announce only: health and hardware
metrics, thermal/fan control, LED list/identify/config, and (outside a container) agent update and
power. It refuses every other command and every container stream, and never contacts Docker.
The server refuses to create or move a project onto the device and does not raise the
"Docker engine is unreachable" warning for it.

## What Home Assistant OS limits

* **Add-ons are containers.** The agent cannot replace its own binary, so it is updated by
  updating the add-on. It has no host shell, so the device console and SSH management are not offered.
* **LEDs** are reached through the host's `/sys/class/leds`, which an add-on only sees with
  `full_access` (Protection mode off). Identify uses the Pi's activity and power LEDs this way.
  The ComputeBlade's own two RGB LEDs need either the RP1 PIO device (`/dev/pio0`, CM5) or Uptime Lab's
  blade agent (CM4); HAOS ships neither, so on HAOS expect the ordinary Pi LEDs only. This has not been
  verified on a real blade.
* **Restart and shut down** go through the Home Assistant Supervisor (the add-on asks for the
  `manager` role). The fan on a blade is controlled by Uptime Lab's blade agent, which HAOS cannot run,
  so fan control is read-only unless the blade's fan is exposed as a standard hwmon/PWM device.

## Home Assistant logs

On the device page, a monitor-only device running the add-on has a **Home Assistant logs** card: pick
Supervisor, Home Assistant Core, this add-on, DNS, Audio or Multicast and follow it live, with the same
pause, clear and filter controls as container logs. The agent reads them from the Supervisor API
(`/supervisor/logs/follow` and the equivalents for the other sources), the same lines Home Assistant shows
under Settings, System, Logs.

* **Permission:** this uses the add-on's existing `hassio_api: true` and `hassio_role: manager`. That role lets
  the add-on read any Home Assistant log, not only its own, so the dashboard restricts who may ask.
* **Who can open what:** operators and administrators can open Supervisor, Core, DNS, Audio, Multicast and this
  add-on's log. Only administrators can open the host (OS journal) log or another app's log by slug.
  Viewers cannot open any. Each open is recorded on the Activity page with the user and the source.
* Logs can contain tokens, addresses and personal data. Nothing is stored by Orchestrator; the text is passed
  through to the browser and discarded when the dialog closes.
* The agent only offers this when it runs inside the add-on (it needs the Supervisor token), so older agents
  and non-Home Assistant monitor-only devices do not show the card. Reinstall or restart the add-on after the
  server is updated so it downloads the new agent.

## Not tested

Nothing here has run on real Home Assistant OS or a ComputeBlade. Covered by unit tests: capability
trimming, command refusal, the server refusing placement, no Docker warning, the install script's
syntax, the log source whitelist and the role rules for opening logs. Untested live: the add-on build and start,
the Supervisor power calls, LEDs from inside an add-on, and the Supervisor `/follow` log endpoints with the
`Range: entries=:-N:` header (written from the Supervisor API docs, not run against a real Supervisor).
