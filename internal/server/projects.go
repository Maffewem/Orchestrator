package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

var (
	projectNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	repoRe        = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	// branchRe keeps a branch from being read as a git option or breaking out of the build context.
	branchRe = regexp.MustCompile(`^[A-Za-z0-9_][^\s#:\x00-\x1f\x7f]*$`)
	portRe   = regexp.MustCompile(`^(\d{1,5}:)?\d{1,5}(/(tcp|udp))?$`)
	volumeRe = regexp.MustCompile(`^[^:\s]+:/[^:\s]*(:ro|:rw)?$`)
	restarts = map[string]bool{"": true, "no": true, "always": true, "unless-stopped": true, "on-failure": true}
)

// ProjectView is a project with its latest deployment, for list and overview pages.
type ProjectView struct {
	*store.Project
	DeviceName string            `json:"device_name"`
	Latest     *store.Deployment `json:"latest_deployment"`
	// Cloudflare is what the monitor last saw of a Cloudflare project.
	Cloudflare *cfStatus `json:"cloudflare,omitempty"`
	// HostAccess lists the host-level options the project uses (host folder mounts, host
	// networking, Compose files). Only an administrator can change them.
	HostAccess []string `json:"host_access,omitempty"`
	// Replicas are the extra copies of the worker on other devices (see cluster.go).
	Replicas []replicaState `json:"replicas,omitempty"`
	// MainURL is where the main copy answers directly (device address and port, or its dedicated address).
	MainURL string `json:"main_url,omitempty"`
	// MainRunningURL is where the main copy's running container answers, and MainPending says the saved
	// own-address settings differ from it and wait for a redeploy.
	MainRunningURL string `json:"main_running_url,omitempty"`
	// NetworkAccess describes each copy's own network address in plain words. Only administrators
	// can change these, because an address can place a worker on another VLAN or on addresses the
	// network trusts.
	NetworkAccess []string `json:"network_access,omitempty"`
	MainPending   bool     `json:"main_pending,omitempty"`
	// NewEnv lists variables a push added to the example env file that have no value yet.
	NewEnv *newEnv `json:"new_env,omitempty"`
}

func (s *Server) projectView(ctx context.Context, p *store.Project) (ProjectView, error) {
	v := ProjectView{Project: p, NewEnv: s.newEnvOf(ctx, p)}
	for _, h := range hostAccessOf(p.Source, p.Runtime) {
		if !strings.HasPrefix(h, dedicatedAccessPrefix) {
			v.HostAccess = append(v.HostAccess, h)
		}
	}
	v.NetworkAccess = s.networkAccessLines(ctx, p)
	if p.Source.Type == store.SourceCloudflare {
		v.DeviceName = "Cloudflare"
		v.Cloudflare = s.cfStatusOf(ctx, p.ID)
	} else if d, err := s.store.GetDevice(ctx, p.DeviceID); err == nil {
		v.DeviceName = d.Name
		v.MainURL = copyURL(p, d, true)
		v.MainRunningURL, v.MainPending = copyRunning(p, d, true)
	} else if !errors.Is(err, store.ErrNotFound) {
		return v, err
	}
	// The latest deployment is the main copy's: a replica's deployment must not stand in for it.
	deps, err := s.store.ListDeployments(ctx, store.DeploymentFilter{ProjectID: p.ID, DeviceID: p.DeviceID, Limit: 1})
	if err == nil && len(deps) == 0 {
		deps, err = s.store.ListDeployments(ctx, store.DeploymentFilter{ProjectID: p.ID, Limit: 1})
	}
	if err != nil {
		return v, err
	}
	if len(deps) > 0 {
		v.Latest = deps[0]
	}
	if p.Source.Type != store.SourceCloudflare {
		v.Replicas = s.replicaStates(ctx, p, s.clusterPolicy(ctx, p.ID))
	}
	return v, nil
}

// seesSecrets reports whether the caller may see environment values: operators and admins,
// who can change or deploy the project anyway.
func seesSecrets(r *http.Request) bool {
	id := identityFrom(r)
	return id != nil && !id.MaskSecrets && store.RoleRank(id.Role) >= store.RoleRank(store.RoleOperator)
}

// maskEnv keeps the names of KEY=value assignments and drops their values (and comments).
func maskEnv(env []string) []string {
	out := []string{}
	for _, e := range store.EnvAssignments(env) {
		k, _, _ := strings.Cut(e, "=")
		out = append(out, k+"=")
	}
	return out
}

