package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMeshContainerNeverAddsNAT(t *testing.T) {
	env := meshContainer("tok")["Env"].([]string)
	if !strings.Contains(strings.Join(env, " "), "SRCNAT_ENABLED=false") {
		t.Fatalf("NAT must be off on the host network: %v", env)
	}
}

// A join is only accepted when there is a Mesh address and the server still answers.
func TestWaitForMesh(t *testing.T) {
	oldIP, oldTimeout, oldPoll := meshIP, meshJoinTimeout, meshJoinPoll
	defer func() { meshIP, meshJoinTimeout, meshJoinPoll = oldIP, oldTimeout, oldPoll }()
	meshJoinTimeout, meshJoinPoll = 100*time.Millisecond, 5*time.Millisecond
	meshIP = func() string { return "100.96.0.7" }

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	a := &Agent{http: &http.Client{}}
	a.cfg.Server = srv.URL
	if ip, err := a.waitForMesh(context.Background()); err != nil || ip != "100.96.0.7" {
		t.Fatalf("got %q, %v", ip, err)
	}
	srv.Close()
	if _, err := a.waitForMesh(context.Background()); err == nil || !strings.Contains(err.Error(), "undone") {
		t.Fatalf("server unreachable: got %v", err)
	}
}
