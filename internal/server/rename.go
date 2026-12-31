package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/Maffewem/Orchestrator/internal/store"
)

// A worker's container (or Compose stack) is named after its project when first deployed and
// keeps that name when the project is renamed: its backups, networks, addresses and stack
// volumes are all keyed by it, and a second name would collide with the running one.

// runningService is the name a project's container was deployed under, or "" if there is none.
func (s *Server) runningService(ctx context.Context, p *store.Project) string {
	deps, err := s.store.ListDeployments(ctx, store.DeploymentFilter{ProjectID: p.ID, DeviceID: p.DeviceID, Limit: 50})
	if err == nil {
		for _, d := range deps {
			if d.PreviewID == "" && d.Status != store.DeploymentFailed && d.Spec.Service != "" {
				return d.Spec.Service
			}
		}
	}
	if d, err := s.store.GetDevice(ctx, p.DeviceID); err == nil && findByName(d, serviceOf(p)) != nil {
		return serviceOf(p) // adopted, or its deployment history has been trimmed
	}
	return ""
}

// serviceTaken says which other project on the device already runs under name after a rename.
func (s *Server) serviceTaken(ctx context.Context, id, deviceID, projectName string) (string, error) {
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return "", err
	}
	name := serviceName(projectName)
	for _, o := range projects {
		if o.ID != id && o.Name != projectName && o.DeviceID == deviceID && o.Runtime.Container == name {
			return fmt.Sprintf("%s is still the container name of the project %s, which was renamed. Choose another name", name, o.Name), nil
		}
	}
	return "", nil
}

// renameTunnelRoutes keeps tunnel routes, which refer to a project by name, on the renamed project.
func (s *Server) renameTunnelRoutes(ctx context.Context, from, to string) {
	devices, err := s.store.ListDevices(ctx)
	if err != nil {
		s.log.Warn("rename tunnel routes", "err", err)
		return
	}
	for _, d := range devices {
		cfg, ok := s.tunnelConfig(ctx, d.ID)
		if !ok {
			continue
		}
		changed := false
		for i := range cfg.Routes {
			if cfg.Routes[i].Service == "project:"+from {
				cfg.Routes[i].Service, changed = "project:"+to, true
			}
		}
		if changed {
			if err := s.saveTunnelConfig(ctx, d.ID, &cfg); err != nil {
				s.log.Warn("rename tunnel routes", "device", d.Name, "err", err)
			}
		}
	}
}

// repairRenamed fixes projects renamed before names were pinned: the last successful deployment
// ran under the old name and that container or stack is still on the device. Runs at boot.
func (s *Server) repairRenamed(ctx context.Context) {
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		s.log.Warn("repair renamed projects", "err", err)
		return
	}
	for _, p := range projects {
		if p.Source.Type == store.SourceCloudflare || p.Runtime.Container != "" {
			continue
		}
		deps, err := s.store.ListDeployments(ctx, store.DeploymentFilter{ProjectID: p.ID, DeviceID: p.DeviceID, Limit: 50})
		if err != nil {
			continue
		}
		old := ""
		for _, d := range deps {
			if d.PreviewID == "" && d.Status == store.DeploymentSucceeded {
				old = d.Spec.Service
				break
			}
		}
		if old == "" || old == serviceName(p.Name) || strings.Contains(old, "--") {
			continue
		}
		d, err := s.store.GetDevice(ctx, p.DeviceID)
		if err != nil {
			continue
		}
		var hasOld, hasNew bool
		for _, c := range d.Containers {
			if p.Source.Type == store.SourceCompose {
				hasOld = hasOld || c.ComposeProject == old
				hasNew = hasNew || (c.ComposeProject == p.Name && c.State == "running")
			} else {
				hasOld = hasOld || (c.Name == old && c.Labels["orchestrator.project"] == p.ID)
				hasNew = hasNew || (c.Name == serviceName(p.Name) && c.State == "running")
			}
		}
		if !hasOld || hasNew {
			continue
		}
		p.Runtime.Container = old
		if err := s.store.UpdateProject(ctx, p); err != nil {
			s.log.Warn("repair renamed project", "project", p.Name, "err", err)
			continue
		}
		s.event(ctx, p.DeviceID, "info", "project.renamed", fmt.Sprintf("%s keeps its container name %s from before it was renamed", p.Name, old))
	}
}