// forRole hides environment values from viewers: they are secrets (tokens, passwords) that
// only people who can change or deploy the project need to see.
func forRole(r *http.Request, v ProjectView) ProjectView {
	if seesSecrets(r) {
		return v
	}
	p := *v.Project
	p.Runtime.Env = maskEnv(v.Project.Runtime.Env)
	v.Project = &p
	v.Latest = deploymentForRole(r, v.Latest)
	return v
}

// deploymentForRole hides the environment values a deployment's spec was sent with from
// viewers, the same way forRole does for the project. The stored deployment is not changed.
func deploymentForRole(r *http.Request, d *store.Deployment) *store.Deployment {
	if d == nil || seesSecrets(r) {
		return d
	}
	c := *d
	if c.Spec.Env != nil {
		c.Spec.Env = maskEnv(c.Spec.Env)
	}
	if c.Spec.Compose != nil {
		cs := *c.Spec.Compose
		if cs.Env != nil {
			cs.Env = maskEnv(cs.Env)
		}
		c.Spec.Compose = &cs
	}
	return &c
}

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.store.ListProjects(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	out := make([]ProjectView, 0, len(projects))
	for _, p := range projects {
		if !keySeesProject(r, p) {
			continue
		}
		v, err := s.projectView(r.Context(), p)
		if err != nil {
			s.internal(w, err)
			return
		}
		out = append(out, forRole(r, v))
	}
	writeJSON(w, http.StatusOK, out)
}

type projectInput struct {
	Name     string        `json:"name"`
	DeviceID string        `json:"device_id"`
	Source   store.Source  `json:"source"`
	Runtime  store.Runtime `json:"runtime"`
}

var nodeVersionRe = regexp.MustCompile(`^(lts|[0-9]+(\.[0-9]+){0,2})$`)

// cleanNode trims the Node build settings and rejects the ones the agent could not use.
func cleanNode(n *api.NodeSpec) error {
	for _, f := range []*string{&n.Install, &n.Build, &n.Start, &n.Version, &n.Output} {
		*f = strings.TrimSpace(*f)
	}
	for _, f := range []string{n.Install, n.Build, n.Start, n.Output} {
		if strings.ContainsAny(f, "\n\r\x00") { // these become lines of a generated Dockerfile
			return errors.New("build commands must be a single line")
		}
	}
	if n.Version != "" && !nodeVersionRe.MatchString(n.Version) {
		return errors.New("node version should look like 22, 20.11 or lts")
	}
	if strings.Contains(n.Output, "..") || strings.HasPrefix(n.Output, "/") {
		return errors.New("output directory must stay inside the project")
	}
	if n.Static {
		n.Start = ""
	} else {
		n.Output = ""
	}
	return nil
}

// cleanCloudflare checks a Cloudflare project's target and keeps only the build settings it uses.
func cleanCloudflare(src *store.Source) error {
	t := src.Cloudflare
	if t == nil {
		return errors.New("choose Cloudflare Pages or Cloudflare Workers")
	}
	if t.Kind != api.CloudflarePages && t.Kind != api.CloudflareWorker {
		return errors.New("the Cloudflare target must be Pages or Workers")
	}
	t.Name, t.Output, t.CompatibilityDate = strings.TrimSpace(t.Name), strings.Trim(strings.TrimSpace(t.Output), "/"), strings.TrimSpace(t.CompatibilityDate)
	if t.Name != "" && !cfNameRe.MatchString(t.Name) {
		return errors.New("the Cloudflare name can use letters, digits, dashes and underscores, at most 63 characters")
	}
	if strings.Contains(t.Output, "..") || strings.ContainsAny(t.Output, "\n\r\x00") || strings.HasPrefix(t.Output, "/") {
		return errors.New("the output path must stay inside the project")
	}
	if t.CompatibilityDate != "" && !cfDateRe.MatchString(t.CompatibilityDate) {
		return errors.New("the compatibility date should look like 2025-01-31")
	}
	if t.Kind == api.CloudflarePages {
		t.CompatibilityDate = ""
	}
	if src.Node != nil {
		n := src.Node
		if err := cleanNode(n); err != nil {
			return err
		}
		n.Version, n.Start, n.Output, n.Static = "", "", "", false
		if n.Install == "" && n.Build == "" {
			src.Node = nil
		}
	}
	return nil
}

