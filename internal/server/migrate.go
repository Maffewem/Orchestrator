package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Maffewem/Orchestrator/internal/agent"
	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

// Migration moves a project to another device: back up its data, deploy it on the target,
// copy the data into the new container, then optionally stop the old one. The project only
// points at the new device once the backup is safely on the server, and goes back to the old
// one if the deployment fails, so a failed migration leaves the source untouched.

const (
	migRunning = "running"
	migDone    = "done"
	migFailed  = "failed"
	// The stages of a move, in order. A move without data skips the first and third.
	stageBackup = 1
	stageDeploy = 2
	stageCopy   = 3
	stageSwitch = 4
	// migJobTimeout is only a backstop. A job that dies is failed by command expiry, which
	// allows for time spent in line behind other jobs.
	migJobTimeout = 24 * time.Hour
	// sourceMigration tags backups made for a migration.
	sourceMigration = "migration"
)

// MigrationView is the progress of the latest migration of a project.
type MigrationView struct {
	Status string `json:"status"`
	Step   string `json:"step"`
	// Stage is how far the move has got, from 1 to migStages, for the progress bar.
	Stage    int       `json:"stage,omitempty"`
	Error    string    `json:"error,omitempty"`
	From     string    `json:"from"`
	To       string    `json:"to"`
	FromID   string    `json:"from_id,omitempty"`
	ToID     string    `json:"to_id,omitempty"`
	Started  time.Time `json:"started_at"`
	Finished time.Time `json:"finished_at,omitempty"`
	Log      []string  `json:"log"`
	// StageStarted is when the current stage began.
	StageStarted time.Time `json:"stage_started_at,omitempty"`
	// CommandID and Worker are the job the current stage waits on and the device doing it.
	CommandID string `json:"command_id,omitempty"`
	WorkerID  string `json:"worker_id,omitempty"`
	BackupID  string `json:"backup_id,omitempty"`

	// The rest is worked out when the view is read.
	Queued     bool      `json:"queued,omitempty"` // the device is busy with an earlier job
	Worker     string    `json:"worker,omitempty"`
	WorkerSeen time.Time `json:"worker_seen_at,omitempty"`
	Bytes      int64     `json:"bytes,omitempty"` // data moved so far in this stage
	TotalBytes int64     `json:"total_bytes,omitempty"`

	// Ports are the host ports the move takes on the new device, so another move can't claim them.
	Ports []string `json:"ports,omitempty"`
	// OldPorts and OldWebPort restore changed ports if the server restarts during the move.
	OldPorts   []string `json:"old_ports,omitempty"`
	OldWebPort string   `json:"old_web_port,omitempty"`
}

type migrations struct {
	// persist saves progress so it survives a server restart (see recoverMigrations).
	persist   func(project string, v MigrationView)
	mu        sync.Mutex
	byProject map[string]*MigrationView
	// transfers lets the target device download a backup that came from another device.
	transfers map[string]string // backup id -> target device id
	// sent counts the bytes of a backup the target has downloaded so far.
	sent map[string]*atomic.Int64
}

func (m *migrations) update(project string, f func(v *MigrationView)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v := m.byProject[project]; v != nil {
		f(v)
		if m.persist != nil {
			c := *v
			c.Log = append([]string(nil), v.Log...)
			m.persist(project, c)
		}
	}
}

func (m *migrations) step(project, step string) {
	m.update(project, func(v *MigrationView) {
		v.Step = step
		v.Log = append(v.Log, time.Now().UTC().Format("15:04:05")+" "+step)
	})
}

func (m *migrations) stage(project string, n int, step string) {
	m.update(project, func(v *MigrationView) {
		v.Stage, v.StageStarted = n, time.Now().UTC()
		v.CommandID, v.WorkerID = "", ""
	})
	m.step(project, step)
}

// job records what the current stage is waiting on.
func (m *migrations) job(project, commandID, deviceID string) {
	m.update(project, func(v *MigrationView) { v.CommandID, v.WorkerID = commandID, deviceID })
}

// counter returns the download count for a backup being moved, or nil for any other backup.
func (m *migrations) counter(backupID, deviceID string) *atomic.Int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.transfers[backupID] != deviceID {
		return nil
	}
	if m.sent == nil {
		m.sent = map[string]*atomic.Int64{}
	}
	n := &atomic.Int64{}
	m.sent[backupID] = n
	return n
}

