package server

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

// clusterPair is a worker on "a" (container exited) with a second device "b".
func clusterPair(t *testing.T) (*harness, api.RegisterResponse, api.RegisterResponse, store.Project) {
	t.Helper()
	h := newHarness(t)
	h.srv.migratePoll = 10 * time.Millisecond
	h.srv.cluster.grace = time.Nanosecond
	a, b := h.register("pi-a"), h.register("pi-b")
	var p store.Project
	h.do("POST", "/api/projects", adminToken, map[string]any{"name": "web", "device_id": a.DeviceID,
		"source": map[string]any{"type": "image", "image": "nginx"}}, &p)
	h.do("PUT", "/api/cluster", adminToken, ClusterConfig{Enabled: true, GraceSeconds: 60}, nil)
	h.do("PUT", "/api/projects/"+p.ID+"/cluster", adminToken, ClusterPolicy{Failover: true, FailBack: true, StartEmpty: true}, nil)
	return h, a, b, p
}

func beat(h *harness, reg api.RegisterResponse, state string, ips ...string) {
	hb := api.HeartbeatRequest{Host: api.HostInfo{Addresses: ips, Capabilities: []string{api.CapBackup, api.CapPreview}}}
	if state != "" {
		hb.Containers = []api.Container{{ID: "c-" + reg.DeviceID, Name: "web", State: state}}
	}
	h.do("POST", "/api/agent/heartbeat", reg.AgentToken, hb, nil)
}

func TestMoveBackAsksWhenHomeStillHasData(t *testing.T) {
	h, a, b, p := clusterPair(t)
	ctx := context.Background()
	beat(h, a, "running")
	beat(h, b, "running")
	p.DeviceID = b.DeviceID
	h.st.UpdateProject(ctx, &p)
	h.srv.saveFailoverRecord(ctx, p.ID, &failoverRecord{FromID: a.DeviceID, FromName: "pi-a", ToID: b.DeviceID, ToName: "pi-b", At: time.Now(), WithData: true})

	h.srv.clusterSweep(ctx)
	h.srv.clusterSweep(ctx)
	rec := h.srv.failoverRecord(ctx, p.ID)
	if rec == nil || !rec.Choose || rec.Home {
		t.Fatalf("should wait for a choice: %+v", rec)
	}
	if got, _ := h.st.GetProject(ctx, p.ID); got.DeviceID != b.DeviceID {
		t.Fatal("moved back without asking")
	}
	if code := h.do("POST", "/api/projects/"+p.ID+"/cluster/keep", adminToken, map[string]string{"device_id": "nope"}, nil); code != 400 {
		t.Fatalf("unknown device: %d", code)
	}
}

func TestNoFailoverWhileWorkerStillAnswers(t *testing.T) {
	h, a, b, p := clusterPair(t)
	ctx := context.Background()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	p.Runtime.Ports = []string{port + ":80"}
	h.st.UpdateProject(ctx, &p)
	beat(h, a, "running", "127.0.0.1")
	h.st.MarkOffline(ctx, time.Now().Add(time.Hour))
	beat(h, b, "")
	h.srv.clusterSweep(ctx)
	h.srv.clusterSweep(ctx)
	if got, _ := h.st.GetProject(ctx, p.ID); got.DeviceID != a.DeviceID {
		t.Fatal("started a second copy of a worker that still answers")
	}
	if hist := h.srv.loadHistory(ctx); len(hist) != 1 || hist[0].Status != histFailed {
		t.Fatalf("history: %+v", hist)
	}
	if h.srv.failoverRecord(ctx, p.ID) != nil {
		t.Fatal("recorded a failover that never happened")
	}
}

func TestSecondFailoverKeepsOriginalHome(t *testing.T) {
	h, a, b, p := clusterPair(t)
	ctx := context.Background()
	c := h.register("pi-c")
	beat(h, a, "")
	beat(h, b, "")
	h.st.MarkOffline(ctx, time.Now().Add(time.Hour)) // a and b are silent
	beat(h, c, "")
	p.DeviceID = b.DeviceID
	h.st.UpdateProject(ctx, &p)
	h.srv.saveFailoverRecord(ctx, p.ID, &failoverRecord{FromID: a.DeviceID, FromName: "pi-a", ToID: b.DeviceID, ToName: "pi-b", At: time.Now()})
	h.srv.clusterSweep(ctx)
	rec := h.srv.failoverRecord(ctx, p.ID)
	if rec == nil || rec.FromID != a.DeviceID || rec.ToID != c.DeviceID {
		t.Fatalf("original home lost: %+v", rec)
	}
}
