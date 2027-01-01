package server

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

// DeviceView is a device as the dashboard sees it, with derived status and health.
type DeviceView struct {
	*store.Device
	Status string `json:"status"` // online | offline
	Health string `json:"health"` // ok | warning | critical
	// Issues explains a non-ok health, Server Manager style.
	Issues []string `json:"issues"`
	// Proxy is the state of the per-device domain proxy: running | stopped | none | agent_too_old.
	Proxy string `json:"proxy"`
	// Link is how the agent reaches this server: https | http | unknown.
	Link string `json:"agent_link"`
	// ContainerIssues explains each failing container, with the numbers behind it and what to do.
	ContainerIssues []ContainerIssue `json:"container_issues"`
	// NetworkNotice is a change to the device's addresses or to the address it reaches the server
	// at, shown until someone acknowledges it.
	NetworkNotice *NetNotice `json:"network_notice,omitempty"`
	// Power is a shutdown or restart that was asked for and has not finished (the device has not come back).
	Power *powerPending `json:"power,omitempty"`
	// PowerImpact is set on the single-device endpoint: what taking the device down affects.
	PowerImpact *PowerImpact `json:"power_impact,omitempty"`
	// IdentifyingUntil is set while the device flashes its LEDs.
	IdentifyingUntil *time.Time `json:"identifying_until,omitempty"`
}

func (s *Server) view(d *store.Device) DeviceView {
	v := DeviceView{Device: d, Status: "online", Health: "ok", Issues: []string{}, ContainerIssues: []ContainerIssue{}, Proxy: proxyState(d), Link: s.agentLink(d.ID), IdentifyingUntil: s.flashing.get(d.ID)}
	v.Power = s.loadPower(context.Background(), d.ID)
	if d.Offline || time.Since(d.LastSeen) > s.offlineAfter() {
		v.Status = "offline"
		v.Health = "critical"
		v.Issues = append(v.Issues, "Agent is not responding")
		return v
	}
	raise := func(level, issue string) {
		v.Issues = append(v.Issues, issue)
		if level == "critical" || v.Health == "ok" {
			v.Health = level
		}
	}
	if n, ok := s.netNote(d.ID); ok {
		v.NetworkNotice = &n
		raise("warning", n.Message)
	}
	if st := s.staleFor(d.ID); len(st) > 0 {
		raise("warning", staleIssue(st))
	}
	if !d.Host.MonitorOnly && (d.Host.Docker == nil || d.Host.Docker.Error != "") {
		raise("warning", "Docker engine is unreachable")
	}
	check := func(name string, used, total uint64) {
		if total == 0 {
			return
		}
		pct := float64(used) / float64(total) * 100
		switch {
		case pct >= 97:
			raise("critical", fmt.Sprintf("%s usage is %.0f%%", name, pct))
		case pct >= 90:
			raise("warning", fmt.Sprintf("%s usage is %.0f%%", name, pct))
		}
	}
	check("Memory", d.Metrics.MemoryUsed, d.Metrics.MemoryTotal)
	check("Disk", d.Metrics.DiskUsed, d.Metrics.DiskTotal)

	// Sustained CPU load: the 5-minute load average per core, so a short spike doesn't count.
	if cpus := float64(d.Host.CPUs); cpus > 0 {
		per := d.Metrics.Load5 / cpus
		switch {
		case per >= 3:
			raise("critical", fmt.Sprintf("CPU is overloaded (load %.1f on %d cores)", d.Metrics.Load5, d.Host.CPUs))
		case per >= 1.5:
			raise("warning", fmt.Sprintf("CPU is heavily loaded (load %.1f on %d cores)", d.Metrics.Load5, d.Host.CPUs))
		}
	}
	warn, crit := s.tempThresholds(context.Background())
	// A blade on a 5 V-only supply can brown out under sustained load (it has about 15 W; PoE+ has 30 W).
	if p := d.Host.Power; p != nil && p.Source == api.PowerBasic && d.Host.CPUs > 0 && d.Metrics.Load5/float64(d.Host.CPUs) >= 1 {
		raise("warning", "Heavily loaded while powered by a 5 V-only supply (up to 15 W); PoE+ gives up to 30 W")
	}
	switch t := d.Metrics.TempC; {
	case t >= crit:
		raise("critical", fmt.Sprintf("Temperature is %.0f°C (critical at %.0f°C)", t, crit))
	case t >= warn:
		raise("warning", fmt.Sprintf("Temperature is %.0f°C (warning at %.0f°C)", t, warn))
	}

	crit2, warn2 := s.thermalIssues(d.ID)
	for _, m := range crit2 {
		raise("critical", m)
	}
	for _, m := range warn2 {
		raise("warning", m)
	}
	for _, w := range s.hardwareIssues(d.ID, d.Metrics) {
		raise("warning", w)
	}

	// Container failures that point at the device rather than the app: crash loops and kills
	// by the kernel's out-of-memory killer (exit code 137). A container the dashboard stopped on
	// purpose, or one someone acknowledged, is listed but does not raise the device's health.
	marked, unstable := s.markUnstable(d.ID, d.Containers)
	if len(unstable) > 0 {
		dc := *d
		dc.Containers = marked
		v.Device = &dc
	}
	oomed := s.oomKilled(d.ID, marked)
	isUnstable := map[string]bool{}
	for _, n := range unstable {
		isUnstable[n] = true
	}
	var projects []*store.Project
	var kinds = map[string]string{}
	var order []api.Container
	for _, c := range marked {
		kind := ""
		switch {
		case oomed[c.Name], c.State == "exited" && c.OOMKilled:
			kind = "oom"
		case isUnstable[c.Name]:
			kind = "loop"
		case c.State == "dead":
			kind = "dead"
		case c.State == "exited" && c.StopRequested:
			// docker stop / kill / compose down on the device: not a failure, whatever the exit code
		case c.State == "exited" && strings.Contains(c.Status, "(137)"):
			kind = "killed"
		}
		if kind == "" {
			s.dismissedFor(d.ID, c) // lets a recovered container's old dismissal lapse
			continue
		}
		if dm, ok := s.dismissedFor(d.ID, c); ok && dm.Reason == "manual" && kind == "killed" {
			continue // we stopped it ourselves
		}
		kinds[c.Name] = kind
		order = append(order, c)
	}
	if len(order) > 0 && s.store != nil {
		projects, _ = s.store.ListProjects(context.Background())
	}
	byKind := map[string][]string{}
	for _, c := range order {
		is := s.describeContainerIssue(context.Background(), d, c, kinds[c.Name], projects)
		if dm, ok := s.dismissedFor(d.ID, c); ok && dm.Reason == "ack" {
			is.Acked, is.AckedBy = true, dm.By
		} else if !(is.Kind == "killed" && c.ExitInspected) {
			// An exit 137 that Docker did not blame on memory and did not log a stop for is listed
			// with its explanation but is not a device warning.
			byKind[is.Kind] = append(byKind[is.Kind], c.Name)
		}
		v.ContainerIssues = append(v.ContainerIssues, is)
	}
	if n := byKind["loop"]; len(n) > 0 {
		raise("warning", "Containers restarting repeatedly: "+strings.Join(n, ", "))
	}
	if n := byKind["dead"]; len(n) > 0 {
		raise("warning", "Containers dead: "+strings.Join(n, ", "))
	}
	if n := byKind["oom"]; len(n) > 0 {
		raise("warning", "Containers killed for running out of memory: "+strings.Join(n, ", ")+". Raise the memory limit in the project settings, or free memory on the device")
	}
	if n := byKind["killed"]; len(n) > 0 {
		raise("warning", "Containers killed (exit 137, possibly out of memory): "+strings.Join(n, ", "))
	}
	return v
}

