package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

func TestDiskKeysReachOnlyTheirDeviceAndAreNotKeptInHistory(t *testing.T) {
	h := newHarness(t)
	var settings struct {
		JoinToken string `json:"join_token"`
	}
	h.do("GET", "/api/settings", adminToken, nil, &settings)
	host := api.HostInfo{Hostname: "pi", Arch: "arm64", Capabilities: []string{api.CapDisks, api.CapDiskCrypt}}
	var reg api.RegisterResponse
	h.do("POST", "/api/agent/register", "", api.RegisterRequest{JoinToken: settings.JoinToken, Name: "pi", Host: host}, &reg)

	var made struct {
		ID          string            `json:"id"`
		Args        map[string]string `json:"args"`
		RecoveryKey string            `json:"recovery_key"`
	}
	if code := h.do("POST", "/api/devices/"+reg.DeviceID+"/disks/encrypt", adminToken, map[string]string{"mountpoint": "/mnt/private", "size_gb": "8"}, &made); code != http.StatusAccepted {
		t.Fatal(code)
	}
	if made.RecoveryKey == "" || made.Args["disk_key"] != "" || made.Args["disk_recovery"] != "" {
		t.Fatalf("response: %+v", made)
	}
	beat := func(hi api.HostInfo) []api.Command {
		var res api.HeartbeatResponse
		h.do("POST", "/api/agent/heartbeat", reg.AgentToken, api.HeartbeatRequest{Host: hi}, &res)
		return res.Commands
	}
	cmds := beat(host)
	if len(cmds) != 1 || cmds[0].Args["disk_key"] == "" || cmds[0].Args["disk_recovery"] != made.RecoveryKey {
		t.Fatalf("agent got %+v", cmds)
	}
	key, uuid := cmds[0].Args["disk_key"], cmds[0].Args["uuid"]
	h.do("POST", "/api/agent/commands/"+made.ID+"/result", reg.AgentToken, api.CommandResult{OK: true}, nil)
	stored, err := h.st.GetCommand(context.Background(), made.ID)
	if err != nil || stored.Args["disk_key"] != "" {
		t.Fatal(err, stored.Args)
	}

	// After a restart the disk is locked, and the server unlocks it.
	host.Encrypted = []api.EncryptedMount{{UUID: uuid, Mountpoint: "/mnt/private", File: true}}
	cmds = beat(host)
	if len(cmds) != 1 || cmds[0].Action != api.ActionDiskUnlock || cmds[0].Args["disk_key"] != key || cmds[0].Args["disk_recovery"] != "" {
		t.Fatalf("unlock: %+v", cmds)
	}
	// Another device claiming the same disk gets nothing.
	var other api.RegisterResponse
	h.do("POST", "/api/agent/register", "", api.RegisterRequest{JoinToken: settings.JoinToken, Name: "other", Host: host}, &other)
	var res api.HeartbeatResponse
	h.do("POST", "/api/agent/heartbeat", other.AgentToken, api.HeartbeatRequest{Host: host}, &res)
	if len(res.Commands) != 0 {
		t.Fatalf("other device got %+v", res.Commands)
	}
}

func TestEncryptedDataOnlyMovesToAMatchingDisk(t *testing.T) {
	dev := func(name string, unlocked ...bool) *store.Device {
		d := &store.Device{Name: name}
		for _, u := range unlocked {
			d.Host.Encrypted = []api.EncryptedMount{{Mountpoint: "/mnt/private", Unlocked: u}}
		}
		return d
	}
	p := &store.Project{Name: "photos"}
	p.Runtime.Volumes = []string{"/mnt/private/photos:/data", "cache:/cache"}
	src := dev("a", true)
	if err := encryptedProblem(p, src, dev("b", true)); err != nil {
		t.Error(err)
	}
	for _, dst := range []*store.Device{dev("c"), dev("d", false)} {
		if encryptedProblem(p, src, dst) == nil {
			t.Error("moved to", dst.Name)
		}
	}
	p.Runtime.Volumes = []string{"/mnt/private-else:/data"}
	if err := encryptedProblem(p, src, dev("c")); err != nil {
		t.Error("a folder outside the disk is not encrypted", err)
	}
}
