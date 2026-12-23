package server

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/Maffewem/Orchestrator/internal/store"
)

var envVarNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type envVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// handleGetProjectEnv lists a project's environment variables. Viewers see the names only, the
// same as everywhere else, because the values are secrets.
func (s *Server) handleGetProjectEnv(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupProject(w, r)
	if !ok {
		return
	}
	lines := p.Runtime.Env
	if !seesSecrets(r) {
		lines = maskEnv(lines)
	}
	vars := []envVar{}
	for _, l := range store.EnvAssignments(lines) {
		k, v, _ := strings.Cut(l, "=")
		vars = append(vars, envVar{Name: k, Value: v})
	}
	sort.Slice(vars, func(i, j int) bool { return vars[i].Name < vars[j].Name })
	writeJSON(w, http.StatusOK, map[string]any{"vars": vars, "masked": !seesSecrets(r)})
}

// handleSetProjectEnv sets and removes variables without resending the whole environment.
// Comments and the order of the other lines are kept. The change applies at the next deployment,
// or straight away when "redeploy" is true.
func (s *Server) handleSetProjectEnv(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupProject(w, r)
	if !ok {
		return
	}
	var req struct {
		Set      map[string]string `json:"set"`
		Unset    []string          `json:"unset"`
		Redeploy bool              `json:"redeploy"`
	}
	if !decode(w, r, &req) {
		return
	}
	// Variables can decide what a program runs (NODE_OPTIONS, LD_PRELOAD) and fill in the paths of a
	// Compose file, so for an app with access to the device they are as sensitive as its image.
	if !mayUseHostAccess(r) && controlsHost(p) {
		writeError(w, http.StatusForbidden, errHostAppAdmin)
		return
	}
	if req.Redeploy && !keyAllows(r, store.PermDeploy) {
		writeError(w, http.StatusForbidden, "this API key may change variables but not deploy; leave out redeploy or add the deploy permission")
		return
	}
	if len(req.Set)+len(req.Unset) == 0 {
		writeError(w, http.StatusBadRequest, "give variables to set or unset")
		return
	}
	if len(req.Set)+len(req.Unset) > 200 {
		writeError(w, http.StatusBadRequest, "at most 200 changes at once")
		return
	}
	drop := map[string]bool{}
	for _, k := range req.Unset {
		if !envVarNameRe.MatchString(k) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("%q is not a valid variable name", k))
			return
		}
		drop[k] = true
	}
	for k, v := range req.Set {
		if !envVarNameRe.MatchString(k) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("%q is not a valid variable name", k))
			return
		}
		if strings.ContainsAny(v, "\n\r\x00") || len(v) > 64<<10 {
			writeError(w, http.StatusBadRequest, k+": values must be a single line of up to 64 KiB")
			return
		}
		if drop[k] {
			writeError(w, http.StatusBadRequest, k+" is both set and unset")
			return
		}
	}
	done := map[string]bool{}
	out := make([]string, 0, len(p.Runtime.Env)+len(req.Set))
	for _, l := range p.Runtime.Env {
		k, _, isVar := strings.Cut(strings.TrimSpace(l), "=")
		if t := strings.TrimSpace(l); !isVar || strings.HasPrefix(t, "#") || !envVarNameRe.MatchString(k) {
			out = append(out, l)
			continue
		}
		if drop[k] {
			continue
		}
		if v, ok := req.Set[k]; ok {
			if !done[k] {
				out = append(out, k+"="+v)
				done[k] = true
			}
			continue
		}
		out = append(out, l)
	}
	keys := make([]string, 0, len(req.Set))
	for k := range req.Set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !done[k] {
			out = append(out, k+"="+req.Set[k])
		}
	}
	p.Runtime.Env = out
	if err := s.store.UpdateProject(r.Context(), p); err != nil {
		s.internal(w, err)
		return
	}
	s.event(r.Context(), p.DeviceID, "info", "project.env", fmt.Sprintf("%s changed %d environment variable(s) of %s", actorName(r), len(req.Set)+len(req.Unset), p.Name))
	resp := map[string]any{"set": keys, "unset": req.Unset, "applied": false}
	if req.Redeploy {
		d, err := s.deploy(r.Context(), p, nil, store.TriggerManual)
		if err != nil {
			writeError(w, http.StatusBadRequest, "saved, but the redeploy could not start: "+err.Error())
			return
		}
		resp["applied"], resp["deployment"] = true, d
	}
	writeJSON(w, http.StatusOK, resp)
}
