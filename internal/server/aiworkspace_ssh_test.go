package server

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/Maffewem/Orchestrator/internal/store"
)

func TestCleanSSHKeys(t *testing.T) {
	good := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPlaceholderPlaceholderPlaceholder123 me@laptop"
	out, err := cleanSSHKeys([]string{good, " " + good + " ", ""})
	if err != nil || len(out) != 1 {
		t.Fatalf("got %v, %v", out, err)
	}
	for _, bad := range []string{
		`command="rm -rf /" ` + good,
		"from=\"1.2.3.4\" " + good,
		"ssh-ed25519 AAAA\nssh-ed25519 BBBB",
		"not a key",
	} {
		if _, err := cleanSSHKeys([]string{bad}); err == nil {
			t.Fatalf("%q should be refused", bad)
		}
	}
}

func TestApplyWorkspaceSSH(t *testing.T) {
	env := map[string]string{}
	set := func(k, v string) { env[k] = v }
	rt := store.Runtime{Ports: []string{}}
	applyWorkspaceSSH(nil, &rt, set)
	if len(rt.Ports) != 0 || env["ORCH_SSH_KEYS"] != "" {
		t.Fatal("nil config must publish nothing")
	}
	c := &store.WorkspaceSSH{Enabled: true, Port: 2222, Keys: []string{"ssh-ed25519 AAAA k"}}
	applyWorkspaceSSH(c, &rt, set)
	if len(rt.Ports) != 1 || rt.Ports[0] != "127.0.0.1:2222:2222" {
		t.Fatalf("default must bind localhost: %v", rt.Ports)
	}
	b, _ := base64.StdEncoding.DecodeString(env["ORCH_SSH_KEYS"])
	if !strings.Contains(string(b), "ssh-ed25519") {
		t.Fatal("keys not passed")
	}
	rt.Ports = nil
	c.LAN = true
	applyWorkspaceSSH(c, &rt, set)
	if rt.Ports[0] != "2222:2222" {
		t.Fatalf("lan: %v", rt.Ports)
	}
	c.Enabled = false
	rt.Ports = nil
	applyWorkspaceSSH(c, &rt, set)
	if len(rt.Ports) != 0 || env["ORCH_SSH_KEYS"] != "" {
		t.Fatal("disabled must publish nothing")
	}
}
