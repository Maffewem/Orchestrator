package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Maffewem/Orchestrator/internal/store"
)

// The guided project form looks inside a repository to fill in how it is built, the port it
// listens on and the settings it expects. Everything here is a suggestion: the agent still makes
// the final choice when it builds, and the form lets people change each value.

type expectedVar struct {
	Key string `json:"key"`
	// Value is the example's default. It is left out for secrets and for obvious placeholders,
	// because a value published in a repository protects nothing.
	Value  string `json:"value,omitempty"`
	Hint   string `json:"hint,omitempty"`
	Secret bool   `json:"secret,omitempty"`
}

type repoInspection struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
	// Kind is docker, node, static or compose; empty when nothing recognisable was found.
	Kind        string        `json:"kind"`
	Build       string        `json:"build,omitempty"`
	Start       string        `json:"start,omitempty"`
	Port        int           `json:"port,omitempty"`
	ComposeFile string        `json:"compose_file,omitempty"`
	EnvFile     string        `json:"env_file,omitempty"`
	Env         []expectedVar `json:"env"`
	// Error says why the repository could not be read.
	Error string `json:"error,omitempty"`
}

var (
	exposeRe      = regexp.MustCompile(`(?im)^\s*EXPOSE\s+(\d{1,5})(?:/tcp)?\b`)
	exampleKeyRe  = regexp.MustCompile(`^(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=(.*)$`)
	secretKeyRe   = regexp.MustCompile(`(?i)(pass|secret|token|key|credential|private)`)
	placeholderRe = regexp.MustCompile(`(?i)^(<.*>|\[.*\]|x{3,}|\.{3}|.*(change[-_ ]?me|replace[-_ ]?me|your[-_ ]).*|todo)$`)
	envExamples   = []string{".env.example", ".env.sample", ".env.template", ".env.dist", "example.env"}
	composeFiles  = []string{"docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml"}
	// A server framework means the app answers requests itself; a bundler alone means a static site.
	serverDeps = []string{"express", "fastify", "koa", "@nestjs/core", "@hapi/hapi", "hono", "next", "nuxt", "@remix-run/node", "@sveltejs/adapter-node", "socket.io"}
	staticDeps = []string{"vite", "astro", "react-scripts", "@vue/cli-service", "@11ty/eleventy", "gatsby", "parcel", "@angular/cli"}
)

// parseEnvExample reads the variables of an example .env file, using the comment above or beside
// each one as its hint.
func parseEnvExample(text string) []expectedVar {
	out, seen, comment := []expectedVar{}, map[string]bool{}, ""
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if c, ok := strings.CutPrefix(line, "#"); ok {
			comment = strings.TrimSpace(c)
			continue
		}
		m := exampleKeyRe.FindStringSubmatch(line)
		if m == nil {
			comment = ""
			continue
		}
		v := expectedVar{Key: m[1], Value: strings.TrimSpace(m[2]), Hint: comment, Secret: secretKeyRe.MatchString(m[1])}
		comment = ""
		if q := v.Value; len(q) > 1 && (q[0] == '"' || q[0] == '\'') && strings.IndexByte(q[1:], q[0]) >= 0 {
			end := strings.IndexByte(q[1:], q[0]) + 1
			if rest := strings.TrimSpace(q[end+1:]); v.Hint == "" && strings.HasPrefix(rest, "#") {
				v.Hint = strings.TrimSpace(rest[1:])
			}
			v.Value = q[1:end]
		} else if strings.HasPrefix(q, "#") {
			v.Value, v.Hint = "", strings.TrimSpace(q[1:])
		} else if i := strings.Index(q, " #"); i >= 0 {
			if v.Hint == "" {
				v.Hint = strings.TrimSpace(q[i+2:])
			}
			v.Value = strings.TrimSpace(q[:i])
		}
		if v.Secret || placeholderRe.MatchString(v.Value) {
			v.Value = ""
		}
		if len(v.Hint) > 160 {
			v.Hint = ""
		}
		if !seen[v.Key] && len(out) < 100 {
			seen[v.Key] = true
			out = append(out, v)
		}
	}
	return out
}

