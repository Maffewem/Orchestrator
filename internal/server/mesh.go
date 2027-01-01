package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

// A device can join the account's Cloudflare Mesh, which gives it a private address the other
// joined devices can reach from any network. The server creates one Mesh node per device.

const (
	meshContainer   = "orchestrator-mesh"
	meshRange       = "100.96.0.0/12"
	meshProfileName = "Orchestrator Mesh nodes"
)

type meshConfig struct {
	Account string `json:"account"`
	NodeID  string `json:"node_id"`
	Token   string `json:"token"`
	// Error is why the last join failed; empty while joining or joined.
	Error string `json:"error,omitempty"`
}

func meshKey(deviceID string) string { return "mesh:" + deviceID }

func (s *Server) meshConfig(ctx context.Context, deviceID string) (meshConfig, bool) {
	var c meshConfig
	v, _ := s.store.GetSetting(ctx, meshKey(deviceID))
	if v == "" || json.Unmarshal([]byte(v), &c) != nil || c.NodeID == "" {
		return meshConfig{}, false
	}
	return c, true
}

func (s *Server) saveMeshConfig(ctx context.Context, deviceID string, c *meshConfig) error {
	if c == nil {
		return s.store.SetSetting(ctx, meshKey(deviceID), "")
	}
	b, _ := json.Marshal(c)
	return s.store.SetSetting(ctx, meshKey(deviceID), string(b))
}

type meshPeer struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	IP     string `json:"ip"`
	Online bool   `json:"online"`
}

type meshView struct {
	// Unsupported says why this device can't join; empty when it can.
	Unsupported string `json:"unsupported,omitempty"`
	Connected   bool   `json:"cloudflare_connected"`
	Enabled     bool   `json:"enabled"`
	State       string `json:"state,omitempty"` // container state
	IP          string `json:"ip,omitempty"`
	Error       string `json:"error,omitempty"`
	// Peers are the other devices on the network, with the address to reach each one.
	Peers []meshPeer `json:"peers"`
}

func meshUnsupported(d *store.Device) string {
	switch {
	case d.Host.MonitorOnly:
		return "This device is monitor-only."
	case hasCap(d, api.CapMesh):
		return ""
	case d.Host.Arch != "amd64" && d.Host.Arch != "arm64":
		return "Cloudflare Mesh only runs on 64-bit systems, and this device reports " + d.Host.Arch + ". A 64-bit OS on a Pi 3 or newer would work."
	}
	return "This device's agent is too old for the private network; update it from the Updates page."
}

func (s *Server) meshView(ctx context.Context, d *store.Device) meshView {
	v := meshView{Unsupported: meshUnsupported(d), Connected: s.cloudflareToken(ctx) != "", Peers: []meshPeer{}}
	if cfg, ok := s.meshConfig(ctx, d.ID); ok {
		v.Enabled, v.Error, v.IP = true, cfg.Error, d.Host.MeshIP
		for _, c := range d.Containers {
			if c.Name == meshContainer {
				v.State = c.State
			}
		}
	}
	devs, _ := s.store.ListDevices(ctx)
	for _, o := range devs {
		if o.ID != d.ID && o.Host.MeshIP != "" {
			v.Peers = append(v.Peers, meshPeer{ID: o.ID, Name: o.Name, IP: o.Host.MeshIP, Online: s.view(o).Status == "online"})
		}
	}
	sort.Slice(v.Peers, func(i, j int) bool { return v.Peers[i].Name < v.Peers[j].Name })
	return v
}

func (s *Server) handleGetMesh(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookupDevice(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.meshView(r.Context(), d))
}