func (m *migrations) mayDownload(backupID, deviceID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.transfers[backupID] == deviceID
}

type migrateRequest struct {
	DeviceID string `json:"device_id"`
	// WithData copies the container's volumes and bind-mount contents (default true).
	WithData *bool `json:"with_data"`
	// StopSource stops the old container once the new one is verified.
	StopSource bool `json:"stop_source"`
	// RemoveSource also deletes the stopped old container or stack. Its volumes are kept.
	RemoveSource bool `json:"remove_source"`
	// FromBackup restores the newest backup on the server instead of copying live data. It is for
	// a source device that is offline.
	FromBackup bool `json:"from_backup"`
	// PortChanges publishes the worker on other host ports on the new device, keyed by the old port.
	PortChanges map[string]string `json:"port_changes,omitempty"`

	auto bool          // started by the cluster rather than a person
	done func(ok bool) // called once the move has ended
}

func (s *Server) handleMigrateProject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupDeviceProject(w, r)
	if !ok {
		return
	}
	var req migrateRequest
	if !decode(w, r, &req) {
		return
	}
	first, status, err := s.startMigration(r.Context(), p, req)
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, first)
}

// startMigration checks a move and starts it in the background. On failure it returns the HTTP status to answer with.
func (s *Server) startMigration(ctx context.Context, p *store.Project, req migrateRequest) (MigrationView, int, error) {
	var none MigrationView
	withData := req.WithData == nil || *req.WithData
	isStack := p.Source.Type == store.SourceCompose
	if isStack {
		withData = false // volumes of a stack are not copied
	}
	if req.DeviceID != "" && req.DeviceID == p.DeviceID {
		name := "that device"
		if cur, err := s.store.GetDevice(ctx, p.DeviceID); err == nil {
			name = cur.Name
		}
		return none, http.StatusBadRequest, errors.New(p.Name + " already runs on " + name + ". Choose a different device to move it to")
	}
	src, err := s.store.GetDevice(ctx, p.DeviceID)
	if err != nil {
		src = nil
		withData = false // the old device is gone: there is nothing to copy from
	}
	dst, err := s.store.GetDevice(ctx, req.DeviceID)
	if err != nil {
		return none, http.StatusBadRequest, errors.New("choose a device to move to")
	}
	if dst.Host.MonitorOnly {
		return none, http.StatusConflict, errMonitorOnly(dst)
	}
	if dst.Maintenance {
		return none, http.StatusConflict, errMaintenance(dst)
	}
	if dst.Offline {
		return none, http.StatusConflict, errors.New(dst.Name + " is offline")
	}
	if slices.Contains(s.clusterPolicy(ctx, p.ID).Replicas, dst.ID) {
		return none, http.StatusConflict, errors.New(dst.Name + " already runs a copy of " + p.Name + ", which a move would overwrite. Remove that copy on the Cluster page first, or choose another device")
	}
	if withData && src != nil && runningCopy(dst, p) {
		return none, http.StatusConflict, errors.New(dst.Name + " already has a running container called " + serviceOf(p) + ", which the move would overwrite. Stop it first, or choose another device")
	}
	var useBackup *store.Backup
	if withData && src != nil {
		switch {
		case src.Offline && req.FromBackup:
			bs, _ := s.store.ListBackups(ctx, src.ID)
			for _, b := range bs { // newest first
				if b.ContainerName == serviceOf(p) && b.Status == store.BackupComplete && !setAside(b) {
					useBackup = b
					break
				}
			}
			if useBackup == nil {
				return none, http.StatusConflict, errors.New(src.Name + " is offline and the server has no backup of " + p.Name + " to restore from")
			}
		case src.Offline:
			return none, http.StatusConflict, errors.New(src.Name + " is offline, so its data can't be copied. Bring it back online, move from the newest backup on the server (the data may be out of date), or migrate without data")
		case findByName(src, serviceOf(p)) == nil:
			withData = false // never deployed: nothing to copy
		case !hasCap(src, api.CapBackup):
			return none, http.StatusConflict, errAgentTooOld(src, "copying data")
		}
	}
	if withData && !hasCap(dst, api.CapBackup) {
		return none, http.StatusConflict, errAgentTooOld(dst, "copying data")
	}
	if isStack && !hasCap(dst, api.CapCompose) {
		return none, http.StatusConflict, errAgentTooOld(dst, "stacks")
	}
	if p.Source.Type == store.SourceGitHub && !hasCap(dst, api.CapPreview) {
		return none, http.StatusConflict, errAgentTooOld(dst, "migration")
	}
	if err := dedicatedMoveProblem(p, dst); err != nil {
		return none, http.StatusConflict, err
	}

	ports, err := changedPorts(p.Runtime.Ports, req.PortChanges)
	if err != nil {
		return none, http.StatusBadRequest, err
	}

	s.mig.mu.Lock()
	if v := s.mig.byProject[p.ID]; v != nil && v.Status == migRunning {
		s.mig.mu.Unlock()
		return none, http.StatusConflict, errors.New("a migration of this project is already running")
	}
	// Checked under the lock, so two moves started together can't both take a port.
	var claimed []string
	if !isStack && dedicatedFor(p, dst.ID) == nil {
		claimed = hostPortKeys(ports)
		if err := s.portProblem(p, dst, ports); err != nil {
			s.mig.mu.Unlock()
			return none, http.StatusConflict, err
		}
	}
	if s.mig.byProject == nil {
		s.mig.byProject, s.mig.transfers = map[string]*MigrationView{}, map[string]string{}
	}
	from, fromID := "(deleted device)", ""
	if src != nil {
		from, fromID = src.Name, src.ID
	}
	v := &MigrationView{Status: migRunning, Step: "Starting", From: from, To: dst.Name, FromID: fromID, ToID: dst.ID, Started: time.Now().UTC(), Log: []string{}, Ports: claimed}
	if len(req.PortChanges) > 0 {
		v.OldPorts, v.OldWebPort = p.Runtime.Ports, p.Runtime.WebPort
	}
	s.mig.byProject[p.ID] = v
	first := *v // the goroutine below mutates v, so the response gets a copy
	if s.mig.persist != nil {
		s.mig.persist(p.ID, first)
	}
	s.mig.mu.Unlock()

	s.event(ctx, dst.ID, "warning", "project.migrate", fmt.Sprintf("Moving %s from %s to %s", p.Name, from, dst.Name))
	// A move a person makes replaces whatever a failover had in mind for the worker.
	done := req.done
	if !req.auto {
		if rec := s.failoverRecord(ctx, p.ID); rec != nil && !rec.Home && rec.FromID != dst.ID {
			id, bg := p.ID, context.WithoutCancel(ctx)
			done = func(ok bool) {
				if ok {
					s.addStaleCopy(bg, id, rec.FromID)
					rec.Home, rec.Choose = true, false
					s.saveFailoverRecord(bg, id, rec)
				}
			}
		}
	}
	go func() {
		s.runMigration(context.WithoutCancel(ctx), p, src, dst, withData, req.StopSource, req.RemoveSource, useBackup, req.PortChanges)
		if done != nil {
			v := s.migrationView(p.ID)
			done(v != nil && v.Status == migDone)
		}
	}()
	return first, http.StatusAccepted, nil
}

