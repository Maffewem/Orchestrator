package agent

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Maffewem/Orchestrator/internal/api"
)

// A container with a CPU limit and privileged mode gets them in its host config, and a private
// orch-ws-* network is created on demand (once) while other network names are left to Docker.
func TestCreateWorkspaceLimitsAndNetwork(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	var created map[string]any
	networkExists := false
	mux := http.NewServeMux()
	mux.HandleFunc("GET /networks/{name}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, "inspect "+r.PathValue("name"))
		if !networkExists {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"message":"no such network"}`))
			return
		}
		w.Write([]byte(`{}`))
	})
	mux.HandleFunc("POST /networks/create", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, "network "+string(b))
		networkExists = true
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"Id":"net"}`))
	})
	mux.HandleFunc("POST /containers/create", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &created)
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"Id":"c1"}`))
	})
	sock := filepath.Join(t.TempDir(), "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &httptest.Server{Listener: l, Config: &http.Server{Handler: mux}}
	srv.Start()
	t.Cleanup(srv.Close)
	d, err := NewDocker("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	spec := api.DeploySpec{Service: "ws", Image: "x", Restart: "no", CPUs: 1.5, Privileged: true, Network: "orch-ws-dev"}
	for range 2 { // the network is created once
		if _, err := d.Create(ctx, "ws", spec, nil); err != nil {
			t.Fatal(err)
		}
	}
	host := created["HostConfig"].(map[string]any)
	if host["NanoCpus"].(float64) != 1.5e9 || host["Privileged"] != true || host["NetworkMode"] != "orch-ws-dev" {
		t.Fatalf("host config: %v", host)
	}
	nets := 0
	for _, c := range calls {
		if len(c) > 7 && c[:7] == "network" {
			nets++
		}
	}
	if nets != 1 {
		t.Fatalf("network created %d times: %v", nets, calls)
	}

	// Another network name is not touched, and a plain container has neither setting.
	calls, created = nil, nil
	if _, err := d.Create(ctx, "plain", api.DeploySpec{Service: "plain", Image: "x", Restart: "no", Network: "bridge"}, nil); err != nil {
		t.Fatal(err)
	}
	host = created["HostConfig"].(map[string]any)
	if _, ok := host["NanoCpus"]; ok || host["Privileged"] != nil || len(calls) != 0 {
		t.Fatalf("unexpected: %v %v", host, calls)
	}
}