func (s *Server) handleSetMesh(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookupDevice(w, r)
	if !ok {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &req) {
		return
	}
	ctx := r.Context()
	s.meshMu.Lock()
	defer s.meshMu.Unlock()
	cfg, had := s.meshConfig(ctx, d.ID)
	if !req.Enabled {
		if had {
			if _, err := s.store.CreateCommand(ctx, d.ID, api.ActionMeshSync, meshContainer, map[string]string{"token": ""}); err != nil {
				s.internal(w, err)
				return
			}
			s.forgetMesh(ctx, d.ID)
			s.event(ctx, d.ID, "info", "mesh.removed", d.Name+" left the private network")
		}
		writeJSON(w, http.StatusOK, s.meshView(ctx, d))
		return
	}
	if why := meshUnsupported(d); why != "" {
		writeError(w, http.StatusConflict, why)
		return
	}
	tok := s.cloudflareToken(ctx)
	if tok == "" {
		writeError(w, http.StatusConflict, "connect Cloudflare in Settings first")
		return
	}
	acct, err := s.meshAccount(ctx, tok)
	if err == nil {
		err = s.prepareMeshAccount(ctx, tok, acct)
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if !had || cfg.Account != acct {
		var node struct {
			ID string `json:"id"`
		}
		body := map[string]any{"name": "orchestrator-" + slug(d.Name) + "-" + d.ID[len(d.ID)-6:]}
		if err := s.meshCall(ctx, tok, "creating the Mesh node", meshPermNode, http.MethodPost, "/accounts/"+acct+"/warp_connector", body, &node); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		cfg = meshConfig{Account: acct, NodeID: node.ID}
		// Saved before the token is fetched, so a failure there doesn't leave an untracked node.
		if err := s.saveMeshConfig(ctx, d.ID, &cfg); err != nil {
			s.internal(w, err)
			return
		}
	}
	if err := s.meshCall(ctx, tok, "fetching the node's token", meshPermNode, http.MethodGet, "/accounts/"+acct+"/warp_connector/"+cfg.NodeID+"/token", nil, &cfg.Token); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	cfg.Error = ""
	if err := s.saveMeshConfig(ctx, d.ID, &cfg); err != nil {
		s.internal(w, err)
		return
	}
	if _, err := s.store.CreateCommand(ctx, d.ID, api.ActionMeshSync, meshContainer, map[string]string{"token": cfg.Token}); err != nil {
		s.internal(w, err)
		return
	}
	s.event(ctx, d.ID, "info", "mesh.enabled", d.Name+" is joining the private network")
	writeJSON(w, http.StatusAccepted, s.meshView(ctx, d))
}

// The token permissions each step of a join needs, as Cloudflare names them.
const (
	meshPermZone    = "Zone > Zone > Read"
	meshPermOrg     = "Account > Access: Organizations, Identity Providers, and Groups > Read"
	meshPermDevices = "Account > Zero Trust > Edit"
	meshPermNode    = "Account > Cloudflare One Connector: WARP > Edit"
)

// meshCall is cfCall with a failure that says which step was refused and what it needs.
// Cloudflare answers a missing permission with only "Authentication error".
func (s *Server) meshCall(ctx context.Context, tok, step, perm, method, path string, body, out any) error {
	err := s.cfCall(ctx, tok, method, path, body, out)
	if err == nil {
		return nil
	}
	msg := fmt.Sprintf("Cloudflare refused %s (%s %s): %s.", step, method, strings.SplitN(path, "?", 2)[0], strings.TrimSuffix(strings.TrimPrefix(err.Error(), "cloudflare: "), "."))
	var ce *cfError
	if errors.As(err, &ce) && (ce.Status == http.StatusUnauthorized || ce.Status == http.StatusForbidden) {
		msg += " The token in Settings needs " + perm + ", and its account resources must include this account."
	}
	return errors.New(msg)
}

// meshAccount is the account set for Pages and Workers, or the one that owns the token's first zone.
func (s *Server) meshAccount(ctx context.Context, tok string) (string, error) {
	if a, _ := s.store.GetSetting(ctx, settingCFAccount); a != "" {
		return a, nil
	}
	var zones []cfZone
	if err := s.meshCall(ctx, tok, "looking up the account", meshPermZone, http.MethodGet, "/zones?per_page=5", nil, &zones); err != nil {
		return "", err
	}
	if len(zones) == 0 || zones[0].Account.ID == "" {
		return "", errors.New("couldn't tell which account the token belongs to; add the account ID under Settings, Cloudflare Pages & Workers")
	}
	return zones[0].Account.ID, nil
}

type meshProfile struct {
	Match   string `json:"match"`
	Enabled bool   `json:"enabled"`
	Include []struct {
		Address string `json:"address"`
	} `json:"include"`
}

// prepareMeshAccount makes the account settings a Mesh needs. The device profile comes first and
// matters most: without one that sends only the Mesh range through Cloudflare, a joining device
// would send nearly all of its traffic there.
func (s *Server) prepareMeshAccount(ctx context.Context, tok, acct string) error {
	base := "/accounts/" + acct
	var org struct {
		AuthDomain string `json:"auth_domain"`
	}
	if err := s.meshCall(ctx, tok, "reading the Zero Trust team name", meshPermOrg, http.MethodGet, base+"/access/organizations", nil, &org); err != nil {
		return err
	}
	if org.AuthDomain == "" {
		return errors.New("set up Zero Trust on the account first (it asks for a team name)")
	}
	match := fmt.Sprintf(`identity.email == "warp_connector@%s"`, org.AuthDomain)
	var profiles []meshProfile
	if err := s.meshCall(ctx, tok, "listing device profiles", meshPermDevices, http.MethodGet, base+"/devices/policies?per_page=1000", nil, &profiles); err != nil {
		return err
	}
	found := false
	for _, p := range profiles {
		if p.Match != match || !p.Enabled {
			continue
		}
		if len(p.Include) != 1 || p.Include[0].Address != meshRange {
			return fmt.Errorf("a device profile for Mesh nodes already exists that sends other traffic through Cloudflare. To use it from here, set its split tunnel to Include %s only", meshRange)
		}
		found = true
	}
	if !found {
		body := map[string]any{
			"name": meshProfileName, "match": match, "precedence": 10, "enabled": true,
			"include":         []map[string]string{{"address": meshRange, "description": "Cloudflare Mesh addresses"}},
			"service_mode_v2": map[string]string{"mode": "warp"},
			"tunnel_protocol": "masque",
		}
		if err := s.meshCall(ctx, tok, "creating the device profile", meshPermDevices, http.MethodPost, base+"/devices/policy", body, nil); err != nil {
			return err
		}
		s.event(ctx, "", "info", "mesh.account", "Cloudflare: device profile \""+meshProfileName+"\" created")
	}
	// Devices reach each other through Gateway, each on an address of its own.
	if err := s.meshCall(ctx, tok, "turning on the Gateway proxy", meshPermDevices, http.MethodPatch, base+"/devices/settings",
		map[string]bool{"gateway_proxy_enabled": true, "gateway_udp_proxy_enabled": true, "use_zt_virtual_ip": true}, nil); err != nil {
		return err
	}
	return s.meshCall(ctx, tok, "allowing device-to-device traffic", meshPermDevices, http.MethodPatch, base+"/zerotrust/connectivity_settings",
		map[string]bool{"offramp_warp_enabled": true, "icmp_proxy_enabled": true}, nil)
}

// forgetMesh deletes the device's Mesh node from Cloudflare (best effort) and its settings.
func (s *Server) forgetMesh(ctx context.Context, deviceID string) {
	cfg, ok := s.meshConfig(ctx, deviceID)
	if !ok {
		return
	}
	if tok := s.cloudflareToken(ctx); tok != "" {
		if err := s.cfCall(ctx, tok, http.MethodDelete, "/accounts/"+cfg.Account+"/warp_connector/"+cfg.NodeID, nil, nil); err != nil && !cfNotFound(err) {
			s.event(ctx, deviceID, "warning", "mesh.node", "couldn't delete the Mesh node in Cloudflare; delete it in the dashboard under Zero Trust: "+err.Error())
		}
	}
	if err := s.saveMeshConfig(ctx, deviceID, nil); err != nil {
		s.log.Error("clear mesh settings", "err", err)
	}
}

// finishMesh records the outcome of a join, for the device page.
func (s *Server) finishMesh(ctx context.Context, d *store.Device, c *api.Command, res api.CommandResult) {
	if !res.OK {
		s.event(ctx, d.ID, "error", "mesh.sync", fmt.Sprintf("Private network on %s failed: %s", d.Name, res.Error))
	}
	cfg, ok := s.meshConfig(ctx, d.ID)
	if !ok || c.Args["token"] == "" {
		return
	}
	cfg.Error = res.Error
	if err := s.saveMeshConfig(ctx, d.ID, &cfg); err != nil {
		s.log.Error("save mesh settings", "err", err)
	}
	if res.OK {
		s.event(ctx, d.ID, "info", "mesh.sync", fmt.Sprintf("%s joined the private network as %s", d.Name, res.Output))
	}
}