func (s *Server) validateProject(ctx context.Context, in *projectInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if !projectNameRe.MatchString(in.Name) {
		return errors.New("name must be lowercase letters, digits and dashes")
	}
	src := &in.Source
	if src.Type == store.SourceCloudflare {
		in.DeviceID = "" // built here and uploaded to Cloudflare: no device involved
	} else if _, err := s.store.GetDevice(ctx, in.DeviceID); err != nil {
		return errors.New("choose a device to deploy to")
	}
	switch src.Type {
	case store.SourceGitHub, store.SourceCloudflare:
		src.Repo = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(src.Repo), githubRemote), ".git")
		// An imported Cloudflare project may have no repository yet: it is only monitored.
		if src.Type == store.SourceCloudflare && src.Repo == "" {
			src.AutoDeploy = false
		} else if !repoRe.MatchString(src.Repo) {
			return errors.New("repository must look like owner/name")
		}
		if src.Branch = strings.TrimSpace(src.Branch); src.Branch == "" {
			src.Branch = "main"
		}
		if !branchRe.MatchString(src.Branch) {
			return errors.New("branch names can't start with - or contain spaces or control characters")
		}
		if strings.Contains(src.Context, "..") || strings.Contains(src.Dockerfile, "..") {
			return errors.New("paths must stay inside the repository")
		}
		if src.Dockerfile = strings.TrimSpace(src.Dockerfile); api.LooksLikeComposeFile(src.Dockerfile) {
			return errors.New("the Dockerfile setting points at a Docker Compose file; use the path of a Dockerfile (empty means \"Dockerfile\")")
		}
		src.Image = ""
		if src.Type == store.SourceCloudflare {
			src.Dockerfile = ""
		}
		if err := cleanWatch(&src.Watch); err != nil {
			return err
		}
		if pv := src.Preview; pv != nil {
			pv.Context, pv.Build, pv.Start = strings.TrimSpace(pv.Context), strings.TrimSpace(pv.Build), strings.TrimSpace(pv.Start)
			if strings.Contains(pv.Context, "..") {
				return errors.New("paths must stay inside the repository")
			}
			for _, f := range []string{pv.Context, pv.Build, pv.Start} {
				if strings.ContainsAny(f, "\n\r\x00") { // build and start commands become lines of a generated Dockerfile
					return errors.New("preview build settings must be a single line")
				}
			}
			if err := cleanWatch(&pv.Watch); err != nil {
				return err
			}
			if src.Node == nil {
				pv.Build, pv.Start = "", "" // only builds with commands have these
			}
			if src.Type == store.SourceCloudflare {
				pv.Start = ""
			}
			if pv.Context == "" && pv.Build == "" && pv.Start == "" && len(pv.Include) == 0 && len(pv.Exclude) == 0 {
				src.Preview = nil
			}
		}
		if src.Type == store.SourceCloudflare {
			if err := cleanCloudflare(src); err != nil {
				return err
			}
			rt := &in.Runtime
			rt.Ports, rt.WebPort, rt.PortNames, rt.Volumes, rt.Command, rt.Labels, rt.Network, rt.Restart, rt.Protections = nil, "", nil, nil, nil, nil, "", "", nil
			rt.Container, rt.Adopted, rt.Unsupported = "", false, nil
		} else if n := src.Node; n != nil {
			if err := cleanNode(n); err != nil {
				return err
			}
			src.Dockerfile = ""
			if len(in.Runtime.Ports) == 0 {
				if n.Static {
					in.Runtime.Ports = []string{"8080:80"}
				} else {
					in.Runtime.Ports = []string{"3000:3000"}
				}
			}
		}
	case store.SourceCompose:
		if src.Repo = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(src.Repo), githubRemote), ".git"); src.Repo != "" {
			if !repoRe.MatchString(src.Repo) {
				return errors.New("repository must look like owner/name")
			}
			if src.Branch = strings.TrimSpace(src.Branch); src.Branch == "" {
				src.Branch = "main"
			}
			if !branchRe.MatchString(src.Branch) {
				return errors.New("branch names can't start with - or contain spaces or control characters")
			}
			src.ComposeFile = strings.Trim(strings.TrimSpace(src.ComposeFile), "/")
			if src.ComposeFile == "" {
				src.ComposeFile = "docker-compose.yml"
			}
			if strings.Contains(src.ComposeFile, "..") {
				return errors.New("the compose file path must stay inside the repository")
			}
			if err := cleanWatch(&src.Watch); err != nil {
				return err
			}
			src.Compose = ""
		} else {
			src.Compose = strings.ReplaceAll(src.Compose, "\r\n", "\n")
			if err := checkComposeFile(src.Compose); err != nil {
				return err
			}
			src.Branch, src.ComposeFile, src.AutoDeploy, src.Watch = "", "", false, store.Watch{}
		}
		src.Context, src.Dockerfile, src.Node, src.Image, src.Preview = "", "", nil, "", nil
		in.Runtime.Ports, in.Runtime.Volumes, in.Runtime.Command, in.Runtime.Labels, in.Runtime.Network, in.Runtime.Protections = nil, nil, nil, nil, "", nil
	case store.SourceImage:
		if src.Image = strings.TrimSpace(src.Image); src.Image == "" {
			return errors.New("image is required")
		}
		src.Repo, src.Branch, src.Context, src.Dockerfile, src.AutoDeploy, src.Node = "", "", "", "", false, nil
		src.Watch, src.Preview = store.Watch{}, nil
	default:
		return errors.New("source type must be github, image, compose or cloudflare")
	}
	in.Runtime.Ports = cleanLabels(in.Runtime.Ports)
	for _, p := range in.Runtime.Ports {
		if !portRe.MatchString(p) {
			return fmt.Errorf("port %q should look like 8080:80 or 53/udp", p)
		}
	}
	cleanPortNames(&in.Runtime)
	in.Runtime.WebPort = strings.TrimSpace(in.Runtime.WebPort)
	if in.Runtime.WebPort != "" {
		if n, err := strconv.Atoi(in.Runtime.WebPort); err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("web port %q should be a host port number", in.Runtime.WebPort)
		}
	}
	in.Runtime.Env = tidyEnv(in.Runtime.Env)
	for _, e := range store.EnvAssignments(in.Runtime.Env) {
		if k, _, ok := strings.Cut(e, "="); !ok || k == "" {
			return fmt.Errorf("environment variable %q should look like KEY=value", e)
		}
	}
	if !restarts[in.Runtime.Restart] {
		return errors.New("unknown restart policy")
	}
	if in.Runtime.MaxRetries < 0 || in.Runtime.MaxRetries > 1000 {
		return errors.New("max restarts should be between 0 and 1000")
	}
	if in.Runtime.Restart != "on-failure" {
		in.Runtime.MaxRetries = 0
	}
	if in.Runtime.CPUs < 0 || in.Runtime.CPUs > 256 {
		return errors.New("the CPU limit must be between 0 (none) and 256 cores")
	}
	if in.Runtime.MemoryMB < 0 || in.Runtime.MemoryMB > 4<<20 {
		return errors.New("memory limit should be a positive number of MiB, or 0 for no limit")
	}
	if pr := in.Runtime.Protections; pr != nil && (pr.PidsLimit < 0 || pr.PidsLimit > 1<<22 || (pr.PidsLimit > 0 && pr.PidsLimit < 16)) {
		return errors.New("the process limit should be 0 (none) or at least 16")
	}
	in.Runtime.Network = strings.TrimSpace(in.Runtime.Network)
	if n := in.Runtime.Network; n != "" && !strings.HasPrefix(n, "container:") && !namedVolumeRe.MatchString(n) {
		return errors.New("a network name can use letters, digits, dots, dashes and underscores")
	}
	in.Runtime.Volumes = cleanLabels(in.Runtime.Volumes)
	for _, v := range in.Runtime.Volumes {
		if !volumeRe.MatchString(v) {
			return fmt.Errorf("volume %q should look like name:/path or /host/path:/path[:ro]", v)
		}
	}
	return nil
}

