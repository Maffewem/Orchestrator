package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Maffewem/Orchestrator/internal/store"
)

// A repository's example .env file lists the settings the app expects. Each production deployment
// compares it with what was there before, so a push that adds a variable is pointed out instead of
// going live with nothing set. It never holds a deployment back: many example entries are optional.

const settingEnvWatch = "envwatch:" // + project ID: JSON envWatch

// envWatch is what is remembered about one project's example file.
type envWatch struct {
	// Source is the repository and folder the names were read from; a change starts afresh.
	Source string `json:"source"`
	// Known are the names the example file has listed, so only additions are reported.
	Known []string `json:"known"`
	// New are added variables still waiting for a value or a dismissal.
	New     []expectedVar `json:"new,omitempty"`
	File    string        `json:"file,omitempty"`
	SHA     string        `json:"sha,omitempty"`
	Message string        `json:"message,omitempty"`
}

// newEnv is the part of envWatch the dashboard shows.
type newEnv struct {
	File    string        `json:"file"`
	SHA     string        `json:"sha"`
	Message string        `json:"message"`
	Vars    []expectedVar `json:"vars"`
}

// watchDir is the repository folder whose example file belongs to the project.
func watchDir(src store.Source) string {
	dir := src.Context
	if src.Type == store.SourceCompose {
		dir = path.Dir(src.ComposeFile)
	}
	if dir = strings.Trim(path.Clean("/"+dir), "/"); dir == "." {
		return ""
	}
	return dir
}

func watchSource(src store.Source) string { return strings.ToLower(src.Repo) + "|" + watchDir(src) }

func watchesEnv(src store.Source) bool {
	return src.FromRepo() && src.Type != store.SourceCloudflare
}

// hasValue reports whether the environment gives name a non-empty value.
func hasValue(env []string, name string) bool {
	set := false
	for _, l := range store.EnvAssignments(env) {
		if k, v, _ := strings.Cut(l, "="); strings.TrimSpace(k) == name {
			set = v != ""
		}
	}
	return set
}

// readEnvExample reads the example file in dir at ref. A folder without one is not an error.
func (s *Server) readEnvExample(ctx context.Context, repo, dir, ref string) (string, []expectedVar, error) {
	parts := strings.Split(dir, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	var list []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := s.githubGet(ctx, "/repos/"+repo+"/contents/"+strings.Join(parts, "/")+"?ref="+url.QueryEscape(ref), &list); err != nil {
		return "", nil, err
	}
	for _, name := range envExamples {
		for _, f := range list {
			if f.Name == name && f.Type == "file" {
				text, err := s.repoFile(ctx, repo, path.Join(dir, name), ref)
				if err != nil {
					return "", nil, err
				}
				return name, parseEnvExample(text), nil
			}
		}
	}
	return "", nil, nil
}

func (s *Server) loadEnvWatch(ctx context.Context, projectID string) (envWatch, bool) {
	var w envWatch
	raw, err := s.store.GetSetting(ctx, settingEnvWatch+projectID)
	if err != nil || json.Unmarshal([]byte(raw), &w) != nil {
		return envWatch{}, false
	}
	return w, true
}

func (s *Server) saveEnvWatch(ctx context.Context, projectID string, w envWatch) error {
	b, err := json.Marshal(w)
	if err != nil {
		return err
	}
	return s.store.SetSetting(ctx, settingEnvWatch+projectID, string(b))
}

// queueEnvCheck checks in the background, so a push is answered without waiting on GitHub.
func (s *Server) queueEnvCheck(p *store.Project, d *store.Deployment) {
	if !watchesEnv(p.Source) || d.Commit == nil {
		return
	}
	id, depID, commit := p.ID, d.ID, *d.Commit
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.checkEnvExample(ctx, id, depID, commit); err != nil {
			s.log.Warn("check example env file", "project", id, "err", err)
		}
	}()
}

