package server

// Clustering for AI workspaces. Everything here is optional and additive: it builds on the
// per-worker cluster policy (failover, replicas) and is inert while AI workspaces are switched off
// or no workspace opts in. Removing the feature removes this file and its few hook lines.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/Maffewem/Orchestrator/internal/store"
)

// wsMayPlaceOn reports whether the workspace may create a project on the device: its own device
// always, plus any device on its allowed list.
func wsMayPlaceOn(ws *store.AIWorkspace, deviceID string) bool {
	if deviceID == ws.DeviceID {
		return true
	}
	for _, id := range ws.Config.Cluster.AllowedDevices {
		if id == deviceID {
			return true
		}
	}
	return false
}

// workspacePolicy builds the cluster policy a workspace's choices imply for one project, keeping
// whatever replicas the project already has unless replication is on.
func workspacePolicy(ws *store.AIWorkspace, p *store.Project, cur ClusterPolicy) ClusterPolicy {
	c := ws.Config.Cluster
	cur.Failover = c.Failover
	cur.Allowed = append([]string(nil), c.AllowedDevices...)
	cur.StartEmpty = c.StartEmpty
	if c.Replicate {
		cur.Replicas = nil
		for _, id := range c.AllowedDevices {
			if id != p.DeviceID {
				cur.Replicas = append(cur.Replicas, id)
			}
		}
	}
	return cur
}

func (s *Server) saveClusterPolicy(ctx context.Context, projectID string, pol ClusterPolicy) {
	b, _ := json.Marshal(pol)
	if err := s.store.SetSetting(ctx, clusterPolicyKey+projectID, string(b)); err != nil {
		s.log.Error("save cluster policy", "err", err)
	}
}

// applyWorkspaceClusterTo applies the workspace's cluster choices to one project it owns. It does
// nothing while the workspace has opted into nothing, so existing behaviour is unchanged.
func (s *Server) applyWorkspaceClusterTo(ctx context.Context, ws *store.AIWorkspace, projectID string) {
	c := ws.Config.Cluster
	if !c.Failover && !c.Replicate {
		return
	}
	p, err := s.store.GetProject(ctx, projectID)
	if err != nil || p.Source.Type == store.SourceCloudflare {
		return
	}
	s.saveClusterPolicy(ctx, p.ID, workspacePolicy(ws, p, s.clusterPolicy(ctx, p.ID)))
}

// applyWorkspaceCluster applies the choices to the workspace itself and to every project it created.
// Replication only ever adds copies here; turning it off leaves existing copies for an administrator
// to retire on the Cluster page, which asks what to do with each.
func (s *Server) applyWorkspaceCluster(ctx context.Context, ws *store.AIWorkspace) {
	ids := []string{ws.ProjectID}
	if own, err := s.store.ListAIWorkspaceResources(ctx, ws.ID); err == nil {
		ids = append(ids, own...)
	}
	for i, id := range ids {
		p, err := s.store.GetProject(ctx, id)
		if err != nil || p.Source.Type == store.SourceCloudflare {
			continue
		}
		pol := workspacePolicy(ws, p, s.clusterPolicy(ctx, id))
		if i == 0 { // the workspace itself is never replicated: two Claude sessions on one volume set make no sense
			pol.Replicas = s.clusterPolicy(ctx, id).Replicas
			pol.FailBack = false
		}
		s.saveClusterPolicy(ctx, id, pol)
	}
}

func (s *Server) handleSetWorkspaceCluster(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.lookupAIWorkspace(w, r)
	if !ok {
		return
	}
	var in store.WorkspaceCluster
	if !decode(w, r, &in) {
		return
	}
	seen := map[string]bool{}
	var clean []string
	for _, id := range in.AllowedDevices {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		if _, err := s.store.GetDevice(r.Context(), id); err != nil {
			writeError(w, http.StatusBadRequest, "an allowed device no longer exists")
			return
		}
		seen[id] = true
		clean = append(clean, id)
	}
	in.AllowedDevices = clean
	if in.Failover && len(clean) == 1 && clean[0] == ws.DeviceID {
		writeError(w, http.StatusBadRequest, "choose at least one device other than the one the workspace runs on")
		return
	}
	ws.Config.Cluster = in
	if err := s.store.UpdateAIWorkspace(r.Context(), ws); err != nil {
		s.internal(w, err)
		return
	}
	s.applyWorkspaceCluster(r.Context(), ws)
	detail := fmt.Sprintf("failover %t, replicate projects %t, allowed devices %d", in.Failover, in.Replicate, len(clean))
	s.auditWorkspace(r.Context(), ws, actorName(r), "workspace.cluster", detail)
	writeJSON(w, http.StatusOK, s.wsView(r.Context(), ws))
}

