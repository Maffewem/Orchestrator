package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Maffewem/Orchestrator/internal/api"
)

func TestExternalAddressFollowsServer(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	ingress := map[string][]any{} // by tunnel
	var records []cfRecord
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok := func(v any) { json.NewEncoder(w).Encode(map[string]any{"success": true, "result": v}) }
		switch {
		case r.URL.Path == "/zones":
			if r.URL.Query().Get("name") == "example.com" {
				ok([]any{map[string]any{"id": "z1", "name": "example.com"}})
			} else {
				ok([]any{})
			}
		case strings.HasPrefix(r.URL.Path, "/zones/z1/dns_records"):
			switch r.Method {
			case http.MethodGet:
				ok(records)
			case http.MethodDelete:
				records = nil
				ok(nil)
			default:
				var rec cfRecord
				json.NewDecoder(r.Body).Decode(&rec)
				rec.ID = "r1"
				records = []cfRecord{rec}
				ok(rec)
			}
		case strings.HasSuffix(r.URL.Path, "/configurations"):
			id := strings.Split(r.URL.Path, "/")[4]
			if r.Method == http.MethodPut {
				var in struct {
					Config struct {
						Ingress []any `json:"ingress"`
					} `json:"config"`
				}
				json.NewDecoder(r.Body).Decode(&in)
				ingress[id] = in.Config.Ingress
			}
			ok(map[string]any{"config": map[string]any{"ingress": ingress[id]}})
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
	}))
	defer cf.Close()
	h.srv.cloudflareAPI = cf.URL
	if err := h.st.SetSetting(ctx, settingCloudflareToken, "tok"); err != nil {
		t.Fatal(err)
	}
	route := func(tunnel string) string {
		for _, e := range ingress[tunnel] {
			if m := e.(map[string]any); m["hostname"] == "orch.example.com" {
				return m["service"].(string)
			}
		}
		return ""
	}
	// beat makes a device report in, saying how it reaches the server.
	beat := func(reg api.RegisterResponse, server string) {
		t.Helper()
		host := api.HostInfo{Arch: "arm64", Server: server, Addresses: []string{"192.168.0.184"}, Capabilities: []string{api.CapTunnel}}
		if code := h.do("POST", "/api/agent/heartbeat", reg.AgentToken, api.HeartbeatRequest{Host: host}, nil); code != 200 {
			t.Fatalf("heartbeat: %d", code)
		}
	}
	tunnel := func(reg api.RegisterResponse, id string) {
		t.Helper()
		tok := base64.StdEncoding.EncodeToString([]byte(`{"a":"acct","t":"` + id + `","s":"s"}`))
		if err := h.srv.saveTunnelConfig(ctx, reg.DeviceID, &tunnelConfig{Token: tok}); err != nil {
			t.Fatal(err)
		}
	}

	pi := h.register("pi")
	beat(pi, "http://127.0.0.1:8080")
	tunnel(pi, "one")
	var view externalView
	if code := h.do("PUT", "/api/settings/external-address", adminToken, map[string]string{"hostname": "orch.example.com"}, &view); code != 200 || view.Error != "" {
		t.Fatalf("publish: %d %+v", code, view)
	}
	if got := route("one"); got != "http://localhost:8080" {
		t.Fatalf("route: %q", got)
	}
	if got := h.srv.agentURLs(ctx); len(got) != 1 || got[0] != "https://orch.example.com" {
		t.Fatalf("announced %v", got)
	}

	beat(pi, "http://127.0.0.1:9000") // the published port changed
	h.srv.syncExternal(ctx, false)
	if got := route("one"); got != "http://localhost:9000" {
		t.Fatalf("after a port change: %q", got)
	}

	// The server moves to another device: the old one goes away.
	vm := h.register("vm")
	tunnel(vm, "two")
	d, _ := h.st.GetDevice(ctx, pi.DeviceID)
	if err := h.st.DeleteDevice(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	beat(vm, "http://127.0.0.1:8080")
	h.srv.syncExternal(ctx, false)
	if got := route("two"); got != "http://localhost:8080" {
		t.Fatalf("after a move: %q", got)
	}
	if len(records) != 1 || records[0].Content != "two.cfargotunnel.com" {
		t.Fatalf("DNS: %+v", records)
	}

	h.do("PUT", "/api/settings/external-address", adminToken, map[string]string{"hostname": ""}, nil)
	if route("two") != "" || len(records) != 0 || len(h.srv.agentURLs(ctx)) != 0 {
		t.Fatalf("remove left %q %+v %v", route("two"), records, h.srv.agentURLs(ctx))
	}
}