// checkEnvExample records the variables the example file at commit adds. depID is the deployment
// of that commit, which is skipped when looking for what came before.
func (s *Server) checkEnvExample(ctx context.Context, projectID, depID string, commit store.Commit) error {
	// One check at a time, so two quick pushes can't overwrite each other's findings.
	s.envCheckMu.Lock()
	defer s.envCheckMu.Unlock()

	p, err := s.store.GetProject(ctx, projectID)
	if err != nil {
		return err
	}
	src, dir := watchSource(p.Source), watchDir(p.Source)
	file, vars, err := s.readEnvExample(ctx, p.Source.Repo, dir, commit.SHA)
	if err != nil {
		return err
	}
	// The first look compares with the commit deployed before, so that a variable added by the
	// first push after an upgrade isn't missed. A project's very first deployment has nothing to
	// compare with: the form that created it already asked about these.
	var before []string
	old, ok := s.loadEnvWatch(ctx, p.ID)
	if !ok || old.Source != src {
		before = names(vars)
		deps, err := s.store.ListDeployments(ctx, store.DeploymentFilter{ProjectID: p.ID, Limit: 20})
		if err != nil {
			return err
		}
		for _, d := range deps {
			if !ok && d.ID != depID && d.PreviewID == "" && d.Commit != nil && d.Commit.SHA != commit.SHA &&
				strings.EqualFold(d.Commit.Repo, p.Source.Repo) {
				if _, prev, err := s.readEnvExample(ctx, p.Source.Repo, dir, d.Commit.SHA); err == nil {
					before = names(prev)
				}
				break
			}
		}
	}

	s.envMu.Lock()
	defer s.envMu.Unlock()
	// Read again: a value may have been saved, or an entry dismissed, during the requests.
	if p, err = s.store.GetProject(ctx, projectID); err != nil {
		return err
	}
	w, ok := s.loadEnvWatch(ctx, p.ID)
	if !ok || w.Source != src {
		w = envWatch{Source: src, Known: before}
	}
	pending := []expectedVar{}
	added := false
	for _, v := range vars {
		isNew := !slices.Contains(w.Known, v.Key)
		waiting := slices.ContainsFunc(w.New, func(n expectedVar) bool { return n.Key == v.Key })
		if (isNew || waiting) && !hasValue(p.Runtime.Env, v.Key) {
			pending = append(pending, v)
			if isNew {
				added = true
			}
		}
	}
	w.New = pending
	// A missing file keeps the old names, so renaming it doesn't report everything again.
	if file != "" {
		w.Known, w.File = names(vars), file
	}
	if added {
		message, _, _ := strings.Cut(commit.Message, "\n")
		w.SHA, w.Message = commit.SHA, message
	}
	// No event or alert of its own: the dashboard shows one entry per project, and that is enough.
	return s.saveEnvWatch(ctx, p.ID, w)
}

func names(vars []expectedVar) []string {
	out := []string{}
	for _, v := range vars {
		out = append(out, v.Key)
	}
	return out
}

// newEnvOf is what still needs a value, or nil.
func (s *Server) newEnvOf(ctx context.Context, p *store.Project) *newEnv {
	if !watchesEnv(p.Source) {
		return nil
	}
	w, ok := s.loadEnvWatch(ctx, p.ID)
	if !ok || w.Source != watchSource(p.Source) {
		return nil
	}
	v := &newEnv{File: w.File, SHA: w.SHA, Message: w.Message}
	for _, n := range w.New {
		if !hasValue(p.Runtime.Env, n.Key) {
			v.Vars = append(v.Vars, n)
		}
	}
	if len(v.Vars) == 0 {
		return nil
	}
	return v
}

// handleDismissNewEnv stops reporting variables the app can do without.
func (s *Server) handleDismissNewEnv(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupProject(w, r)
	if !ok {
		return
	}
	var req struct {
		Keys []string `json:"keys"`
	}
	if !decode(w, r, &req) {
		return
	}
	s.envMu.Lock()
	defer s.envMu.Unlock()
	st, ok := s.loadEnvWatch(r.Context(), p.ID)
	if ok {
		st.New = slices.DeleteFunc(st.New, func(v expectedVar) bool { return slices.Contains(req.Keys, v.Key) })
		if err := s.saveEnvWatch(r.Context(), p.ID, st); err != nil {
			s.internal(w, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
