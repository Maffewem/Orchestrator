package server

// What an AI workspace's own API key may do. The key has the operator role at most, and on top of
// that it is limited to the projects its workspace created: every route below is checked against
// the workspace's resource list before the handler runs. Anything not listed is refused, so new
// routes are closed to workspaces until someone adds them here on purpose.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Maffewem/Orchestrator/internal/store"
)

// workspaceIdentity resolves a workspace's API key. While the feature is off, or once the
// workspace is gone, the key is worth nothing.
func (s *Server) workspaceIdentity(ctx context.Context, k *store.APIKey) *identity {
	if !s.aiWorkspaceEnabled(ctx) {
		return nil
	}
	ws, err := s.store.AIWorkspaceByKey(ctx, k.ID)
	if err != nil {
		return nil
	}
	return &identity{Name: "workspace:" + ws.Name, Role: store.RoleOperator, Key: true, Workspace: ws.ID}
}

// What a route's {id} refers to.
const (
	scopeNone       = iota // no project involved
	scopeProject           // {id} is a project the workspace must own
	scopeDeployment        // {id} is a deployment of such a project
	scopeList              // lists projects; the handler filters to what the workspace may see
)

var workspaceRoutes = map[string]int{
	"GET /api/workspace/self":             scopeNone,
	"GET /api/workspace/projects":         scopeNone,
	"POST /api/workspace/projects":        scopeNone,
	"GET /api/workspace/approvals":        scopeNone,
	"GET /api/projects":                   scopeList,
	"POST /api/workspace/approvals":       scopeNone,
	"POST /api/workspace/claude":          scopeNone,
	"GET /api/projects/{id}":              scopeProject,
	"PATCH /api/projects/{id}":            scopeProject,
	"DELETE /api/projects/{id}":           scopeProject,
	"GET /api/projects/{id}/deployments":  scopeProject,
	"POST /api/projects/{id}/deployments": scopeProject,
	"GET /api/projects/{id}/env":          scopeProject,
	"GET /api/projects/{id}/domains":      scopeProject,
	"PUT /api/projects/{id}/env":          scopeProject,
	"GET /api/projects/{id}/metrics":      scopeProject,
	"GET /api/deployments/{id}":           scopeDeployment,
	"POST /api/deployments/{id}/retry":    scopeDeployment,
	"POST /api/deployments/{id}/rollback": scopeDeployment,
}

// workspaceDenied returns why a workspace key may not make this call, or "" when it may. Calls that
// change something are written to the workspace's audit trail.
func (s *Server) workspaceDenied(r *http.Request, pattern string, id *identity) string {
	kind, ok := workspaceRoutes[pattern]
	if !ok {
		return "an AI workspace's key can only use the /api/workspace routes and the projects it created; ask an administrator if it needs more"
	}
	ctx := r.Context()
	detail := r.URL.Path
	readAll := false
	if r.Method == http.MethodGet {
		if ws, err := s.store.GetAIWorkspace(ctx, id.Workspace); err == nil {
			readAll = ws.Config.ReadAll
		}
	}
	if kind == scopeList {
		if !readAll {
			return "this workspace can only list its own projects (GET /api/workspace/projects); an administrator can turn on read-only access to all projects"
		}
		id.MaskSecrets = true
		return ""
	}
	switch kind {
	case scopeProject, scopeDeployment:
		pid := r.PathValue("id")
		if kind == scopeDeployment {
			d, err := s.store.GetDeployment(ctx, pid)
			if err != nil {
				return "that deployment does not belong to this workspace"
			}
			pid = d.ProjectID
		}
		if !s.store.AIWorkspaceOwns(ctx, id.Workspace, pid) {
			if readAll { // read-only access to every project, secrets masked
				id.MaskSecrets = true
				return ""
			}
			return "that project was not created by this workspace"
		}
		if p, err := s.store.GetProject(ctx, pid); err == nil {
			detail = p.Name + " " + r.URL.Path
			// A workspace may not move a project to another device.
			if pattern == "PATCH /api/projects/{id}" {
				body, _ := io.ReadAll(io.LimitReader(r.Body, 8<<20))
				r.Body = io.NopCloser(bytes.NewReader(body))
				var in struct {
					DeviceID *string `json:"device_id"`
				}
				if json.Unmarshal(body, &in) == nil && in.DeviceID != nil && *in.DeviceID != p.DeviceID {
					return "a workspace can't move a project to another device"
				}
			}
		}
	}
	if kind != scopeNone && r.Method != http.MethodGet { // the /api/workspace routes record themselves
		s.store.AddAIAudit(ctx, id.Workspace, "workspace", r.Method+" "+strings.TrimPrefix(pattern[strings.Index(pattern, " ")+1:], "/api/"), detail)
	}
	return ""
}

