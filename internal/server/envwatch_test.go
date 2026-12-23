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
	"github.com/Maffewem/Orchestrator/internal/store"
)

func TestEnvExampleWatch(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	examples := map[string]string{
		"one":   "PORT=3000\n",
		"two":   "PORT=3000\n# Needed to take payments\nSTRIPE_SECRET_KEY=\nEMAIL_FROM=shop@example.com\n",
		"three": "PORT=3000\nSTRIPE_SECRET_KEY=\nEMAIL_FROM=shop@example.com\nDEBUG=\n",
	}
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text, ok := examples[r.URL.Query().Get("ref")]
		switch {
		case ok && strings.HasSuffix(r.URL.Path, "/contents/web"):
			w.Write([]byte(`[{"name":".env.example","type":"file"}]`))
		case ok && strings.HasSuffix(r.URL.Path, "/contents/web/.env.example"):
			json.NewEncoder(w).Encode(map[string]string{"encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(text))})
		default:
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		}
	}))
	t.Cleanup(gh.Close)
	h.srv.githubAPI = gh.URL

	p := &store.Project{Name: "shop", DeviceID: "dev", Source: store.Source{Type: store.SourceGitHub, Repo: "o/app", Branch: "main", Context: "web"}}
	if err := h.st.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	check := func(sha string) *newEnv {
		t.Helper()
		commit := store.Commit{Repo: "o/app", Branch: "main", SHA: sha, Message: "Add checkout\n\nbody"}
		if err := h.srv.checkEnvExample(ctx, p.ID, "", commit); err != nil {
			t.Fatal(err)
		}
		got, err := h.st.GetProject(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return h.srv.newEnvOf(ctx, got)
	}

	if got := check("one"); got != nil {
		t.Fatalf("the first deployment reports nothing: %+v", got)
	}
	got := check("two")
	if got == nil || strings.Join(names(got.Vars), ",") != "STRIPE_SECRET_KEY,EMAIL_FROM" || got.SHA != "two" || got.Message != "Add checkout" {
		t.Fatalf("added variables: %+v", got)
	}

	// A value saved for one and a dismissal of the other leave only what a later push adds.
	p.Runtime.Env = []string{"STRIPE_SECRET_KEY=sk_test"}
	if err := h.st.UpdateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"keys":["EMAIL_FROM"]}`))
	r.SetPathValue("id", p.ID)
	w := httptest.NewRecorder()
	h.srv.handleDismissNewEnv(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("dismiss: %d %s", w.Code, w.Body)
	}
	if got := check("two"); got != nil {
		t.Fatalf("handled variables came back: %+v", got)
	}
	if got := check("three"); got == nil || strings.Join(names(got.Vars), ",") != "DEBUG" {
		t.Fatalf("only the newest is reported: %+v", got)
	}
	if err := h.srv.checkEnvExample(ctx, p.ID, "", store.Commit{SHA: "gone"}); err == nil {
		t.Fatal("an unreadable repository should be an error")
	}
}

// A project that was deployed before this existed is compared with what it last deployed.
func TestEnvExampleWatchFirstLook(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text := map[string]string{"old": "A=\n", "new": "A=\nB=\n"}[r.URL.Query().Get("ref")]
		if strings.HasSuffix(r.URL.Path, "/contents/") {
			w.Write([]byte(`[{"name":".env.example","type":"file"}]`))
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(text))})
	}))
	t.Cleanup(gh.Close)
	h.srv.githubAPI = gh.URL

	dev, _, err := h.st.CreateDevice(ctx, "pi", nil, api.HostInfo{})
	if err != nil {
		t.Fatal(err)
	}
	p := &store.Project{Name: "shop", DeviceID: dev.ID, Source: store.Source{Type: store.SourceGitHub, Repo: "o/app", Branch: "main"}}
	if err := h.st.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.CreateDeployment(ctx, store.NewDeployment{ProjectID: p.ID, DeviceID: dev.ID, Trigger: store.TriggerPush,
		Commit: &store.Commit{Repo: "o/app", Branch: "main", SHA: "old"}}); err != nil {
		t.Fatal(err)
	}
	if err := h.srv.checkEnvExample(ctx, p.ID, "", store.Commit{Repo: "o/app", SHA: "new"}); err != nil {
		t.Fatal(err)
	}
	if got := h.srv.newEnvOf(ctx, p); got == nil || strings.Join(names(got.Vars), ",") != "B" {
		t.Fatalf("compared with the last deployment: %+v", got)
	}
}
