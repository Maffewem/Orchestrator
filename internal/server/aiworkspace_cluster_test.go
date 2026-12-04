package server

import (
	"net/http"
	"testing"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

func TestAIWorkspaceClusterPlacementPolicyAndFollow(t *testing.T) {
	f := newWSFixture(t)
	ctx := t.Context()
	f.h.do("PUT", "/api/settings/ai-workspace", adminToken, map[string]any{"enabled": true}, nil)
	two := f.h.register("pi-two")
	f.h.do("POST", "/api/agent/heartbeat", two.AgentToken, api.HeartbeatRequest{Host: api.HostInfo{Hostname: "pi-two", Capabilities: []string{api.CapWorkspace, api.CapPreview, api.CapBackup}}}, &api.HeartbeatResponse{})
	_, ws := f.create(t, "dev", "proxy", nil)
	key := f.key(t, ws)
	proj := func(name, dev string) map[string]any {
		in := map[string]any{"name": name, "source": map[string]any{"type": "image", "image": "nginx:1.27"}, "runtime": map[string]any{"ports": []string{}}}
		if dev != "" {
			in["device_id"] = dev
		}
		return in
	}

	// Without a cluster setup a workspace stays on its own device and its projects get no policy.
	if code := f.h.do("POST", "/api/workspace/projects", key, proj("a", two.DeviceID), nil); code != http.StatusForbidden {
		t.Fatalf("other device before allowing it: %d", code)
	}
	var a struct{ ID string }
	if code := f.h.do("POST", "/api/workspace/projects", key, proj("a", ""), &a); code != http.StatusCreated {
		t.Fatalf("own device: %d", code)
	}
	if pol := f.h.srv.clusterPolicy(ctx, a.ID); pol.Failover || len(pol.Replicas) > 0 {
		t.Fatalf("unexpected policy: %+v", pol)
	}

	// Failover to the only same device is refused; a real list is applied to the workspace and its projects.
	if code := f.h.do("PUT", "/api/ai-workspaces/"+ws.ID+"/cluster", adminToken, store.WorkspaceCluster{Failover: true, AllowedDevices: []string{f.device}}, nil); code != http.StatusBadRequest {
		t.Fatalf("same device only: %d", code)
	}
	cl := store.WorkspaceCluster{Failover: true, StartEmpty: true, Replicate: true, AllowedDevices: []string{f.device, two.DeviceID}}
	if code := f.h.do("PUT", "/api/ai-workspaces/"+ws.ID+"/cluster", adminToken, cl, nil); code != 200 {
		t.Fatalf("set cluster: %d", code)
	}
	if code := f.h.do("PUT", "/api/ai-workspaces/"+ws.ID+"/cluster", key, cl, nil); code != http.StatusForbidden {
		t.Fatalf("a workspace must not change its own cluster rules: %d", code)
	}
	main := f.h.srv.clusterPolicy(ctx, ws.ProjectID)
	if !main.Failover || !main.StartEmpty || len(main.Allowed) != 2 || len(main.Replicas) != 0 || main.FailBack {
		t.Fatalf("workspace policy (never replicated): %+v", main)
	}
	if pol := f.h.srv.clusterPolicy(ctx, a.ID); !pol.Failover || len(pol.Replicas) != 1 || pol.Replicas[0] != two.DeviceID {
		t.Fatalf("existing project policy: %+v", pol)
	}

	// New projects may now be placed on an allowed device and pick up the rules; others stay refused.
	var b struct{ ID string }
	if code := f.h.do("POST", "/api/workspace/projects", key, proj("b", two.DeviceID), &b); code != http.StatusCreated {
		t.Fatalf("allowed device: %d", code)
	}
	if got, _ := f.h.st.GetProject(ctx, b.ID); got.DeviceID != two.DeviceID {
		t.Fatalf("placed on %s", got.DeviceID)
	}
	if pol := f.h.srv.clusterPolicy(ctx, b.ID); !pol.Failover || len(pol.Replicas) != 1 || pol.Replicas[0] != f.device {
		t.Fatalf("new project policy: %+v", pol)
	}
	if code := f.h.do("POST", "/api/workspace/projects", key, proj("c", "dev_missing"), nil); code != http.StatusForbidden {
		t.Fatalf("unlisted device: %d", code)
	}

	// After the workspace is moved (by failover or by hand) the record and its Docker sidecar follow.
	p, _ := f.h.st.GetProject(ctx, ws.ProjectID)
	p.DeviceID = two.DeviceID
	f.h.st.UpdateProject(ctx, p)
	f.h.srv.syncWorkspacePlacement(ctx)
	got, _ := f.h.st.GetAIWorkspace(ctx, ws.ID)
	if got.DeviceID != two.DeviceID {
		t.Fatalf("workspace still on %s", got.DeviceID)
	}
	if side, _ := f.h.st.GetProject(ctx, got.Config.SidecarID); side == nil || side.DeviceID != two.DeviceID {
		t.Fatalf("sidecar did not follow: %+v", side)
	}

	// The cluster view lists workspaces with limits per device, and omits them while the feature is off.
	var view struct {
		Workspaces *clusterWorkspaces `json:"workspaces"`
	}
	f.h.do("GET", "/api/cluster", adminToken, nil, &view)
	if view.Workspaces == nil || len(view.Workspaces.Items) != 1 || view.Workspaces.Items[0].DeviceID != two.DeviceID || len(view.Workspaces.Items[0].Notes) == 0 {
		t.Fatalf("view: %+v", view.Workspaces)
	}
	f.h.do("PUT", "/api/settings/ai-workspace", adminToken, map[string]any{"enabled": false}, nil)
	view.Workspaces = nil
	f.h.do("GET", "/api/cluster", adminToken, nil, &view)
	if view.Workspaces != nil {
		t.Fatal("workspaces shown while the feature is off")
	}
}
