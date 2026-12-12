package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Maffewem/Orchestrator/internal/api"
)

// hardwareCaps are the capabilities this platform adds. Containers have no host to control.
func hardwareCaps() []string {
	if InContainer() {
		if hostHardware() {
			// A privileged Home Assistant add-on: the LEDs are the device's, but a shell or sshd
			// here would be the add-on's own, not the host's, so those are not offered.
			return []string{api.CapLED}
		}
		return nil
	}
	return []string{api.CapLED, api.CapConsole, api.CapSSH}
}

// hostHardware is set (ORCH_HOST_HARDWARE=1) by an add-on that runs privileged and can see the
// device's own /sys and /dev, so LEDs and fans can be driven although the agent is in a container.
func hostHardware() bool { return os.Getenv("ORCH_HOST_HARDWARE") == "1" }

// hwContainer is true when hardware control is out of reach because the agent is in a container.
func hwContainer() bool { return InContainer() && !hostHardware() }

// hw holds the hardware controllers, created on first use.
type hardware struct {
	leds  *ledCtl
	ssh   *sshCtl
	power powerCache
}

func (a *Agent) hardware() *hardware {
	a.devhwOnce.Do(func() {
		dir := filepath.Dir(a.cfg.StatePath)
		if a.cfg.StatePath == "" {
			dir = os.TempDir()
		}
		a.devhw = &hardware{leds: newLEDCtl(dir, "/sys/class/leds", hostSampler()), ssh: newSSHCtl(dir)}
	})
	return a.devhw
}

// powerSource is the blade's supply, read only while the LED profile says this device is a blade.
func (a *Agent) powerSource() *api.PowerSource {
	if hwContainer() {
		return nil
	}
	hw := a.hardware()
	hw.leds.mu.Lock()
	blade := hw.leds.cfg.Profile == api.LEDProfileBlade
	hw.leds.mu.Unlock()
	if !blade {
		return nil
	}
	return hw.power.get()
}

// identifyInfo reports whether Identify has an LED it can really flash here, and what it would flash.
func (a *Agent) identifyInfo() *api.IdentifyInfo {
	if hwContainer() {
		return &api.IdentifyInfo{Reason: "The agent runs in a container, so it cannot reach the device's LEDs. Install it as a service on the device."}
	}
	st := a.hardware().leds.list()
	if !st.Supported {
		return &api.IdentifyInfo{Reason: st.Note}
	}
	for _, l := range st.LEDs {
		if l.Role != "other" {
			if st.Profile == api.LEDProfileBlade {
				if st.Colours {
					return &api.IdentifyInfo{Available: true, Method: "Compute Blade LEDs (blue pulse)"}
				}
				return &api.IdentifyInfo{Available: true, Method: "Compute Blade identify LED"}
			}
			return &api.IdentifyInfo{Available: true, Method: "Activity and power LEDs"}
		}
	}
	return &api.IdentifyInfo{Reason: "This device has no activity or power LED the agent can flash."}
}

// startHardware runs the LED rules and the SSH trial watcher.
func (a *Agent) startHardware(ctx context.Context) {
	if hwContainer() {
		return
	}
	hw := a.hardware()
	go hw.leds.run(ctx)
	go hw.ssh.watch(ctx, a.log.Info)
}

func jsonOut(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

// hardwareCommand runs LED and SSH commands. handled is false for anything else.
func (a *Agent) hardwareCommand(ctx context.Context, c api.Command) (handled bool, out string, err error) {
	switch c.Action {
	case api.ActionLEDList, api.ActionLEDIdentify, api.ActionLEDConfig, api.ActionSSHStatus, api.ActionSSHCheck, api.ActionSSHConfig, api.ActionSSHConfirm, api.ActionSSHKey:
	default:
		return false, "", nil
	}
	if hwContainer() {
		return true, "", errors.New("this agent runs in a container, so it cannot control the device's LEDs or SSH; install it as a service on the device")
	}
	hw := a.hardware()
	switch c.Action {
	case api.ActionLEDList:
		out, err = jsonOut(hw.leds.list())
	case api.ActionLEDIdentify:
		if c.Args["stop"] == "1" {
			hw.leds.identifyOff()
			break
		}
		secs, _ := strconv.Atoi(c.Args["seconds"])
		var only []string
		if l := c.Args["led"]; l != "" {
			only = []string{l}
		}
		// The LEDs flash in the background so the command queue is not held up.
		if secs, err = hw.leds.identifyRun(secs, only); err == nil {
			out = strconv.Itoa(secs)
		}
	case api.ActionLEDConfig:
		var cfg api.LEDConfig
		if err = json.Unmarshal([]byte(c.Args["config"]), &cfg); err == nil {
			err = hw.leds.setConfig(cfg)
		}
	case api.ActionSSHStatus:
		out, err = jsonOut(hw.ssh.status(ctx))
	case api.ActionSSHCheck:
		var s api.SSHSettings
		if err = json.Unmarshal([]byte(c.Args["settings"]), &s); err == nil {
			var ck api.SSHCheck
			if ck, err = hw.ssh.check(ctx, s); err == nil {
				out, err = jsonOut(ck)
			}
		}
	case api.ActionSSHConfig:
		var s api.SSHSettings
		if err = json.Unmarshal([]byte(c.Args["settings"]), &s); err == nil {
			trial, _ := strconv.Atoi(c.Args["trial"])
			out, err = hw.ssh.apply(ctx, s, c.Args["confirm"] == "1", trial)
		}
	case api.ActionSSHConfirm:
		out, err = hw.ssh.confirm(ctx, c.Args["revert"] == "1")
	case api.ActionSSHKey:
		switch c.Args["op"] {
		case "add":
			out, err = hw.ssh.addKey(c.Args["user"], c.Args["key"])
		case "remove":
			out, err = hw.ssh.removeKey(ctx, c.Args["user"], c.Args["fingerprint"], c.Args["confirm"] == "1")
		default:
			err = errors.New("ssh.key needs op add or remove")
		}
	}
	return true, strings.TrimSpace(out), err
}