func (s *Server) currentWorkspace(w http.ResponseWriter, r *http.Request) (*store.AIWorkspace, bool) {
	id := identityFrom(r)
	if id == nil || id.Workspace == "" {
		writeError(w, http.StatusForbidden, "these routes are for an AI workspace's own key")
		return nil, false
	}
	ws, err := s.store.GetAIWorkspace(r.Context(), id.Workspace)
	if err != nil {
		writeError(w, http.StatusNotFound, "this workspace no longer exists")
		return nil, false
	}
	return ws, true
}

func (s *Server) handleWorkspaceSelf(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.currentWorkspace(w, r)
	if !ok {
		return
	}
	dev := ""
	if d, err := s.store.GetDevice(r.Context(), ws.DeviceID); err == nil {
		dev = d.Name
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name": ws.Name, "device_id": ws.DeviceID, "device_name": dev, "mode": ws.Config.Mode,
		"read_all": ws.Config.ReadAll, "cpus": ws.Config.CPUs, "memory_mb": ws.Config.MemoryMB, "projects": s.store.CountAIWorkspaceResources(r.Context(), ws.ID),
		"can":    []string{"create and manage its own projects (POST /api/workspace/projects)", "read and set their environment (PUT /api/projects/{id}/env)", "deploy, retry and roll back its projects", "ask an administrator to approve host-level options (POST /api/workspace/approvals)"},
		"cannot": []string{"change, deploy or delete projects it did not create", "mount host folders, use host networking or privileged mode without approval", "manage keys, webhooks or accounts"},
	})
}