const migrationKey = "migration:"

func (s *Server) persistMigration(project string, v MigrationView) {
	b, _ := json.Marshal(v)
	if err := s.store.SetSetting(context.Background(), migrationKey+project, string(b)); err != nil {
		s.log.Error("save migration", "err", err)
	}
}

// recoverMigrations runs at boot. A migration that was in progress when the server stopped can't
// carry on, so it is marked failed and the project is left on whichever device actually runs it.
func (s *Server) recoverMigrations(ctx context.Context) {
	saved, err := s.store.ListSettingsWithPrefix(ctx, migrationKey)
	if err != nil {
		s.log.Error("recover migrations", "err", err)
		return
	}
	for key, raw := range saved {
		var v MigrationView
		if json.Unmarshal([]byte(raw), &v) != nil || v.Status != migRunning {
			continue
		}
		id := strings.TrimPrefix(key, migrationKey)
		v.Status, v.Finished = migFailed, time.Now().UTC()
		msg := "The server restarted during the move. Nothing was changed."
		if p, err := s.store.GetProject(ctx, id); err == nil && v.ToID != "" && p.DeviceID == v.ToID {
			dst, derr := s.store.GetDevice(ctx, v.ToID)
			if derr == nil && findByName(dst, serviceOf(p)) != nil {
				msg = fmt.Sprintf("The server restarted during the move. %s is now on %s: check that its data arrived (a migration backup is on the Backups page) and stop the old container yourself if it is still running.", p.Name, v.To)
			} else if v.FromID != "" {
				p.DeviceID = v.FromID
				if v.OldPorts != nil {
					p.Runtime.Ports, p.Runtime.WebPort = v.OldPorts, v.OldWebPort
				}
				s.store.UpdateProject(ctx, p)
				s.syncProxy(ctx, v.ToID)
				s.syncProxy(ctx, v.FromID)
				msg = fmt.Sprintf("The server restarted during the move before %s ran on %s, so it was put back on %s.", p.Name, v.To, v.From)
			}
		}
		v.Error = msg
		v.Log = append(v.Log, time.Now().UTC().Format("15:04:05")+" Failed: "+msg)
		s.persistMigration(id, v)
		s.log.Warn("migration interrupted", "project", id)
	}
}

