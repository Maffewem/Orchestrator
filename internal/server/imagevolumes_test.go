package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestParseImageRef(t *testing.T) {
	for in, want := range map[string]string{
		"postgres":                  "registry-1.docker.io library/postgres latest",
		"postgres:18":               "registry-1.docker.io library/postgres 18",
		"pihole/pihole":             "registry-1.docker.io pihole/pihole latest",
		"ghcr.io/owner/app:v1":      "ghcr.io owner/app v1",
		"localhost:5000/app":        "localhost:5000 app latest",
		"docker.io/library/redis:7": "registry-1.docker.io library/redis 7",
	} {
		h, r, ref, err := parseImageRef(in)
		if got := h + " " + r + " " + ref; err != nil || got != want {
			t.Errorf("%s: got %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "UPPER", "a/../b", "host.io/app?x=1", "app:bad tag"} {
		if _, _, _, err := parseImageRef(in); err == nil {
			t.Errorf("%q should be refused", in)
		}
	}
}

func TestDeclaredVolumes(t *testing.T) {
	child, config := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	var reg *httptest.Server
	reg = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Write([]byte(`{"token":"t"}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer t" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+reg.URL+`/token",service="x"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v2/app/manifests/1":
			w.Write([]byte(`{"manifests":[{"digest":"` + child + `","platform":{"os":"linux","architecture":"arm64"}}]}`))
		case "/v2/app/manifests/" + child:
			w.Write([]byte(`{"config":{"digest":"` + config + `"}}`))
		case "/v2/app/blobs/" + config:
			w.Write([]byte(`{"config":{"Volumes":{"/data/":{},"/config":{},"/":{},"/a:b":{}},"ExposedPorts":{"8080/tcp":{},"53/udp":{},"80/tcp":{}}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer reg.Close()
	host := strings.TrimPrefix(reg.URL, "https://")

	got, ports, err := declaredVolumes(context.Background(), reg.Client(), host+"/app:1")
	if err != nil || !slices.Equal(got, []string{"/config", "/data"}) || !slices.Equal(ports, []int{80, 8080}) {
		t.Fatalf("got %v, %v, %v", got, ports, err)
	}
	if _, _, err := declaredVolumes(context.Background(), reg.Client(), host+"/missing:1"); err == nil {
		t.Fatal("expected an error for a missing image")
	}
}

func TestRegistryClientRefusesPrivateAddresses(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "")
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	// http.ProxyFromEnvironment is read once per process, so only check when no proxy is in use.
	c := registryClient()
	if c.Transport.(*http.Transport).Proxy != nil {
		t.Skip("a proxy is configured")
	}
	_, err := c.Get(srv.URL)
	if err == nil || !strings.Contains(err.Error(), "private addresses") {
		t.Fatalf("got %v", err)
	}
}
