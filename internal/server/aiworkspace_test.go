package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

type wsFixture struct {
	h      *harness
	device string
	reg    api.RegisterResponse
}

func newWSFixture(t *testing.T) *wsFixture {
	t.Helper()
	t.Setenv("ORCH_AI_WORKSPACE", "")
	h := newHarness(t)
	reg := h.register("pi")
	h.do("POST", "/api/agent/heartbeat", reg.AgentToken, api.HeartbeatRequest{Host: api.HostInfo{Hostname: "pi", Capabilities: []string{api.CapWorkspace, api.CapPreview, api.CapStream}}}, &api.HeartbeatResponse{})
	return &wsFixture{h: h, device: reg.DeviceID, reg: reg}
}

func (f *wsFixture) create(t *testing.T, name, mode string, extra map[string]any) (int, wsView) {
	t.Helper()
	body := map[string]any{"name": name, "device_id": f.device, "credential_kind": "api_key", "credential": "sk-ant-test-123", "mode": mode, "server_url": "http://orch.test:8080"}
	for k, v := range extra {
		body[k] = v
	}
	var v wsView
	code := f.h.do("POST", "/api/ai-workspaces", adminToken, body, &v)
	return code, v
}

func (f *wsFixture) key(t *testing.T, ws wsView) string {
	t.Helper()
	// The key is shown to the workspace only, through its environment.
	p, err := f.h.st.GetProject(t.Context(), ws.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range p.Runtime.Env {
		if tok, ok := strings.CutPrefix(l, "ORCH_API_KEY="); ok {
			return tok
		}
	}
	t.Fatal("workspace has no key in its environment")
	return ""
}

func TestAIWorkspaceOffByDefault(t *testing.T) {
	f := newWSFixture(t)
	var st struct {
		Enabled bool `json:"enabled"`
	}
	if code := f.h.do("GET", "/api/ai-workspace", adminToken, nil, &st); code != 200 || st.Enabled {
		t.Fatalf("status: %d %+v", code, st)
	}
	if code, _ := f.create(t, "dev", "api", nil); code != http.StatusNotFound {
		t.Fatalf("create while off: %d", code)
	}
	if code := f.h.do("GET", "/api/ai-workspaces", adminToken, nil, nil); code != http.StatusNotFound {
		t.Fatalf("list while off: %d", code)
	}
	// Only administrators can switch it on, and the environment variable overrides the setting.
	op := f.h.makeUser("olly", "operator")
	if code := f.h.do("PUT", "/api/settings/ai-workspace", op, map[string]any{"enabled": true}, nil); code != http.StatusForbidden {
		t.Fatalf("operator toggle: %d", code)
	}
	t.Setenv("ORCH_AI_WORKSPACE", "0")
	if code := f.h.do("PUT", "/api/settings/ai-workspace", adminToken, map[string]any{"enabled": true}, nil); code != http.StatusConflict {
		t.Fatalf("toggle under env override: %d", code)
	}
}

func TestAIWorkspaceModes(t *testing.T) {
	f := newWSFixture(t)
	f.h.do("PUT", "/api/settings/ai-workspace", adminToken, map[string]any{"enabled": true}, nil)

	// Default mode: no Docker access, credential stored sealed, scoped key in the environment.
	code, ws := f.create(t, "dev", "", map[string]any{"cpus": 2, "memory_mb": 4096})
	if code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	p, _ := f.h.st.GetProject(t.Context(), ws.ProjectID)
	if p.Runtime.CPUs != 2 || p.Runtime.MemoryMB != 4096 || p.Runtime.Privileged || ws.Config.SidecarID != "" {
		t.Fatalf("limits/sidecar: %+v %+v", p.Runtime, ws.Config)
	}
	env := strings.Join(p.Runtime.Env, "\n")
	if !strings.Contains(env, "ANTHROPIC_API_KEY=sk-ant-test-123") || strings.Contains(env, "DOCKER_HOST") {
		t.Fatalf("env: %s", env)
	}
	if hostAccessOf(p.Source, p.Runtime) != nil {
		t.Fatalf("api mode must not use host-level options: %v", hostAccessOf(p.Source, p.Runtime))
	}
	// The API never returns the credential, even to administrators.
	var got struct {
		Workspace wsView `json:"workspace"`
	}
	f.h.do("GET", "/api/ai-workspaces/"+ws.ID, adminToken, nil, &got)
	if b := got.Workspace.Project.Runtime.Env; strings.Contains(strings.Join(b, ""), "sk-ant") {
		t.Fatalf("credential leaked: %v", b)
	}
	if code, _ := f.create(t, "dev", "api", nil); code != http.StatusConflict {
		t.Fatalf("duplicate: %d", code)
	}

	// Socket proxy: read-only by default, with a sidecar on a private network.
	code, px := f.create(t, "px", "proxy", nil)
	if code != http.StatusCreated || px.Config.SidecarID == "" {
		t.Fatalf("proxy: %d %+v", code, px.Config)
	}
	side, _ := f.h.st.GetProject(t.Context(), px.Config.SidecarID)
	if !strings.Contains(strings.Join(side.Runtime.Env, " "), "POST=0") || !strings.Contains(strings.Join(side.Runtime.Env, " "), "EXEC=0") {
		t.Fatalf("proxy should be read-only: %v", side.Runtime.Env)
	}
	pp, _ := f.h.st.GetProject(t.Context(), px.ProjectID)
	if !strings.Contains(strings.Join(pp.Runtime.Env, " "), "DOCKER_HOST=tcp://px-docker:2375") || pp.Runtime.Network != "orch-ws-px" {
		t.Fatalf("proxy workspace: %v %q", pp.Runtime.Env, pp.Runtime.Network)
	}
	// Switch it to writes, then to the sandbox, then back to API-only: the sidecar follows.
	if code := f.h.do("PATCH", "/api/ai-workspaces/"+px.ID, adminToken, map[string]any{"proxy_writes": true}, nil); code != 200 {
		t.Fatalf("writes: %d", code)
	}
	side, _ = f.h.st.GetProject(t.Context(), px.Config.SidecarID)
	if !strings.Contains(strings.Join(side.Runtime.Env, " "), "POST=1") {
		t.Fatalf("writes not applied: %v", side.Runtime.Env)
	}
	if code := f.h.do("PATCH", "/api/ai-workspaces/"+px.ID, adminToken, map[string]any{"mode": "dind"}, nil); code != 200 {
		t.Fatalf("dind: %d", code)
	}
	updated, _ := f.h.st.GetAIWorkspace(t.Context(), px.ID)
	dind, _ := f.h.st.GetProject(t.Context(), updated.Config.SidecarID)
	if !dind.Runtime.Privileged || dind.Name != "px-dind" {
		t.Fatalf("dind sidecar: %+v", dind)
	}
	if code := f.h.do("PATCH", "/api/ai-workspaces/"+px.ID, adminToken, map[string]any{"mode": "api"}, nil); code != 200 {
		t.Fatalf("api: %d", code)
	}
	if _, err := f.h.st.GetProject(t.Context(), updated.Config.SidecarID); err == nil {
		t.Fatal("the sidecar should be removed when the mode no longer needs it")
	}

	// The host socket needs an explicit confirmation.
	if code, _ := f.create(t, "root", "sock", nil); code != http.StatusBadRequest {
		t.Fatalf("sock without confirmation: %d", code)
	}
	code, sk := f.create(t, "root", "sock", map[string]any{"confirm_root": true})
	if code != http.StatusCreated {
		t.Fatalf("sock: %d", code)
	}
	sp, _ := f.h.st.GetProject(t.Context(), sk.ProjectID)
	if !strings.Contains(strings.Join(sp.Runtime.Volumes, " "), "/var/run/docker.sock:/var/run/docker.sock") {
		t.Fatalf("socket not mounted: %v", sp.Runtime.Volumes)
	}
	// Only administrators manage workspaces.
	op := f.h.makeUser("olly", "operator")
	if code := f.h.do("POST", "/api/ai-workspaces", op, map[string]any{"name": "x"}, nil); code != http.StatusForbidden {
		t.Fatalf("operator create: %d", code)
	}
}

func TestAIWorkspaceScopedKey(t *testing.T) {
	f := newWSFixture(t)
	f.h.do("PUT", "/api/settings/ai-workspace", adminToken, map[string]any{"enabled": true}, nil)
	_, ws := f.create(t, "dev", "api", nil)
	_, other := f.create(t, "other", "api", nil)
	key, otherKey := f.key(t, ws), f.key(t, other)

	var self map[string]any
	if code := f.h.do("GET", "/api/workspace/self", key, nil, &self); code != 200 || self["name"] != "dev" {
		t.Fatalf("self: %d %v", code, self)
	}
	// Everything outside its own projects is closed, including what operators normally may do.
	for _, c := range [][2]string{{"GET", "/api/projects"}, {"GET", "/api/devices"}, {"GET", "/api/settings"}, {"GET", "/api/projects/" + ws.ProjectID},
		{"GET", "/api/ai-workspaces"}, {"POST", "/api/devices/" + f.device + "/streams"}, {"GET", "/api/api-keys"}} {
		if code := f.h.do(c[0], c[1], key, map[string]any{}, nil); code != http.StatusForbidden {
			t.Fatalf("%s %s: %d", c[0], c[1], code)
		}
	}
	// It creates a project on its own device, and only on its own device.
	in := map[string]any{"name": "notes", "device_id": "dev_other", "source": map[string]any{"type": "image", "image": "nginx:1.27"}, "runtime": map[string]any{"ports": []string{"8081:80"}}}
	if code := f.h.do("POST", "/api/workspace/projects", key, in, nil); code != http.StatusForbidden {
		t.Fatalf("other device: %d", code)
	}
	in["device_id"] = f.device
	var made struct{ ID string }
	if code := f.h.do("POST", "/api/workspace/projects", key, in, &made); code != http.StatusCreated || made.ID == "" {
		t.Fatalf("create: %d", code)
	}
	var mine []map[string]any
	f.h.do("GET", "/api/workspace/projects", key, nil, &mine)
	if len(mine) != 1 {
		t.Fatalf("mine: %v", mine)
	}
	// It can use its own project but not the other workspace's, nor the workspace's own container.
	if code := f.h.do("GET", "/api/projects/"+made.ID, key, nil, nil); code != 200 {
		t.Fatalf("get own: %d", code)
	}
	for _, id := range []string{ws.ProjectID, other.ProjectID} {
		if code := f.h.do("GET", "/api/projects/"+id+"/env", key, nil, nil); code != http.StatusForbidden {
			t.Fatalf("foreign env %s: %d", id, code)
		}
	}
	if code := f.h.do("GET", "/api/projects/"+made.ID, otherKey, nil, nil); code != http.StatusForbidden {
		t.Fatalf("other workspace's key on my project: %d", code)
	}
	if code := f.h.do("PATCH", "/api/projects/"+made.ID, key, map[string]any{"device_id": "dev_elsewhere"}, nil); code != http.StatusForbidden {
		t.Fatalf("move: %d", code)
	}

	// The environment endpoint keeps comments and order, and sets or removes single variables.
	if code := f.h.do("PUT", "/api/projects/"+made.ID+"/env", key, map[string]any{"set": map[string]string{"A": "1", "B": "2"}}, nil); code != 200 {
		t.Fatalf("set env: %d", code)
	}
	f.h.do("PUT", "/api/projects/"+made.ID+"/env", key, map[string]any{"set": map[string]string{"A": "9"}, "unset": []string{"B"}}, nil)
	var list struct {
		Vars []envVar `json:"vars"`
	}
	f.h.do("GET", "/api/projects/"+made.ID+"/env", key, nil, &list)
	if len(list.Vars) != 1 || list.Vars[0].Name != "A" || list.Vars[0].Value != "9" {
		t.Fatalf("env: %+v", list.Vars)
	}
	if code := f.h.do("PUT", "/api/projects/"+made.ID+"/env", key, map[string]any{"set": map[string]string{"bad name": "x"}}, nil); code != http.StatusBadRequest {
		t.Fatalf("bad name: %d", code)
	}
	if code := f.h.do("POST", "/api/projects/"+made.ID+"/deployments", key, nil, nil); code != http.StatusAccepted {
		t.Fatalf("deploy: %d", code)
	}

	// Host-level options are refused; the workspace may ask, an administrator decides.
	host := map[string]any{"name": "data", "source": map[string]any{"type": "image", "image": "nginx:1.27"}, "runtime": map[string]any{"volumes": []string{"/srv/data:/data"}}}
	if code := f.h.do("POST", "/api/workspace/projects", key, host, nil); code != http.StatusForbidden {
		t.Fatalf("host mount: %d", code)
	}
	var ap store.AIApproval
	if code := f.h.do("POST", "/api/workspace/approvals", key, map[string]any{"kind": "project.create", "payload": host}, &ap); code != http.StatusAccepted || ap.Status != "pending" || !strings.Contains(ap.Summary, "/srv/data") {
		t.Fatalf("request: %d %+v", code, ap)
	}
	if code := f.h.do("POST", "/api/ai-workspaces/"+ws.ID+"/approvals/"+ap.ID, key, map[string]any{"decision": "approve"}, nil); code != http.StatusForbidden {
		t.Fatalf("a workspace approving itself: %d", code)
	}
	if code := f.h.do("POST", "/api/ai-workspaces/"+ws.ID+"/approvals/"+ap.ID, adminToken, map[string]any{"decision": "approve"}, nil); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	if code := f.h.do("POST", "/api/ai-workspaces/"+ws.ID+"/approvals/"+ap.ID, adminToken, map[string]any{"decision": "approve"}, nil); code != http.StatusConflict {
		t.Fatalf("approve twice: %d", code)
	}
	f.h.do("GET", "/api/workspace/projects", key, nil, &mine)
	if len(mine) != 2 {
		t.Fatalf("approved project should belong to the workspace: %v", mine)
	}

	// Everything it did is in the audit trail, marked as the workspace's.
	var audit []store.AIAudit
	f.h.do("GET", "/api/ai-workspaces/"+ws.ID+"/audit", adminToken, nil, &audit)
	seen := map[string]bool{}
	for _, a := range audit {
		seen[a.Action] = true
	}
	for _, want := range []string{"workspace.created", "project.created", "approval.requested", "approval.approved", "project.refused"} {
		if !seen[want] {
			t.Errorf("audit lacks %s: %+v", want, audit)
		}
	}

	// Turning the feature off, or deleting the workspace, kills the key at once.
	f.h.do("PUT", "/api/settings/ai-workspace", adminToken, map[string]any{"enabled": false}, nil)
	if code := f.h.do("GET", "/api/workspace/self", key, nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("key with feature off: %d", code)
	}
	f.h.do("PUT", "/api/settings/ai-workspace", adminToken, map[string]any{"enabled": true}, nil)
	if code := f.h.do("DELETE", "/api/ai-workspaces/"+ws.ID, adminToken, nil, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if code := f.h.do("GET", "/api/workspace/self", key, nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("key after delete: %d", code)
	}
	// Projects it created remain as ordinary workers.
	if code := f.h.do("GET", "/api/projects/"+made.ID, adminToken, nil, nil); code != 200 {
		t.Fatalf("created project after delete: %d", code)
	}
	// And a workspace key can never be minted by hand or used as an ordinary operator key.
	if code := f.h.do("POST", "/api/api-keys", adminToken, map[string]any{"name": "x", "role": "workspace"}, nil); code != http.StatusBadRequest {
		t.Fatalf("mint workspace key: %d", code)
	}
	_, orphan, _ := f.h.st.CreateWorkspaceKey(t.Context(), "orphan", "t")
	if code := f.h.do("GET", "/api/devices", orphan, nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("orphan workspace key: %d", code)
	}
}

func TestProjectEnvViewerMasked(t *testing.T) {
	f := newWSFixture(t)
	h := f.h
	var p struct{ ID string }
	h.do("POST", "/api/projects", adminToken, map[string]any{"name": "app", "device_id": f.device, "source": map[string]any{"type": "image", "image": "nginx"}, "runtime": map[string]any{"env": []string{"# note", "TOKEN=secret"}}}, &p)
	viewer := h.makeUser("vic", "viewer")
	var list struct {
		Vars   []envVar `json:"vars"`
		Masked bool     `json:"masked"`
	}
	h.do("GET", "/api/projects/"+p.ID+"/env", viewer, nil, &list)
	if !list.Masked || len(list.Vars) != 1 || list.Vars[0].Value != "" {
		t.Fatalf("viewer: %+v", list)
	}
	if code := h.do("PUT", "/api/projects/"+p.ID+"/env", viewer, map[string]any{"set": map[string]string{"A": "b"}}, nil); code != http.StatusForbidden {
		t.Fatalf("viewer put: %d", code)
	}
	h.do("PUT", "/api/projects/"+p.ID+"/env", adminToken, map[string]any{"set": map[string]string{"TOKEN": "new"}}, nil)
	got, _ := h.st.GetProject(t.Context(), p.ID)
	if len(got.Runtime.Env) != 2 || got.Runtime.Env[0] != "# note" || got.Runtime.Env[1] != "TOKEN=new" {
		t.Fatalf("comments and order must survive: %v", got.Runtime.Env)
	}
}

func TestAIWorkspaceClaudeUpkeep(t *testing.T) {
	f := newWSFixture(t)
	f.h.do("PUT", "/api/settings/ai-workspace", adminToken, map[string]any{"enabled": true}, nil)
	_, ws := f.create(t, "dev", "api", nil)
	key := f.key(t, ws)
	type reply struct {
		AutoUpdate   bool   `json:"auto_update"`
		AutoRelaunch bool   `json:"auto_relaunch"`
		Request      string `json:"request"`
	}
	report := func(v, latest string) reply {
		var r reply
		if code := f.h.do("POST", "/api/workspace/claude", key, map[string]any{"version": v, "latest": latest, "state": "idle"}, &r); code != 200 {
			t.Fatalf("report: %d", code)
		}
		return r
	}
	// Updating is on by default, and a report with nothing queued gets no request.
	if r := report("2.0.1", "2.0.2"); !r.AutoUpdate || r.AutoRelaunch || r.Request != "" {
		t.Fatalf("defaults: %+v", r)
	}
	// Queueing needs a running workspace, and only administrators may do it.
	body := map[string]any{"action": "update"}
	if code := f.h.do("POST", "/api/ai-workspaces/"+ws.ID+"/claude", adminToken, body, nil); code != http.StatusConflict {
		t.Fatalf("stopped workspace: %d", code)
	}
	f.h.do("POST", "/api/agent/heartbeat", f.reg.AgentToken, api.HeartbeatRequest{Host: api.HostInfo{Hostname: "pi", Capabilities: []string{api.CapWorkspace, api.CapPreview, api.CapStream}},
		Containers: []api.Container{{ID: "c1", Name: ws.Container, State: "running"}}}, &api.HeartbeatResponse{})
	if code := f.h.do("POST", "/api/ai-workspaces/"+ws.ID+"/claude", f.h.makeUser("olly", "operator"), body, nil); code != http.StatusForbidden {
		t.Fatalf("operator: %d", code)
	}
	if code := f.h.do("POST", "/api/ai-workspaces/"+ws.ID+"/claude", adminToken, map[string]any{"action": "rm -rf"}, nil); code != http.StatusBadRequest {
		t.Fatalf("bad action: %d", code)
	}
	if code := f.h.do("POST", "/api/ai-workspaces/"+ws.ID+"/claude", adminToken, map[string]any{"action": "update", "keep_updated": false, "auto_relaunch": true}, nil); code != 200 {
		t.Fatalf("queue: %d", code)
	}
	// The request is handed over once, together with the new settings.
	if r := report("2.0.1", "2.0.2"); r.Request != "update" || r.AutoUpdate || !r.AutoRelaunch {
		t.Fatalf("after queue: %+v", r)
	}
	if r := report("2.0.2", "2.0.2"); r.Request != "" {
		t.Fatalf("request repeated: %+v", r)
	}
	var got struct {
		Workspace wsView `json:"workspace"`
	}
	f.h.do("GET", "/api/ai-workspaces/"+ws.ID, adminToken, nil, &got)
	if c := got.Workspace.Config.Claude; c == nil || c.Version != "2.0.2" || c.UpdatedAt == 0 {
		t.Fatalf("status: %+v", c)
	}
	// The schedule queues updates only for workspaces that keep Claude up to date.
	f.h.srv.claudeUpdatePass(t.Context())
	if r := report("2.0.2", "2.0.2"); r.Request != "" {
		t.Fatalf("opted-out workspace was queued: %+v", r)
	}
	f.h.do("POST", "/api/ai-workspaces/"+ws.ID+"/claude", adminToken, map[string]any{"keep_updated": true}, nil)
	f.h.srv.claudeUpdatePass(t.Context())
	if r := report("2.0.2", "2.0.2"); r.Request != "update" {
		t.Fatalf("scheduled: %+v", r)
	}
}

func TestAIWorkspaceReadAll(t *testing.T) {
	f := newWSFixture(t)
	f.h.do("PUT", "/api/settings/ai-workspace", adminToken, map[string]any{"enabled": true}, nil)
	_, ws := f.create(t, "dev", "api", nil)
	_, other := f.create(t, "other", "api", nil)
	key := f.key(t, ws)
	otherKey := f.key(t, other)

	// Off by default.
	if code := f.h.do("GET", "/api/projects", key, nil, nil); code != http.StatusForbidden {
		t.Fatalf("list while off: %d", code)
	}
	if code := f.h.do("PATCH", "/api/ai-workspaces/"+ws.ID, adminToken, map[string]any{"read_all": true}, nil); code != 200 {
		t.Fatalf("turn on: %d", code)
	}
	if code := f.h.do("GET", "/api/projects", key, nil, nil); code != 200 {
		t.Fatalf("list: %d", code)
	}
	// Another workspace's container is readable, but its key is masked.
	var env struct {
		Vars   []struct{ Name, Value string }
		Masked bool
	}
	if code := f.h.do("GET", "/api/projects/"+other.ProjectID+"/env", key, nil, &env); code != 200 || !env.Masked {
		t.Fatalf("env: %d %+v", code, env)
	}
	for _, v := range env.Vars {
		if v.Value != "" {
			t.Fatalf("secret leaked: %s", v.Name)
		}
	}
	var ds []struct{ Spec struct{ Env []string } }
	f.h.do("GET", "/api/projects/"+other.ProjectID+"/deployments", key, nil, &ds)
	for _, d := range ds {
		for _, e := range d.Spec.Env {
			if strings.Contains(e, otherKey) || strings.Contains(e, "sk-ant") {
				t.Fatalf("deployment env leaked: %s", e)
			}
		}
	}
	// Writes stay closed.
	for _, c := range [][2]string{{"PATCH", "/api/projects/" + other.ProjectID}, {"PUT", "/api/projects/" + other.ProjectID + "/env"}, {"DELETE", "/api/projects/" + other.ProjectID}, {"POST", "/api/projects/" + other.ProjectID + "/deployments"}} {
		if code := f.h.do(c[0], c[1], key, map[string]any{}, nil); code != http.StatusForbidden {
			t.Fatalf("%s %s: %d", c[0], c[1], code)
		}
	}
	if code := f.h.do("GET", "/api/devices", key, nil, nil); code != http.StatusForbidden {
		t.Fatalf("devices: %d", code)
	}
	var audit []struct{ Action string }
	f.h.do("GET", "/api/ai-workspaces/"+ws.ID+"/audit", adminToken, nil, &audit)
	found := false
	for _, a := range audit {
		found = found || a.Action == "workspace.read_all"
	}
	if !found {
		t.Fatalf("no audit entry: %v", audit)
	}
}

func TestAIWorkspaceUserEnv(t *testing.T) {
	f := newWSFixture(t)
	f.h.do("PUT", "/api/settings/ai-workspace", adminToken, map[string]any{"enabled": true}, nil)
	code, ws := f.create(t, "env-ws", "api", nil)
	if code != 201 && code != 200 {
		t.Fatalf("create: %d", code)
	}
	url := "/api/ai-workspaces/" + ws.ID + "/env"
	// Reserved names are refused.
	for _, bad := range []string{"ANTHROPIC_API_KEY=x", "ORCH_API_KEY=x", "DOCKER_HOST=tcp://x"} {
		if code := f.h.do("PUT", url, adminToken, map[string]any{"env": []string{bad}}, nil); code != 400 {
			t.Fatalf("%s: want 400, got %d", bad, code)
		}
	}
	var out struct{ Env []string }
	if code := f.h.do("PUT", url, adminToken, map[string]any{"env": []string{"# note", "GH_TOKEN=abc", "FOO=bar"}}, &out); code != 200 {
		t.Fatalf("put: %d", code)
	}
	p, _ := f.h.st.GetProject(t.Context(), ws.ProjectID)
	have := strings.Join(p.Runtime.Env, "\n")
	for _, want := range []string{"GH_TOKEN=abc", "FOO=bar", "ANTHROPIC_API_KEY=sk-ant-test-123", "ORCH_API_KEY="} {
		if !strings.Contains(have, want) {
			t.Fatalf("missing %q in %q", want, have)
		}
	}
	if strings.Contains(strings.Join(out.Env, "\n"), "ANTHROPIC_API_KEY") {
		t.Fatalf("reserved variables must not be listed: %v", out.Env)
	}
}