// errCloudflareAdmin explains why only administrators may set up Cloudflare projects.
const errCloudflareAdmin = "only administrators can create or change Cloudflare projects, because their builds run on the Orchestrator server itself; operators can still deploy, retry and roll them back"

// mayConfigureCloudflare reports whether the caller may create or change a Cloudflare project.
// Cloudflare builds run on this server: the install and build commands, the repository's own
// scripts and the project's environment all execute as the server's user, next to its database
// and secret key. Letting an operator choose them would let them take over the server.
func mayConfigureCloudflare(r *http.Request) bool {
	id := identityFrom(r)
	return id != nil && id.Role == store.RoleAdmin
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var in projectInput
	if !decode(w, r, &in) {
		return
	}
	if in.Source.Type == store.SourceCloudflare && !mayConfigureCloudflare(r) {
		writeError(w, http.StatusForbidden, errCloudflareAdmin)
		return
	}
	if err := s.validateProject(r.Context(), &in); err == nil {
		err = s.validateDedicated(r.Context(), "", &in)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	} else {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !hostAccessAllowed(r, nil, hostAccessOf(in.Source, in.Runtime)) {
		writeError(w, http.StatusForbidden, errHostAccessAdmin)
		return
	}
	if d, _ := s.store.GetDevice(r.Context(), in.DeviceID); d != nil && d.Host.MonitorOnly {
		writeError(w, http.StatusConflict, errMonitorOnly(d).Error())
		return
	} else if d != nil && d.Maintenance {
		writeError(w, http.StatusConflict, errMaintenance(d).Error())
		return
	}
	if msg := s.keyMayCreate(r, &in); msg != "" {
		writeError(w, http.StatusForbidden, msg)
		return
	}
	if in.Runtime.Protections == nil && in.Source.Type != store.SourceCompose && in.Source.Type != store.SourceCloudflare {
		in.Runtime.Protections = &api.Protections{OwnNetwork: true, NoNewPrivileges: true, PidsLimit: api.DefaultPidsLimit}
	}
	if taken, err := s.serviceTaken(r.Context(), "", in.DeviceID, in.Name); err != nil {
		s.internal(w, err)
		return
	} else if taken != "" {
		writeError(w, http.StatusConflict, taken)
		return
	}
	p := &store.Project{Name: in.Name, DeviceID: in.DeviceID, Source: in.Source, Runtime: in.Runtime}
	if err := s.store.CreateProject(r.Context(), p); errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a project with that name already exists")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	s.event(r.Context(), p.DeviceID, "info", "project.created", "Project "+p.Name+" created")
	v, err := s.projectView(r.Context(), p)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, forRole(r, v))
}

