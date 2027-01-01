package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

// The external address is a public hostname for this server itself, for devices away from its
// network. Orchestrator publishes it on the Cloudflare Tunnel of whichever device the server runs
// on, and repoints it when the server's address or device changes, so nobody has to maintain it
// in the Cloudflare dashboard.

const settingExternal = "external_address"

// externalState is the hostname and where it currently leads.
type externalState struct {
	Hostname string `json:"hostname"`
	DeviceID string `json:"device_id,omitempty"` // whose tunnel carries it
	Tunnel   string `json:"tunnel,omitempty"`
	Target   string `json:"target,omitempty"`
	Error    string `json:"error,omitempty"` // why it could not be applied last time
}

type externalView struct {
	externalState
	Device string `json:"device,omitempty"` // that device's name
}

func (s *Server) externalAddress(ctx context.Context) externalState {
	var st externalState
	s.getJSON(ctx, settingExternal, &st)
	return st
}

func (s *Server) externalView(ctx context.Context) externalView {
	v := externalView{externalState: s.externalAddress(ctx)}
	if d, err := s.store.GetDevice(ctx, v.DeviceID); err == nil {
		v.Device = d.Name
	}
	return v
}

// externalURL is what agents are told to use, or "" when none is set up.
func (s *Server) externalURL(ctx context.Context) string {
	if st := s.externalAddress(ctx); st.Hostname != "" && st.Tunnel != "" {
		return "https://" + st.Hostname
	}
	return ""
}

// syncExternal brings the external address in line with where the server is now. It does nothing
// when that has not changed since it was last applied, unless force is set.
func (s *Server) syncExternal(ctx context.Context, force bool) {
	s.externalMu.Lock()
	defer s.externalMu.Unlock()
	st := s.externalAddress(ctx)
	if st.Hostname == "" || s.haStandby() || s.movePaused() {
		return
	}
	next, d, err := s.planExternal(ctx, st)
	if err == nil && !force && st.Error == "" && next == st {
		return
	}
	if err == nil {
		err = s.applyExternal(ctx, st, next, d)
	}
	if err != nil {
		if st.Error != err.Error() {
			s.event(ctx, "", "warning", "external.address", "External address "+st.Hostname+": "+err.Error())
		}
		st.Error = err.Error()
		s.setJSON(ctx, settingExternal, st)
		return
	}
	s.event(ctx, d.ID, "info", "external.address", "External address "+next.Hostname+" now leads to "+next.Target+" through the tunnel on "+d.Name)
}

// planExternal works out which device's tunnel should carry the hostname and where to send it.
func (s *Server) planExternal(ctx context.Context, st externalState) (externalState, *store.Device, error) {
	next := externalState{Hostname: st.Hostname}
	all, err := s.store.ListDevices(ctx)
	if err != nil {
		return next, nil, err
	}
	// Only online devices say where the server is now: after a move the old host's record
	// still claims it.
	online := slices.DeleteFunc(slices.Clone(all), func(d *store.Device) bool { return s.view(d).Status != "online" })
	d := serverHostDevice(online)
	if d == nil { // e.g. just restarted: keep the device it was on
		if i := slices.IndexFunc(all, func(o *store.Device) bool { return o.ID == st.DeviceID }); i >= 0 {
			d = all[i]
		}
	}
	if d == nil {
		return next, nil, errors.New("can't tell which device this server runs on; install the agent there and wait for it to show online")
	}
	next.DeviceID = d.ID
	port := "8080"
	// The port agents on the host's network use is the published one, which Docker may have
	// mapped to something other than the port this process listens on.
	for _, o := range online {
		h, p := urlHost(o.Host.Server)
		if strings.HasPrefix(o.Host.Server, "http://") && (o.ID == d.ID && isLoopback(h) || slices.Contains(d.Host.Addresses, h)) {
			port = p
		}
	}
	host := "localhost"
	if cfg, has := s.tunnelConfig(ctx, d.ID); has {
		t, err := parseTunnelToken(cfg.Token)
		if err != nil {
			return next, d, err
		}
		next.Tunnel = t.Tunnel
		// Any connector of a shared tunnel may take a request, so localhost could be the wrong one.
		if len(s.tunnelPeers(ctx, t.Tunnel, d)) > 1 {
			if host = deviceIPv4(d); host == "" {
				return next, d, errors.New(d.Name + " reports no IPv4 address")
			}
		}
	}
	next.Target = "http://" + net.JoinHostPort(host, port)
	return next, d, nil
}

