package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Maffewem/Orchestrator/internal/api"
)

// A network-only address is opened up from the dashboard: the tunnel is created, the private A
// record Orchestrator made gives way to the tunnel's CNAME, and going back restores it.
func TestCreateTunnelAndOpenLANAddress(t *testing.T) {
	var mu sync.Mutex
	records := map[string]cfRecord{}
	n, created, denied := 0, 0, true
	connector := base64.StdEncoding.EncodeToString([]byte(`{"a":"acct","t":"tun-1"}`))
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		ok := func(v any) { json.NewEncoder(w).Encode(map[string]any{"success": true, "result": v}) }
		id, one := strings.CutPrefix(r.URL.Path, "/zones/z1/dns_records/")
		switch {
		case r.URL.Path == "/zones":
			zs := []map[string]any{}
			if r.URL.Query().Get("name") == "example.com" {
				zs = append(zs, map[string]any{"id": "z1", "name": "example.com", "account": map[string]string{"id": "acct"}})
			}
			ok(zs)
		case r.URL.Path == "/zones/z1/dns_records" && r.Method == http.MethodGet:
			out := []cfRecord{}
			for _, rec := range records {
				if rec.Name == r.URL.Query().Get("name") {
					out = append(out, rec)
				}
			}
			ok(out)
		case r.URL.Path == "/zones/z1/dns_records" && r.Method == http.MethodPost:
			var rec cfRecord
			json.NewDecoder(r.Body).Decode(&rec)
			n++
			rec.ID = "r" + string(rune('0'+n))
			records[rec.ID] = rec
			ok(rec)
		case one && r.Method == http.MethodDelete:
			delete(records, id)
			ok(nil)
		case r.URL.Path == "/accounts/acct/cfd_tunnel" && denied:
			w.WriteHeader(http.StatusForbidden)
			json.NewEncoder(w).Encode(map[string]any{"success": false})
		case r.URL.Path == "/accounts/acct/cfd_tunnel" && r.Method == http.MethodGet:
			ok([]any{})
		case r.URL.Path == "/accounts/acct/cfd_tunnel" && r.Method == http.MethodPost:
			created++
			ok(map[string]string{"id": "tun-1"})
		case r.URL.Path == "/accounts/acct/cfd_tunnel/tun-1/token":
			ok(connector)
		case r.URL.Path == "/accounts/acct/cfd_tunnel/tun-1/configurations":
			ok(nil)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
	}))
	defer cf.Close()
	only := func(typ, content string) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if len(records) != 1 {
			t.Fatalf("want one record, got %+v", records)
		}
		for _, r := range records {
			if r.Type != typ || r.Content != content {
				t.Fatalf("want %s %s, got %+v", typ, content, r)
			}
		}
	}

	h := newHarness(t)
	h.srv.cloudflareAPI = cf.URL
	reg := h.register("pi-4")
	h.do("POST", "/api/agent/heartbeat", reg.AgentToken, api.HeartbeatRequest{
		Host: api.HostInfo{Addresses: []string{"192.168.1.20"}, Capabilities: []string{api.CapProxy, api.CapTunnel}}}, &api.HeartbeatResponse{})
	h.do("PUT", "/api/settings/domain", adminToken, map[string]string{"base_domain": "example.com"}, nil)
	var p ProjectView
	h.do("POST", "/api/projects", adminToken, map[string]any{
		"name": "blog", "device_id": reg.DeviceID,
		"source":  map[string]any{"type": "image", "image": "nginx"},
		"runtime": map[string]any{"ports": []string{"8081:80"}},
	}, &p)
	create := "/api/devices/" + reg.DeviceID + "/tunnel/create"
	body := map[string]string{"hostname": "blog.example.com", "via": "proxy"}
	var v domainsView
	h.do("GET", "/api/projects/"+p.ID+"/domains", adminToken, nil, &v)
	if v.TunnelSetup != "no_cloudflare" || v.DeviceID != reg.DeviceID {
		t.Fatalf("view without Cloudflare: %+v", v)
	}
	if code := h.do("POST", create, adminToken, body, nil); code != http.StatusConflict {
		t.Fatalf("create without Cloudflare: %d", code)
	}

	ctx := context.Background()
	h.srv.store.SetSetting(ctx, settingCloudflareToken, "tok")
	urls := "/api/projects/" + p.ID + "/domains/urls"
	h.do("PUT", urls, adminToken, urlPrefs{Production: true}, &v)
	only("A", "192.168.1.20")

	if code := h.do("POST", create, adminToken, body, nil); code != http.StatusBadGateway {
		t.Fatalf("token without tunnel permission: %d", code)
	}
	mu.Lock()
	denied = false
	mu.Unlock()
	if code := h.do("POST", create, adminToken, body, nil); code != http.StatusAccepted {
		t.Fatalf("create: %d", code)
	}
	if code := h.do("POST", create, adminToken, body, nil); code != http.StatusOK || created != 1 {
		t.Fatalf("creating again should change nothing: %d, %d created", code, created)
	}
	if cfg, _ := h.srv.tunnelConfig(ctx, reg.DeviceID); cfg.Token != connector || cfg.Via != "proxy" {
		t.Fatalf("config: %+v", cfg)
	}

	v = domainsView{}
	if code := h.do("PUT", urls, adminToken, urlPrefs{Production: true, Tunnel: true}, &v); code != http.StatusOK || len(v.Warnings) != 0 || v.Production.Status != "tunnel" {
		t.Fatalf("open it: %d %+v", code, v)
	}
	only("CNAME", "tun-1.cfargotunnel.com")
	h.do("PUT", urls, adminToken, urlPrefs{Production: true}, nil)
	only("A", "192.168.1.20")

	// Switching the address off takes its record away, and on brings it back.
	h.do("PUT", urls, adminToken, urlPrefs{}, nil)
	none := func(when string) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if len(records) != 0 {
			t.Fatalf("records left %s: %+v", when, records)
		}
	}
	none("after switching the address off")
	h.do("PUT", urls, adminToken, urlPrefs{Production: true}, nil)
	only("A", "192.168.1.20")

	// A record a person made is never replaced.
	mu.Lock()
	for id, r := range records {
		r.Comment = ""
		records[id] = r
	}
	mu.Unlock()
	v = domainsView{}
	h.do("PUT", urls, adminToken, urlPrefs{Production: true, Tunnel: true}, &v)
	if len(v.Warnings) == 0 {
		t.Fatal("no warning about a record Orchestrator did not create")
	}
	only("A", "192.168.1.20")

	// Nor removed. One that is ours goes with the project, and so does its tunnel route.
	h.do("PUT", urls, adminToken, urlPrefs{}, nil)
	only("A", "192.168.1.20")
	mu.Lock()
	clear(records)
	mu.Unlock()
	h.do("PUT", urls, adminToken, urlPrefs{Production: true, Tunnel: true}, nil)
	only("CNAME", "tun-1.cfargotunnel.com")
	if code := h.do("DELETE", "/api/projects/"+p.ID, adminToken, nil, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	none("after deleting the project")
	if cfg, _ := h.srv.tunnelConfig(ctx, reg.DeviceID); len(cfg.Routes) != 0 {
		t.Fatalf("routes left: %+v", cfg.Routes)
	}
}