func (s *Server) lookupProject(w http.ResponseWriter, r *http.Request) (*store.Project, bool) {
	p, err := s.store.GetProject(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such project")
		return nil, false
	} else if err != nil {
		s.internal(w, err)
		return nil, false
	}
	return p, true
}

// lookupDeviceProject is lookupProject for features that act on a device (domains, tunnels,
// stacks, migration), which a project deployed to Cloudflare does not have.
func (s *Server) lookupDeviceProject(w http.ResponseWriter, r *http.Request) (*store.Project, bool) {
	p, ok := s.lookupProject(w, r)
	if ok && p.Source.Type == store.SourceCloudflare {
		writeError(w, http.StatusBadRequest, "this project runs on Cloudflare, not on a device")
		return nil, false
	}
	return p, ok
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupProject(w, r)
	if !ok {
		return
	}
	v, err := s.projectView(r.Context(), p)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, forRole(r, v))
}

func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupProject(w, r)
	if !ok {
		return
	}
	// Taken before decoding: decoding into the copy below can overwrite slices shared with p.
	hadHostAccess := hostAccessOf(p.Source, p.Runtime)
	was := projectCopy(p)
	in := projectInput{Name: p.Name, DeviceID: p.DeviceID, Source: p.Source, Runtime: p.Runtime}
	if !decode(w, r, &in) {
		return
	}
	if (p.Source.Type == store.SourceCloudflare || in.Source.Type == store.SourceCloudflare) && !mayConfigureCloudflare(r) {
		writeError(w, http.StatusForbidden, errCloudflareAdmin)
		return
	}
	oldDevice := p.DeviceID
	// Renaming a Cloudflare project must not orphan what it deployed: Cloudflare names the
	// project, not the dashboard, so keep pointing at the old name unless one was set on purpose.
	if p.Source.Type == store.SourceCloudflare && in.Source.Type == store.SourceCloudflare &&
		in.Source.Cloudflare != nil && in.Source.Cloudflare.Name == "" && in.Name != p.Name &&
		serviceName(in.Name) != cfNameOf(p) {
		in.Source.Cloudflare.Name = cfNameOf(p)
	}
	err := s.validateProject(r.Context(), &in)
	if err == nil {
		err = s.validateDedicated(r.Context(), p.ID, &in)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !hostAccessAllowed(r, hadHostAccess, hostAccessOf(in.Source, in.Runtime)) {
		writeError(w, http.StatusForbidden, errHostAccessAdmin)
		return
	}
	if !mayUseHostAccess(r) && controlsHost(was) && changesWhatRuns(was, &in) {
		writeError(w, http.StatusForbidden, errHostAppAdmin)
		return
	}
	if msg := s.keyMayUpdate(r, was, &in); msg != "" {
		writeError(w, http.StatusForbidden, msg)
		return
	}
	if in.DeviceID != p.DeviceID {
		if d, _ := s.store.GetDevice(r.Context(), in.DeviceID); d != nil && d.Host.MonitorOnly {
			writeError(w, http.StatusConflict, errMonitorOnly(d).Error())
			return
		} else if d != nil && d.Maintenance {
			writeError(w, http.StatusConflict, errMaintenance(d).Error())
			return
		}
	}
	renamed := p.Source.Type != store.SourceCloudflare && in.Source.Type != store.SourceCloudflare && in.Name != p.Name
	if renamed {
		if taken, err := s.serviceTaken(r.Context(), p.ID, in.DeviceID, in.Name); err != nil {
			s.internal(w, err)
			return
		} else if taken != "" {
			writeError(w, http.StatusConflict, taken)
			return
		}
		if name := s.runningService(r.Context(), was); in.Runtime.Container == "" && name != "" && name != serviceName(in.Name) {
			in.Runtime.Container = name
		}
	}
	oldRT := p.Runtime
	p.Name, p.DeviceID, p.Source, p.Runtime = in.Name, in.DeviceID, in.Source, in.Runtime
	if err := s.store.UpdateProject(r.Context(), p); errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "a project with that name already exists")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	if renamed {
		s.renameTunnelRoutes(r.Context(), was.Name, p.Name)
	}
	s.applyLimitsLive(r.Context(), p, oldRT, oldDevice)
	s.syncProxy(r.Context(), p.DeviceID)
	if oldDevice != "" && oldDevice != p.DeviceID {
		s.syncProxy(r.Context(), oldDevice) // drop the project's routes from the device it left
	}
	v, err := s.projectView(r.Context(), p)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, forRole(r, v))
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupProject(w, r)
	if !ok {
		return
	}
	if pvs, _ := s.store.ListPreviews(r.Context(), p.ID); len(pvs) > 0 {
		s.previewMu.Lock()
		for _, pv := range pvs {
			s.removePreview(r.Context(), p, pv, "its project was deleted")
		}
		s.previewMu.Unlock()
	}
	removed := false
	if r.URL.Query().Get("remove_container") == "1" {
		d, err := s.store.GetDevice(r.Context(), p.DeviceID)
		switch {
		case err != nil:
			// The device is gone, so there is no container left to remove.
		case p.Source.Type == store.SourceCompose && !hasCap(d, api.CapCompose):
			writeError(w, http.StatusConflict, "this device's agent is too old to remove stacks; update it from the Updates page first")
			return
		case !hasCap(d, api.CapPreview):
			writeError(w, http.StatusConflict, "this device's agent is too old to remove containers; update it from the Updates page first")
			return
		default:
			action, target := api.ActionRemove, serviceOf(p)
			if p.Source.Type == store.SourceCompose {
				action, target = api.ActionStackDown, serviceOf(p)
			}
			if _, err := s.store.CreateCommand(r.Context(), d.ID, action, target, nil); err != nil {
				s.internal(w, err)
				return
			}
			removed = true
		}
	}
	was := s.directHosts(r.Context(), p)
	if err := s.store.DeleteProject(r.Context(), p.ID); err != nil {
		s.internal(w, err)
		return
	}
	if p.DeviceID != "" {
		s.dropTunnelRoutes(r.Context(), p, removed)
		s.releaseDNS(r.Context(), p, was)
	}
	defer s.syncProxy(context.WithoutCancel(r.Context()), p.DeviceID)
	_ = s.store.SetSetting(r.Context(), settingEnvWatch+p.ID, "")
	left := " (its container was left running)"
	if p.Source.Type == store.SourceCloudflare {
		left = " (what it deployed to Cloudflare was left in place)"
	} else if removed {
		left = " (its container was removed)"
	}
	s.event(r.Context(), p.DeviceID, "warning", "project.deleted", "Project "+p.Name+" deleted"+left)
	w.WriteHeader(http.StatusNoContent)
}

