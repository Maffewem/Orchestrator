package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The account is only usable when the profile for Mesh nodes sends just the Mesh range through Cloudflare.
func TestPrepareMeshAccount(t *testing.T) {
	var calls []string
	profiles := []any{}
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, r.Method+" "+r.URL.Path+" "+string(body))
		var result any = map[string]any{}
		switch {
		case strings.HasSuffix(r.URL.Path, "/access/organizations"):
			result = map[string]any{"auth_domain": "team.cloudflareaccess.com"}
		case strings.HasSuffix(r.URL.Path, "/devices/policies"):
			result = profiles
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
	}))
	defer cf.Close()
	s := newBackupTestServer(t)
	s.cloudflareAPI = cf.URL
	ctx := context.Background()

	if err := s.prepareMeshAccount(ctx, "tok", "acct"); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(calls, "\n")
	for _, want := range []string{"POST /accounts/acct/devices/policy ", `"include":[{"address":"100.96.0.0/12"`, "PATCH /accounts/acct/devices/settings", "PATCH /accounts/acct/zerotrust/connectivity_settings"} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q in\n%s", want, all)
		}
	}

	// Someone's profile with no include list would route everything: refuse, and change nothing.
	calls = nil
	profiles = []any{map[string]any{"match": `identity.email == "warp_connector@team.cloudflareaccess.com"`, "enabled": true}}
	if err := s.prepareMeshAccount(ctx, "tok", "acct"); err == nil {
		t.Fatal("accepted a profile that routes everything")
	}
	for _, c := range calls {
		if !strings.HasPrefix(c, "GET ") {
			t.Fatalf("changed the account: %s", c)
		}
	}
}
