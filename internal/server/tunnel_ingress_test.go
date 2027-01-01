package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTunnelApplyKeepsHandMadeHostnames(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	remote := map[string]any{"warp-routing": map[string]any{"enabled": true}, "ingress": []any{
		map[string]any{"hostname": "*.example.com", "service": "http://wild"},
		map[string]any{"hostname": "edge.example.com", "service": "http://192.168.0.2:8080", "originRequest": map[string]any{"noTLSVerify": true}},
		map[string]any{"service": "http_status:404"},
	}}
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			var in struct {
				Config map[string]any `json:"config"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			remote = in.Config
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{"config": remote}})
	}))
	defer cf.Close()
	h.srv.cloudflareAPI = cf.URL
	tun := tunnelToken{Account: "a", Tunnel: "t"}
	token := base64.StdEncoding.EncodeToString([]byte(`{"a":"a","t":"t","s":"s"}`))
	hosts := func() string {
		var out []string
		for _, e := range remote["ingress"].([]any) {
			name, _ := e.(map[string]any)["hostname"].(string)
			out = append(out, name)
		}
		return strings.Join(out, ",")
	}
	apply := func(names ...string) {
		t.Helper()
		cfg := tunnelConfig{Token: token}
		rules, seen := []map[string]any{}, map[string]bool{}
		for _, n := range names {
			cfg.Routes = append(cfg.Routes, tunnelRoute{Hostname: n, Service: "http://x"})
			rules = append(rules, map[string]any{"hostname": n, "service": "http://x"})
			seen[n] = true
		}
		if err := h.srv.saveTunnelConfig(ctx, "dev", &cfg); err != nil {
			t.Fatal(err)
		}
		if err := h.srv.putTunnelIngress(ctx, "tok", tun, rules, seen); err != nil {
			t.Fatal(err)
		}
	}

	apply("app.example.com")
	if got := hosts(); got != "app.example.com,edge.example.com,*.example.com," {
		t.Fatalf("add: %s", got)
	}
	apply() // our route is removed, theirs stay
	if got := hosts(); got != "edge.example.com,*.example.com," {
		t.Fatalf("remove: %s", got)
	}
	if remote["warp-routing"] == nil || remote["ingress"].([]any)[0].(map[string]any)["originRequest"] == nil {
		t.Fatalf("other settings were dropped: %v", remote)
	}
}