// deploy queues a deployment of p. GitHub projects build commit; image projects ignore it.
func (s *Server) deploy(ctx context.Context, p *store.Project, commit *store.Commit, trigger string) (*store.Deployment, error) {
	return s.deployWith(ctx, p, commit, trigger, nil)
}

// deployWith is deploy with a chance to adjust the spec before it is queued.
func (s *Server) deployWith(ctx context.Context, p *store.Project, commit *store.Commit, trigger string, tweak func(*api.DeploySpec)) (*store.Deployment, error) {
	if p.Source.Type == store.SourceCloudflare {
		return s.deployCloudflare(ctx, p, commit, trigger, nil)
	}
	dev, err := s.store.GetDevice(ctx, p.DeviceID)
	if err != nil {
		return nil, errors.New("the project's device no longer exists")
	}
	if dev.Host.MonitorOnly {
		return nil, errMonitorOnly(dev)
	}
	if p.Source.Type == store.SourceCompose && !hasCap(dev, api.CapCompose) {
		return nil, errors.New("this device's agent is too old for stacks; update it from the Updates page first")
	}
	if !p.Source.FromRepo() {
		commit = nil
	}
	if p.Source.Type == store.SourceCompose && p.Source.Repo != "" {
		// The compose file is read at the commit being deployed, so a push changes the stack.
		if commit == nil {
			return nil, errors.New("no commit to read the compose file from")
		}
		yaml, err := s.repoFile(ctx, p.Source.Repo, p.Source.ComposeFile, commit.SHA)
		if err != nil {
			return nil, err
		}
		if err := checkComposeFile(yaml); err != nil {
			return nil, fmt.Errorf("%s: %w", p.Source.ComposeFile, err)
		}
		cp := *p
		cp.Source.Compose = yaml
		p = &cp
	}
	spec, err := specFor(p, commit)
	if err != nil {
		return nil, err
	}
	s.noteMissingProtections(ctx, dev, &spec)
	s.applyKeepImages(ctx, &spec)
	if tweak != nil {
		tweak(&spec)
	}
	d, err := s.store.CreateDeployment(ctx, store.NewDeployment{
		ProjectID: p.ID, DeviceID: p.DeviceID, Trigger: trigger, Commit: commit, Spec: spec,
	})
	if err != nil {
		return nil, err
	}
	msg := fmt.Sprintf("Deployment of %s queued (%s)", p.Name, trigger)
	if commit != nil {
		msg = fmt.Sprintf("Deployment of %s queued for %s@%.7s (%s)", p.Name, commit.Branch, commit.SHA, trigger)
	}
	s.event(ctx, p.DeviceID, "info", "deployment.queued", msg)
	if trigger != replicaTrigger && trigger != "migration" {
		s.rollReplicas(ctx, p, d, commit, tweak)
	}
	// Retries and rollbacks redeploy older commits, which would turn the comparison backwards.
	if trigger == store.TriggerPush || trigger == store.TriggerPoll || trigger == store.TriggerManual {
		s.queueEnvCheck(p, d)
	}
	return d, nil
}

