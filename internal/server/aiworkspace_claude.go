package server

// Keeping Claude Code current inside AI workspaces. Part of the AI workspace feature: it is
// registered from registerAIWorkspace and goes away with it.
//
// The container does the work (see workspace/ws-claude.sh): it installs updates into the
// `.claude` volume, so they survive a redeploy, and never touches a running session. It reports
// versions to the server and collects requests (check, update, restart) and settings in the
// reply, so nothing here needs the device agent or a container restart.

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Maffewem/Orchestrator/internal/store"
)

const (
	claudeCheck   = "check"
	claudeUpdate  = "update"
	claudeRestart = "restart"
)

// handleWorkspaceClaude is the container's periodic report. The reply carries its settings and
// at most one pending request, which is then cleared.
func (s *Server) handleWorkspaceClaude(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.currentWorkspace(w, r)
	if !ok {
		return
	}
	var in store.ClaudeStatus
	if !decode(w, r, &in) {
		return
	}
	clip := func(v string, n int) string {
		if len(v) > n {
			return v[:n]
		}
		return v
	}
	cur := ws.Config.Claude
	st := &store.ClaudeStatus{Version: clip(in.Version, 40), Running: clip(in.Running, 40), Latest: clip(in.Latest, 40), State: clip(in.State, 20), Note: clip(in.Note, 300), ReportedAt: time.Now().Unix()}
	if cur != nil {
		st.UpdatedAt = cur.UpdatedAt
		if cur.Version != "" && st.Version != cur.Version {
			st.UpdatedAt = st.ReportedAt // the installed version changed since the last report
		}
	}
	req := ws.Config.ClaudeRequest
	ws.Config.Claude, ws.Config.ClaudeRequest = st, ""
	if err := s.store.UpdateAIWorkspace(r.Context(), ws); err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"auto_update": !ws.Config.NoClaudeUpdate, "auto_relaunch": ws.Config.AutoRelaunch, "request": req})
}

// handleAIWorkspaceClaude lets an administrator change the upkeep settings or queue an action.
func (s *Server) handleAIWorkspaceClaude(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.lookupAIWorkspace(w, r)
	if !ok {
		return
	}
	var in struct {
		Action       string `json:"action"` // check, update or restart
		KeepUpdated  *bool  `json:"keep_updated"`
		AutoRelaunch *bool  `json:"auto_relaunch"`
	}
	if !decode(w, r, &in) {
		return
	}
	switch in.Action {
	case "", claudeCheck, claudeUpdate, claudeRestart:
	default:
		writeError(w, http.StatusBadRequest, "action must be check, update or restart")
		return
	}
	var did []string
	if in.KeepUpdated != nil {
		ws.Config.NoClaudeUpdate = !*in.KeepUpdated
		did = append(did, fmt.Sprintf("keep Claude Code up to date %s", map[bool]string{true: "on", false: "off"}[*in.KeepUpdated]))
	}
	if in.AutoRelaunch != nil {
		ws.Config.AutoRelaunch = *in.AutoRelaunch
		did = append(did, fmt.Sprintf("relaunch Claude when it exits %s", map[bool]string{true: "on", false: "off"}[*in.AutoRelaunch]))
	}
	if in.Action != "" {
		if st := s.workspaceState(r.Context(), ws); st != "running" {
			writeError(w, http.StatusConflict, "the workspace is not running, so there is nothing to "+in.Action)
			return
		}
		ws.Config.ClaudeRequest = in.Action
		did = append(did, "requested "+in.Action)
	}
	if len(did) == 0 {
		writeError(w, http.StatusBadRequest, "nothing to change")
		return
	}
	if err := s.store.UpdateAIWorkspace(r.Context(), ws); err != nil {
		s.internal(w, err)
		return
	}
	s.auditWorkspace(r.Context(), ws, actorName(r), "claude."+firstNonEmpty(in.Action, "settings"), strings.Join(did, ", "))
	writeJSON(w, http.StatusOK, s.wsView(r.Context(), ws))
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// workspaceState is the main container's state ("running", "stopped", ...).
func (s *Server) workspaceState(ctx context.Context, ws *store.AIWorkspace) string {
	return s.wsView(ctx, ws).State
}

// claudeUpdatePass runs when the Orchestrator update schedule fires, so unattended changes all land
// in the window the administrator chose. Containers install the update into their volume; the
// running session is left alone and picks it up on its next restart.
func (s *Server) claudeUpdatePass(ctx context.Context) {
	if !s.aiWorkspaceEnabled(ctx) {
		return
	}
	all, err := s.store.ListAIWorkspaces(ctx)
	if err != nil {
		return
	}
	for _, ws := range all {
		if ws.Config.NoClaudeUpdate || ws.Config.ClaudeRequest == claudeRestart {
			continue
		}
		ws.Config.ClaudeRequest = claudeUpdate
		if err := s.store.UpdateAIWorkspace(ctx, ws); err != nil {
			s.log.Warn("queue claude update", "workspace", ws.Name, "err", err)
		}
	}
}
