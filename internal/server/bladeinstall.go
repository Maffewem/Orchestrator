package server

import (
	"net/http"
	"strings"

	"github.com/Maffewem/Orchestrator/internal/api"
)

// handleBladeInstall asks a device's agent to install Uptime Lab's Compute Blade agent and
// bladectl. It runs package installs as root on the device, so it is admin only, needs the
// device name typed back, and is recorded in Activity.
func (s *Server) handleBladeInstall(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookupDevice(w, r)
	if !ok {
		return
	}
	var req struct {
		Confirm string `json:"confirm"`
	}
	if !decode(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Confirm) != d.Name {
		writeError(w, http.StatusBadRequest, "type the device name ("+d.Name+") to confirm")
		return
	}
	if !hasCap(d, api.CapBladeInstall) {
		writeError(w, http.StatusConflict, "this device's agent is too old to install the Compute Blade agent; update the agent from the Updates page first")
		return
	}
	if d.Offline || s.view(d).Status != "online" {
		writeError(w, http.StatusConflict, d.Name+" is offline")
		return
	}
	who := "an admin"
	if i := identityFrom(r); i != nil {
		who = i.Name
	}
	cmd, err := s.store.CreateCommand(r.Context(), d.ID, api.ActionBladeInstall, "", map[string]string{"confirm": "install", "by": who})
	if err != nil {
		s.internal(w, err)
		return
	}
	s.event(r.Context(), d.ID, "info", api.ActionBladeInstall, who+" asked "+d.Name+" to install the Compute Blade agent")
	writeJSON(w, http.StatusAccepted, cmd)
}
