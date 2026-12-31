package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

func TestRenameKeepsDeployedContainerName(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	reg := h.register("pi")
	create := func(name string) (store.Project, int) {
		var p store.Project
		code := h.do("POST", "/api/projects", adminToken, map[string]any{
			"name": name, "device_id": reg.DeviceID, "source": map[string]any{"type": "image", "image": "nginx"},
		}, &p)
		return p, code
	}

	// Never deployed: the new name is used.
	fresh, _ := create("draft")
	var got store.Project
	if code := h.do("PATCH", "/api/projects/"+fresh.ID, adminToken, map[string]any{"name": "final"}, &got); code != http.StatusOK || got.Runtime.Container != "" {
		t.Fatalf("rename before deploy: %d, container %q", code, got.Runtime.Container)
	}

	p, _ := create("web")
	var dep store.Deployment
	if code := h.do("POST", "/api/projects/"+p.ID+"/deployments", adminToken, nil, &dep); code != http.StatusAccepted {
		t.Fatalf("deploy: %d", code)
	}
	if code := h.do("PATCH", "/api/projects/"+p.ID, adminToken, map[string]any{"name": "site"}, &got); code != http.StatusOK || got.Runtime.Container != "web" {
		t.Fatalf("rename: %d, container %q", code, got.Runtime.Container)
	}
	if code := h.do("POST", "/api/projects/"+p.ID+"/deployments", adminToken, nil, &dep); code != http.StatusAccepted || dep.Spec.Service != "web" {
		t.Fatalf("redeploy: %d, service %q", code, dep.Spec.Service)
	}
	if _, code := create("web"); code != http.StatusConflict {
		t.Fatalf("reusing the old name on the same device: %d", code)
	}

	// A project renamed before the fix is repaired at boot.
	sp, _ := h.st.GetProject(ctx, p.ID)
	sp.Runtime.Container = ""
	if err := h.st.UpdateProject(ctx, sp); err != nil {
		t.Fatal(err)
	}
	h.do("POST", "/api/agent/heartbeat", reg.AgentToken, api.HeartbeatRequest{Containers: []api.Container{
		{ID: "c1", Name: "web", State: "running", Labels: map[string]string{"orchestrator.project": p.ID}},
	}}, &api.HeartbeatResponse{})
	// The last successful deployment ran under the old name.
	deps, _ := h.st.ListDeployments(ctx, store.DeploymentFilter{ProjectID: p.ID})
	if err := h.st.FinishDeployment(ctx, deps[len(deps)-1].ID, true, ""); err != nil {
		t.Fatal(err)
	}
	h.srv.repairRenamed(ctx)
	if sp, _ = h.st.GetProject(ctx, p.ID); sp.Runtime.Container != "web" {
		t.Fatalf("repair: container %q", sp.Runtime.Container)
	}
}

func TestOldCopyIsNotListedUnderTheProject(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, b := h.register("pi-a"), h.register("pi-b")
	var p store.Project
	h.do("POST", "/api/projects", adminToken, map[string]any{
		"name": "web", "device_id": a.DeviceID, "source": map[string]any{"type": "image", "image": "nginx"},
	}, &p)
	for _, reg := range []api.RegisterResponse{a, b} {
		h.do("POST", "/api/agent/heartbeat", reg.AgentToken, api.HeartbeatRequest{Containers: []api.Container{
			{ID: "c-" + reg.DeviceID, Name: "web", State: "exited", Labels: map[string]string{"orchestrator.project": p.ID}},
		}}, &api.HeartbeatResponse{})
	}
	sp, _ := h.st.GetProject(ctx, p.ID)
	sp.DeviceID = b.DeviceID
	h.st.UpdateProject(ctx, sp)
	var list []fleetContainer
	h.do("GET", "/api/containers", adminToken, nil, &list)
	if len(list) != 2 {
		t.Fatalf("containers: %d", len(list))
	}
	for _, c := range list {
		old := c.DeviceID == a.DeviceID
		if (c.ProjectID == "") != old || (c.OldCopyOf == "web") != old {
			t.Fatalf("%s: project %q, old copy of %q", c.DeviceName, c.ProjectID, c.OldCopyOf)
		}
	}
}