// --- agent API ---

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req api.RegisterRequest
	if !decode(w, r, &req) {
		return
	}
	key := "register|" + s.clientIP(r)
	if s.logins.locked(key) {
		writeError(w, http.StatusTooManyRequests, "too many failed attempts; try again in a minute")
		return
	}
	join, err := s.store.GetSetting(r.Context(), settingJoinToken)
	if err != nil {
		s.internal(w, err)
		return
	}
	enrolID := ""
	if join == "" || subtle.ConstantTimeCompare([]byte(req.JoinToken), []byte(join)) != 1 {
		// Not the shared join token: it may be a scoped enrolment token (expiring, limited, revocable).
		if enrolID = s.useEnrol(r, req.JoinToken); enrolID == "" {
			s.logins.fail(key)
			writeError(w, http.StatusUnauthorized, "invalid join token")
			return
		}
	}
	clampHost(&req.Host)
	name := clampText(req.Name, 100)
	if name == "" {
		name = req.Host.Hostname
	}
	if name == "" {
		name = "unnamed-device"
	}
	// An agent that lost its saved identity (reinstalled, state file wiped, token rejected) must not
	// leave an offline twin behind: take over the matching offline device instead.
	// Taking over an existing device's identity is a power of the shared join token only: a scoped
	// enrolment token (made to be left on a card or a disk) can only add new devices.
	var d *store.Device
	var token string
	if enrolID == "" {
		d, token, err = s.store.ReenrollDevice(r.Context(), name, req.Host)
	}
	if err == nil && d != nil {
		s.event(r.Context(), d.ID, "info", "device.reenrolled", fmt.Sprintf("%s re-registered and kept its existing record", d.Name))
	} else if err == nil {
		d, token, err = s.store.CreateDevice(r.Context(), name, clampLabels(req.Labels), req.Host)
		if err == nil {
			s.event(r.Context(), d.ID, "info", "device.registered", fmt.Sprintf("%s was added", d.Name))
		}
	}
	if err != nil {
		if enrolID != "" {
			s.releaseEnrol(r, enrolID)
		}
		s.internal(w, err)
		return
	}
	if enrolID != "" {
		s.noteEnrolDevice(r, enrolID, d.Name)
		s.event(r.Context(), d.ID, "info", "enrol.used", d.Name+" registered with an enrolment token")
	}
	s.applyDeviceSetup(r.Context(), d, req.Setup)
	writeJSON(w, http.StatusCreated, api.RegisterResponse{DeviceID: d.ID, AgentToken: token, ServerKey: s.serverKey()})
}

