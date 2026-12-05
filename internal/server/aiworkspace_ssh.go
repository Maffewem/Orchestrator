package server

import (
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"net/http"

	"github.com/Maffewem/Orchestrator/internal/store"
)

// Optional SSH into an AI workspace. Off by default. When on, the workspace image runs sshd as the
// unprivileged workspace user on container port 2222: key-only, no passwords, no forwarding, and every
// session is forced into the shared tmux session "claude". The host port is bound to 127.0.0.1 unless
// an administrator chooses LAN, so the usual route is a Cloudflare Tunnel in front of it.

const wsSSHContainerPort = 2222

var wsSSHKeyRe = regexp.MustCompile(`^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(?:256|384|521)|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com) [A-Za-z0-9+/]+={0,2}(?: [^\x00-\x1f\x7f]{0,120})?$`)

// cleanSSHKeys trims and validates public keys. Lines with options (command=, from=, ...) are refused
// so a key can never widen what the forced command allows.
func cleanSSHKeys(in []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, k := range in {
		k = strings.TrimSpace(k)
		if k == "" || seen[k] {
			continue
		}
		if !wsSSHKeyRe.MatchString(k) {
			return nil, fmt.Errorf("%q is not a plain public key (ssh-ed25519 AAAA… comment); options such as command= are not allowed", truncate(k, 40))
		}
		seen[k] = true
		out = append(out, k)
	}
	if len(out) > 20 {
		return nil, errors.New("at most 20 keys")
	}
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// applyWorkspaceSSH sets the workspace container's port mapping and key variable from its SSH settings.
func applyWorkspaceSSH(c *store.WorkspaceSSH, rt *store.Runtime, set func(k, v string)) {
	if c == nil || !c.Enabled || c.Port == 0 || len(c.Keys) == 0 {
		set("ORCH_SSH_KEYS", "")
		return
	}
	bind := "127.0.0.1:"
	if c.LAN {
		bind = ""
	}
	rt.Ports = append(rt.Ports, fmt.Sprintf("%s%d:%d", bind, c.Port, wsSSHContainerPort))
	set("ORCH_SSH_KEYS", base64.StdEncoding.EncodeToString([]byte(strings.Join(c.Keys, "\n"))))
}

func (s *Server) handleSetWorkspaceSSH(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.lookupAIWorkspace(w, r)
	if !ok {
		return
	}
	var in struct {
		Enabled    bool     `json:"enabled"`
		Port       int      `json:"port"`
		LAN        bool     `json:"lan"`
		Keys       []string `json:"keys"`
		ConfirmLAN bool     `json:"confirm_lan"`
	}
	if !decode(w, r, &in) {
		return
	}
	cfg := &store.WorkspaceSSH{Enabled: in.Enabled, Port: in.Port, LAN: in.LAN}
	if in.Enabled {
		keys, err := cleanSSHKeys(in.Keys)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if len(keys) == 0 {
			writeError(w, http.StatusBadRequest, "add at least one public key; there is no password login")
			return
		}
		if in.Port < 1024 || in.Port > 65535 {
			writeError(w, http.StatusBadRequest, "choose a host port between 1024 and 65535, for example "+strconv.Itoa(2222))
			return
		}
		if in.LAN && !in.ConfirmLAN && !(ws.Config.SSH != nil && ws.Config.SSH.LAN) {
			writeError(w, http.StatusBadRequest, "publishing SSH on the network needs confirm_lan: it is a shell on this device for anyone holding a listed key who can reach the port")
			return
		}
		cfg.Keys = keys
	} else if ws.Config.SSH != nil { // keep the settings so they can be switched back on
		cfg.Port, cfg.LAN, cfg.Keys = ws.Config.SSH.Port, ws.Config.SSH.LAN, ws.Config.SSH.Keys
	}
	if _, err := s.requireWorkspaceDevice(r.Context(), ws.DeviceID); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	ws.Config.SSH = cfg
	if err := s.reconcileWorkspace(r.Context(), ws, nil); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	detail := "SSH turned off"
	if cfg.Enabled {
		scope := "localhost only (for a tunnel)"
		if cfg.LAN {
			scope = "all network interfaces"
		}
		detail = fmt.Sprintf("SSH turned on: host port %d, %s, %d key(s)", cfg.Port, scope, len(cfg.Keys))
	}
	s.auditWorkspace(r.Context(), ws, actorName(r), "workspace.ssh", detail)
	s.event(r.Context(), ws.DeviceID, "warning", "aiworkspace.ssh", fmt.Sprintf("%s changed AI workspace %s: %s", actorName(r), ws.Name, detail))
	writeJSON(w, http.StatusOK, s.wsView(r.Context(), ws))
}