// syncWorkspacePlacement follows a workspace that failover (or a manual migration) moved: the
// workspace record and its Docker sidecar are brought to the device the workspace now runs on.
// A running Claude session does not move with it; the entrypoint resumes the last conversation.
func (s *Server) syncWorkspacePlacement(ctx context.Context) {
	if !s.aiWorkspaceEnabled(ctx) {
		return
	}
	list, err := s.store.ListAIWorkspaces(ctx)
	if err != nil {
		return
	}
	for _, ws := range list {
		p, err := s.store.GetProject(ctx, ws.ProjectID)
		if err != nil || p.DeviceID == ws.DeviceID {
			continue
		}
		from := ws.DeviceID
		ws.DeviceID = p.DeviceID
		if sc, err := s.store.GetProject(ctx, ws.Config.SidecarID); err == nil && sc.DeviceID != p.DeviceID {
			s.removeProjectContainer(ctx, sc.DeviceID, serviceOf(sc)) // queued if that device is offline
			sc.DeviceID = p.DeviceID
			if err := s.store.UpdateProject(ctx, sc); err == nil {
				if _, err := s.deploy(ctx, sc, nil, store.TriggerManual); err != nil {
					s.log.Warn("start workspace sidecar after move", "workspace", ws.Name, "err", err)
				}
			}
		}
		if err := s.store.UpdateAIWorkspace(ctx, ws); err != nil {
			s.log.Error("follow workspace move", "err", err)
			continue
		}
		s.auditWorkspace(ctx, ws, "cluster", "workspace.moved", "now on "+deviceLabel(ctx, s, p.DeviceID))
		s.event(ctx, p.DeviceID, "warning", "aiworkspace.moved", fmt.Sprintf("AI workspace %s moved from %s to %s. Its Claude session restarted there and resumes the last conversation if its files were restored.", ws.Name, deviceLabel(ctx, s, from), deviceLabel(ctx, s, p.DeviceID)))
	}
}

func deviceLabel(ctx context.Context, s *Server, id string) string {
	if d, err := s.store.GetDevice(ctx, id); err == nil {
		return d.Name
	}
	return id
}

// --- cluster-wide view ---

type clusterWorkspace struct {
	ID        string                 `json:"id"`
	Name      string                 `json:"name"`
	ProjectID string                 `json:"project_id"`
	DeviceID  string                 `json:"device_id"`
	Device    string                 `json:"device"`
	State     string                 `json:"state"`
	Mode      string                 `json:"mode"`
	CPUs      float64                `json:"cpus"`
	MemoryMB  int                    `json:"memory_mb"`
	Projects  int                    `json:"projects"`
	Cluster   store.WorkspaceCluster `json:"cluster"`
	Failover  *failoverRecord        `json:"last_failover,omitempty"`
	Targets   []targetFit            `json:"targets,omitempty"`
	// Notes are limits an administrator should know about for this workspace.
	Notes []string `json:"notes,omitempty"`
}

type workspaceDeviceLoad struct {
	DeviceID   string  `json:"device_id"`
	Device     string  `json:"device"`
	Workspaces int     `json:"workspaces"`
	CPUs       float64 `json:"cpus"`
	MemoryMB   int     `json:"memory_mb"`
	Unlimited  int     `json:"unlimited"` // workspaces with no CPU or memory limit
}

type clusterWorkspaces struct {
	Items   []clusterWorkspace    `json:"items"`
	Devices []workspaceDeviceLoad `json:"devices"`
}

func (s *Server) clusterWorkspaceView(ctx context.Context, devices map[string]*store.Device, targets map[string][]targetFit) *clusterWorkspaces {
	if !s.aiWorkspaceEnabled(ctx) {
		return nil
	}
	list, err := s.store.ListAIWorkspaces(ctx)
	if err != nil {
		return nil
	}
	out := &clusterWorkspaces{Items: []clusterWorkspace{}, Devices: []workspaceDeviceLoad{}}
	load := map[string]*workspaceDeviceLoad{}
	for _, ws := range list {
		v := s.wsView(ctx, ws)
		cw := clusterWorkspace{ID: ws.ID, Name: ws.Name, ProjectID: ws.ProjectID, DeviceID: ws.DeviceID, Device: v.Device, State: v.State,
			Mode: ws.Config.Mode, CPUs: ws.Config.CPUs, MemoryMB: ws.Config.MemoryMB, Projects: v.Projects, Cluster: ws.Config.Cluster,
			Failover: s.failoverRecord(ctx, ws.ProjectID), Targets: targets[ws.ProjectID]}
		if ws.Config.Cluster.Failover {
			cw.Notes = append(cw.Notes, "A running Claude session cannot move. After a failover it starts again and resumes the last conversation if the files were restored from a backup.")
			if ws.Config.Mode == store.WSModeDinD {
				cw.Notes = append(cw.Notes, "Containers inside the Docker-in-Docker sandbox stay on the old device; the new device gets an empty sandbox.")
			}
			if ws.Config.Mode == store.WSModeSock || ws.Config.Mode == store.WSModeProxy {
				cw.Notes = append(cw.Notes, "Docker access is per device: after a move it reaches the new device's containers, not the old one's.")
			}
		}
		out.Items = append(out.Items, cw)
		l := load[ws.DeviceID]
		if l == nil {
			l = &workspaceDeviceLoad{DeviceID: ws.DeviceID, Device: v.Device}
			load[ws.DeviceID] = l
		}
		l.Workspaces++
		l.CPUs += ws.Config.CPUs
		l.MemoryMB += ws.Config.MemoryMB
		if ws.Config.CPUs == 0 || ws.Config.MemoryMB == 0 {
			l.Unlimited++
		}
	}
	for _, l := range load {
		out.Devices = append(out.Devices, *l)
	}
	sort.Slice(out.Devices, func(i, j int) bool { return out.Devices[i].Device < out.Devices[j].Device })
	sort.Slice(out.Items, func(i, j int) bool { return out.Items[i].Name < out.Items[j].Name })
	return out
}
