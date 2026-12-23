package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

type keyFixture struct {
	h          *harness
	one, two   api.RegisterResponse
	web, other store.Project
}

func newKeyFixture(t *testing.T) *keyFixture {
	h := newHarness(t)
	f := &keyFixture{h: h, one: h.register("one"), two: h.register("two")}
	mk := func(name, dev string) (p store.Project) {
		if code := h.do("POST", "/api/projects", adminToken, map[string]any{"name": name, "device_id": dev, "source": map[string]any{"type": "image", "image": "nginx"},
			"runtime": map[string]any{"env": []string{"SECRET=hunter2"}, "volumes": []string{name + "-data:/data"}}}, &p); code != http.StatusCreated {
			t.Fatalf("create %s: %d", name, code)
		}
		return p
	}
	f.web, f.other = mk("web", f.one.DeviceID), mk("other", f.two.DeviceID)
	beat := func(r api.RegisterResponse, p store.Project) {
		h.do("POST", "/api/agent/heartbeat", r.AgentToken, api.HeartbeatRequest{Host: api.HostInfo{Hostname: "x", Capabilities: []string{api.CapStream, api.CapBackup}},
			Containers: []api.Container{{ID: "c-" + p.Name, Name: p.Name, State: "running", Labels: map[string]string{"orchestrator.project": p.ID}},
				{ID: "loose-" + p.Name, Name: "loose", State: "running"}, {ID: "own-" + p.Name, Name: "orchestrator", State: "running"}}}, &api.HeartbeatResponse{})
	}
	beat(f.one, f.web)
	beat(f.two, f.other)
	return f
}

func (f *keyFixture) key(t *testing.T, access map[string]any) string {
	t.Helper()
	var v struct{ Token string }
	if code := f.h.do("POST", "/api/api-keys", adminToken, map[string]any{"name": "k", "access": access}, &v); code != http.StatusCreated {
		t.Fatalf("create key: %d", code)
	}
	return v.Token
}

// A key for deploying one project can do that and nothing else.
func TestLimitedKeyDeploysOneProject(t *testing.T) {
	f := newKeyFixture(t)
	k := f.key(t, map[string]any{"permissions": []string{"deploy"}, "projects": []string{f.web.ID}})
	web, other, dev := "/api/projects/"+f.web.ID, "/api/projects/"+f.other.ID, "/api/devices/"+f.one.DeviceID
	for _, c := range []struct {
		method, path string
		body         any
		want         int
	}{
		{"GET", web, nil, 200},
		{"POST", web + "/deployments", map[string]any{}, 202},
		{"GET", web + "/deployments", nil, 200},
		{"GET", other, nil, 403},
		{"POST", other + "/deployments", map[string]any{}, 403},
		{"PUT", web + "/env", map[string]any{"set": map[string]string{"A": "1"}}, 403},
		{"PATCH", web, map[string]any{"source": map[string]any{"type": "image", "image": "evil"}}, 403},
		{"DELETE", web, nil, 403},
		{"POST", "/api/projects", map[string]any{}, 403},
		{"GET", dev, nil, 403},
		{"POST", dev + "/commands", map[string]any{"action": "container.stop", "target": "c-web"}, 403},
		{"POST", dev + "/streams", map[string]any{"kind": "logs", "container": "c-web"}, 403},
		{"GET", "/api/overview", nil, 403},
		{"GET", "/api/events", nil, 403},
		{"GET", "/api/settings", nil, 403},
		{"GET", "/api/backups", nil, 403},
		{"GET", "/api/api-keys", nil, 403},
	} {
		if code := f.h.do(c.method, c.path, k, c.body, nil); code != c.want {
			t.Errorf("%s %s: %d, want %d", c.method, c.path, code, c.want)
		}
	}
	// Lists show only what the key covers, and variables without their values.
	var ps []ProjectView
	f.h.do("GET", "/api/projects", k, nil, &ps)
	if len(ps) != 1 || ps[0].ID != f.web.ID || strings.Join(ps[0].Runtime.Env, "") != "SECRET=" {
		t.Errorf("projects: %+v", ps)
	}
	var ds []store.Deployment
	f.h.do("POST", other+"/deployments", adminToken, map[string]any{}, nil)
	f.h.do("GET", "/api/deployments", k, nil, &ds)
	if len(ds) != 1 || ds[0].ProjectID != f.web.ID || strings.Contains(strings.Join(ds[0].Spec.Env, ""), "hunter2") {
		t.Errorf("deployments: %+v", ds)
	}
	var cs []fleetContainer
	f.h.do("GET", "/api/containers", k, nil, &cs)
	if len(cs) != 1 || cs[0].Name != "web" {
		t.Errorf("containers: %+v", cs)
	}
	var devs []DeviceView
	f.h.do("GET", "/api/devices", k, nil, &devs)
	if len(devs) != 0 {
		t.Errorf("a key for one project sees %d devices", len(devs))
	}
	var all []store.Deployment
	f.h.do("GET", "/api/deployments", adminToken, nil, &all)
	for _, d := range all {
		if d.ProjectID == f.other.ID {
			if code := f.h.do("POST", "/api/deployments/"+d.ID+"/retry", k, nil, nil); code != 403 {
				t.Errorf("retrying another project's deployment: %d", code)
			}
		}
	}
}