// applyExternal publishes next, creating the device's tunnel if it has none, and takes the
// hostname off the tunnel that carried it before.
func (s *Server) applyExternal(ctx context.Context, old, next externalState, d *store.Device) error {
	tok := s.cloudflareToken(ctx)
	if tok == "" {
		return errors.New("connect Cloudflare in Settings first (the token needs Cloudflare Tunnel > Edit and DNS > Edit)")
	}
	cfg, has := s.tunnelConfig(ctx, d.ID)
	if !has {
		if !hasCap(d, api.CapTunnel) {
			return errors.New("the agent on " + d.Name + " is too old for tunnels; update it from the Updates page")
		}
		s.tunnelCreate.Lock()
		defer s.tunnelCreate.Unlock()
		token, err := s.cfCreateTunnel(ctx, tok, next.Hostname, d)
		if err != nil {
			return err
		}
		cfg = tunnelConfig{Token: token}
		if err := s.saveTunnelConfig(ctx, d.ID, &cfg); err != nil {
			return err
		}
		if _, err := s.store.CreateCommand(ctx, d.ID, api.ActionTunnelSync, tunnelContainer, map[string]string{"token": token}); err != nil {
			return err
		}
	}
	t, err := parseTunnelToken(cfg.Token)
	if err != nil {
		return err
	}
	next.Tunnel = t.Tunnel
	// applyTunnelRoutes reads the stored state to add the rule.
	s.setJSON(ctx, settingExternal, next)
	for _, w := range s.applyTunnelRoutes(ctx, d, cfg, tok) {
		if strings.HasPrefix(w, next.Hostname+":") || strings.HasPrefix(w, "couldn't update the tunnel") {
			s.setJSON(ctx, settingExternal, old)
			return errors.New(w)
		}
	}
	if old.Tunnel != "" && old.Tunnel != next.Tunnel {
		s.withdrawExternal(ctx, tok, old)
	}
	return nil
}

// withdrawExternal rewrites the tunnel the hostname used to be on, which drops it.
func (s *Server) withdrawExternal(ctx context.Context, tok string, old externalState) {
	all, _ := s.store.ListDevices(ctx)
	for _, d := range all {
		cfg, has := s.tunnelConfig(ctx, d.ID)
		if !has {
			continue
		}
		if t, err := parseTunnelToken(cfg.Token); err == nil && t.Tunnel == old.Tunnel {
			for _, w := range s.applyTunnelRoutes(ctx, d, cfg, tok) {
				s.event(ctx, d.ID, "warning", "tunnel.routes", w)
			}
			return
		}
	}
}

func (s *Server) externalLoop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.syncExternal(ctx, false)
		}
	}
}

// handleSetExternal sets, re-applies or (with an empty hostname) removes the external address.
func (s *Server) handleSetExternal(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hostname string `json:"hostname"`
	}
	if !decode(w, r, &req) {
		return
	}
	ctx := r.Context()
	host := strings.ToLower(strings.TrimSpace(req.Hostname))
	host = strings.TrimSuffix(strings.TrimPrefix(host, "https://"), "/")
	if host != "" && !validHostname(host) {
		writeError(w, http.StatusBadRequest, "enter a hostname such as orchestrator.example.com")
		return
	}
	s.externalMu.Lock()
	old := s.externalAddress(ctx)
	next := old
	if host != old.Hostname {
		next = externalState{Hostname: host, DeviceID: old.DeviceID}
		s.setJSON(ctx, settingExternal, next)
		if tok := s.cloudflareToken(ctx); tok != "" && old.Tunnel != "" {
			s.withdrawExternal(ctx, tok, old)
			if err := s.cfDeleteTunnelCNAME(ctx, tok, old.Hostname, old.Tunnel+".cfargotunnel.com"); err != nil {
				s.event(ctx, "", "warning", "external.address", old.Hostname+": couldn't remove the DNS record: "+err.Error())
			}
		}
	}
	s.externalMu.Unlock()
	s.syncExternal(ctx, true)
	writeJSON(w, http.StatusOK, s.externalView(ctx))
}
