package agent

import "github.com/Maffewem/Orchestrator/internal/api"

// A monitor-only device is watched but never deployed to. It reports health, metrics, thermal
// state and its LEDs, and can restart itself or update its agent; everything that needs a
// container engine is left out, both from the capabilities it announces and from what it will run.

// monitorCaps is what a monitor-only agent offers (hardware capabilities are added separately).
func monitorCaps() []string {
	caps := []string{api.CapDiscover, api.CapFence, api.CapHWMetrics, api.CapThermal}
	// A container cannot replace its own binary (an add-on is updated from Home Assistant), and can
	// only restart the machine through the Supervisor.
	if !InContainer() {
		caps = append(caps, api.CapUpdate)
	}
	if !InContainer() || supervisorToken() != "" {
		caps = append(caps, api.CapPower)
	}
	if supervisorToken() != "" {
		caps = append(caps, api.CapStream, api.CapHALogs)
	}
	return caps
}

// monitorAllowed says whether a monitor-only agent runs a command.
func monitorAllowed(action string) bool {
	switch action {
	case api.ActionAgentUpdate, api.ActionDevicePower,
		api.ActionLEDList, api.ActionLEDIdentify, api.ActionLEDConfig:
		return true
	}
	return false
}
