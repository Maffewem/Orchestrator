package server

// What a limited API key may do. Such a key has the operator role at most, and on top of that every
// route is checked against its permissions and against the projects, devices and addresses it is
// limited to, before the handler runs. A route that is not listed here is refused, so new routes are
// closed to limited keys until someone adds them on purpose.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

// What a route acts on, and so what is compared with the key's limits.
type routeScope int

const (
	onSelf        routeScope = iota // nothing beyond the key itself
	onList                          // a list the handler filters with keySees*
	onFleet                         // the whole fleet: only for a key without project or device limits
	onProject                       // {id} is a project
	onDeployment                    // {id} is a deployment
	onDevice                        // {id} is a device; not for a key limited to projects
	onWorker                        // {id} is a device and {cid} or {name} a container on it
	onCommandBody                   // {id} is a device and the body names the container and action
	onStreamBody                    // {id} is a device and the body names the container to follow
	onStream                        // {id} is a stream this key opened
	onCommand                       // {id} is a queued command
	onBackup                        // {id} is a backup
	onNewProject                    // the handler checks the project with keyMayCreate
)

type limitedRoute struct {
	perm string
	on   routeScope
}

var limitedRoutes = map[string]limitedRoute{
	"GET /api/auth/me": {store.PermView, onSelf},

	"GET /api/projects":                                  {store.PermView, onList},
	"GET /api/projects/{id}":                             {store.PermView, onProject},
	"GET /api/projects/{id}/env":                         {store.PermView, onProject}, // names only without the env permission
	"GET /api/projects/{id}/deployments":                 {store.PermView, onProject},
	"GET /api/projects/{id}/domains":                     {store.PermView, onProject},
	"GET /api/projects/{id}/previews":                    {store.PermView, onProject},
	"GET /api/projects/{id}/metrics":                     {store.PermView, onProject},
	"GET /api/projects/{id}/metrics/prefs":               {store.PermView, onProject},
	"GET /api/projects/{id}/migration":                   {store.PermView, onProject},
	"GET /api/projects/{id}/tunnel":                      {store.PermView, onProject},
	"GET /api/projects/{id}/cloudflare":                  {store.PermView, onProject},
	"GET /api/deployments":                               {store.PermView, onList},
	"GET /api/deployments/{id}":                          {store.PermView, onDeployment},
	"GET /api/containers":                                {store.PermView, onList},
	"GET /api/devices":                                   {store.PermView, onList},
	"GET /api/devices/{id}":                              {store.PermView, onDevice},
	"GET /api/devices/{id}/metrics":                      {store.PermView, onDevice},
	"GET /api/devices/{id}/workers/{name}/metrics":       {store.PermView, onWorker},
	"GET /api/devices/{id}/workers/{name}/metrics/prefs": {store.PermView, onWorker},
	"GET /api/commands/{id}":                             {store.PermView, onCommand},
	"GET /api/overview":                                  {store.PermView, onFleet},
	"GET /api/alerts":                                    {store.PermView, onFleet},
	"GET /api/events":                                    {store.PermView, onFleet},
	"GET /api/cluster":                                   {store.PermView, onFleet},
	"GET /api/connectivity":                              {store.PermView, onFleet},

	"POST /api/devices/{id}/streams": {store.PermLogs, onStreamBody},
	"GET /api/streams/{id}/output":   {store.PermLogs, onStream},
	"DELETE /api/streams/{id}":       {store.PermLogs, onStream},

	"POST /api/projects/{id}/deployments": {store.PermDeploy, onProject},
	"POST /api/deployments/{id}/retry":    {store.PermDeploy, onDeployment},
	"POST /api/deployments/{id}/rollback": {store.PermDeploy, onDeployment},

	"POST /api/devices/{id}/commands": {store.PermControl, onCommandBody},
	"POST /api/projects/{id}/stack":   {store.PermControl, onProject},

	"PUT /api/projects/{id}/env": {store.PermEnv, onProject},

	"POST /api/projects":                       {store.PermSettings, onNewProject},
	"PATCH /api/projects/{id}":                 {store.PermSettings, onProject},
	"PUT /api/projects/{id}/previews/settings": {store.PermSettings, onProject},
	"DELETE /api/projects/{id}/previews/{pid}": {store.PermSettings, onProject},
	"PUT /api/projects/{id}/domains/urls":      {store.PermSettings, onProject},
	"POST /api/projects/{id}/domains/check":    {store.PermSettings, onProject},
	"POST /api/projects/{id}/domains":          {store.PermSettings, onProject},
	"DELETE /api/projects/{id}/domains/{did}":  {store.PermSettings, onProject},

	"GET /api/backups":                                   {store.PermBackups, onList},
	"GET /api/backups/{id}/download":                     {store.PermBackups, onBackup},
	"POST /api/backups/{id}/restore":                     {store.PermBackups, onBackup},
	"DELETE /api/backups/{id}":                           {store.PermBackups, onBackup},
	"POST /api/devices/{id}/containers/{cid}/backup":     {store.PermBackups, onWorker},
	"GET /api/devices/{id}/workers/{name}/backup-policy": {store.PermBackups, onWorker},
	"PUT /api/devices/{id}/workers/{name}/backup-policy": {store.PermBackups, onWorker},
}