func (s *Server) handleGetMigration(w http.ResponseWriter, r *http.Request) {
	s.mig.mu.Lock()
	v := s.mig.byProject[r.PathValue("id")]
	var cp *MigrationView
	if v != nil {
		c := *v
		c.Log = append([]string(nil), v.Log...)
		cp = &c
	}
	s.mig.mu.Unlock()
	if cp == nil {
		// Not run since this process started: show the last saved state, if any.
		if raw, err := s.store.GetSetting(r.Context(), migrationKey+r.PathValue("id")); err == nil {
			var saved MigrationView
			if json.Unmarshal([]byte(raw), &saved) == nil {
				cp = &saved
			}
		}
	}
	if cp == nil {
		writeError(w, http.StatusNotFound, "no migration has run for this project")
		return
	}
	if cp.Status == migRunning {
		s.describeProgress(r.Context(), cp)
	}
	writeJSON(w, http.StatusOK, cp)
}

// describeProgress adds what shows a running move is alive: whether its job is still in line,
// when the device doing it last checked in, and how much data has moved.
func (s *Server) describeProgress(ctx context.Context, v *MigrationView) {
	if v.CommandID != "" {
		ahead, err := s.store.CommandsAhead(ctx, v.CommandID)
		v.Queued = err == nil && ahead > 0
	}
	if d, err := s.store.GetDevice(ctx, v.WorkerID); err == nil {
		v.Worker, v.WorkerSeen = d.Name, d.LastSeen
	}
	b, err := s.store.GetBackup(ctx, v.BackupID)
	if err != nil {
		return
	}
	switch v.Stage {
	case stageBackup:
		parts, _ := filepath.Glob(filepath.Join(s.cfg.BackupDir, b.ID+".*.part"))
		for _, part := range parts {
			if st, err := os.Stat(part); err == nil {
				v.Bytes = st.Size()
			}
		}
	case stageCopy:
		s.mig.mu.Lock()
		n := s.mig.sent[b.ID]
		s.mig.mu.Unlock()
		if n != nil {
			v.Bytes, v.TotalBytes = n.Load(), b.Size
		}
	}
}

// countingWriter counts what is written to a response.
type countingWriter struct {
	http.ResponseWriter
	n *atomic.Int64
}

func (c countingWriter) Write(b []byte) (int, error) {
	n, err := c.ResponseWriter.Write(b)
	c.n.Add(int64(n))
	return n, err
}

func findByName(d *store.Device, name string) *api.Container {
	for i := range d.Containers {
		if d.Containers[i].Name == name {
			return &d.Containers[i]
		}
	}
	return nil
}

var errMigrateTimeout = errors.New("timed out")