func (s *Server) handleWorkspaceProjects(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.currentWorkspace(w, r)
	if !ok {
		return
	}
	ids, err := s.store.ListAIWorkspaceResources(r.Context(), ws.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	out := []ProjectView{}
	for _, id := range ids {
		if p, err := s.store.GetProject(r.Context(), id); err == nil {
			if v, err := s.projectView(r.Context(), p); err == nil {
				out = append(out, forRole(r, v))
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// bufferedResponse captures a handler's answer so the caller can look at it first.
type bufferedResponse struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (b *bufferedResponse) Header() http.Header         { return b.header }
func (b *bufferedResponse) WriteHeader(code int)        { b.code = code }
func (b *bufferedResponse) Write(p []byte) (int, error) { return b.body.Write(p) }

// handleWorkspaceCreateProject creates a project on the workspace's own device through the normal
// create handler, so every rule that applies to operators applies here, then records the project as
// the workspace's own. Host-level options are refused (see the approvals route).
func (s *Server) handleWorkspaceCreateProject(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.currentWorkspace(w, r)
	if !ok {
		return
	}
	var in projectInput
	if !decode(w, r, &in) {
		return
	}
	if in.DeviceID == "" {
		in.DeviceID = ws.DeviceID
	}
	if !wsMayPlaceOn(ws, in.DeviceID) {
		msg := "a workspace can only create projects on its own device"
		if len(ws.Config.Cluster.AllowedDevices) > 0 {
			msg += " or one of its allowed devices"
		}
		writeError(w, http.StatusForbidden, msg)
		return
	}
	if s.store.CountAIWorkspaceResources(r.Context(), ws.ID) >= maxWorkspaceProjects {
		writeError(w, http.StatusConflict, fmt.Sprintf("a workspace can own at most %d projects; delete some first", maxWorkspaceProjects))
		return
	}
	body, _ := json.Marshal(in)
	r2 := r.Clone(r.Context())
	r2.Body = io.NopCloser(bytes.NewReader(body))
	rec := &bufferedResponse{header: http.Header{}, code: http.StatusOK}
	s.handleCreateProject(rec, r2)
	if rec.code == http.StatusCreated {
		var v struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		var pv struct {
			Project struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"project"`
		}
		if json.Unmarshal(rec.body.Bytes(), &v) == nil && v.ID != "" {
			pv.Project.ID, pv.Project.Name = v.ID, v.Name
		} else {
			json.Unmarshal(rec.body.Bytes(), &pv)
		}
		if pv.Project.ID != "" {
			s.store.AddAIWorkspaceResource(r.Context(), ws.ID, pv.Project.ID)
			s.applyWorkspaceClusterTo(r.Context(), ws, pv.Project.ID)
			s.auditWorkspace(r.Context(), ws, "workspace", "project.created", pv.Project.Name)
		}
	} else if rec.code == http.StatusForbidden && len(hostAccessOf(in.Source, in.Runtime)) > 0 {
		s.auditWorkspace(r.Context(), ws, "workspace", "project.refused", "host-level options need approval")
		writeError(w, http.StatusForbidden, errHostAccessAdmin+" A workspace can ask an administrator to approve it: POST /api/workspace/approvals with kind \"project.create\" and the same body as payload.")
		return
	}
	for k, vs := range rec.header {
		w.Header()[k] = vs
	}
	w.WriteHeader(rec.code)
	w.Write(rec.body.Bytes())
}

const maxWorkspaceProjects = 50

func (s *Server) handleWorkspaceApprovals(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.currentWorkspace(w, r)
	if !ok {
		return
	}
	rows, err := s.store.ListAIApprovals(r.Context(), ws.ID, false)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

// handleWorkspaceRequestApproval records a request an administrator can approve in the dashboard.
func (s *Server) handleWorkspaceRequestApproval(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.currentWorkspace(w, r)
	if !ok {
		return
	}
	var req struct {
		Kind    string          `json:"kind"`
		Payload json.RawMessage `json:"payload"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Kind != approvalProjectCreate {
		writeError(w, http.StatusBadRequest, `kind must be "project.create"`)
		return
	}
	var in projectInput
	if err := json.Unmarshal(req.Payload, &in); err != nil {
		writeError(w, http.StatusBadRequest, "payload must be a project, as for POST /api/workspace/projects")
		return
	}
	if pending, _ := s.store.ListAIApprovals(r.Context(), ws.ID, true); len(pending) >= 10 {
		writeError(w, http.StatusConflict, "there are already 10 requests waiting for an administrator")
		return
	}
	in.DeviceID = ws.DeviceID
	if err := s.validateProject(r.Context(), &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	summary := "Create worker " + in.Name
	if access := hostAccessOf(in.Source, in.Runtime); len(access) > 0 {
		summary += " with " + strings.Join(access, ", ")
	}
	// The payload may hold secrets (environment values), so the store seals it and never returns it.
	payload, _ := json.Marshal(in)
	a := &store.AIApproval{WorkspaceID: ws.ID, Kind: req.Kind, Summary: summary, Payload: payload}
	if err := s.store.CreateAIApproval(r.Context(), a); err != nil {
		s.internal(w, err)
		return
	}
	s.auditWorkspace(r.Context(), ws, "workspace", "approval.requested", summary)
	s.event(r.Context(), ws.DeviceID, "warning", "aiworkspace.approval", fmt.Sprintf("Workspace %s is asking for approval: %s", ws.Name, summary))
	writeJSON(w, http.StatusAccepted, a)
}
