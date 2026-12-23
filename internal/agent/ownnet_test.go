package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/Maffewem/Orchestrator/internal/api"
)

func TestFreeRangeAvoidsWhatIsUsed(t *testing.T) {
	pfx := func(s ...string) (out []netip.Prefix) {
		for _, v := range s {
			out = append(out, netip.MustParsePrefix(v))
		}
		return out
	}
	pools := []string{"10.201.0.0/24", "10.202.0.0/24"}
	for _, c := range []struct {
		used []netip.Prefix
		want string
	}{
		{nil, "10.201.0.0/26"},
		{pfx("10.201.0.0/26", "10.201.0.70/32"), "10.201.0.128/26"},
		{pfx("10.201.0.0/16"), "10.202.0.0/26"}, // the home network uses the whole first pool
		{pfx("10.0.0.0/8"), ""},
	} {
		got, ok := freeRange(c.used, pools, 26)
		if ok != (c.want != "") || (ok && got.String() != c.want) {
			t.Errorf("used %v: %v %v, want %s", c.used, got, ok, c.want)
		}
	}
}

// A network is only removed when nothing uses it: not a running container, and not a stopped one
// either, which could not start again without it.
func TestPruneOwnNetworks(t *testing.T) {
	old, fresh := time.Now().Add(-time.Hour).Format(time.RFC3339), time.Now().Format(time.RFC3339)
	var removed []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodDelete:
			removed = append(removed, path.Base(r.URL.Path))
		case strings.HasSuffix(r.URL.Path, "/networks"):
			fmt.Fprintf(w, `[{"Name":"orch-net-gone","Created":%q},{"Name":"orch-net-new","Created":%q},{"Name":"orch-net-stopped","Created":%q},{"Name":"mine","Created":%q}]`, old, fresh, old, old)
		default:
			fmt.Fprint(w, `[{"State":"exited","HostConfig":{"NetworkMode":"orch-net-stopped"}}]`)
		}
	}))
	defer srv.Close()
	d, err := NewDocker("tcp://" + strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	d.pruneOwnNetworks(t.Context())
	if len(removed) != 1 || removed[0] != "orch-net-gone" {
		t.Fatalf("removed %v", removed)
	}
}

func TestParseRoutes(t *testing.T) {
	table := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" +
		"eth0\t00000000\t0100A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"eth0\t0000A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n"
	got := parseRoutes(table)
	if len(got) != 1 || got[0].String() != "192.168.0.0/24" {
		t.Fatalf("routes: %v", got)
	}
}

func TestWantsOwnNetwork(t *testing.T) {
	on := &api.Protections{OwnNetwork: true}
	for i, c := range []struct {
		spec api.DeploySpec
		want bool
	}{
		{api.DeploySpec{Protections: on}, true},
		{api.DeploySpec{}, false},
		{api.DeploySpec{Protections: on, Network: "host"}, false},
		{api.DeploySpec{Protections: on, Network: "shared"}, false},
		{api.DeploySpec{Protections: on, Dedicated: &api.DedicatedIP{}}, false},
	} {
		if wantsOwnNetwork(c.spec) != c.want {
			t.Errorf("case %d", i)
		}
	}
}
