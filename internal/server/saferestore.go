package server

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

// A safe restore first backs up the worker as it is now, and only restores once that copy is
// complete. The copy is what Undo restores. The server drives both steps, so closing the page
// doesn't interrupt them.

const (
	settingRestoreRun = "restore_run:" // + device ID | container name
	sourceSafety      = "before-restore"
)

const (
	restoreCopying   = "copying"
	restoreRestoring = "restoring"
	restoreDone      = "done"
	restoreFailed    = "failed"
)

type restoreRun struct {
	DeviceID      string `json:"device_id"`
	ContainerName string `json:"container_name"`
	// BackupID is what is being restored; SafetyID is the copy taken first.
	BackupID string `json:"backup_id"`
	SafetyID string `json:"safety_id"`
	// Undo marks a run that puts back an earlier run's safety copy.
	Undo   bool   `json:"undo,omitempty"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	// BackupTaken is when the data being restored was backed up.
	BackupTaken time.Time `json:"backup_taken"`
	StartedAt   time.Time `json:"started_at"`
	UpdatedAt   time.Time `json:"updated_at"`

	CopyCommand    string `json:"copy_command"`
	RestoreCommand string `json:"restore_command,omitempty"`
}

func (r *restoreRun) active() bool { return r.Status == restoreCopying || r.Status == restoreRestoring }

func restoreKey(deviceID, container string) string {
	return settingRestoreRun + deviceID + "|" + container
}

// restoreMu serialises changes to restore runs, so two results can't both start the restore.
type restoreRuns struct{ mu sync.Mutex }

func containerNamed(d *store.Device, name string) *api.Container {
	for i := range d.Containers {
		if d.Containers[i].Name == name {
			return &d.Containers[i]
		}
	}
	return nil
}

// startSafeRestore queues the safety copy; settleRestore continues when it has finished.
func (s *Server) startSafeRestore(ctx context.Context, d *store.Device, b *store.Backup) (*restoreRun, error) {
	s.restores.mu.Lock()
	defer s.restores.mu.Unlock()
	var run restoreRun
	if s.getJSON(ctx, restoreKey(d.ID, b.ContainerName), &run) && s.settleRestore(ctx, &run) && run.active() {
		return nil, fmt.Errorf("%s is already being restored", b.ContainerName)
	}
	c := containerNamed(d, b.ContainerName)
	copyOf, err := s.createBackup(ctx, d, c, sourceSafety)
	if err != nil {
		return nil, fmt.Errorf("nothing was changed, because a copy of the current data could not be made first: %w", err)
	}
	now := time.Now().UTC()
	run = restoreRun{DeviceID: d.ID, ContainerName: b.ContainerName, BackupID: b.ID, SafetyID: copyOf.ID, Undo: b.Source == sourceSafety,
		Status: restoreCopying, BackupTaken: b.CreatedAt, StartedAt: now, UpdatedAt: now, CopyCommand: copyOf.CommandID}
	s.setJSON(ctx, restoreKey(d.ID, b.ContainerName), run)
	return &run, nil
}

// settleRestore moves a run forward from the state of its commands. It returns true so it can be
// chained after a load. Callers hold restores.mu.
func (s *Server) settleRestore(ctx context.Context, run *restoreRun) bool {
	before := *run
	fail := func(msg string) { run.Status, run.Error = restoreFailed, msg }
	if run.Status == restoreCopying {
		b, berr := s.store.GetBackup(ctx, run.SafetyID)
		c, cerr := s.store.GetCommand(ctx, run.CopyCommand)
		switch {
		case berr != nil:
			fail("The copy of the current data was deleted before the restore started. Nothing was changed.")
		case b.Status == store.BackupFailed:
			fail("The copy of the current data failed, so nothing was changed: " + b.Error)
		case cerr == nil && c.Status == api.CommandFailed:
			fail("The copy of the current data failed, so nothing was changed: " + c.Error)
		case b.Status == store.BackupComplete && (cerr != nil || c.Status == api.CommandSucceeded):
			s.beginRestore(ctx, run, fail)
		}
	}
	if run.Status == restoreRestoring {
		c, err := s.store.GetCommand(ctx, run.RestoreCommand)
		switch {
		case err != nil:
			fail("The restore's record is gone, so its result is unknown. Check the worker.")
		case c.Status == api.CommandFailed:
			fail("The restore stopped partway: " + c.Error + ". Undo puts the earlier data back.")
		case c.Status == api.CommandSucceeded:
			run.Status = restoreDone
			s.pruneSafetyCopies(ctx, run)
		}
	}
	if *run != before {
		run.UpdatedAt = time.Now().UTC()
		s.setJSON(ctx, restoreKey(run.DeviceID, run.ContainerName), run)
	}
	return true
}

func (s *Server) beginRestore(ctx context.Context, run *restoreRun, fail func(string)) {
	d, err := s.store.GetDevice(ctx, run.DeviceID)
	if err != nil {
		fail("The device was removed. Nothing was changed.")
		return
	}
	if b, err := s.store.GetBackup(ctx, run.BackupID); err != nil || b.Status != store.BackupComplete {
		fail("The backup was deleted before the restore started. Nothing was changed.")
		return
	}
	c := containerNamed(d, run.ContainerName)
	if c == nil {
		fail(run.ContainerName + " is no longer on the device. Nothing was changed.")
		return
	}
	cmd, err := s.store.CreateCommand(ctx, d.ID, api.ActionRestore, c.ID, map[string]string{"backup_id": run.BackupID})
	if err != nil {
		s.log.Error("queue restore", "err", err)
		fail("The restore could not be started. Nothing was changed.")
		return
	}
	run.Status, run.RestoreCommand = restoreRestoring, cmd.ID
	verb := "Restoring"
	if run.Undo {
		verb = "Undoing a restore of"
	}
	s.event(ctx, d.ID, "warning", "backup.restore", fmt.Sprintf("%s %s from a backup taken %s", verb, run.ContainerName, run.BackupTaken.Format("2 Jan 15:04")))
}

// pruneSafetyCopies keeps only the copy the finished run made (what Undo needs), so repeated
// restores don't fill the backup disk.
func (s *Server) pruneSafetyCopies(ctx context.Context, run *restoreRun) {
	bs, err := s.store.ListBackups(ctx, run.DeviceID)
	if err != nil {
		return
	}
	for _, b := range bs {
		if b.Source == sourceSafety && b.ContainerName == run.ContainerName && b.ID != run.SafetyID && b.Status != store.BackupPending {
			if s.store.DeleteBackup(ctx, b.ID) == nil {
				s.removeBackupFiles(b.ID)
			}
		}
	}
}

// restoreCommandFinished continues the run that a finished backup or restore command belongs to.
func (s *Server) restoreCommandFinished(ctx context.Context, d *store.Device, c *api.Command) {
	s.restores.mu.Lock()
	defer s.restores.mu.Unlock()
	runs, err := s.store.ListSettingsWithPrefix(ctx, settingRestoreRun+d.ID+"|")
	if err != nil {
		return
	}
	for key := range runs {
		var run restoreRun
		if s.getJSON(ctx, key, &run) && run.active() && (run.CopyCommand == c.ID || run.RestoreCommand == c.ID) {
			s.settleRestore(ctx, &run)
		}
	}
}

// handleListRestores returns the latest restore of each worker: GET /api/restores.
func (s *Server) handleListRestores(w http.ResponseWriter, r *http.Request) {
	s.restores.mu.Lock()
	defer s.restores.mu.Unlock()
	runs, err := s.store.ListSettingsWithPrefix(r.Context(), settingRestoreRun)
	if err != nil {
		s.internal(w, err)
		return
	}
	type view struct {
		restoreRun
		CanUndo bool `json:"can_undo"`
	}
	out := []view{}
	for key := range runs {
		var run restoreRun
		if !s.getJSON(r.Context(), key, &run) {
			continue
		}
		s.settleRestore(r.Context(), &run)
		b, err := s.store.GetBackup(r.Context(), run.SafetyID)
		// Until the restore itself was queued nothing changed, so there is nothing to undo.
		out = append(out, view{run, err == nil && b.Status == store.BackupComplete && !run.active() && run.RestoreCommand != ""})
	}
	writeJSON(w, http.StatusOK, out)
}