// waitFor polls cond until it reports done, fails, or the timeout passes.
func (s *Server) waitFor(ctx context.Context, timeout time.Duration, cond func() (bool, error)) error {
	poll := s.migratePoll
	if poll == 0 {
		poll = 2 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		done, err := cond()
		if err != nil || done {
			return err
		}
		if time.Now().After(deadline) {
			return errMigrateTimeout
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

func (s *Server) runMigration(ctx context.Context, p *store.Project, src, dst *store.Device, withData, stopSource, removeSource bool, useBackup *store.Backup, portChanges map[string]string) {
	m := &s.mig
	fail := func(err error) {
		m.update(p.ID, func(v *MigrationView) {
			v.Status, v.Error, v.Finished = migFailed, err.Error(), time.Now().UTC()
			v.Log = append(v.Log, time.Now().UTC().Format("15:04:05")+" Failed: "+err.Error())
		})
		s.event(ctx, dst.ID, "error", "project.migrate", fmt.Sprintf("Moving %s to %s failed: %s", p.Name, dst.Name, err))
	}
	name := serviceOf(p)

	// 1. Back up the data from the old device.
	var backup *store.Backup
	if useBackup != nil {
		backup = useBackup
		m.stage(p.ID, stageBackup, fmt.Sprintf("%s is offline: using the backup from %s", src.Name, useBackup.CreatedAt.Format("2006-01-02 15:04")))
		m.mu.Lock()
		m.transfers[backup.ID] = dst.ID
		m.mu.Unlock()
		defer func() {
			m.mu.Lock()
			delete(m.transfers, backup.ID)
			delete(m.sent, backup.ID)
			m.mu.Unlock()
		}()
	} else if withData {
		m.stage(p.ID, stageBackup, "Backing up "+name+" on "+src.Name)
		c := findByName(src, name)
		b, err := s.createBackup(ctx, src, c, sourceMigration)
		if err != nil {
			fail(err)
			return
		}
		backup = b
		m.update(p.ID, func(v *MigrationView) { v.BackupID = b.ID })
		m.job(p.ID, b.CommandID, src.ID)
		err = s.waitFor(ctx, migJobTimeout, func() (bool, error) {
			cur, err := s.store.GetBackup(ctx, b.ID)
			if err != nil {
				return false, err
			}
			if cur.Status == store.BackupFailed {
				return false, fmt.Errorf("backup failed: %s", cur.Error)
			}
			if cur.Status == store.BackupComplete {
				return true, nil
			}
			return false, s.commandFailure(ctx, b.CommandID)
		})
		if err != nil {
			fail(fmt.Errorf("backing up %s: %w", name, err))
			return
		}
		m.mu.Lock()
		m.transfers[b.ID] = dst.ID
		m.mu.Unlock()
		defer func() {
			m.mu.Lock()
			delete(m.transfers, b.ID)
			delete(m.sent, b.ID)
			m.mu.Unlock()
		}()
	}

	// Keep what the destination already holds before the restore replaces it.
	if backup != nil {
		if d, err := s.store.GetDevice(ctx, dst.ID); err == nil {
			if c := findByName(d, name); c != nil {
				m.step(p.ID, "Backing up the data already on "+d.Name+" first")
				if err := s.safetyBackup(ctx, p.ID, d, c); err != nil {
					fail(fmt.Errorf("backing up the data already on %s: %w. Nothing was replaced", d.Name, err))
					return
				}
			}
		}
	}

	// A dedicated address can't be held twice on one network: the old copy stops first and
	// comes back if the move fails.
	restartSource := func() {}
	if src != nil && !src.Offline && p.Runtime.Dedicated != nil && p.Runtime.CopyAddresses[dst.ID] == nil && p.Source.Type != store.SourceCompose {
		if p.Runtime.Dedicated.HostIP != "" && !hasCap(src, api.CapDedicatedRelease) {
			// An old agent keeps answering for the device access address after the worker stops,
			// so the destination would find it in use.
			fail(fmt.Errorf("the agent on %s is too old to release the worker's device access address (%s) when it stops, so %s couldn't use it. Update the agent on %s from the Updates page and try again", src.Name, p.Runtime.Dedicated.HostIP, dst.Name, src.Name))
			return
		}
		if c := findByName(src, name); c != nil && c.State == "running" && hasCap(src, api.CapPreview) {
			m.step(p.ID, "Stopping "+name+" on "+src.Name+" so its dedicated address is free")
			s.markStopped(ctx, src.ID, *c)
			cmd, err := s.store.CreateCommand(ctx, src.ID, api.ActionStop, c.ID, nil)
			if err == nil {
				_, err = s.waitCommand(ctx, cmd.ID, time.Minute)
			}
			if err != nil {
				fail(fmt.Errorf("stopping the old copy: %w", err))
				return
			}
			restartSource = func() {
				if _, err := s.store.CreateCommand(ctx, src.ID, api.ActionStart, c.ID, nil); err != nil {
					s.log.Error("migrate: restart source", "err", err)
				}
			}
		}
	}

	// 2. Point the project at the new device and deploy there.
	m.stage(p.ID, stageDeploy, "Deploying to "+dst.Name)
	oldDevice := p.DeviceID
	p.DeviceID = dst.ID
	undoAddress := adoptCopyAddress(p, oldDevice, dst.ID) // the destination's own address setting, if it has one
	before := p.Runtime
	applyPortChanges(&p.Runtime, portChanges)
	if err := s.store.UpdateProject(ctx, p); err != nil {
		undoAddress()
		p.Runtime = before
		fail(err)
		return
	}
	revert := func() {
		restartSource()
		undoAddress()
		p.Runtime.Ports, p.Runtime.WebPort, p.Runtime.PortNames = before.Ports, before.WebPort, before.PortNames
		p.DeviceID = oldDevice
		s.store.UpdateProject(ctx, p)
		s.syncProxy(ctx, dst.ID)
		s.syncProxy(ctx, oldDevice)
	}
	var commit *store.Commit
	if p.Source.FromRepo() {
		var err error
		if commit, err = s.commitForMove(ctx, p); err != nil {
			revert()
			fail(err)
			return
		}
	}
	dep, err := s.deploy(ctx, p, commit, "migration")
	if err != nil {
		revert()
		fail(err)
		return
	}
	m.job(p.ID, dep.CommandID, dst.ID)
	err = s.waitFor(ctx, migJobTimeout, func() (bool, error) {
		cur, err := s.store.GetDeployment(ctx, dep.ID)
		if err != nil {
			return false, err
		}
		if cur.Status == store.DeploymentFailed {
			return false, fmt.Errorf("deployment failed: %s", cur.Error)
		}
		return cur.Status == store.DeploymentSucceeded, nil
	})
	if err != nil {
		revert()
		hint := ""
		if strings.Contains(err.Error(), "dedicated address") {
			hint = fmt.Sprintf(" To move it, give %s its own address settings (Settings, then switch to that copy) or free the address, then try again. Update the agent on %s and %s if it is old", dst.Name, src.Name, dst.Name)
		}
		fail(fmt.Errorf("%w. %s was left on %s%s", err, p.Name, src.Name, hint))
		return
	}

	// 3. Copy the data into the new container.
	if backup != nil {
		m.stage(p.ID, stageCopy, "Copying data into the new container")
		var target string
		err := s.waitFor(ctx, 2*time.Minute, func() (bool, error) {
			d, err := s.store.GetDevice(ctx, dst.ID)
			if err != nil {
				return false, err
			}
			if c := findByName(d, name); c != nil {
				target = c.ID
			}
			return target != "", nil
		})
		if err == nil {
			var cmd *api.Command
			if cmd, err = s.store.CreateCommand(ctx, dst.ID, api.ActionRestore, target, map[string]string{"backup_id": backup.ID}); err == nil {
				m.update(p.ID, func(v *MigrationView) { v.BackupID = backup.ID })
				m.job(p.ID, cmd.ID, dst.ID)
				err = s.waitFor(ctx, migJobTimeout, func() (bool, error) {
					cur, err := s.store.GetCommand(ctx, cmd.ID)
					if err != nil {
						return false, err
					}
					if cur.Status == api.CommandFailed {
						return false, errors.New(cur.Error)
					}
					return cur.Status == api.CommandSucceeded, nil
				})
			}
		}
		if err != nil {
			// The new container is running without its data; the old one is untouched.
			fail(fmt.Errorf("copying data: %w. %s now runs on %s without its data; the backup is kept on the Backups page and can be restored there", err, p.Name, dst.Name))
			s.syncProxy(ctx, oldDevice)
			s.syncProxy(ctx, dst.ID)
			return
		}
	}

	// 4. Domains follow the project, then the old copy is retired.
	m.stage(p.ID, stageSwitch, "Switching over to "+dst.Name)
	s.syncProxy(ctx, dst.ID)
	s.syncProxy(ctx, oldDevice)
	for _, line := range s.moveTunnelRoutes(ctx, p, oldDevice, dst, portChanges) {
		m.step(p.ID, line)
	}
	s.logDomainMoves(ctx, p, dst)
	if src != nil && stopSource && !src.Offline && p.Source.Type == store.SourceCompose {
		m.step(p.ID, "Stopping the old stack on "+src.Name)
		if _, err := s.store.CreateCommand(ctx, src.ID, api.ActionStackStop, name, nil); err != nil {
			s.log.Error("migrate: stop source stack", "err", err)
		}
		if removeSource && hasCap(src, api.CapCompose) {
			m.step(p.ID, "Removing the old stack from "+src.Name+" (volumes are kept)")
			if _, err := s.store.CreateCommand(ctx, src.ID, api.ActionStackDown, name, nil); err != nil {
				s.log.Error("migrate: remove source stack", "err", err)
			}
		}
	} else if src != nil && stopSource && !src.Offline {
		if c := findByName(src, name); c != nil && hasCap(src, api.CapPreview) {
			m.step(p.ID, "Stopping the old container on "+src.Name)
			s.markStopped(ctx, src.ID, *c)
			if _, err := s.store.CreateCommand(ctx, src.ID, api.ActionStop, c.ID, nil); err != nil {
				s.log.Error("migrate: stop source", "err", err)
			}
			if removeSource {
				m.step(p.ID, "Removing the old container from "+src.Name+" (volumes are kept)")
				if _, err := s.store.CreateCommand(ctx, src.ID, api.ActionRemove, name, nil); err != nil {
					s.log.Error("migrate: remove source", "err", err)
				}
			}
		}
	}
	m.update(p.ID, func(v *MigrationView) {
		v.Status, v.Step, v.Finished = migDone, "Done", time.Now().UTC()
		v.Log = append(v.Log, time.Now().UTC().Format("15:04:05")+" Done")
	})
	s.event(ctx, dst.ID, "info", "project.migrate", fmt.Sprintf("%s moved to %s", p.Name, dst.Name))
}

// sourceBeforeMove tags the backup taken of data that a move is about to replace.
const (
	sourceBeforeMove = "before-move"
	keepBeforeMove   = 3
)

// setAside reports whether a backup only preserves replaced data, so it is never the "newest
// backup" a failover or move brings a worker up from.
func setAside(b *store.Backup) bool { return b.Source == sourceSafety || b.Source == sourceBeforeMove }

func (s *Server) safetyBackup(ctx context.Context, project string, d *store.Device, c *api.Container) error {
	b, err := s.createBackup(ctx, d, c, sourceBeforeMove)
	if err != nil {
		return err
	}
	s.mig.job(project, b.CommandID, d.ID)
	err = s.waitFor(ctx, migJobTimeout, func() (bool, error) {
		cur, err := s.store.GetBackup(ctx, b.ID)
		if err != nil {
			return false, err
		}
		if cur.Status == store.BackupFailed {
			return false, fmt.Errorf("backup failed: %s", cur.Error)
		}
		if cur.Status == store.BackupComplete {
			return true, nil
		}
		return false, s.commandFailure(ctx, b.CommandID)
	})
	if err != nil {
		return err
	}
	bs, _ := s.store.ListBackups(ctx, d.ID)
	n := 0
	for _, old := range bs { // newest first
		if old.ContainerName == c.Name && old.Source == sourceBeforeMove && old.Status == store.BackupComplete {
			if n++; n > keepBeforeMove {
				if err := s.store.DeleteBackup(ctx, old.ID); err != nil {
					s.log.Error("prune backup", "err", err)
				} else {
					s.removeBackupFiles(old.ID)
				}
			}
		}
	}
	return nil
}

// commandFailure reports the error of a command that failed or was cancelled.
func (s *Server) commandFailure(ctx context.Context, id string) error {
	c, err := s.store.GetCommand(ctx, id)
	if err != nil {
		return err
	}
	if c.Status == api.CommandFailed || c.Status == api.CommandCancelled {
		return errors.New("backup failed: " + c.Error)
	}
	return nil
}

// logDomainMoves tells the migration log what happened to the project's domains: with Cloudflare
// connected the A records were already updated by the proxy sync, otherwise they must be changed by hand.
func (s *Server) logDomainMoves(ctx context.Context, p *store.Project, dst *store.Device) {
	var hosts []string
	if base := s.baseDomain(ctx); base != "" && s.urlPrefs(ctx, p.ID).Production {
		hosts = append(hosts, slug(p.Name)+"."+base)
	}
	if list, err := s.store.ListDomains(ctx, p.ID); err == nil {
		for _, dm := range list {
			hosts = append(hosts, dm.Hostname)
		}
	}
	if len(hosts) == 0 {
		return
	}
	ips := ipv4s(dst)
	if s.cloudflareToken(ctx) != "" {
		s.mig.step(p.ID, "Cloudflare DNS for "+strings.Join(hosts, ", ")+" now points at "+dst.Name)
		return
	}
	s.mig.step(p.ID, "Update DNS for "+strings.Join(hosts, ", ")+" to point at "+strings.Join(ips, ", ")+" ("+dst.Name+")")
}

// changedPorts returns the mappings with their host ports replaced as asked.
func changedPorts(ports []string, changes map[string]string) ([]string, error) {
	for old, to := range changes {
		if n, err := strconv.Atoi(to); err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("port %q for %s should be a number from 1 to 65535", to, old)
		}
	}
	out := make([]string, len(ports))
	for i, m := range ports {
		base, proto, hasProto := strings.Cut(m, "/")
		parts := strings.Split(base, ":")
		if len(parts) >= 2 {
			host := len(parts) - 2 // host:container or ip:host:container
			if to, ok := changes[parts[host]]; ok {
				parts[host] = to
			}
		}
		out[i] = strings.Join(parts, ":")
		if hasProto {
			out[i] += "/" + proto
		}
	}
	return out, nil
}

// applyPortChanges moves a worker to its new host ports, along with the settings keyed by them.
// It builds new values, so a copy of the runtime taken earlier keeps the old ones.
func applyPortChanges(rt *store.Runtime, changes map[string]string) {
	if len(changes) == 0 {
		return
	}
	rt.Ports, _ = changedPorts(rt.Ports, changes)
	if to, ok := changes[rt.WebPort]; ok {
		rt.WebPort = to
	}
	names := map[string]string{}
	for host, name := range rt.PortNames {
		if to, ok := changes[host]; ok {
			host = to
		}
		names[host] = name
	}
	if len(names) > 0 {
		rt.PortNames = names
	}
}

// hostPortKeys lists the host ports of the mappings as "port/protocol".
func hostPortKeys(ports []string) []string {
	var out []string
	for _, m := range ports {
		base, proto, ok := strings.Cut(m, "/")
		if !ok {
			proto = "tcp"
		}
		if parts := strings.Split(base, ":"); len(parts) >= 2 {
			out = append(out, parts[len(parts)-2]+"/"+proto)
		}
	}
	return out
}

// portProblem says why the worker's ports can't be published on dst: a container there holds
// one, or another move on its way there will. Other processes are only seen by the agent, during
// the deployment. The caller holds s.mig.mu.
func (s *Server) portProblem(p *store.Project, dst *store.Device, ports []string) error {
	bad := agent.ContainerPortConflicts(api.DeploySpec{Service: serviceOf(p), Ports: ports}, dst.Containers)
	if len(bad) > 0 {
		return fmt.Errorf("port conflict on %s: %s", dst.Name, bad[0])
	}
	want := hostPortKeys(ports)
	for id, v := range s.mig.byProject {
		if id == p.ID || v.Status != migRunning || v.ToID != dst.ID {
			continue
		}
		for _, port := range v.Ports {
			if slices.Contains(want, port) {
				return fmt.Errorf("port conflict on %s: port %s is taken by another worker that is moving there", dst.Name, port)
			}
		}
	}
	return nil
}