type repoPackage struct {
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

// nodeKind tells a Node server from a static site by what the project depends on and can run.
func nodeKind(p repoPackage) string {
	has := func(names []string) bool {
		return slices.ContainsFunc(names, func(n string) bool { return p.Dependencies[n] != "" || p.DevDependencies[n] != "" })
	}
	switch {
	case has(serverDeps) && p.Scripts["start"] != "":
		return "node"
	case has(staticDeps) && p.Scripts["build"] != "":
		return "static"
	case p.Scripts["start"] != "":
		return "node"
	case p.Scripts["build"] != "":
		return "static"
	}
	return "node"
}

func (s *Server) inspectRepo(ctx context.Context, repo, branch, dir string) repoInspection {
	v := repoInspection{Repo: repo, Branch: branch, Env: []expectedVar{}}
	fail := func(err error) repoInspection {
		v.Error = err.Error()
		if strings.Contains(v.Error, "404") {
			v.Error = "GitHub has no such repository, branch or folder, or it is private and GitHub isn't connected."
		}
		return v
	}
	if branch == "" {
		var info githubRepo
		if err := s.githubGet(ctx, "/repos/"+repo, &info); err != nil {
			return fail(err)
		}
		v.Branch = info.DefaultBranch
	}
	prefix, parts := "", strings.Split(dir, "/")
	if dir != "" {
		for i := range parts {
			parts[i] = url.PathEscape(parts[i])
		}
		prefix = strings.Join(parts, "/")
	}
	var list []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := s.githubGet(ctx, "/repos/"+repo+"/contents/"+prefix+"?ref="+url.QueryEscape(v.Branch), &list); err != nil {
		return fail(err)
	}
	files := map[string]bool{}
	for _, f := range list {
		files[f.Name] = f.Type == "file"
	}
	read := func(name string) string {
		if !files[name] {
			return ""
		}
		text, err := s.repoFile(ctx, repo, strings.TrimPrefix(dir+"/"+name, "/"), v.Branch)
		if err != nil {
			s.log.Debug("inspect repository", "repo", repo, "file", name, "err", err)
		}
		return text
	}
	for _, f := range envExamples {
		if files[f] {
			v.EnvFile, v.Env = f, parseEnvExample(read(f))
			break
		}
	}
	for _, f := range composeFiles {
		if files[f] {
			v.ComposeFile = strings.TrimPrefix(dir+"/"+f, "/")
			break
		}
	}
	switch {
	case files["Dockerfile"]:
		v.Kind = "docker"
		// The last EXPOSE belongs to the final stage, which is the one that runs.
		if m := exposeRe.FindAllStringSubmatch(read("Dockerfile"), -1); len(m) > 0 {
			json.Unmarshal([]byte(m[len(m)-1][1]), &v.Port)
		}
		if v.Port > 65535 {
			v.Port = 0
		}
	case files["package.json"]:
		var p repoPackage
		if json.Unmarshal([]byte(read("package.json")), &p) != nil {
			break
		}
		v.Kind = nodeKind(p)
		if p.Scripts["build"] != "" {
			v.Build = "npm run build"
		}
		if v.Port = 80; v.Kind == "node" {
			v.Port = 3000 // the agent sets PORT to the mapped port
			if p.Scripts["start"] != "" {
				v.Start = "npm start"
			}
		}
	case v.ComposeFile != "":
		v.Kind = "compose"
	}
	return v
}

func (s *Server) handleInspectRepo(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	repo := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(q.Get("repo")), githubRemote), ".git")
	branch, dir := strings.TrimSpace(q.Get("branch")), strings.Trim(strings.TrimSpace(q.Get("dir")), "/")
	if !repoRe.MatchString(repo) {
		writeError(w, http.StatusBadRequest, "repository must look like owner/name")
		return
	}
	if (branch != "" && !branchRe.MatchString(branch)) || strings.Contains(dir, "..") {
		writeError(w, http.StatusBadRequest, "that branch or folder can't be used")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.inspectRepo(ctx, repo, branch, dir))
}

// maxPortName keeps a port's name short enough for one line on a phone.
const maxPortName = 40

// cleanPortNames trims the names given to host ports and drops those whose port is gone.
func cleanPortNames(rt *store.Runtime) {
	keep := map[string]string{}
	for _, m := range rt.Ports {
		base, _, _ := strings.Cut(m, "/")
		parts := strings.Split(base, ":")
		if len(parts) < 2 {
			continue
		}
		host := parts[len(parts)-2]
		name := []rune(strings.Join(strings.Fields(rt.PortNames[host]), " "))
		if len(name) > maxPortName {
			name = name[:maxPortName]
		}
		if len(name) > 0 {
			keep[host] = string(name)
		}
	}
	if rt.PortNames = keep; len(keep) == 0 {
		rt.PortNames = nil
	}
}
