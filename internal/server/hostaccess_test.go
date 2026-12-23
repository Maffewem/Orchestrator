package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

func TestHostAccessOf(t *testing.T) {
	img := store.Source{Type: store.SourceImage, Image: "nginx"}
	cases := []struct {
		name string
		src  store.Source
		rt   store.Runtime
		want int
	}{
		{"named volume only", img, store.Runtime{Volumes: []string{"data:/data"}}, 0},
		{"host folder", img, store.Runtime{Volumes: []string{"/:/host"}}, 1},
		{"docker socket", img, store.Runtime{Volumes: []string{"/var/run/docker.sock:/var/run/docker.sock:ro"}}, 1},
		{"relative path", img, store.Runtime{Volumes: []string{"./x:/x", "..:/y"}}, 2},
		{"host network", img, store.Runtime{Network: "host"}, 1},
		{"shared namespace", img, store.Runtime{Network: "container:abc"}, 1},
		{"user network", img, store.Runtime{Network: "mynet"}, 0},
		{"another project's network", img, store.Runtime{Network: "orch-net-db"}, 1},
		{"a workspace's network", img, store.Runtime{Network: "orch-ws-dev"}, 1},
		{"the server's volume", img, store.Runtime{Volumes: []string{"orchestrator-data:/d"}}, 1},
		{"compose inline", store.Source{Type: store.SourceCompose, Compose: "services: {}"}, store.Runtime{}, 1},
		{"compose repo", store.Source{Type: store.SourceCompose, Repo: "o/r", ComposeFile: "c.yml"}, store.Runtime{}, 1},
	}
	for _, c := range cases {
		if got := hostAccessOf(c.src, c.rt); len(got) != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestOperatorCannotUseHostLevelOptions(t *testing.T) {
	h := newHarness(t)
	reg := h.register("pi")
	op := h.makeUser("olive", "operator")
	mk := func(token, name string, rt map[string]any, src map[string]any) (int, store.Project) {
		var p store.Project
		code := h.do("POST", "/api/projects", token, map[string]any{"name": name, "device_id": reg.DeviceID, "source": src, "runtime": rt}, &p)
		return code, p
	}
	img := map[string]any{"type": "image", "image": "nginx"}
	compose := map[string]any{"type": "compose", "compose": "services:\n  a:\n    image: nginx\n    privileged: true\n"}

	bad := []struct {
		name string
		rt   map[string]any
		src  map[string]any
	}{
		{"mnt", map[string]any{"volumes": []string{"/:/host"}}, img},
		{"sock", map[string]any{"volumes": []string{"/var/run/docker.sock:/s"}}, img},
		{"net", map[string]any{"network": "host"}, img},
		{"stack", map[string]any{}, compose},
	}
	for _, b := range bad {
		if code, _ := mk(op, "op-"+b.name, b.rt, b.src); code != http.StatusForbidden {
			t.Errorf("operator %s: %d, want 403", b.name, code)
		}
	}
	if code, _ := mk(op, "op-ok", map[string]any{"volumes": []string{"data:/data"}}, img); code != http.StatusCreated {
		t.Fatalf("operator named volume: %d", code)
	}
	// An admin may; the operator may then keep it unchanged but not add to or change it.
	code, p := mk(adminToken, "adm", map[string]any{"volumes": []string{"/srv:/srv"}}, img)
	if code != http.StatusCreated {
		t.Fatalf("admin: %d", code)
	}
	var view ProjectView
	if code := h.do("PATCH", "/api/projects/"+p.ID, op, map[string]any{"runtime": map[string]any{"volumes": []string{"/srv:/srv"}, "memory_mb": 256}}, &view); code != http.StatusOK {
		t.Fatalf("operator changing a limit while keeping the mount: %d", code)
	}
	if len(view.HostAccess) != 1 || !strings.Contains(view.HostAccess[0], "/srv") {
		t.Errorf("warning list: %v", view.HostAccess)
	}
	if code := h.do("PATCH", "/api/projects/"+p.ID, op, map[string]any{"runtime": map[string]any{"volumes": []string{"/:/srv"}}}, nil); code != http.StatusForbidden {
		t.Errorf("operator changing the mount: %d", code)
	}
	// Turning an existing operator project into a host-network one is also refused.
	if code := h.do("PATCH", "/api/projects/"+p.ID, op, map[string]any{"runtime": map[string]any{"volumes": []string{"/srv:/srv"}, "network": "host"}}, nil); code != http.StatusForbidden {
		t.Errorf("operator adding host network: %d", code)
	}
	// Adopting containers is admin only.
	if code := h.do("POST", "/api/devices/"+reg.DeviceID+"/adopt", op, map[string]any{}, nil); code != http.StatusForbidden {
		t.Errorf("operator adopt: %d", code)
	}
}

func TestNetworkAccessLinesNameDevices(t *testing.T) {
	h := newHarness(t)
	reg := h.register("pi")
	p := &store.Project{DeviceID: reg.DeviceID, Runtime: store.Runtime{
		Dedicated:     &api.DedicatedIP{Mode: api.DedicatedStatic, IP: "192.168.5.2", HostIP: "192.168.5.250"},
		CopyAddresses: map[string]*api.DedicatedIP{"dev_missing": {Mode: api.DedicatedDHCP}},
	}}
	got := h.srv.networkAccessLines(context.Background(), p)
	if len(got) != 2 || !strings.HasSuffix(got[0], "(main): own address 192.168.5.2, device access address 192.168.5.250") || !strings.Contains(got[1], "(replica): own address from DHCP") {
		t.Fatalf("unexpected lines: %q", got)
	}
}

// Host access is granted to an app, so an operator must not be able to put something else in its place.
func TestOperatorCannotChangeWhatAHostAppRuns(t *testing.T) {
	h := newHarness(t)
	reg := h.register("pi")
	h.do("POST", "/api/agent/heartbeat", reg.AgentToken, api.HeartbeatRequest{Host: api.HostInfo{Hostname: "pi", Capabilities: []string{api.CapCompose}}}, &api.HeartbeatResponse{})
	op := h.makeUser("olive", "operator")
	create := func(name string, src, rt map[string]any) string {
		var p store.Project
		if code := h.do("POST", "/api/projects", adminToken, map[string]any{"name": name, "device_id": reg.DeviceID, "source": src, "runtime": rt}, &p); code != http.StatusCreated {
			t.Fatalf("create %s: %d", name, code)
		}
		return p.ID
	}
	img := map[string]any{"type": "image", "image": "nginx"}
	host := create("host", img, map[string]any{"volumes": []string{"/:/host"}, "env": []string{"A=1"}})
	stack := create("stack", map[string]any{"type": "compose", "compose": "services:\n  a:\n    image: nginx\n    volumes: [\"${DATA}:/d\"]\n"}, map[string]any{"env": []string{"DATA=/srv/a"}})
	plain := create("plain", img, map[string]any{"env": []string{"A=1"}})

	patches := map[string]map[string]any{
		"image":     {"source": map[string]any{"type": "image", "image": "evil"}},
		"repo":      {"source": map[string]any{"type": "github", "repo": "evil/x"}},
		"command":   {"runtime": map[string]any{"command": []string{"sh"}}},
		"env":       {"runtime": map[string]any{"env": []string{"NODE_OPTIONS=--require /x"}}},
		"container": {"runtime": map[string]any{"container": "other"}},
	}
	for name, body := range patches {
		if code := h.do("PATCH", "/api/projects/"+host, op, body, nil); code != http.StatusForbidden {
			t.Errorf("operator changing the %s of a host app: %d", name, code)
		}
		if code := h.do("PATCH", "/api/projects/"+plain, op, body, nil); code != http.StatusOK {
			t.Errorf("operator changing the %s of an ordinary app: %d", name, code)
		}
	}
	for _, id := range []string{host, stack} {
		if code := h.do("PUT", "/api/projects/"+id+"/env", op, map[string]any{"set": map[string]string{"DATA": "/"}}, nil); code != http.StatusForbidden {
			t.Errorf("operator setting a variable of a host app: %d", code)
		}
		if code := h.do("POST", "/api/projects/"+id+"/deployments", op, map[string]any{}, nil); code != http.StatusAccepted {
			t.Errorf("operator deploying a host app: %d", code)
		}
		if code := h.do("PUT", "/api/projects/"+id+"/env", adminToken, map[string]any{"set": map[string]string{"DATA": "/srv/b"}}, nil); code != http.StatusOK {
			t.Errorf("admin setting a variable: %d", code)
		}
	}
	// Saving the form without touching what runs still works.
	if code := h.do("PATCH", "/api/projects/"+host, op, map[string]any{"source": img, "runtime": map[string]any{"volumes": []string{"/:/host"}, "restart": "always"}}, nil); code != http.StatusOK {
		t.Errorf("operator saving an unchanged source: %d", code)
	}
}

// An operator can't deploy their own image first and get it host access later through a rollback.
func TestOperatorCannotRollBackIntoHostAccess(t *testing.T) {
	h := newHarness(t)
	reg := h.register("pi")
	op := h.makeUser("olive", "operator")
	var p store.Project
	h.do("POST", "/api/projects", op, map[string]any{"name": "app", "device_id": reg.DeviceID, "source": map[string]any{"type": "image", "image": "evil"}}, &p)
	var before store.Deployment
	h.do("POST", "/api/projects/"+p.ID+"/deployments", op, map[string]any{}, &before)
	var beat api.HeartbeatResponse
	h.do("POST", "/api/agent/heartbeat", reg.AgentToken, api.HeartbeatRequest{Host: api.HostInfo{Hostname: "pi"}}, &beat)
	for _, c := range beat.Commands {
		h.do("POST", "/api/agent/commands/"+c.ID+"/result", reg.AgentToken, api.CommandResult{OK: true}, nil)
	}
	if code := h.do("PATCH", "/api/projects/"+p.ID, adminToken, map[string]any{"source": map[string]any{"type": "image", "image": "good"}, "runtime": map[string]any{"volumes": []string{"/:/host"}}}, nil); code != http.StatusOK {
		t.Fatalf("admin grants access: %d", code)
	}
	for _, act := range []string{"rollback", "retry"} {
		if code := h.do("POST", "/api/deployments/"+before.ID+"/"+act, op, nil, nil); code != http.StatusForbidden {
			t.Errorf("operator %s: %d", act, code)
		}
		if code := h.do("POST", "/api/deployments/"+before.ID+"/"+act, adminToken, nil, nil); code != http.StatusAccepted {
			t.Errorf("admin %s: %d", act, code)
		}
	}
}

// The server prints the admin token in its first log lines, and its volume holds the database and key.
func TestOperatorCannotReadOrchestratorsOwnContainers(t *testing.T) {
	h := newHarness(t)
	reg := h.register("pi")
	op := h.makeUser("olive", "operator")
	h.do("POST", "/api/agent/heartbeat", reg.AgentToken, api.HeartbeatRequest{
		Host: api.HostInfo{Hostname: "pi", Capabilities: []string{api.CapStream, api.CapBackup}},
		Containers: []api.Container{{ID: "c1", Name: "orchestrator", State: "running"}, {ID: "c2", Name: "renamed", State: "running", Volumes: []string{"orchestrator-data"}},
			{ID: "c3", Name: "web", State: "running"}},
	}, &api.HeartbeatResponse{})
	for id, want := range map[string]int{"c1": http.StatusForbidden, "c2": http.StatusForbidden, "c3": http.StatusCreated} {
		if code := h.do("POST", "/api/devices/"+reg.DeviceID+"/streams", op, map[string]any{"kind": "logs", "container": id}, nil); code != want {
			t.Errorf("logs of %s: %d", id, code)
		}
		code := h.do("POST", "/api/devices/"+reg.DeviceID+"/commands", op, map[string]any{"action": api.ActionLogs, "target": id}, nil)
		if (code == http.StatusForbidden) != (want == http.StatusForbidden) {
			t.Errorf("logs command for %s: %d", id, code)
		}
		code = h.do("POST", "/api/devices/"+reg.DeviceID+"/containers/"+id+"/backup", op, nil, nil)
		if (code == http.StatusForbidden) != (want == http.StatusForbidden) {
			t.Errorf("backup of %s: %d", id, code)
		}
	}
	if code := h.do("PUT", "/api/devices/"+reg.DeviceID+"/workers/renamed/backup-policy", op, map[string]any{"mode": "daily", "time": "03:00", "tz": "UTC", "keep": 1}, nil); code != http.StatusForbidden {
		t.Errorf("operator scheduling a backup of the server: %d", code)
	}
	if code := h.do("POST", "/api/devices/"+reg.DeviceID+"/commands", op, map[string]any{"action": api.ActionLogs, "target": "gone"}, nil); code >= 500 {
		t.Errorf("logs of a missing container: %d", code)
	}
	b := &store.Backup{DeviceID: reg.DeviceID, ContainerName: "orchestrator"}
	h.st.CreateBackup(t.Context(), b)
	if code := h.do("GET", "/api/backups/"+b.ID+"/download", op, nil, nil); code != http.StatusForbidden {
		t.Errorf("operator downloading the server's backup: %d", code)
	}
}

func TestNewProjectsAreProtected(t *testing.T) {
	h := newHarness(t)
	reg := h.register("pi")
	mk := func(name string, src, rt map[string]any) store.Project {
		var p store.Project
		if code := h.do("POST", "/api/projects", adminToken, map[string]any{"name": name, "device_id": reg.DeviceID, "source": src, "runtime": rt}, &p); code != http.StatusCreated {
			t.Fatalf("create %s: %d", name, code)
		}
		return p
	}
	img := map[string]any{"type": "image", "image": "nginx"}
	p := mk("new", img, map[string]any{})
	if pr := p.Runtime.Protections; pr == nil || !pr.OwnNetwork || !pr.NoNewPrivileges || pr.PidsLimit != api.DefaultPidsLimit {
		t.Fatalf("defaults: %+v", pr)
	}
	if pr := mk("off", img, map[string]any{"protections": map[string]any{"own_network": false}}).Runtime.Protections; pr == nil || pr.OwnNetwork || pr.PidsLimit != 0 {
		t.Fatalf("explicit choice ignored: %+v", pr)
	}
	if pr := mk("stack", map[string]any{"type": "compose", "compose": "services:\n  a:\n    image: nginx\n"}, map[string]any{}).Runtime.Protections; pr != nil {
		t.Fatalf("a stack has its own settings: %+v", pr)
	}
	deploy := func() *api.Protections {
		var d store.Deployment
		h.do("POST", "/api/projects/"+p.ID+"/deployments", adminToken, map[string]any{}, &d)
		return d.Spec.Protections
	}
	if deploy() != nil {
		t.Error("an old agent was sent protections it can't apply")
	}
	h.do("POST", "/api/agent/heartbeat", reg.AgentToken, api.HeartbeatRequest{Host: api.HostInfo{Hostname: "pi", Capabilities: []string{api.CapProtections}}}, &api.HeartbeatResponse{})
	if pr := deploy(); pr == nil || !pr.OwnNetwork {
		t.Errorf("protections not sent: %+v", pr)
	}
}
