package server

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

type restoreView struct {
	restoreRun
	CanUndo bool `json:"can_undo"`
}

func TestSafeRestore(t *testing.T) {
	h := newHarness(t)
	h.srv.cfg.BackupDir = t.TempDir()
	reg := h.register("pi-4")
	beat := func() []api.Command {
		var hb api.HeartbeatResponse
		h.do("POST", "/api/agent/heartbeat", reg.AgentToken, api.HeartbeatRequest{
			Host:       api.HostInfo{Capabilities: []string{api.CapBackup}},
			Containers: []api.Container{{ID: "abc123", Name: "web", State: "running"}},
		}, &hb)
		return hb.Commands
	}
	finish := func(c api.Command, errMsg string) {
		t.Helper()
		if c.Action == api.ActionBackup && errMsg == "" {
			req, _ := http.NewRequest("POST", h.ts.URL+"/api/agent/backups/"+c.Args["backup_id"], bytes.NewReader([]byte("data")))
			req.Header.Set("Authorization", "Bearer "+reg.AgentToken)
			if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusNoContent {
				t.Fatalf("upload: %v %v", resp, err)
			}
		}
		h.do("POST", "/api/agent/commands/"+c.ID+"/result", reg.AgentToken, api.CommandResult{OK: errMsg == "", Error: errMsg}, nil)
	}
	next := func(action string) api.Command {
		t.Helper()
		cmds := beat()
		if len(cmds) != 1 || cmds[0].Action != action {
			t.Fatalf("want one %s, got %+v", action, cmds)
		}
		return cmds[0]
	}
	latest := func() restoreView {
		t.Helper()
		var out []restoreView
		h.do("GET", "/api/restores", adminToken, nil, &out)
		if len(out) != 1 {
			t.Fatalf("restores: %+v", out)
		}
		return out[0]
	}
	beat()

	var old store.Backup
	h.do("POST", "/api/devices/"+reg.DeviceID+"/containers/abc123/backup", adminToken, nil, &old)
	finish(next(api.ActionBackup), "")
	restore := func(id string) int {
		return h.do("POST", "/api/backups/"+id+"/restore?safety=1", adminToken, nil, nil)
	}

	// A failed copy leaves the data alone.
	if code := restore(old.ID); code != http.StatusAccepted {
		t.Fatalf("restore: %d", code)
	}
	if code := restore(old.ID); code != http.StatusConflict {
		t.Fatalf("a second restore at once should be refused, got %d", code)
	}
	finish(next(api.ActionBackup), "disk on fire")
	if v := latest(); v.Status != restoreFailed || v.CanUndo || len(beat()) != 0 {
		t.Fatalf("after a failed copy: %+v", v)
	}

	// The restore is only queued once the copy is complete.
	restore(old.ID)
	copyCmd := next(api.ActionBackup)
	if cmds := beat(); len(cmds) != 0 {
		t.Fatalf("restore queued before the copy finished: %+v", cmds)
	}
	finish(copyCmd, "")
	cmd := next(api.ActionRestore)
	if cmd.Args["backup_id"] != old.ID || latest().Status != restoreRestoring {
		t.Fatalf("restore command: %+v", cmd)
	}
	finish(cmd, "")
	first := latest()
	if first.Status != restoreDone || !first.CanUndo {
		t.Fatalf("after the restore: %+v", first)
	}

	// Undo restores the copy, and is itself undoable. Older copies are cleared away.
	if code := restore(first.SafetyID); code != http.StatusAccepted {
		t.Fatalf("undo: %d", code)
	}
	finish(next(api.ActionBackup), "")
	if cmd = next(api.ActionRestore); cmd.Args["backup_id"] != first.SafetyID {
		t.Fatalf("undo restores %+v", cmd)
	}
	finish(cmd, "")
	if v := latest(); v.Status != restoreDone || !v.Undo || !v.CanUndo {
		t.Fatalf("after undo: %+v", v)
	}
	var list []store.Backup
	h.do("GET", "/api/backups", adminToken, nil, &list)
	copies := 0
	for _, b := range list {
		if b.Source == sourceSafety {
			copies++
		}
	}
	if copies != 1 {
		t.Fatalf("want only the latest copy kept, have %d", copies)
	}
}
