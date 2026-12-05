package server

// AI workspaces: a worker that runs Claude Code in tmux beside the fleet it manages.
//
// The whole feature lives in this file, aiworkspace_scope.go, aiworkspace_docs.go, store/aiworkspace.go
// and web/src/pages/aiworkspace/. It is off by default (setting "ai_workspace" or ORCH_AI_WORKSPACE=1).
// A workspace is an ordinary image project (plus an optional Docker sidecar project), so everything
// the dashboard already does for workers works on it. See docs/AI_WORKSPACE.md for how to remove it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

const (
	settingAIWorkspace = "ai_workspace"
	// aiWorkspaceHome is the workspace user's home inside the image (see workspace/Dockerfile).
	aiWorkspaceHome = "/home/claude"
	wsProxyImage    = "tecnativa/docker-socket-proxy:0.3.0"
	wsDinDImage     = "docker:27-dind"
	defaultWSImage  = "ghcr.io/maffewem/orchestrator-workspace:latest"
)

// Environment variables that carry the Claude credential, by kind.
var wsCredentialEnv = map[string]string{"api_key": "ANTHROPIC_API_KEY", "oauth_token": "CLAUDE_CODE_OAUTH_TOKEN"}

var wsNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)

// aiWorkspaceEnv reports the ORCH_AI_WORKSPACE override: on, off, or unset.
func aiWorkspaceEnv() (on, set bool) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ORCH_AI_WORKSPACE"))) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	}
	return false, false
}

// aiWorkspaceEnabled is the feature flag. The environment variable wins over the saved setting.
func (s *Server) aiWorkspaceEnabled(ctx context.Context) bool {
	if on, set := aiWorkspaceEnv(); set {
		return on
	}
	v, _ := s.store.GetSetting(ctx, settingAIWorkspace)
	return v == "1"
}

// aiOn answers 404 while the feature is off, as if the routes did not exist.
func (s *Server) aiOn(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.aiWorkspaceEnabled(r.Context()) {
			writeError(w, http.StatusNotFound, "AI workspaces are switched off; an administrator can enable them in Settings")
			return
		}
		h(w, r)
	}
}

// registerAIWorkspace adds the feature's routes. reg registers a route at the role its pattern implies.
func (s *Server) registerAIWorkspace(mux *http.ServeMux) {
	reg := func(pattern, role string, h http.HandlerFunc) {
		s.routes = append(s.routes, routeInfo{pattern, role})
		mux.Handle(pattern, s.authedAs(pattern, role, h))
	}
	on := s.aiOn
	reg("GET /api/ai-workspace", store.RoleViewer, s.handleAIWorkspaceStatus)
	reg("PUT /api/settings/ai-workspace", store.RoleAdmin, s.handleSetAIWorkspace)
	reg("GET /api/ai-workspaces", store.RoleViewer, on(s.handleListAIWorkspaces))
	reg("POST /api/ai-workspaces", store.RoleAdmin, on(s.handleCreateAIWorkspace))
	reg("GET /api/ai-workspaces/{id}", store.RoleViewer, on(s.handleGetAIWorkspace))
	reg("PATCH /api/ai-workspaces/{id}", store.RoleAdmin, on(s.handleUpdateAIWorkspace))
	reg("GET /api/ai-workspaces/{id}/env", store.RoleAdmin, on(s.handleGetWorkspaceEnv))
	reg("PUT /api/ai-workspaces/{id}/env", store.RoleAdmin, on(s.handlePutWorkspaceEnv))
	reg("DELETE /api/ai-workspaces/{id}", store.RoleAdmin, on(s.handleDeleteAIWorkspace))
	reg("PUT /api/ai-workspaces/{id}/cluster", store.RoleAdmin, on(s.handleSetWorkspaceCluster))
	reg("POST /api/ai-workspaces/{id}/terminal", store.RoleAdmin, on(s.handleAIWorkspaceTerminal))
	reg("PUT /api/ai-workspaces/{id}/ssh", store.RoleAdmin, on(s.handleSetWorkspaceSSH))
	reg("POST /api/ai-workspaces/{id}/claude", store.RoleAdmin, on(s.handleAIWorkspaceClaude))
	reg("GET /api/ai-workspaces/{id}/audit", store.RoleViewer, on(s.handleAIWorkspaceAudit))
	reg("GET /api/ai-workspaces/{id}/approvals", store.RoleViewer, on(s.handleListAIApprovals))
	reg("POST /api/ai-workspaces/{id}/approvals/{aid}", store.RoleAdmin, on(s.handleDecideAIApproval))
	// What a workspace calls with its own key (operator at most, never admin).
	reg("GET /api/workspace/self", store.RoleOperator, on(s.handleWorkspaceSelf))
	reg("GET /api/workspace/projects", store.RoleOperator, on(s.handleWorkspaceProjects))
	reg("POST /api/workspace/projects", store.RoleOperator, on(s.handleWorkspaceCreateProject))
	reg("GET /api/workspace/approvals", store.RoleOperator, on(s.handleWorkspaceApprovals))
	reg("POST /api/workspace/approvals", store.RoleOperator, on(s.handleWorkspaceRequestApproval))
	reg("POST /api/workspace/claude", store.RoleOperator, on(s.handleWorkspaceClaude))
}