const (
	errKeyProject = "this API key is not allowed to use that project"
	errKeyDevice  = "this API key is not allowed to use that device"
	errKeyWorker  = "this API key is not allowed to use that container"
)

// limitedKeyDenied returns why a limited key may not make this call, or "" when it may.
func (s *Server) limitedKeyDenied(r *http.Request, pattern string, a *store.KeyAccess) string {
	if !addressAllowed(a, s.clientIP(r)) {
		return "this API key can't be used from your address"
	}
	rt, ok := limitedRoutes[pattern]
	if !ok {
		return "an API key with limited permissions can't use this route"
	}
	if !a.Can(rt.perm) {
		return fmt.Sprintf("this API key doesn't have the %q permission", rt.perm)
	}
	ctx, id := r.Context(), r.PathValue("id")
	switch rt.on {
	case onFleet:
		if len(a.Projects)+len(a.Devices) > 0 {
			return "this route covers the whole fleet, and this API key is limited to some projects or devices"
		}
	case onProject:
		if p, err := s.store.GetProject(ctx, id); err != nil || !coversProject(a, p) {
			return errKeyProject
		}
	case onDeployment:
		d, err := s.store.GetDeployment(ctx, id)
		if err != nil || !s.coversDeployment(ctx, a, d) {
			return errKeyProject
		}
	case onDevice:
		if !coversDevice(a, id) || len(a.Projects) > 0 {
			return errKeyDevice
		}
	case onWorker:
		name := r.PathValue("name")
		if cid := r.PathValue("cid"); cid != "" {
			name = cid
		}
		if !s.coversWorker(ctx, a, id, name) {
			return errKeyWorker
		}
	case onCommandBody:
		var b struct{ Action, Target string }
		if !peekJSON(r, &b) || !s.coversWorker(ctx, a, id, b.Target) {
			return errKeyWorker
		}
		if d, err := s.store.GetDevice(ctx, id); err == nil {
			if c := findContainerByID(d, b.Target); c != nil && ownContainer(c.Name, c.Volumes) {
				return "an API key with limited permissions can't control Orchestrator's own containers"
			}
		}
		switch b.Action {
		case api.ActionStart, api.ActionStop, api.ActionRestart:
		default:
			return "an API key with limited permissions can only start, stop and restart containers"
		}
	case onStreamBody:
		var b struct{ Kind, Container string }
		if !peekJSON(r, &b) || b.Kind != api.StreamLogs {
			return "an API key with limited permissions can only follow container logs"
		}
		if !s.coversWorker(ctx, a, id, b.Container) {
			return errKeyWorker
		}
	case onStream:
		if st := s.streams.get(id); st == nil || st.user != actorName(r) {
			return "this API key did not open that stream"
		}
	case onCommand:
		c, err := s.store.GetCommand(ctx, id)
		if err != nil || !s.coversWorker(ctx, a, c.DeviceID, c.Target) {
			return "this API key is not allowed to see that command"
		}
	case onBackup:
		b, err := s.store.GetBackup(ctx, id)
		if err != nil || !s.coversWorker(ctx, a, b.DeviceID, b.ContainerName) {
			return "this API key is not allowed to use that backup"
		}
	}
	// Removing a stack deletes its containers and possibly its data, which is more than stopping it.
	if pattern == "POST /api/projects/{id}/stack" {
		var b struct{ Action string }
		if !peekJSON(r, &b) || (b.Action != "start" && b.Action != "stop") {
			return "an API key with limited permissions can only start and stop a stack"
		}
	}
	return ""
}

