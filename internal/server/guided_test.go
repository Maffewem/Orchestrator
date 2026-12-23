package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Maffewem/Orchestrator/internal/store"
)

func TestParseEnvExample(t *testing.T) {
	got := parseEnvExample("# Signs sessions\nSESSION_SECRET=abc\n\n# unrelated note\n\nPORT=3000 # where it listens\nexport NAME=\"my app\" # shown in the title\nDB=<your database>\nDB=again\nEMPTY= # optional\nbad line\n")
	want := []expectedVar{
		{Key: "SESSION_SECRET", Hint: "Signs sessions", Secret: true},
		{Key: "PORT", Value: "3000", Hint: "where it listens"},
		{Key: "NAME", Value: "my app", Hint: "shown in the title"},
		{Key: "DB"},
		{Key: "EMPTY", Hint: "optional"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

// fakeRepo serves files through GitHub's contents API.
func fakeRepo(t *testing.T, files map[string]string) *httptest.Server {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch name, isFile := strings.CutPrefix(r.URL.Path, "/repos/o/app/contents/"); {
		case r.URL.Path == "/repos/o/app":
			w.Write([]byte(`{"default_branch":"trunk"}`))
		case isFile && name == "":
			if r.URL.Query().Get("ref") != "trunk" {
				t.Errorf("wrong branch: %s", r.URL)
			}
			list := []map[string]string{}
			for f := range files {
				list = append(list, map[string]string{"name": f, "type": "file"})
			}
			json.NewEncoder(w).Encode(list)
		case isFile && files[name] != "":
			json.NewEncoder(w).Encode(map[string]string{"encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(files[name]))})
		default:
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		}
	}))
	t.Cleanup(gh.Close)
	return gh
}

func TestInspectRepo(t *testing.T) {
	h := newHarness(t)
	for _, c := range []struct {
		name  string
		files map[string]string
		kind  string
		port  int
	}{
		{"dockerfile, last stage's port", map[string]string{"Dockerfile": "FROM a\nEXPOSE 1\nFROM b\nexpose 8080/tcp\n", "package.json": "{}"}, "docker", 8080},
		{"server", map[string]string{"package.json": `{"scripts":{"start":"node .","build":"tsc"},"dependencies":{"express":"5"}}`}, "node", 3000},
		{"static site", map[string]string{"package.json": `{"scripts":{"build":"vite build","start":"vite"},"devDependencies":{"vite":"7"}}`}, "static", 80},
		{"compose", map[string]string{"compose.yml": "services: {}"}, "compose", 0},
		{"nothing known", map[string]string{"main.py": "x"}, "", 0},
	} {
		h.srv.githubAPI = fakeRepo(t, c.files).URL
		var v repoInspection
		if code := h.do("GET", "/api/github/inspect?repo=o/app", adminToken, nil, &v); code != http.StatusOK || v.Kind != c.kind || v.Port != c.port || v.Branch != "trunk" || v.Error != "" {
			t.Errorf("%s: %d %+v", c.name, code, v)
		}
	}
	var v repoInspection
	h.do("GET", "/api/github/inspect?repo=o/missing", adminToken, nil, &v)
	if !strings.Contains(v.Error, "no such repository") {
		t.Errorf("missing repository: %+v", v)
	}
	if code := h.do("GET", "/api/github/inspect?repo=o/app&dir=../x", adminToken, nil, nil); code != http.StatusBadRequest {
		t.Errorf("a folder outside the repository should be refused, got %d", code)
	}
}

func TestCleanPortNames(t *testing.T) {
	rt := store.Runtime{Ports: []string{"8080:80", "192.168.0.2:53:53/udp"}, PortNames: map[string]string{"8080": "  Web   page ", "53": "DNS", "9999": "gone", "": "x"}}
	cleanPortNames(&rt)
	if want := map[string]string{"8080": "Web page", "53": "DNS"}; !reflect.DeepEqual(rt.PortNames, want) {
		t.Fatalf("got %v", rt.PortNames)
	}
}

func TestSearchDockerHub(t *testing.T) {
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("query") != "a&b" {
			t.Errorf("query not escaped: %s", r.URL)
		}
		w.Write([]byte(`{"results":[{"repo_name":"library/nginx","is_official":true,"pull_count":5},{"repo_name":"BAD NAME"}]}`))
	}))
	defer hub.Close()
	got, err := searchDockerHub(context.Background(), hub.Client(), hub.URL, "a&b")
	if err != nil || len(got) != 1 || got[0].Name != "nginx" || !got[0].Official {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestCheckAddress(t *testing.T) {
	status := http.StatusOK
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
	defer site.Close()
	host := strings.TrimPrefix(site.URL, "http://")
	check := func(ips ...string) domainCheck {
		return checkAddress(context.Background(), host, ips, []string{"http"}, false)
	}
	if v := check("127.0.0.1"); !v.OK || v.Status != 200 {
		t.Errorf("answering site: %+v", v)
	}
	if v := check(); v.OK || !strings.Contains(v.Detail, "private address") {
		t.Errorf("a private address that isn't the device's must not be contacted: %+v", v)
	}
	for code, ok := range map[int]bool{302: true, 401: true, 404: true, 500: true, 502: false, 530: false} {
		if status = code; check("127.0.0.1").OK != ok {
			t.Errorf("status %d: want ok=%v", code, ok)
		}
	}
	site.Close()
	if v := check("127.0.0.1"); v.OK || !strings.Contains(v.Detail, "refused") {
		t.Errorf("closed port: %+v", v)
	}
}
