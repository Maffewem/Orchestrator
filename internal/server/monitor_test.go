package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Maffewem/Orchestrator/internal/api"
)

func TestMonitorOnlyDevice(t *testing.T) {
	h := newHarness(t)
	reg := h.register("haos-blade")
	// A monitor-only agent sends no Docker details, which must not count as a fault.
	h.do("POST", "/api/agent/heartbeat", reg.AgentToken, api.HeartbeatRequest{Host: api.HostInfo{
		Hostname: "haos-blade", Arch: "arm64", MonitorOnly: true, Capabilities: []string{api.CapHWMetrics, api.CapLED},
	}}, &api.HeartbeatResponse{})

	var d DeviceView
	if code := h.do("GET", "/api/devices/"+reg.DeviceID, adminToken, nil, &d); code != http.StatusOK {
		t.Fatalf("get device: %d", code)
	}
	if !d.Host.MonitorOnly {
		t.Fatal("device should be monitor-only")
	}
	for _, is := range d.Issues {
		if strings.Contains(is, "Docker") {
			t.Fatalf("a monitor-only device must not warn about Docker: %v", d.Issues)
		}
	}

	body := map[string]any{
		"name": "web", "device_id": reg.DeviceID,
		"source":  map[string]any{"type": "image", "image": "nginx:alpine"},
		"runtime": map[string]any{},
	}
	if code := h.do("POST", "/api/projects", adminToken, body, nil); code != http.StatusConflict {
		t.Fatalf("a project on a monitor-only device should be refused, got %d", code)
	}
}