func TestLimitedKeyContainers(t *testing.T) {
	f := newKeyFixture(t)
	perms := []string{"logs", "control", "backups"}
	byProject := f.key(t, map[string]any{"permissions": perms, "projects": []string{f.web.ID}})
	byDevice := f.key(t, map[string]any{"permissions": perms, "devices": []string{f.one.DeviceID}})
	one, two := "/api/devices/"+f.one.DeviceID, "/api/devices/"+f.two.DeviceID
	for _, c := range []struct {
		name, key, dev, target string
		ok                     bool
	}{
		{"own project", byProject, one, "c-web", true},
		{"unmanaged container", byProject, one, "loose-web", false},
		{"other device", byProject, two, "c-other", false},
		{"any on its device", byDevice, one, "loose-web", true},
		{"device key elsewhere", byDevice, two, "c-other", false},
	} {
		check := func(what string, code int) {
			if (code < 300) != c.ok {
				t.Errorf("%s, %s: %d", c.name, what, code)
			}
		}
		check("restart", f.h.do("POST", c.dev+"/commands", c.key, map[string]any{"action": api.ActionRestart, "target": c.target}, nil))
		check("logs", f.h.do("POST", c.dev+"/streams", c.key, map[string]any{"kind": "logs", "container": c.target}, nil))
	}
	for _, body := range []map[string]any{{"action": api.ActionRemove, "target": "c-web"}, {"action": api.ActionUpdate, "target": "c-web"}, {"action": api.ActionStop, "target": "own-web"}} {
		if code := f.h.do("POST", one+"/commands", byDevice, body, nil); code != 403 {
			t.Errorf("%v: %d", body, code)
		}
	}
	for _, kind := range []string{"shell", "console", "halogs"} {
		if code := f.h.do("POST", one+"/streams", byDevice, map[string]any{"kind": kind, "container": "c-web"}, nil); code != 403 {
			t.Errorf("%s: %d", kind, code)
		}
	}
	// Someone else's log stream stays theirs.
	var st struct{ ID string }
	f.h.do("POST", one+"/streams", adminToken, map[string]any{"kind": "logs", "container": "c-web"}, &st)
	if code := f.h.do("GET", "/api/streams/"+st.ID+"/output", byProject, nil, nil); code != 403 {
		t.Errorf("reading another's stream: %d", code)
	}
	mine, theirs := &store.Backup{DeviceID: f.one.DeviceID, ContainerName: "web"}, &store.Backup{DeviceID: f.two.DeviceID, ContainerName: "other"}
	f.h.st.CreateBackup(t.Context(), mine)
	f.h.st.CreateBackup(t.Context(), theirs)
	var bs []store.Backup
	f.h.do("GET", "/api/backups", byProject, nil, &bs)
	if len(bs) != 1 || bs[0].ID != mine.ID {
		t.Errorf("backups: %+v", bs)
	}
	if code := f.h.do("DELETE", "/api/backups/"+theirs.ID, byProject, nil, nil); code != 403 {
		t.Errorf("deleting another project's backup: %d", code)
	}
}