func (s *Server) handleHeartbeat(w http.ResponseWriter, r *http.Request) {
	d := deviceFrom(r)
	var req api.HeartbeatRequest
	if !decode(w, r, &req) {
		return
	}
	s.noteAgentLink(d.ID, r)
	ctx := r.Context()
	clampHost(&req.Host)
	if err := s.store.UpdateDeviceState(ctx, d.ID, req.Host, req.Metrics, req.Containers); err != nil {
		s.internal(w, err)
		return
	}
	if d.Offline {
		s.event(ctx, d.ID, "info", "device.online", d.Name+" is back online")
	}
	s.powerReturned(ctx, d, req.Metrics)
	s.diffContainers(r, d, req.Containers)
	s.noteNetworkChanges(ctx, d, req.Host)

	s.recordHistory(ctx, d.ID, s.metrics.add(d.ID, req.Metrics))
	s.ingestStats(ctx, d, req.Containers, req.Stats)
	s.noteStale(ctx, d.Name, d.ID, req.StaleServers)
	s.ingestThermal(ctx, d.ID, req.Thermal)

	// A server in standby has handed over: it gives out no work, only the new address.
	if to := s.standby(); to != "" {
		writeJSON(w, http.StatusOK, api.HeartbeatResponse{
			IntervalSeconds: int(s.cfg.HeartbeatInterval / time.Second),
			ServerKey:       s.serverKey(), ServerURLs: s.agentURLs(ctx), MoveTo: to,
		})
		return
	}
	cmds, err := s.store.DispatchCommands(ctx, d.ID)
	if err != nil {
		s.internal(w, err)
		return
	}
	withCredentials(cmds, s.githubToken(ctx))
	// A one-use enrolment token for a rebuilt machine is added only here, in the response to the device that will
	// write the image, so it is never kept in the command history that dashboard users can read.
	for i := range cmds {
		if cmds[i].Action == api.ActionImageFlash && cmds[i].Args["enrol"] == "1" {
			cmds[i].Args["join_token"] = s.takePlain(r, cmds[i].ID)
		}
	}
	s.signCommands(cmds)
	cancel, _ := s.store.RecentlyCancelled(ctx, d.ID, time.Now().Add(-15*time.Minute))
	writeJSON(w, http.StatusOK, api.HeartbeatResponse{
		Cancel:          cancel,
		Commands:        cmds,
		IntervalSeconds: int(s.cfg.HeartbeatInterval / time.Second),
		ServerKey:       s.serverKey(),
		ServerURLs:      s.agentURLs(ctx),
		Thermal:         s.policyForAgent(ctx, d.ID),
	})
}

// diffContainers turns container state changes into activity events.
func (s *Server) diffContainers(r *http.Request, d *store.Device, now []api.Container) {
	// The first snapshot after registration is not a change.
	if len(d.Containers) == 0 {
		return
	}
	before := make(map[string]api.Container, len(d.Containers))
	for _, c := range d.Containers {
		before[c.ID] = c
	}
	for _, c := range now {
		old, ok := before[c.ID]
		delete(before, c.ID)
		switch {
		case !ok:
			s.event(r.Context(), d.ID, "info", "container.created", fmt.Sprintf("Container %s created (%s)", c.Name, c.Image))
		case old.State != c.State:
			level := "info"
			if c.State == "exited" || c.State == "dead" {
				level = "warning"
			}
			s.event(r.Context(), d.ID, level, "container.state", fmt.Sprintf("Container %s is now %s", c.Name, c.State))
		}
	}
	for _, c := range before {
		s.event(r.Context(), d.ID, "info", "container.removed", fmt.Sprintf("Container %s removed", c.Name))
	}
}

