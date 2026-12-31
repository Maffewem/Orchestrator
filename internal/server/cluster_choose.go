package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

const clusterStaleKey = "cluster:stale:"

func runningCopy(d *store.Device, p *store.Project) bool {
	c := findByName(d, serviceOf(p))
	return c != nil && c.State == "running"
}

// answers reports whether something accepts connections at a worker's address. The server can't
// see a dedicated address on its own host, so false does not prove the worker is down.
func answers(address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "80")
	}
	conn, err := net.DialTimeout("tcp", host, 2*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func (s *Server) lastHistoryIs(ctx context.Context, e failoverEntry) bool {
	for _, old := range s.loadHistory(ctx) {
		if old.ProjectID == e.ProjectID {
			return old.Status == e.Status && old.FromID == e.FromID && old.Error == e.Error
		}
	}
	return false
}

func (s *Server) staleCopies(ctx context.Context, project string) []string {
	var ids []string
	if raw, err := s.store.GetSetting(ctx, clusterStaleKey+project); err == nil && raw != "" {
		json.Unmarshal([]byte(raw), &ids)
	}
	return ids
}

func (s *Server) saveStaleCopies(ctx context.Context, project string, ids []string) {
	b, _ := json.Marshal(ids)
	if err := s.store.SetSetting(ctx, clusterStaleKey+project, string(b)); err != nil {
		s.log.Error("save stale copies", "err", err)
	}
}

func (s *Server) addStaleCopy(ctx context.Context, project, deviceID string) {
	if ids := s.staleCopies(ctx, project); !slices.Contains(ids, deviceID) {
		s.saveStaleCopies(ctx, project, append(ids, deviceID))
	}
}

// stopStaleCopies stops copies left behind by a second failover or by a move made while their
// device was away, once it is back and the worker is running where it now belongs.
func (s *Server) stopStaleCopies(ctx context.Context, p *store.Project, pol ClusterPolicy, byID map[string]*store.Device) {
	ids := s.staleCopies(ctx, p.ID)
	if len(ids) == 0 {
		return
	}
	cur := byID[p.DeviceID]
	var left []string
	for _, id := range ids {
		d := byID[id]
		switch {
		case d == nil || id == p.DeviceID || slices.Contains(pol.Replicas, id):
		case d.Offline || cur == nil || cur.Offline || (p.Source.Type != store.SourceCompose && !runningCopy(cur, p)):
			left = append(left, id)
		case p.Source.Type == store.SourceCompose:
			s.store.CreateCommand(ctx, id, api.ActionStackStop, serviceOf(p), nil)
		case runningCopy(d, p):
			c := findByName(d, serviceOf(p))
			s.markStopped(ctx, id, *c)
			s.store.CreateCommand(ctx, id, api.ActionStop, c.ID, nil)
			s.event(ctx, id, "info", "cluster.failover", fmt.Sprintf("Stopped the out-of-date copy of %s on %s. Its data is kept", p.Name, d.Name))
		}
	}
	if len(left) != len(ids) {
		s.saveStaleCopies(ctx, p.ID, left)
	}
}

// commitForMove is the commit a move deploys: the head of the branch, or, when GitHub can't be
// reached, the one that last deployed successfully.
func (s *Server) commitForMove(ctx context.Context, p *store.Project) (*store.Commit, error) {
	commit, err := s.latestCommit(ctx, p.Source.Repo, p.Source.Branch)
	if err == nil {
		return commit, nil
	}
	deps, derr := s.store.ListDeployments(ctx, store.DeploymentFilter{ProjectID: p.ID, Limit: 50})
	if derr != nil {
		return nil, err
	}
	for _, d := range deps {
		if d.Status == store.DeploymentSucceeded && d.PreviewID == "" && d.Commit != nil && d.Commit.Repo == p.Source.Repo && d.Commit.Branch == p.Source.Branch {
			return d.Commit, nil
		}
	}
	return nil, err
}

// handleKeepData answers "which data should be kept?" after a device came back from a failover.
// Keeping the current data moves the worker home (the home data is backed up first). Keeping the
// home data starts the home copy again and stops the other one, whose data stays on its device.
func (s *Server) handleKeepData(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupDeviceProject(w, r)
	if !ok {
		return
	}
	var req struct {
		DeviceID string `json:"device_id"`
	}
	if !decode(w, r, &req) {
		return
	}
	ctx := context.WithoutCancel(r.Context())
	s.keep.Lock()
	defer s.keep.Unlock()
	rec := s.failoverRecord(ctx, p.ID)
	if rec == nil || rec.Home || !rec.Choose {
		writeError(w, http.StatusConflict, "there is nothing to choose for this worker")
		return
	}
	if v := s.migrationView(p.ID); v != nil && v.Status == migRunning {
		writeError(w, http.StatusConflict, "a move of this worker is already running")
		return
	}
	home, err := s.store.GetDevice(ctx, rec.FromID)
	if err != nil || home.Offline || home.Maintenance {
		writeError(w, http.StatusConflict, rec.FromName+" must be online and out of maintenance")
		return
	}
	entry := failoverEntry{ProjectID: p.ID, Worker: p.Name, Kind: kindFailback, FromID: p.DeviceID, FromName: rec.ToName,
		ToID: home.ID, ToName: home.Name, Status: histRunning}
	switch req.DeviceID {
	case p.DeviceID:
		entry.Reason, entry.WithData = "Chosen: keep the data from "+rec.ToName, true
		id := s.addHistory(ctx, entry)
		t := true
		if _, status, err := s.startMigration(ctx, p, migrateRequest{DeviceID: home.ID, StopSource: true, WithData: &t, auto: true}); err != nil {
			s.failHistory(ctx, id, "Failed to start: "+err.Error())
			writeError(w, status, err.Error())
			return
		}
	case home.ID:
		entry.Reason = "Chosen: keep the data on " + home.Name
		if err := s.returnHome(ctx, p, home); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		rec.Home, rec.Choose = true, false
		s.saveFailoverRecord(ctx, p.ID, rec)
		now := time.Now().UTC()
		entry.Status, entry.Finished = histDone, &now
		s.addHistory(ctx, entry)
	default:
		writeError(w, http.StatusBadRequest, "choose one of the two devices that hold data")
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// returnHome starts the worker's old copy on its home device again and stops the current one.
// Nothing is copied or deleted.
func (s *Server) returnHome(ctx context.Context, p *store.Project, home *store.Device) error {
	old := findByName(home, serviceOf(p))
	if old == nil {
		return errors.New(home.Name + " no longer has a copy of " + p.Name)
	}
	run := func(deviceID, action, container string) error {
		cmd, err := s.store.CreateCommand(ctx, deviceID, action, container, nil)
		if err != nil {
			return err
		}
		done, err := s.waitCommand(ctx, cmd.ID, time.Minute)
		if err == nil && done.Status == api.CommandFailed {
			err = errors.New(done.Error)
		}
		return err
	}
	// Stop first: two copies may not share a dedicated address.
	var curContainer string
	cur, err := s.store.GetDevice(ctx, p.DeviceID)
	if err == nil && !cur.Offline {
		if c := findByName(cur, serviceOf(p)); c != nil && c.State == "running" {
			s.markStopped(ctx, cur.ID, *c)
			if err := run(cur.ID, api.ActionStop, c.ID); err != nil {
				return fmt.Errorf("stopping the copy on %s: %w", cur.Name, err)
			}
			curContainer = c.ID
		}
	}
	if err := run(home.ID, api.ActionStart, old.ID); err != nil {
		if curContainer != "" {
			run(cur.ID, api.ActionStart, curContainer)
		}
		return fmt.Errorf("starting the copy on %s: %w", home.Name, err)
	}
	from := p.DeviceID
	if cur != nil && cur.Offline {
		s.addStaleCopy(ctx, p.ID, from)
	}
	p.DeviceID = home.ID
	adoptCopyAddress(p, from, home.ID)
	if err := s.store.UpdateProject(ctx, p); err != nil {
		return err
	}
	s.syncProxy(ctx, home.ID)
	s.syncProxy(ctx, from)
	s.moveTunnelRoutes(ctx, p, from, home, nil)
	return nil
}