func (s *Server) handleDeployProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupProject(w, r)
	if !ok {
		return
	}
	if msg := s.adoptedWarning(r, p); msg != "" {
		writeError(w, http.StatusConflict, msg)
		return
	}
	var commit *store.Commit
	if p.Source.FromRepo() {
		var err error
		if commit, err = s.latestCommit(r.Context(), p.Source.Repo, p.Source.Branch); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
	}
	d, err := s.deploy(r.Context(), p, commit, store.TriggerManual)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, d)
}

func (s *Server) handleListDeployments(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	f := store.DeploymentFilter{ProjectID: q.Get("project"), DeviceID: q.Get("device"), Limit: limit}
	if id := r.PathValue("id"); id != "" {
		f.ProjectID = id
	}
	deps, err := s.store.ListDeployments(r.Context(), f)
	if err != nil {
		s.internal(w, err)
		return
	}
	out := make([]*store.Deployment, 0, len(deps))
	for _, d := range deps {
		if s.keySeesDeployment(r, d) {
			out = append(out, deploymentForRole(r, d))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) lookupDeployment(w http.ResponseWriter, r *http.Request) (*store.Deployment, bool) {
	d, err := s.store.GetDeployment(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such deployment")
		return nil, false
	} else if err != nil {
		s.internal(w, err)
		return nil, false
	}
	return d, true
}

func (s *Server) handleGetDeployment(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.lookupDeployment(w, r); ok {
		writeJSON(w, http.StatusOK, deploymentForRole(r, d))
	}
}

// handleRetryDeployment redeploys the same revision with the project's current settings.
func (s *Server) handleRetryDeployment(w http.ResponseWriter, r *http.Request) {
	old, ok := s.lookupDeployment(w, r)
	if !ok {
		return
	}
	p, err := s.store.GetProject(r.Context(), old.ProjectID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusGone, "the project was deleted")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	if !mayUseHostAccess(r) && controlsHost(p) && !ranWithHostAccess(old) {
		writeError(w, http.StatusForbidden, errHostRedeploy)
		return
	}
	var d *store.Deployment
	if old.PreviewID != "" {
		pv, perr := s.store.GetPreview(r.Context(), old.PreviewID)
		if perr != nil || old.Commit == nil {
			writeError(w, http.StatusGone, "the preview was removed")
			return
		}
		d, err = s.deployPreview(r.Context(), p, pv, old.Commit, store.TriggerRetry)
	} else {
		d, err = s.deploy(r.Context(), p, old.Commit, store.TriggerRetry)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, d)
}

// handleStepUpdate receives deployment progress from an agent.
func (s *Server) handleStepUpdate(w http.ResponseWriter, r *http.Request) {
	d := deviceFrom(r)
	idx, err := strconv.Atoi(r.PathValue("idx"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid step")
		return
	}
	var u api.StepUpdate
	if !decode(w, r, &u) {
		return
	}
	err = s.store.UpdateStep(r.Context(), d.ID, r.PathValue("id"), idx, u)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such deployment step")
		return
	} else if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) finishDeployment(ctx context.Context, dev *store.Device, c *api.Command, res api.CommandResult) {
	if err := s.store.FinishDeployment(ctx, c.Target, res.OK, res.Error); err != nil {
		s.log.Error("finish deployment", "err", err)
		return
	}
	name := c.Target
	if c.Deploy != nil {
		name = c.Deploy.Service
	}
	if res.OK && strings.HasPrefix(res.Output, "sha256:") && len(res.Output) < 100 {
		if err := s.store.SetDeploymentDigest(ctx, c.Target, res.Output); err != nil {
			s.log.Error("record image digest", "err", err)
		}
	}
	if res.OK {
		s.event(ctx, dev.ID, "info", "deployment.succeeded", fmt.Sprintf("%s deployed to %s", name, dev.Name))
	} else {
		s.event(ctx, dev.ID, "error", "deployment.failed", fmt.Sprintf("%s failed to deploy to %s: %s", name, dev.Name, res.Error))
	}
}

// adoptedWarning explains what the first deployment of an adopted project would change, unless
// the request carries confirm=1. Once Orchestrator has recreated the container (it then has the
// project label) there is nothing left to warn about.
func (s *Server) adoptedWarning(r *http.Request, p *store.Project) string {
	if !p.Runtime.Adopted || r.URL.Query().Get("confirm") == "1" {
		return ""
	}
	dev, err := s.store.GetDevice(r.Context(), p.DeviceID)
	if err != nil {
		return ""
	}
	for _, c := range dev.Containers {
		if c.Name != serviceOf(p) || c.Labels["orchestrator.project"] != "" {
			continue
		}
		msg := "Deploying recreates " + c.Name + ": the running container is replaced by a new one built from this project's settings."
		if len(p.Runtime.Unsupported) > 0 {
			msg += " These settings can't be carried over and will be lost: " + strings.Join(p.Runtime.Unsupported, ", ") + "."
		}
		return msg + " Confirm to continue."
	}
	return ""
}

// tidyEnv keeps an environment's comments and blank lines (so a pasted .env survives saving) while
// trimming each line, collapsing runs of blank lines and dropping repeated assignments.
func tidyEnv(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, l := range in {
		l = strings.TrimSpace(l)
		switch {
		case l == "":
			if len(out) == 0 || out[len(out)-1] == "" {
				continue
			}
		case !strings.HasPrefix(l, "#"):
			if seen[l] {
				continue
			}
			seen[l] = true
		}
		out = append(out, l)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// applyLimitsLive pushes a changed restart policy or memory limit to the running container with
// docker update, so it takes effect at once, without a redeploy and without recreating the
// container (which matters for adopted ones). Best effort: a redeploy applies the same values.
func (s *Server) applyLimitsLive(ctx context.Context, p *store.Project, old store.Runtime, oldDevice string) {
	rt := p.Runtime
	if p.DeviceID == "" || p.DeviceID != oldDevice || p.Source.Type == store.SourceCloudflare || p.Source.Type == store.SourceCompose {
		return
	}
	if rt.Restart == old.Restart && rt.MaxRetries == old.MaxRetries && rt.MemoryMB == old.MemoryMB {
		return
	}
	d, err := s.store.GetDevice(ctx, p.DeviceID)
	if err != nil || d == nil || !hasCap(d, api.CapLimits) {
		return
	}
	name := serviceOf(p)
	args := map[string]string{"restart": rt.Restart, "retries": strconv.Itoa(rt.MaxRetries)}
	if args["restart"] == "" {
		args["restart"] = "unless-stopped"
	}
	if rt.MemoryMB > 0 && rt.MemoryMB != old.MemoryMB { // removing a limit needs a redeploy
		args["memory_mb"] = strconv.Itoa(rt.MemoryMB)
	}
	for _, c := range d.Containers {
		if c.Name == name {
			if _, err := s.store.CreateCommand(ctx, d.ID, api.ActionUpdate, c.ID, args); err != nil {
				s.log.Warn("apply restart limits", "err", err)
			}
			return
		}
	}
}
