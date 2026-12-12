package agent

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/Maffewem/Orchestrator/internal/api"
)

func TestMonitorOnlyAgent(t *testing.T) {
	a, err := New(Config{Server: "http://x", MonitorOnly: true, StatePath: t.TempDir() + "/s.json", Logger: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	h := a.hostInfo()
	if !h.MonitorOnly {
		t.Fatal("host info should say monitor-only")
	}
	for _, c := range h.Capabilities {
		switch c {
		case api.CapBackup, api.CapProxy, api.CapCompose, api.CapPreview, api.CapDisks, api.CapDedicatedIP, api.CapTunnel, api.CapStats, api.CapBladeInstall:
			t.Errorf("monitor-only agent must not offer %q", c)
		}
	}
	for _, act := range []string{api.ActionDeploy, api.ActionStart, api.ActionProxySync, api.ActionDiskFormat, api.ActionBackup} {
		res := a.execute(context.Background(), api.Command{ID: "1", Action: act})
		if res.Error == "" || !strings.Contains(res.Error, "monitor-only") {
			t.Errorf("%s should be refused, got %+v", act, res)
		}
	}
	if !monitorAllowed(api.ActionLEDIdentify) || !monitorAllowed(api.ActionDevicePower) {
		t.Error("LED identify and power must work on a monitor-only device")
	}
}

func TestHALogPath(t *testing.T) {
	for src, want := range map[string]string{"supervisor": "/supervisor/logs", "core": "/core/logs", "host": "/host/logs", "addon:self": "/addons/self/logs", "addon:5c335cd0_orchestrator_monitor": "/addons/5c335cd0_orchestrator_monitor/logs"} {
		if got, err := haLogPath(src); err != nil || got != want {
			t.Errorf("%s: %q %v", src, got, err)
		}
	}
	for _, bad := range []string{"", "addon:", "addon:../x", "network", "/core/logs", "addon:a/b"} {
		if _, err := haLogPath(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}