// --- feature flag ---

func (s *Server) handleAIWorkspaceStatus(w http.ResponseWriter, r *http.Request) {
	_, locked := aiWorkspaceEnv()
	n := 0
	if ws, err := s.store.ListAIWorkspaces(r.Context()); err == nil {
		n = len(ws)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": s.aiWorkspaceEnabled(r.Context()), "locked_by_env": locked,
		"image": s.workspaceImage(r.Context()), "workspaces": n,
	})
}

func (s *Server) handleSetAIWorkspace(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &req) {
		return
	}
	if _, set := aiWorkspaceEnv(); set {
		writeError(w, http.StatusConflict, "ORCH_AI_WORKSPACE is set on the server, which overrides this setting; change or remove it there")
		return
	}
	v := "0"
	if req.Enabled {
		v = "1"
	}
	if err := s.store.SetSetting(r.Context(), settingAIWorkspace, v); err != nil {
		s.internal(w, err)
		return
	}
	s.event(r.Context(), "", "warning", "aiworkspace.setting", fmt.Sprintf("%s set AI workspaces to %s", actorName(r), map[bool]string{true: "on", false: "off"}[req.Enabled]))
	writeJSON(w, http.StatusOK, map[string]any{"enabled": req.Enabled})
}

// workspaceImage is the image new workspaces use: the server's own registry and channel, with the
// workspace image name.
func (s *Server) workspaceImage(ctx context.Context) string {
	if self, _ := s.selfInfo(ctx); self != nil && self.ImageRef != "" {
		ref := self.ImageRef
		if i := strings.LastIndex(ref, "@"); i > 0 {
			ref = ref[:i]
		}
		slash := strings.LastIndex(ref, "/")
		name, tag := ref[slash+1:], "latest"
		if c := strings.Index(name, ":"); c >= 0 {
			name, tag = name[:c], name[c+1:]
		}
		if name == "orchestrator" && !strings.HasPrefix(tag, "sha-") {
			return ref[:slash+1] + "orchestrator-workspace:" + tag
		}
	}
	return defaultWSImage
}

// --- views ---

type wsView struct {
	*store.AIWorkspace
	Project   *store.Project `json:"project,omitempty"`
	Sidecar   *store.Project `json:"sidecar,omitempty"`
	Device    string         `json:"device_name,omitempty"`
	State     string         `json:"state"` // running, stopped, missing, unknown
	Projects  int            `json:"projects"`
	Pending   int            `json:"pending_approvals"`
	Container string         `json:"container,omitempty"`
	// ContainerID is the workspace container's current ID on its device (empty when it does not
	// exist yet); the dashboard needs it to start, stop and restart the workspace.
	ContainerID string `json:"container_id,omitempty"`
}

func (s *Server) wsView(ctx context.Context, w *store.AIWorkspace) wsView {
	v := wsView{AIWorkspace: w, State: "unknown"}
	if p, err := s.store.GetProject(ctx, w.ProjectID); err == nil {
		v.Container = serviceOf(p)
		p.Runtime.Env = maskEnv(p.Runtime.Env)
		v.Project = p
	} else {
		v.State = "missing"
	}
	if w.Config.SidecarID != "" {
		if p, err := s.store.GetProject(ctx, w.Config.SidecarID); err == nil {
			p.Runtime.Env = maskEnv(p.Runtime.Env)
			v.Sidecar = p
		}
	}
	if d, err := s.store.GetDevice(ctx, w.DeviceID); err == nil {
		v.Device = d.Name
		if v.Project != nil {
			v.State = "stopped"
			for _, c := range d.Containers {
				if c.Name == v.Container {
					v.State, v.ContainerID = c.State, c.ID
				}
			}
		}
	}
	v.Projects = s.store.CountAIWorkspaceResources(ctx, w.ID)
	if ap, err := s.store.ListAIApprovals(ctx, w.ID, true); err == nil {
		v.Pending = len(ap)
	}
	return v
}