func TestLimitedKeySettings(t *testing.T) {
	f := newKeyFixture(t)
	web := "/api/projects/" + f.web.ID
	k := f.key(t, map[string]any{"permissions": []string{"settings"}, "projects": []string{f.web.ID}})
	rt := func(m map[string]any) map[string]any { return map[string]any{"runtime": m} }
	for name, c := range map[string]struct {
		body map[string]any
		want int
	}{
		"memory":             {rt(map[string]any{"memory_mb": 128}), 200},
		"variables":          {rt(map[string]any{"env": []string{"A=1"}}), 403},
		"host folder":        {rt(map[string]any{"volumes": []string{"/:/h"}}), 403},
		"another's volume":   {rt(map[string]any{"volumes": []string{"other-data:/d"}}), 403},
		"own new volume":     {rt(map[string]any{"volumes": []string{"web-data:/data", "web-cache:/c"}}), 200},
		"shared network":     {rt(map[string]any{"network": "shared"}), 403},
		"rename":             {map[string]any{"name": "other2"}, 403},
		"container takeover": {rt(map[string]any{"container": "loose"}), 403},
		"other device":       {map[string]any{"device_id": f.two.DeviceID}, 403},
	} {
		var v ProjectView
		if code := f.h.do("PATCH", web, k, c.body, &v); code != c.want {
			t.Errorf("%s: %d, want %d", name, code, c.want)
		} else if code == 200 && strings.Contains(strings.Join(v.Runtime.Env, ""), "hunter2") {
			t.Errorf("%s: the answer shows a variable's value", name)
		}
	}
	p, _ := f.h.st.GetProject(t.Context(), f.web.ID)
	if strings.Join(p.Runtime.Env, "") != "SECRET=hunter2" {
		t.Errorf("variables were changed: %v", p.Runtime.Env)
	}
	// A key for a device can create there, but not over a container that already exists.
	d := f.key(t, map[string]any{"permissions": []string{"settings"}, "devices": []string{f.one.DeviceID}})
	mk := func(name, dev string) int {
		return f.h.do("POST", "/api/projects", d, map[string]any{"name": name, "device_id": dev, "source": map[string]any{"type": "image", "image": "nginx"}}, nil)
	}
	if a, b, c := mk("fresh", f.one.DeviceID), mk("fresh2", f.two.DeviceID), mk("loose", f.one.DeviceID); a != 201 || b != 403 || c != 403 {
		t.Errorf("create: %d %d %d", a, b, c)
	}
	// Variables and deploying are separate permissions.
	e := f.key(t, map[string]any{"permissions": []string{"env"}})
	set := map[string]any{"set": map[string]string{"A": "1"}, "redeploy": true}
	if code := f.h.do("PUT", web+"/env", e, set, nil); code != 403 {
		t.Errorf("redeploy without the permission: %d", code)
	}
	delete(set, "redeploy")
	if code := f.h.do("PUT", web+"/env", e, set, nil); code != 200 {
		t.Errorf("set a variable: %d", code)
	}
}

func TestLimitedKeyAddressesAndEditing(t *testing.T) {
	f := newKeyFixture(t)
	if k := f.key(t, map[string]any{"addresses": []string{"203.0.113.0/24"}}); f.h.do("GET", "/api/projects", k, nil, nil) != 403 {
		t.Error("key used from another address")
	}
	if k := f.key(t, map[string]any{"addresses": []string{"127.0.0.1", "::1"}}); f.h.do("GET", "/api/projects", k, nil, nil) != 200 {
		t.Error("key refused from its own address")
	}
	for _, bad := range []map[string]any{{"permissions": []string{"root"}}, {"projects": []string{"prj_missing"}}, {"devices": []string{" "}}, {"addresses": []string{"home"}}} {
		if code := f.h.do("POST", "/api/api-keys", adminToken, map[string]any{"name": "x", "access": bad}, nil); code != 400 {
			t.Errorf("%v: %d", bad, code)
		}
	}
	// A key with a whole role keeps working, and can be limited later without a new key.
	var old struct {
		Key   store.APIKey
		Token string
	}
	f.h.do("POST", "/api/api-keys", adminToken, map[string]any{"name": "old", "role": "operator"}, &old)
	if code := f.h.do("GET", "/api/overview", old.Token, nil, nil); code != 200 {
		t.Fatalf("operator key: %d", code)
	}
	var k store.APIKey
	if code := f.h.do("PATCH", "/api/api-keys/"+old.Key.ID, adminToken, map[string]any{"access": map[string]any{"projects": []string{f.web.ID}}}, &k); code != 200 || k.Role != store.RoleLimited || !k.Access.Can("view") {
		t.Fatalf("limit: %d %+v", code, k)
	}
	if code := f.h.do("GET", "/api/overview", old.Token, nil, nil); code != 403 {
		t.Errorf("after limiting: %d", code)
	}
	if code := f.h.do("PATCH", "/api/api-keys/"+old.Key.ID, old.Token, map[string]any{"role": "admin"}, nil); code != 403 {
		t.Errorf("a key widening itself: %d", code)
	}
	// Deleting the only project a key covers must not widen it.
	f.h.do("DELETE", "/api/projects/"+f.web.ID, adminToken, nil, nil)
	var ps []ProjectView
	f.h.do("GET", "/api/projects", old.Token, nil, &ps)
	if len(ps) != 0 {
		t.Errorf("key widened after its project was deleted: %d projects", len(ps))
	}
}

// Every route in the table must exist, and must never be one that needs an administrator.
func TestLimitedRoutesAreReal(t *testing.T) {
	h := newHarness(t)
	h.srv.Handler()
	roles := map[string]string{}
	for _, r := range h.srv.routes {
		roles[r.Pattern] = r.Role
	}
	for p := range limitedRoutes {
		if roles[p] == "" || roles[p] == store.RoleAdmin || keyForbidden(p) {
			t.Errorf("%s: role %q", p, roles[p])
		}
	}
}