// peekJSON decodes the body into v and puts the body back for the handler.
func peekJSON(r *http.Request, v any) bool {
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	r.Body = io.NopCloser(bytes.NewReader(b))
	return err == nil && json.Unmarshal(b, v) == nil
}

func addressAllowed(a *store.KeyAccess, ip string) bool {
	if len(a.Addresses) == 0 {
		return true
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap().WithZone("")
	return slices.ContainsFunc(a.Addresses, func(s string) bool {
		p, err := parseAddressRange(s)
		return err == nil && p.Contains(addr)
	})
}

// parseAddressRange reads one address or a range such as 192.168.0.0/24.
func parseAddressRange(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil {
		a = a.Unmap()
		return a.Prefix(a.BitLen())
	}
	p, err := netip.ParsePrefix(s)
	return p.Masked(), err
}

func coversDevice(a *store.KeyAccess, id string) bool {
	return len(a.Devices) == 0 || slices.Contains(a.Devices, id)
}

func coversProject(a *store.KeyAccess, p *store.Project) bool {
	return (len(a.Projects) == 0 || slices.Contains(a.Projects, p.ID)) && coversDevice(a, p.DeviceID)
}

func (s *Server) coversDeployment(ctx context.Context, a *store.KeyAccess, d *store.Deployment) bool {
	p, err := s.store.GetProject(ctx, d.ProjectID)
	return err == nil && coversProject(a, p)
}

// coversWorker reports whether a container (by id or name) on a device is within the key's limits.
// For a key limited to projects the container must belong to one of them.
func (s *Server) coversWorker(ctx context.Context, a *store.KeyAccess, deviceID, container string) bool {
	if !coversDevice(a, deviceID) {
		return false
	}
	if len(a.Projects) == 0 {
		return true
	}
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return false
	}
	if d, err := s.store.GetDevice(ctx, deviceID); err == nil {
		for _, c := range d.Containers {
			if c.ID == container || c.Name == container {
				p := containerOwner(projects, d, c)
				return p != nil && slices.Contains(a.Projects, p.ID)
			}
		}
	}
	// Not running there now, such as a backup of a container that was removed.
	for _, p := range projects {
		if p.DeviceID == deviceID && serviceOf(p) == container {
			return slices.Contains(a.Projects, p.ID)
		}
	}
	return false
}

func keyAccess(r *http.Request) *store.KeyAccess {
	if id := identityFrom(r); id != nil {
		return id.Access
	}
	return nil
}

// keyAllows reports whether the caller has a permission; only a limited key can lack one here.
func keyAllows(r *http.Request, perm string) bool {
	a := keyAccess(r)
	return a == nil || a.Can(perm)
}

// The keySees functions filter lists; everyone but a limited key sees everything.

func keySeesProject(r *http.Request, p *store.Project) bool {
	a := keyAccess(r)
	return a == nil || coversProject(a, p)
}

func keySeesDevice(r *http.Request, id string) bool {
	a := keyAccess(r)
	return a == nil || (coversDevice(a, id) && len(a.Projects) == 0)
}

func keySeesContainer(r *http.Request, c *fleetContainer) bool {
	a := keyAccess(r)
	return a == nil || (coversDevice(a, c.DeviceID) && (len(a.Projects) == 0 || slices.Contains(a.Projects, c.ProjectID)))
}

func (s *Server) keySeesDeployment(r *http.Request, d *store.Deployment) bool {
	a := keyAccess(r)
	return a == nil || len(a.Projects)+len(a.Devices) == 0 || s.coversDeployment(r.Context(), a, d)
}

func (s *Server) keySeesWorker(r *http.Request, deviceID, container string) bool {
	a := keyAccess(r)
	return a == nil || s.coversWorker(r.Context(), a, deviceID, container)
}

// keyMayCreate returns why a limited key may not create this project, or "".
func (s *Server) keyMayCreate(r *http.Request, in *projectInput) string {
	a := keyAccess(r)
	if a == nil {
		return ""
	}
	if len(a.Projects) > 0 {
		return "this API key is limited to certain projects, so it can't create new ones"
	}
	if !coversDevice(a, in.DeviceID) {
		return errKeyDevice
	}
	if !a.Can(store.PermEnv) && len(store.EnvAssignments(in.Runtime.Env)) > 0 {
		return `setting variables needs the "env" permission`
	}
	if len(a.Devices) == 0 {
		return ""
	}
	if d, err := s.store.GetDevice(r.Context(), in.DeviceID); err == nil {
		name := serviceOf(&store.Project{Name: in.Name, Runtime: in.Runtime})
		if containerNamed(d, name) != nil {
			return "a container called " + name + " already runs on that device, and this API key can't replace it"
		}
	}
	return s.keyMayShare(r.Context(), "", in, nil, "")
}