func (s *Server) lookupAIWorkspace(w http.ResponseWriter, r *http.Request) (*store.AIWorkspace, bool) {
	ws, err := s.store.GetAIWorkspace(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such workspace")
		return nil, false
	} else if err != nil {
		s.internal(w, err)
		return nil, false
	}
	return ws, true
}

func (s *Server) handleListAIWorkspaces(w http.ResponseWriter, r *http.Request) {
	all, err := s.store.ListAIWorkspaces(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	out := make([]wsView, 0, len(all))
	for _, ws := range all {
		out = append(out, s.wsView(r.Context(), ws))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetAIWorkspace(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.lookupAIWorkspace(w, r)
	if !ok {
		return
	}
	v := s.wsView(r.Context(), ws)
	res, _ := s.store.ListAIWorkspaceResources(r.Context(), ws.ID)
	var made []*store.Project
	for _, id := range res {
		if p, err := s.store.GetProject(r.Context(), id); err == nil {
			p.Runtime.Env = maskEnv(p.Runtime.Env)
			made = append(made, p)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspace": v, "created": made})
}

// --- create, update, delete ---

type wsInput struct {
	Name           string  `json:"name"`
	DeviceID       string  `json:"device_id"`
	CredentialKind string  `json:"credential_kind"` // api_key or oauth_token
	Credential     string  `json:"credential"`
	Mode           string  `json:"mode"`
	ProxyWrites    bool    `json:"proxy_writes"`
	ReadAll        bool    `json:"read_all"`     // read-only access to every project
	ConfirmRoot    bool    `json:"confirm_root"` // required for mode "sock"
	CPUs           float64 `json:"cpus"`
	MemoryMB       int     `json:"memory_mb"`
	Image          string  `json:"image"`
	ServerURL      string  `json:"server_url"`
}

func (in *wsInput) check() error {
	switch in.Mode {
	case "":
		in.Mode = store.WSModeAPI
	case store.WSModeAPI, store.WSModeProxy, store.WSModeDinD:
	case store.WSModeSock:
		if !in.ConfirmRoot {
			return errors.New("the Docker socket gives the workspace root on the device; confirm that you understand (confirm_root) to use it")
		}
	default:
		return errors.New("mode must be api, proxy, dind or sock")
	}
	if in.ProxyWrites && in.Mode != store.WSModeProxy {
		in.ProxyWrites = false
	}
	if in.CPUs < 0 || in.CPUs > 64 {
		return errors.New("CPU limit must be between 0 (none) and 64 cores")
	}
	if in.MemoryMB < 0 || in.MemoryMB > 1<<20 {
		return errors.New("memory limit is out of range")
	}
	return nil
}

func (s *Server) requireWorkspaceDevice(ctx context.Context, id string) (*store.Device, error) {
	d, err := s.store.GetDevice(ctx, id)
	if err != nil {
		return nil, errors.New("choose a device to run the workspace on")
	}
	if d.Maintenance {
		return nil, errMaintenance(d)
	}
	if !hasCap(d, api.CapWorkspace) {
		return nil, errors.New(errAgentTooOld(d, "AI workspaces (CPU limits, privileged sandboxes and private networks)").Error())
	}
	return d, nil
}

func (s *Server) handleCreateAIWorkspace(w http.ResponseWriter, r *http.Request) {
	var in wsInput
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !wsNameRe.MatchString(in.Name) {
		writeError(w, http.StatusBadRequest, "name must be lowercase letters, digits and dashes (up to 41 characters)")
		return
	}
	if err := in.check(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	envName, ok := wsCredentialEnv[in.CredentialKind]
	if !ok {
		writeError(w, http.StatusBadRequest, "credential_kind must be api_key or oauth_token")
		return
	}
	if cred := strings.TrimSpace(in.Credential); cred == "" || strings.ContainsAny(cred, "\n\r\x00") {
		writeError(w, http.StatusBadRequest, "paste the Claude credential (a single line)")
		return
	}
	in.Credential = strings.TrimSpace(in.Credential)
	d, err := s.requireWorkspaceDevice(r.Context(), in.DeviceID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	existing, _ := s.store.ListAIWorkspaces(r.Context())
	for _, e := range existing {
		if e.Name == in.Name {
			writeError(w, http.StatusConflict, "a workspace with that name already exists")
			return
		}
	}
	image := strings.TrimSpace(in.Image)
	if image == "" {
		image = s.workspaceImage(r.Context())
	}
	serverURL := strings.TrimRight(strings.TrimSpace(in.ServerURL), "/")
	if serverURL == "" {
		if urls := s.agentURLs(r.Context()); len(urls) > 0 {
			serverURL = strings.TrimRight(urls[0], "/")
		} else {
			scheme := "http"
			if r.TLS != nil {
				scheme = "https"
			}
			serverURL = scheme + "://" + r.Host
		}
	}
	ctx := r.Context()
	who := actorName(r)
	cfg := store.WorkspaceConfig{Mode: in.Mode, ProxyWrites: in.ProxyWrites, ReadAll: in.ReadAll, CPUs: in.CPUs, MemoryMB: in.MemoryMB, Image: image, Credential: envName}
	ws := &store.AIWorkspace{Name: in.Name, DeviceID: d.ID, Config: cfg, CreatedBy: who}
	if err := s.store.CreateAIWorkspace(ctx, ws); errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a workspace with that name already exists")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	fail := func(status int, err error) {
		s.removeWorkspaceRecords(ctx, ws, true)
		writeError(w, status, err.Error())
	}
	k, token, err := s.store.CreateWorkspaceKey(ctx, "workspace "+ws.Name, who)
	if err != nil {
		fail(http.StatusInternalServerError, err)
		return
	}
	ws.KeyID = k.ID
	if err := s.store.UpdateAIWorkspace(ctx, ws); err != nil {
		fail(http.StatusInternalServerError, err)
		return
	}
	env := []string{
		envName + "=" + in.Credential,
		"ORCH_URL=" + serverURL,
		"ORCH_API_KEY=" + token,
		"ORCH_WORKSPACE=" + ws.Name,
		"ORCH_DEVICE=" + d.ID,
	}
	if err := s.reconcileWorkspace(ctx, ws, env); err != nil {
		fail(http.StatusBadRequest, err)
		return
	}
	s.auditWorkspace(ctx, ws, who, "workspace.created", fmt.Sprintf("created on %s, access mode %s%s", d.Name, cfg.Mode, map[bool]string{true: ", read-only access to all projects", false: ""}[cfg.ReadAll]))
	s.event(ctx, d.ID, "warning", "aiworkspace.created", fmt.Sprintf("%s created AI workspace %s (access mode %s)", who, ws.Name, cfg.Mode))
	writeJSON(w, http.StatusCreated, s.wsView(ctx, ws))
}

// wsNames are the container and project names a workspace uses.
func wsSidecarName(ws *store.AIWorkspace) string {
	if ws.Config.Mode == store.WSModeDinD {
		return ws.Name + "-dind"
	}
	return ws.Name + "-docker"
}

func wsNetwork(ws *store.AIWorkspace) string { return "orch-ws-" + ws.Name }

// reconcileWorkspace makes the workspace's projects match its configuration and (re)deploys them.
// env is merged into the workspace project's environment (an empty list keeps what it has).
func (s *Server) reconcileWorkspace(ctx context.Context, ws *store.AIWorkspace, env []string) error {
	cfg := &ws.Config
	var sidecar *store.Project
	sideNeeded := cfg.Mode == store.WSModeProxy || cfg.Mode == store.WSModeDinD
	if cfg.SidecarID != "" {
		sidecar, _ = s.store.GetProject(ctx, cfg.SidecarID)
	}
	dockerHost := ""
	cfg.Network = ""
	if sideNeeded {
		cfg.Network = wsNetwork(ws)
		name := wsSidecarName(ws)
		rt := store.Runtime{Ports: []string{}, Restart: "unless-stopped", Network: cfg.Network}
		src := store.Source{Type: store.SourceImage}
		switch cfg.Mode {
		case store.WSModeProxy:
			src.Image = wsProxyImage
			post := "0"
			if cfg.ProxyWrites {
				post = "1"
			}
			rt.Env = []string{"CONTAINERS=1", "IMAGES=1", "NETWORKS=1", "VOLUMES=1", "INFO=1", "VERSION=1", "POST=" + post,
				"EXEC=0", "BUILD=0", "SERVICES=0", "SWARM=0", "SECRETS=0", "CONFIGS=0", "PLUGINS=0", "NODES=0", "TASKS=0", "SYSTEM=0", "AUTH=0", "DISTRIBUTION=0", "SESSION=0", "GRPC=0"}
			rt.Volumes = []string{"/var/run/docker.sock:/var/run/docker.sock:ro"}
			rt.MemoryMB = 128
		case store.WSModeDinD:
			src.Image = wsDinDImage
			rt.Env = []string{"DOCKER_TLS_CERTDIR="}
			rt.Volumes = []string{ws.Name + "-dind:/var/lib/docker"}
			rt.Privileged = true
			rt.MemoryMB, rt.CPUs = cfg.MemoryMB, cfg.CPUs
		}
		if sidecar == nil {
			sidecar = &store.Project{Name: name, DeviceID: ws.DeviceID, Source: src, Runtime: rt}
			if err := s.store.CreateProject(ctx, sidecar); err != nil {
				return fmt.Errorf("creating %s: %w", name, err)
			}
		} else {
			old := sidecar.Name
			sidecar.Name, sidecar.Source, sidecar.Runtime = name, src, rt
			if old != name { // the sidecar changed kind: its old container must go
				s.removeProjectContainer(ctx, sidecar.DeviceID, old)
			}
			if err := s.store.UpdateProject(ctx, sidecar); err != nil {
				return err
			}
		}
		cfg.SidecarID = sidecar.ID
		dockerHost = "tcp://" + serviceOf(sidecar) + ":2375"
	} else if sidecar != nil {
		s.removeWorkspaceProject(ctx, sidecar)
		cfg.SidecarID = ""
	}

	vols := []string{ws.Name + "-workspace:" + aiWorkspaceHome + "/workspace", ws.Name + "-claude:" + aiWorkspaceHome + "/.claude"}
	if cfg.Mode == store.WSModeSock {
		vols = append(vols, "/var/run/docker.sock:/var/run/docker.sock")
		dockerHost = ""
	}
	rt := store.Runtime{Ports: []string{}, Env: []string{}, Restart: "unless-stopped", Volumes: vols, Network: cfg.Network, CPUs: cfg.CPUs, MemoryMB: cfg.MemoryMB}
	main, _ := s.store.GetProject(ctx, ws.ProjectID)
	if main != nil {
		rt.Env = main.Runtime.Env
	}
	set := func(k, v string) {
		for i, l := range rt.Env {
			if strings.HasPrefix(l, k+"=") {
				if v == "" {
					rt.Env = append(rt.Env[:i], rt.Env[i+1:]...)
				} else {
					rt.Env[i] = k + "=" + v
				}
				return
			}
		}
		if v != "" {
			rt.Env = append(rt.Env, k+"="+v)
		}
	}
	for _, l := range env {
		k, v, _ := strings.Cut(l, "=")
		set(k, v)
	}
	set("DOCKER_HOST", dockerHost)
	// Tell the workspace which numbers are its own container's caps and which are the device's, so
	// Claude does not mistake the workspace's memory limit for the device's RAM.
	set("ORCH_LIMIT_MEMORY_MB", strconv.Itoa(cfg.MemoryMB))
	set("ORCH_LIMIT_CPUS", strconv.FormatFloat(cfg.CPUs, 'f', -1, 64))
	if dev, err := s.store.GetDevice(ctx, ws.DeviceID); err == nil && dev != nil {
		set("ORCH_DEVICE_MEMORY_MB", strconv.FormatUint(dev.Host.MemoryTotal>>20, 10))
		set("ORCH_DEVICE_CPUS", strconv.Itoa(dev.Host.CPUs))
		set("ORCH_DEVICE_NAME", dev.Name)
	}
	applyWorkspaceSSH(cfg.SSH, &rt, set)
	src := store.Source{Type: store.SourceImage, Image: cfg.Image}
	if main == nil {
		main = &store.Project{Name: ws.Name, DeviceID: ws.DeviceID, Source: src, Runtime: rt}
		if err := s.store.CreateProject(ctx, main); errors.Is(err, store.ErrConflict) {
			return errors.New("a worker named " + ws.Name + " already exists; choose another workspace name")
		} else if err != nil {
			return err
		}
		ws.ProjectID = main.ID
	} else {
		main.Source, main.Runtime = src, rt
		if err := s.store.UpdateProject(ctx, main); err != nil {
			return err
		}
	}
	if err := s.store.UpdateAIWorkspace(ctx, ws); err != nil {
		return err
	}
	if sidecar != nil && sideNeeded {
		if _, err := s.deploy(ctx, sidecar, nil, store.TriggerManual); err != nil {
			return fmt.Errorf("starting %s: %w", sidecar.Name, err)
		}
	}
	if _, err := s.deploy(ctx, main, nil, store.TriggerManual); err != nil {
		return fmt.Errorf("starting the workspace: %w", err)
	}
	return nil
}

func (s *Server) removeProjectContainer(ctx context.Context, deviceID, project string) {
	if d, err := s.store.GetDevice(ctx, deviceID); err == nil && hasCap(d, api.CapPreview) {
		s.store.CreateCommand(ctx, d.ID, api.ActionRemove, serviceName(project), nil)
	}
}

// removeWorkspaceProject deletes a project and removes its container; volumes are kept.
func (s *Server) removeWorkspaceProject(ctx context.Context, p *store.Project) {
	s.removeProjectContainer(ctx, p.DeviceID, serviceOf(p))
	if err := s.store.DeleteProject(ctx, p.ID); err != nil {
		s.log.Warn("remove workspace project", "project", p.Name, "err", err)
	}
	s.syncProxy(context.WithoutCancel(ctx), p.DeviceID)
}

// removeWorkspaceRecords revokes the key and drops the workspace's rows (not the projects it created).
func (s *Server) removeWorkspaceRecords(ctx context.Context, ws *store.AIWorkspace, withProjects bool) {
	if ws.KeyID != "" {
		s.store.DeleteAPIKey(ctx, ws.KeyID)
	}
	if withProjects {
		if p, err := s.store.GetProject(ctx, ws.Config.SidecarID); err == nil {
			s.removeWorkspaceProject(ctx, p)
		}
		if p, err := s.store.GetProject(ctx, ws.ProjectID); err == nil {
			s.removeWorkspaceProject(ctx, p)
		}
	}
	s.store.DeleteAIWorkspace(ctx, ws.ID)
}

func (s *Server) handleUpdateAIWorkspace(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.lookupAIWorkspace(w, r)
	if !ok {
		return
	}
	var in struct {
		Mode           *string  `json:"mode"`
		ProxyWrites    *bool    `json:"proxy_writes"`
		ReadAll        *bool    `json:"read_all"`
		ConfirmRoot    bool     `json:"confirm_root"`
		CPUs           *float64 `json:"cpus"`
		MemoryMB       *int     `json:"memory_mb"`
		CredentialKind string   `json:"credential_kind"`
		Credential     string   `json:"credential"`
	}
	if !decode(w, r, &in) {
		return
	}
	cfg := ws.Config
	// Read-only access to all projects is only a server-side rule, so changing it never restarts the workspace.
	if in.ReadAll != nil && *in.ReadAll != cfg.ReadAll {
		ws.Config.ReadAll = *in.ReadAll
		if err := s.store.UpdateAIWorkspace(r.Context(), ws); err != nil {
			s.internal(w, err)
			return
		}
		state := "off"
		if ws.Config.ReadAll {
			state = "on"
		}
		s.auditWorkspace(r.Context(), ws, actorName(r), "workspace.read_all", "read-only access to all projects turned "+state)
		s.event(r.Context(), ws.DeviceID, "warning", "aiworkspace.updated", fmt.Sprintf("%s turned read-only access to all projects %s for AI workspace %s", actorName(r), state, ws.Name))
		cfg = ws.Config
	}
	probe := wsInput{Mode: cfg.Mode, ProxyWrites: cfg.ProxyWrites, CPUs: cfg.CPUs, MemoryMB: cfg.MemoryMB, ConfirmRoot: in.ConfirmRoot}
	if in.Mode == nil && in.ProxyWrites == nil && in.CPUs == nil && in.MemoryMB == nil && in.Credential == "" {
		writeJSON(w, http.StatusOK, s.wsView(r.Context(), ws))
		return
	}
	if in.Mode != nil {
		probe.Mode = *in.Mode
	}
	if in.ProxyWrites != nil {
		probe.ProxyWrites = *in.ProxyWrites
	}
	if in.CPUs != nil {
		probe.CPUs = *in.CPUs
	}
	if in.MemoryMB != nil {
		probe.MemoryMB = *in.MemoryMB
	}
	if probe.Mode == store.WSModeSock && cfg.Mode == store.WSModeSock {
		probe.ConfirmRoot = true // already confirmed when it was chosen
	}
	if err := probe.check(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := s.requireWorkspaceDevice(r.Context(), ws.DeviceID); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	var env []string
	if in.Credential != "" {
		name, ok := wsCredentialEnv[in.CredentialKind]
		cred := strings.TrimSpace(in.Credential)
		if !ok || cred == "" || strings.ContainsAny(cred, "\n\r\x00") {
			writeError(w, http.StatusBadRequest, "send credential_kind (api_key or oauth_token) with a single-line credential")
			return
		}
		if name != ws.Config.Credential { // switching kind: drop the old variable
			env = append(env, ws.Config.Credential+"=")
		}
		env = append(env, name+"="+cred)
		ws.Config.Credential = name
	}
	old := ws.Config.Mode
	ws.Config.Mode, ws.Config.ProxyWrites, ws.Config.CPUs, ws.Config.MemoryMB = probe.Mode, probe.ProxyWrites, probe.CPUs, probe.MemoryMB
	if err := s.reconcileWorkspace(r.Context(), ws, env); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	detail := fmt.Sprintf("access mode %s, CPUs %g, memory %d MB", ws.Config.Mode, ws.Config.CPUs, ws.Config.MemoryMB)
	if len(env) > 0 {
		detail += ", credential replaced"
	}
	if old != ws.Config.Mode {
		detail += " (was " + old + ")"
	}
	s.auditWorkspace(r.Context(), ws, actorName(r), "workspace.updated", detail)
	s.event(r.Context(), ws.DeviceID, "warning", "aiworkspace.updated", fmt.Sprintf("%s changed AI workspace %s: %s", actorName(r), ws.Name, detail))
	writeJSON(w, http.StatusOK, s.wsView(r.Context(), ws))
}

func (s *Server) handleDeleteAIWorkspace(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.lookupAIWorkspace(w, r)
	if !ok {
		return
	}
	// The workspace's own containers go; the projects it created stay, as ordinary workers.
	n := s.store.CountAIWorkspaceResources(r.Context(), ws.ID)
	s.removeWorkspaceRecords(r.Context(), ws, true)
	s.event(r.Context(), ws.DeviceID, "warning", "aiworkspace.deleted", fmt.Sprintf("%s deleted AI workspace %s; its volumes and the %d project(s) it created were kept", actorName(r), ws.Name, n))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) auditWorkspace(ctx context.Context, ws *store.AIWorkspace, actor, action, detail string) {
	if err := s.store.AddAIAudit(ctx, ws.ID, actor, action, detail); err != nil {
		s.log.Warn("workspace audit", "err", err)
	}
}

func (s *Server) handleAIWorkspaceTerminal(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.lookupAIWorkspace(w, r)
	if !ok {
		return
	}
	p, err := s.store.GetProject(r.Context(), ws.ProjectID)
	if err != nil {
		writeError(w, http.StatusConflict, "the workspace's worker is missing")
		return
	}
	s.auditWorkspace(r.Context(), ws, actorName(r), "terminal.opened", "opened the terminal")
	// The dashboard then opens the usual admin-only shell stream on this device and container.
	writeJSON(w, http.StatusOK, map[string]string{"device_id": ws.DeviceID, "container": serviceOf(p)})
}

func (s *Server) handleAIWorkspaceAudit(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.lookupAIWorkspace(w, r)
	if !ok {
		return
	}
	rows, err := s.store.ListAIAudit(r.Context(), ws.ID, 300)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

// --- approvals ---

func (s *Server) handleListAIApprovals(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.lookupAIWorkspace(w, r)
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

func (s *Server) handleDecideAIApproval(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.lookupAIWorkspace(w, r)
	if !ok {
		return
	}
	var req struct {
		Decision string `json:"decision"` // approve or deny
	}
	if !decode(w, r, &req) {
		return
	}
	a, err := s.store.GetAIApproval(r.Context(), r.PathValue("aid"))
	if err != nil || a.WorkspaceID != ws.ID {
		writeError(w, http.StatusNotFound, "no such request")
		return
	}
	who := actorName(r)
	switch req.Decision {
	case "deny":
		if done, _ := s.store.DecideAIApproval(r.Context(), a.ID, "denied", who, ""); !done {
			writeError(w, http.StatusConflict, "that request was already decided")
			return
		}
		s.auditWorkspace(r.Context(), ws, who, "approval.denied", a.Summary)
	case "approve":
		// Claim it first so a double click cannot apply it twice.
		if done, _ := s.store.DecideAIApproval(r.Context(), a.ID, "approved", who, ""); !done {
			writeError(w, http.StatusConflict, "that request was already decided")
			return
		}
		result, err := s.applyApproval(r.Context(), ws, a, who)
		if err != nil {
			s.markApproval(r.Context(), a.ID, "failed", err.Error())
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.markApproval(r.Context(), a.ID, "approved", result)
		s.auditWorkspace(r.Context(), ws, who, "approval.approved", a.Summary)
	default:
		writeError(w, http.StatusBadRequest, "decision must be approve or deny")
		return
	}
	a, _ = s.store.GetAIApproval(r.Context(), a.ID)
	writeJSON(w, http.StatusOK, a)
}

// markApproval rewrites the result of an approval that was already decided.
func (s *Server) markApproval(ctx context.Context, id, status, result string) {
	s.store.SetAIApprovalResult(ctx, id, status, result)
}

const approvalProjectCreate = "project.create"

// applyApproval carries out what the administrator approved. Only project creation exists today:
// a new worker that uses host-level options the workspace's own key may not set.
func (s *Server) applyApproval(ctx context.Context, ws *store.AIWorkspace, a *store.AIApproval, who string) (string, error) {
	if a.Kind != approvalProjectCreate {
		return "", errors.New("unknown request kind")
	}
	var in projectInput
	if err := json.Unmarshal(a.Payload, &in); err != nil {
		return "", err
	}
	in.DeviceID = ws.DeviceID
	if err := s.validateProject(ctx, &in); err != nil {
		return "", err
	}
	if err := s.validateDedicated(ctx, "", &in); err != nil {
		return "", err
	}
	if in.Source.Type == store.SourceCloudflare {
		return "", errors.New("Cloudflare projects can't be created by a workspace")
	}
	p := &store.Project{Name: in.Name, DeviceID: in.DeviceID, Source: in.Source, Runtime: in.Runtime}
	if err := s.store.CreateProject(ctx, p); errors.Is(err, store.ErrConflict) {
		return "", errors.New("a project with that name already exists")
	} else if err != nil {
		return "", err
	}
	s.store.AddAIWorkspaceResource(ctx, ws.ID, p.ID)
	s.event(ctx, p.DeviceID, "info", "project.created", fmt.Sprintf("Project %s created for workspace:%s after %s approved it", p.Name, ws.Name, who))
	s.auditWorkspace(ctx, ws, "workspace", "project.created", p.Name+" (host-level options, approved by "+who+")")
	return p.ID, nil
}

// --- user environment variables ---

// wsReservedEnv are variables the workspace sets itself; people cannot overwrite them.
// ORCH_* (the workspace key and its context) is reserved by prefix.
var wsReservedEnv = map[string]bool{"ANTHROPIC_API_KEY": true, "CLAUDE_CODE_OAUTH_TOKEN": true, "DOCKER_HOST": true,
	"HOME": true, "PATH": true, "TERM": true, "TMUX": true, "CLAUDE_CONFIG_DIR": true}

func wsEnvReserved(k string) bool { return wsReservedEnv[k] || strings.HasPrefix(k, "ORCH_") }

func envKey(line string) string { k, _, _ := strings.Cut(line, "="); return k }

// userEnv returns the workspace project's environment without the reserved variables.
func userEnv(env []string) []string {
	out := []string{}
	for _, l := range env {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "#") || t == "" || !wsEnvReserved(envKey(t)) {
			out = append(out, l)
		}
	}
	return out
}

func (s *Server) handleGetWorkspaceEnv(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.lookupAIWorkspace(w, r)
	if !ok {
		return
	}
	main, err := s.store.GetProject(r.Context(), ws.ProjectID)
	if err != nil {
		writeError(w, http.StatusNotFound, "the workspace has no container yet")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"env": userEnv(main.Runtime.Env)})
}

// handlePutWorkspaceEnv replaces the user's variables and redeploys, so they reach the tmux
// session where Claude runs (it starts from the container's environment).
func (s *Server) handlePutWorkspaceEnv(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.lookupAIWorkspace(w, r)
	if !ok {
		return
	}
	var in struct {
		Env []string `json:"env"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Env = tidyEnv(in.Env)
	for _, e := range store.EnvAssignments(in.Env) {
		k, _, has := strings.Cut(e, "=")
		if !has || k == "" || strings.ContainsAny(k, " \t\"'") {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("environment variable %q should look like KEY=value", e))
			return
		}
		if wsEnvReserved(k) {
			writeError(w, http.StatusBadRequest, k+" is set by the workspace itself and can't be changed here (use Claude credential to replace the credential)")
			return
		}
	}
	main, err := s.store.GetProject(r.Context(), ws.ProjectID)
	if err != nil {
		writeError(w, http.StatusNotFound, "the workspace has no container yet")
		return
	}
	kept := []string{}
	for _, l := range main.Runtime.Env {
		t := strings.TrimSpace(l)
		if t != "" && !strings.HasPrefix(t, "#") && wsEnvReserved(envKey(t)) {
			kept = append(kept, l)
		}
	}
	main.Runtime.Env = append(kept, in.Env...)
	if err := s.store.UpdateProject(r.Context(), main); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.reconcileWorkspace(r.Context(), ws, nil); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	names := []string{}
	for _, e := range store.EnvAssignments(in.Env) {
		names = append(names, envKey(e))
	}
	detail := fmt.Sprintf("environment set (%d variables: %s)", len(names), strings.Join(names, ", "))
	s.auditWorkspace(r.Context(), ws, actorName(r), "workspace.env", detail)
	writeJSON(w, http.StatusOK, map[string]any{"env": userEnv(main.Runtime.Env)})
}