func (s *Server) handleCommandResult(w http.ResponseWriter, r *http.Request) {
	d := deviceFrom(r)
	var res api.CommandResult
	if !decode(w, r, &res) {
		return
	}
	if err := s.store.TouchDispatched(r.Context(), d.ID); err != nil {
		s.log.Error("touch commands", "err", err)
	}
	c, err := s.store.CompleteCommand(r.Context(), d.ID, r.PathValue("id"), res)
	if errors.Is(err, store.ErrCancelled) {
		w.WriteHeader(http.StatusNoContent) // the user already gave up on it
		return
	} else if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such command")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	switch c.Action {
	case api.ActionLogs:
	case api.ActionDeploy:
		s.finishDeployment(r.Context(), d, c, res)
	case api.ActionBackup:
		if !res.OK {
			s.backupCommandFailed(r, c, res)
			s.event(r.Context(), d.ID, "error", "backup.failed", fmt.Sprintf("Backup of %s failed: %s", containerName(d, c.Target), res.Error))
		}
		s.restoreCommandFinished(r.Context(), d, c)
	case api.ActionAgentUpdate:
		if res.OK {
			s.event(r.Context(), d.ID, "info", "agent.update", fmt.Sprintf("Agent on %s: %s", d.Name, res.Output))
		} else {
			s.event(r.Context(), d.ID, "error", "agent.update", fmt.Sprintf("Agent update on %s failed: %s", d.Name, res.Error))
		}
	case api.ActionProxySync:
		if res.OK {
			s.event(r.Context(), d.ID, "info", "proxy.sync", "Domain proxy on "+d.Name+" updated")
		} else {
			s.event(r.Context(), d.ID, "error", "proxy.sync", fmt.Sprintf("Domain proxy on %s failed: %s", d.Name, res.Error))
		}
	case api.ActionMeshSync:
		s.finishMesh(r.Context(), d, c, res)
	case api.ActionTunnelSync:
		if res.OK {
			s.event(r.Context(), d.ID, "info", "tunnel.sync", "Cloudflare Tunnel on "+d.Name+" updated")
		} else {
			s.event(r.Context(), d.ID, "error", "tunnel.sync", fmt.Sprintf("Cloudflare Tunnel on %s failed: %s", d.Name, res.Error))
		}
	case api.ActionStackStart, api.ActionStackStop, api.ActionStackDown:
		verb := strings.TrimPrefix(c.Action, "stack.")
		if res.OK {
			s.event(r.Context(), d.ID, "info", c.Action, fmt.Sprintf("Stack %s: %s succeeded", c.Target, verb))
		} else {
			s.event(r.Context(), d.ID, "error", c.Action, fmt.Sprintf("Stack %s: %s failed: %s", c.Target, verb, res.Error))
		}
	case api.ActionDiskList:
		// A refresh is not worth an activity entry unless it fails.
		if !res.OK {
			s.event(r.Context(), d.ID, "error", "disk.list", fmt.Sprintf("Listing disks on %s failed: %s", d.Name, res.Error))
		}
	case api.ActionDiskFormat, api.ActionDiskPartition, api.ActionDiskMount, api.ActionDiskUnmount, api.ActionShareMount:
		// The audit trail records the outcome next to the request, with who asked.
		state, level := "succeeded", "info"
		if !res.OK {
			state, level = "failed ("+res.Error+")", "error"
		}
		s.event(r.Context(), d.ID, level, c.Action, diskSummary(c.Args["by"], c.Action, c.Args, d.Name, state))
	case api.ActionDockerPrune:
		s.dockerPruneResult(r.Context(), d, c, res)
	case api.ActionDockerReport:
		if !res.OK {
			s.event(r.Context(), d.ID, "error", "docker.report", fmt.Sprintf("Reading Docker storage on %s failed: %s", d.Name, res.Error))
		}
	case api.ActionImageFlash:
		state, level := "succeeded", "info"
		if !res.OK {
			state, level = "failed ("+res.Error+")", "error"
		}
		s.event(r.Context(), d.ID, level, c.Action, imageSummary(c.Args["by"], c.Args, d.Name, state))
	case api.ActionBootSet:
		state, level := "succeeded", "info"
		if !res.OK {
			state, level = "failed ("+res.Error+")", "error"
		}
		s.event(r.Context(), d.ID, level, c.Action, fmt.Sprintf("%s: set boot order to %s %s on %s", c.Args["by"], c.Args["order"], state, d.Name))
	case api.ActionDevicePower:
		s.powerResult(r.Context(), d, c, res)
	case api.ActionBladeInstall:
		state, level := "succeeded", "info"
		if !res.OK {
			state, level = "failed ("+res.Error+")", "error"
		}
		s.event(r.Context(), d.ID, level, c.Action, fmt.Sprintf("%s: installing the Compute Blade agent on %s %s", c.Args["by"], d.Name, state))
	case api.ActionLEDList, api.ActionLEDIdentify, api.ActionLEDConfig, api.ActionSSHStatus, api.ActionSSHCheck, api.ActionSSHConfig, api.ActionSSHConfirm, api.ActionSSHKey:
		// The Hardware tab shows the outcome (and the reason, when a device cannot do it) where it was
		// asked; the API handlers audit the changes that happened. Not an alert on top of that.
	case api.ActionRemove:
		if !res.OK {
			s.event(r.Context(), d.ID, "error", "container.remove", fmt.Sprintf("Removing %s failed: %s", c.Target, res.Error))
		}
	case api.ActionRestore:
		lvl, msg := "info", "restored from backup"
		if !res.OK {
			lvl, msg = "error", "restore failed: "+res.Error
		}
		s.event(r.Context(), d.ID, lvl, "backup.restore", fmt.Sprintf("%s %s", containerName(d, c.Target), msg))
		s.restoreCommandFinished(r.Context(), d, c)
	default:
		verb := strings.TrimPrefix(c.Action, "container.")
		if res.OK {
			s.event(r.Context(), d.ID, "info", "command."+verb, fmt.Sprintf("%s %s succeeded", verb, containerName(d, c.Target)))
		} else {
			s.event(r.Context(), d.ID, "error", "command."+verb, fmt.Sprintf("%s %s failed: %s", verb, containerName(d, c.Target), res.Error))
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func containerName(d *store.Device, id string) string {
	for _, c := range d.Containers {
		if c.ID == id {
			return c.Name
		}
	}
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// --- admin API ---

type overview struct {
	Devices struct {
		Total    int `json:"total"`
		Online   int `json:"online"`
		Offline  int `json:"offline"`
		Warning  int `json:"warning"`
		Critical int `json:"critical"`
	} `json:"devices"`
	Containers struct {
		Total   int `json:"total"`
		Running int `json:"running"`
		Stopped int `json:"stopped"`
	} `json:"containers"`
	Cloudflare   cfSummary     `json:"cloudflare"`
	RecentEvents []store.Event `json:"recent_events"`
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	devices, err := s.store.ListDevices(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	var o overview
	for _, d := range devices {
		v := s.view(d)
		o.Devices.Total++
		if v.Status == "online" {
			o.Devices.Online++
		} else {
			o.Devices.Offline++
		}
		switch v.Health {
		case "warning":
			o.Devices.Warning++
		case "critical":
			o.Devices.Critical++
		}
		for _, c := range d.Containers {
			o.Containers.Total++
			if c.State == "running" {
				o.Containers.Running++
			} else {
				o.Containers.Stopped++
			}
		}
	}
	o.Cloudflare = s.cfOverview(r.Context())
	if o.RecentEvents, err = s.store.ListEvents(r.Context(), "", 30); err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.store.ListDevices(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	out := make([]DeviceView, 0, len(devices))
	for _, d := range devices {
		if keySeesDevice(r, d.ID) {
			out = append(out, s.view(d))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) lookupDevice(w http.ResponseWriter, r *http.Request) (*store.Device, bool) {
	d, err := s.store.GetDevice(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such device")
		return nil, false
	} else if err != nil {
		s.internal(w, err)
		return nil, false
	}
	return d, true
}

func (s *Server) handleGetDevice(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.lookupDevice(w, r); ok {
		v := s.view(d)
		imp := s.powerImpact(r.Context(), d)
		v.PowerImpact = &imp
		writeJSON(w, http.StatusOK, v)
	}
}

func (s *Server) handleUpdateDevice(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookupDevice(w, r)
	if !ok {
		return
	}
	var req struct {
		Name   *string   `json:"name"`
		Labels *[]string `json:"labels"`
		// Maintenance blocks new workers, previews and adoptions on the device.
		Maintenance *bool `json:"maintenance"`
		// MaintenanceNote says why; MaintenanceHours ends maintenance by itself (0 = never).
		MaintenanceNote  *string `json:"maintenance_note"`
		MaintenanceHours *int    `json:"maintenance_hours"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Name != nil {
		name := clampText(*req.Name, 100)
		if name == "" {
			writeError(w, http.StatusBadRequest, "name cannot be empty")
			return
		}
		d.Name = name
	}
	if req.Labels != nil {
		d.Labels = clampLabels(*req.Labels)
	}
	if err := s.store.UpdateDeviceMeta(r.Context(), d.ID, d.Name, d.Labels); err != nil {
		s.internal(w, err)
		return
	}
	if req.Maintenance != nil || req.MaintenanceNote != nil || req.MaintenanceHours != nil {
		on, note := d.Maintenance, d.MaintenanceNote
		if req.Maintenance != nil {
			on = *req.Maintenance
		}
		if req.MaintenanceNote != nil {
			note = strings.TrimSpace(*req.MaintenanceNote)
			if len(note) > 300 {
				note = note[:300]
			}
		}
		var until time.Time
		if req.MaintenanceHours != nil {
			if *req.MaintenanceHours < 0 || *req.MaintenanceHours > 24*90 {
				writeError(w, http.StatusBadRequest, "maintenance can end automatically after 1 hour to 90 days")
				return
			}
			if *req.MaintenanceHours > 0 {
				until = time.Now().Add(time.Duration(*req.MaintenanceHours) * time.Hour)
			}
		} else if d.MaintenanceUntil != nil {
			until = *d.MaintenanceUntil
		}
		if err := s.store.SetDeviceMaintenance(r.Context(), d.ID, on, note, until); err != nil {
			s.internal(w, err)
			return
		}
		if on != d.Maintenance {
			if on {
				s.event(r.Context(), d.ID, "warning", "device.maintenance", d.Name+" entered maintenance mode: no new workers will be scheduled on it")
			} else {
				s.event(r.Context(), d.ID, "info", "device.maintenance", d.Name+" left maintenance mode")
			}
		}
		if fresh, err := s.store.GetDevice(r.Context(), d.ID); err == nil {
			d = fresh
		}
	}
	writeJSON(w, http.StatusOK, s.view(d))
}

// errMaintenance is why a device refuses new work.
// errMonitorOnly is why nothing can be placed on a monitor-only device.
func errMonitorOnly(d *store.Device) error {
	return errors.New(d.Name + " is a monitor-only device: it is watched for health but never deployed to, so choose another device")
}

func errMaintenance(d *store.Device) error {
	return errors.New(d.Name + " is in maintenance mode: choose another device, or take it out of maintenance mode first")
}

func (s *Server) handleDeleteDevice(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookupDevice(w, r)
	if !ok {
		return
	}
	s.forgetMesh(r.Context(), d.ID)
	if err := s.store.DeleteDevice(r.Context(), d.ID); err != nil {
		s.internal(w, err)
		return
	}
	s.event(r.Context(), "", "warning", "device.removed", d.Name+" was removed")
	w.WriteHeader(http.StatusNoContent)
}

var allowedActions = map[string]bool{
	api.ActionStart:   true,
	api.ActionStop:    true,
	api.ActionRestart: true,
	api.ActionUpdate:  true,
	api.ActionLogs:    true,
	api.ActionRemove:  true,
}

func (s *Server) handleCreateCommand(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookupDevice(w, r)
	if !ok {
		return
	}
	var req struct {
		Action string            `json:"action"`
		Target string            `json:"target"`
		Args   map[string]string `json:"args"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !allowedActions[req.Action] {
		writeError(w, http.StatusBadRequest, "unsupported action")
		return
	}
	known := false
	for _, c := range d.Containers {
		if c.ID == req.Target {
			known = true
			break
		}
	}
	if !known {
		writeError(w, http.StatusBadRequest, "container is not known on this device")
		return
	}
	if c := findContainerByID(d, req.Target); c != nil && req.Action == api.ActionLogs && !mayUseHostAccess(r) && ownContainer(c.Name, c.Volumes) {
		writeError(w, http.StatusForbidden, errOwnContainer)
		return
	}
	if req.Action == api.ActionUpdate {
		if !hasCap(d, api.CapLimits) {
			writeError(w, http.StatusConflict, "this device's agent is too old to change restart limits; update it from the Updates page first")
			return
		}
		if !restarts[req.Args["restart"]] {
			writeError(w, http.StatusBadRequest, "unknown restart policy")
			return
		}
		for _, k := range []string{"retries", "memory_mb"} {
			if v := req.Args[k]; v != "" {
				if n, err := strconv.Atoi(v); err != nil || n < 0 || n > 4<<20 {
					writeError(w, http.StatusBadRequest, k+" should be a non-negative number")
					return
				}
			}
		}
		req.Args = map[string]string{"restart": req.Args["restart"], "retries": req.Args["retries"], "memory_mb": req.Args["memory_mb"], "stop": req.Args["stop"]}
	}
	if c := findContainerByID(d, req.Target); c != nil && (req.Action == api.ActionStop || req.Action == api.ActionRemove || (req.Action == api.ActionUpdate && req.Args["stop"] == "1")) {
		s.markStopped(r.Context(), d.ID, *c)
	}
	if req.Action == api.ActionRemove {
		// The agent removes by name. Orchestrator's own containers and containers of projects that
		// still exist are never removed from here; deleting the project is the way to do that.
		name := containerName(d, req.Target)
		projects, err := s.store.ListProjects(r.Context())
		if err != nil {
			s.internal(w, err)
			return
		}
		for _, c := range d.Containers {
			if c.ID != req.Target {
				continue
			}
			if strings.HasPrefix(c.Name, "orchestrator") {
				writeError(w, http.StatusBadRequest, "this is one of Orchestrator's own containers and can't be removed from here")
				return
			}
			for _, p := range projects {
				if p.ID == c.Labels["orchestrator.project"] || (p.DeviceID == d.ID && p.Runtime.Adopted && serviceOf(p) == c.Name) {
					writeError(w, http.StatusBadRequest, "this container belongs to project "+p.Name+"; delete the project (and tick \"remove the container\") instead")
					return
				}
			}
		}
		if !hasCap(d, api.CapPreview) {
			writeError(w, http.StatusConflict, "this device's agent is too old to remove containers; update it from the Updates page first")
			return
		}
		req.Target = name
	}
	c, err := s.store.CreateCommand(r.Context(), d.ID, req.Action, req.Target, req.Args)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, c)
}

func (s *Server) handleGetCommand(w http.ResponseWriter, r *http.Request) {
	c, err := s.store.GetCommand(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such command")
		return
	} else if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, scrubCommand(c))
}

type fleetContainer struct {
	api.Container
	DeviceID        string   `json:"device_id"`
	DeviceName      string   `json:"device_name"`
	DeviceStatus    string   `json:"device_status"`
	DeviceAddresses []string `json:"device_addresses"`
	// ProjectID/ProjectName are set for containers deployed by Orchestrator.
	ProjectID   string `json:"project_id,omitempty"`
	ProjectName string `json:"project_name,omitempty"`
	// OldCopyOf names the project a container was deployed for, when that project now runs elsewhere.
	OldCopyOf string `json:"old_copy_of,omitempty"`
}

func (s *Server) handleListContainers(w http.ResponseWriter, r *http.Request) {
	devices, err := s.store.ListDevices(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	projects, err := s.store.ListProjects(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	names := map[string]string{}
	adopted := map[string]*store.Project{} // device|container name -> project, until the first redeploy labels the container
	stacks := map[string]*store.Project{}  // device|compose project name -> project
	for _, p := range projects {
		names[p.ID] = p.Name
		if p.Source.Type == store.SourceCompose {
			stacks[p.DeviceID+"|"+serviceOf(p)] = p
		}
		if p.Runtime.Adopted {
			adopted[p.DeviceID+"|"+serviceOf(p)] = p
		}
	}
	// Where each project has copies now: its device, its replicas, and while a move runs, both ends.
	home := map[string][]string{}
	for _, p := range projects {
		home[p.ID] = append([]string{p.DeviceID}, s.clusterPolicy(r.Context(), p.ID).Replicas...)
		if v := s.migrationView(p.ID); v != nil && v.Status == migRunning {
			home[p.ID] = append(home[p.ID], v.FromID, v.ToID)
		}
	}
	out := []fleetContainer{}
	for _, d := range devices {
		status := s.view(d).Status
		addrs := d.Host.Addresses
		if addrs == nil {
			addrs = []string{}
		}
		marked, _ := s.markUnstable(d.ID, d.Containers)
		for _, c := range marked {
			fc := fleetContainer{Container: c, DeviceID: d.ID, DeviceName: d.Name, DeviceStatus: status, DeviceAddresses: addrs}
			if id := c.Labels["orchestrator.project"]; names[id] != "" {
				if slices.Contains(home[id], d.ID) {
					fc.ProjectID, fc.ProjectName = id, names[id]
				} else {
					fc.OldCopyOf = names[id]
				}
			} else if p := stacks[d.ID+"|"+c.ComposeProject]; p != nil && c.ComposeProject != "" {
				fc.ProjectID, fc.ProjectName = p.ID, p.Name
			} else if p := adopted[d.ID+"|"+c.Name]; p != nil && c.Labels["orchestrator.project"] == "" {
				fc.ProjectID, fc.ProjectName = p.ID, p.Name
			}
			if keySeesContainer(r, &fc) {
				out = append(out, fc)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events, err := s.store.ListEvents(r.Context(), r.URL.Query().Get("device"), limit)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	join, err := s.store.GetSetting(r.Context(), settingJoinToken)
	if err != nil {
		s.internal(w, err)
		return
	}
	secret, err := s.store.GetSetting(r.Context(), settingWebhookSecret)
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"join_token":                 join,
		"heartbeat_interval_seconds": int(s.cfg.HeartbeatInterval / time.Second),
		"version":                    s.cfg.Version,
		"base_domain":                s.baseDomain(r.Context()),
		"agent_urls":                 s.manualAgentURLs(r.Context()),
		"agent_urls_auto":            s.autoAgentURLs(r.Context()),
		"backup_password_set":        s.backupPassword(r.Context()) != "",
		"backup_plain_key":           s.backupPlainKey(r.Context()),
		"cloudflare":                 s.cloudflareStatus(r.Context()),
		"ssl_mode":                   s.sslMode(r.Context()),
		"security":                   s.securityView(r.Context()),
		"temperature":                s.tempView(r.Context()),
		"docker_gc":                  s.dockerGCView(r.Context()),
		"sso":                        s.ssoView(r.Context()),
		"https":                      s.httpsView(r.Context()),
		"github": map[string]any{
			"connected":      s.githubToken(r.Context()) != "",
			"webhook_path":   "/api/github/webhook",
			"webhook_secret": secret,
		},
	})
}

// handleSetGitHub stores (or, with an empty token, removes) the GitHub access token.
func (s *Server) handleSetGitHub(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if !decode(w, r, &req) {
		return
	}
	tok := strings.TrimSpace(req.Token)
	if err := s.store.SetSetting(r.Context(), settingGitHubToken, tok); err != nil {
		s.internal(w, err)
		return
	}
	if tok != "" {
		var me struct {
			Login string `json:"login"`
		}
		if err := s.githubGet(r.Context(), "/user", &me); err != nil {
			s.store.SetSetting(r.Context(), settingGitHubToken, "")
			writeError(w, http.StatusBadRequest, "GitHub rejected the token: "+err.Error())
			return
		}
		s.event(r.Context(), "", "info", "settings.github", "GitHub connected as "+me.Login)
		writeJSON(w, http.StatusOK, map[string]any{"connected": true, "login": me.Login})
		return
	}
	s.event(r.Context(), "", "info", "settings.github", "GitHub disconnected")
	writeJSON(w, http.StatusOK, map[string]any{"connected": false})
}

func (s *Server) handleRotateJoinToken(w http.ResponseWriter, r *http.Request) {
	tok := store.NewToken()
	if err := s.store.SetSetting(r.Context(), settingJoinToken, tok); err != nil {
		s.internal(w, err)
		return
	}
	s.event(r.Context(), "", "info", "settings.join_token", "Join token was rotated")
	writeJSON(w, http.StatusOK, map[string]string{"join_token": tok})
}

// clampText trims s, drops control characters and cuts it to at most n runes. Names that come from
// a device or a dashboard form are shown on every page and end up in events, so they stay short.
func clampText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n]))
	}
	return s
}

// clampHost bounds what a registering or heartbeating agent can make the server store and serve.
func clampHost(h *api.HostInfo) {
	h.Hostname, h.OS, h.Platform, h.Arch = clampText(h.Hostname, 253), clampText(h.OS, 40), clampText(h.Platform, 120), clampText(h.Arch, 40)
	h.Kernel, h.Model, h.AgentVersion = clampText(h.Kernel, 120), clampText(h.Model, 120), clampText(h.AgentVersion, 60)
	if len(h.Addresses) > 64 {
		h.Addresses = h.Addresses[:64]
	}
	for i, a := range h.Addresses {
		h.Addresses[i] = clampText(a, 64)
	}
	if len(h.Capabilities) > 256 {
		h.Capabilities = h.Capabilities[:256]
	}
}

// clampLabels keeps a device's labels few and short.
func clampLabels(in []string) []string {
	out := cleanLabels(in)
	if len(out) > 20 {
		out = out[:20]
	}
	for i, l := range out {
		out[i] = clampText(l, 40)
	}
	return out
}

func cleanLabels(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, l := range in {
		l = strings.TrimSpace(l)
		if l == "" || seen[l] {
			continue
		}
		seen[l] = true
		out = append(out, l)
	}
	return out
}

func findContainerByID(d *store.Device, id string) *api.Container {
	for i := range d.Containers {
		if d.Containers[i].ID == id {
			return &d.Containers[i]
		}
	}
	return nil
}