// keyMayUpdate returns why a limited key may not save this change, or "".
func (s *Server) keyMayUpdate(r *http.Request, was *store.Project, in *projectInput) string {
	a := keyAccess(r)
	if a == nil {
		return ""
	}
	if !a.Can(store.PermEnv) && !slices.Equal(store.EnvAssignments(was.Runtime.Env), store.EnvAssignments(in.Runtime.Env)) {
		return `changing variables needs the "env" permission; leave env out of the request to keep them`
	}
	if len(a.Projects)+len(a.Devices) == 0 {
		return ""
	}
	if in.DeviceID != was.DeviceID && (len(a.Devices) == 0 || !coversDevice(a, in.DeviceID)) {
		return "this API key can't move a project to that device"
	}
	// The container name decides which container a deployment replaces.
	if in.Name != was.Name || in.Runtime.Container != was.Runtime.Container {
		return "this API key is limited to certain projects or devices, so it can't rename one"
	}
	return s.keyMayShare(r.Context(), was.ID, in, was.Runtime.Volumes, was.Runtime.Network)
}

// keyMayShare stops a key with limits reaching other projects' data through what containers share by
// name: volumes and networks. It may add volumes named after the project and keep what is there.
func (s *Server) keyMayShare(ctx context.Context, projectID string, in *projectInput, volumes []string, network string) string {
	if in.Runtime.Network != network && in.Runtime.Network != "" {
		return "this API key is limited to certain projects or devices, so it can't join a shared network"
	}
	source := func(v string) string { n, _, _ := strings.Cut(v, ":"); return n }
	had := map[string]bool{}
	for _, v := range volumes {
		had[source(v)] = true
	}
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return "could not check the volumes"
	}
	for _, v := range in.Runtime.Volumes {
		n := source(v)
		if had[n] {
			continue
		}
		if !strings.HasPrefix(n, in.Name+"-") && !strings.HasPrefix(n, in.Name+"_") {
			return fmt.Sprintf("this API key can only add volumes whose name starts with %q", in.Name+"-")
		}
		for _, p := range projects {
			if p.ID != projectID && slices.ContainsFunc(p.Runtime.Volumes, func(o string) bool { return source(o) == n }) {
				return "the volume " + n + " belongs to another project"
			}
		}
	}
	return ""
}

// cleanKeyAccess checks and tidies the limits given for a key.
func (s *Server) cleanKeyAccess(ctx context.Context, a *store.KeyAccess) error {
	tidy := func(in []string) []string {
		var out []string
		for _, v := range in {
			if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		return out
	}
	for _, p := range a.Permissions {
		if !slices.Contains(store.KeyPermissions, p) {
			return fmt.Errorf("unknown permission %q; use %s", p, strings.Join(store.KeyPermissions, ", "))
		}
	}
	// Every other permission is useless without seeing what it applies to.
	a.Permissions = tidy(append([]string{store.PermView}, a.Permissions...))
	// An empty list means no limit, so a list that only held blanks must not quietly become one.
	for _, l := range []*[]string{&a.Projects, &a.Devices, &a.Addresses} {
		n := len(*l)
		if *l = tidy(*l); n > 0 && len(*l) == 0 {
			return errors.New("a limit can't be made of empty entries")
		}
		if len(*l) > 200 {
			return errors.New("a key can be limited to at most 200 projects, devices or addresses")
		}
	}
	for _, id := range a.Projects {
		if _, err := s.store.GetProject(ctx, id); err != nil {
			return fmt.Errorf("no project with the id %q", id)
		}
	}
	for _, id := range a.Devices {
		if _, err := s.store.GetDevice(ctx, id); err != nil {
			return fmt.Errorf("no device with the id %q", id)
		}
	}
	for _, v := range a.Addresses {
		if _, err := parseAddressRange(v); err != nil {
			return fmt.Errorf("%q is not an IP address or a range such as 192.168.0.0/24", v)
		}
	}
	return nil
}
