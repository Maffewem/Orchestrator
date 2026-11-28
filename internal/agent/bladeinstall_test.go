package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestInstallBlade(t *testing.T) {
	deb := []byte("not really a package")
	sum := sha256.Sum256(deb)
	good := "sha256:" + hex.EncodeToString(sum[:])
	var srv *httptest.Server
	digest := good
	only := false
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/release":
			fmt.Fprintf(w, `{"tag_name":"v9.9.9","assets":[
			 %[3]s
			 {"name":"bladectl_9.9.9_linux_arm64.deb","browser_download_url":"%[1]s/b.deb","digest":%[2]q},
			 {"name":"bladectl_9.9.9_linux_amd64.deb","browser_download_url":"%[1]s/c.deb","digest":%[2]q}]}`, srv.URL, digest, agentEntry(only, srv.URL, digest))
		default:
			w.Write(deb)
		}
	}))
	defer srv.Close()
	var ran []string
	run := func(name string, args ...string) (string, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return "", nil
	}
	if _, err := exec.LookPath("dpkg"); err != nil {
		t.Skip("no dpkg on this machine")
	}
	out, err := installBlade(context.Background(), srv.Client(), srv.URL+"/release", "arm64", run)
	if err != nil || !strings.Contains(out, "v9.9.9") || len(ran) != 2 || !strings.HasPrefix(ran[0], "dpkg -i ") || strings.Contains(ran[0], "bladectl") || !strings.Contains(ran[0], "compute-blade-agent_9.9.9_linux_arm64.deb") || strings.Contains(ran[0], "amd64") || !strings.Contains(ran[1], "enable --now compute-blade-agent.service") {
		t.Fatalf("out %q err %v ran %v", out, err, ran)
	}
	// A release with only the bladectl package (which carries the agent) installs that one.
	ran = nil
	only = true
	if _, err := installBlade(context.Background(), srv.Client(), srv.URL+"/release", "arm64", run); err != nil || len(ran) != 2 || !strings.Contains(ran[0], "bladectl_9.9.9") {
		t.Fatalf("bladectl-only release: %v %v", err, ran)
	}
	only = false
	// A wrong checksum must stop before anything is installed.
	ran = nil
	digest = "sha256:" + strings.Repeat("0", 64)
	if _, err := installBlade(context.Background(), srv.Client(), srv.URL+"/release", "arm64", run); err == nil || len(ran) != 0 {
		t.Fatalf("checksum mismatch accepted: %v %v", err, ran)
	}
	// So must a missing checksum.
	digest = ""
	if _, err := installBlade(context.Background(), srv.Client(), srv.URL+"/release", "arm64", run); err == nil || len(ran) != 0 {
		t.Fatalf("missing checksum accepted: %v %v", err, ran)
	}
}

func agentEntry(only bool, base, digest string) string {
	if only {
		return `{"name":"notes.txt","browser_download_url":"","digest":""},`
	}
	return fmt.Sprintf(`{"name":"compute-blade-agent_9.9.9_linux_arm64.deb","browser_download_url":"%s/a.deb","digest":%q},`, base, digest)
}
