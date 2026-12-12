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
