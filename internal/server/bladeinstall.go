package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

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

// bladeReleases remembers the newest published Compute Blade release (looked up at most every
// six hours) and when each device was last sent an automatic update.
type bladeReleases struct {
	mu     sync.Mutex
	latest string
	tried  time.Time
	url    string // test hook; the project's GitHub API URL when empty
	sent   map[string]time.Time
}

const bladeLatestURL = "https://api.github.com/repos/compute-blade-community/compute-blade-agent/releases/latest"

func (b *bladeReleases) newest(ctx context.Context) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if time.Since(b.tried) < 6*time.Hour {
		return b.latest
	}
	b.tried = time.Now()
	u := b.url
	if u == "" {
		u = bladeLatestURL
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(cctx, http.MethodGet, u, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return b.latest
	}
	defer resp.Body.Close()
	var rel struct {
		Tag string `json:"tag_name"`
	}
	if resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel) == nil && rel.Tag != "" {
		b.latest = strings.TrimPrefix(rel.Tag, "v")
	}
	return b.latest
}

// versionNewer reports whether version a is newer than b (dotted numbers; extra text is ignored).
func versionNewer(a, b string) bool {
	num := func(s string) []int {
		var out []int
		for _, p := range strings.Split(strings.TrimPrefix(s, "v"), ".") {
			end := 0
			for end < len(p) && p[end] >= '0' && p[end] <= '9' {
				end++
			}
			n, _ := strconv.Atoi(p[:end]) // a package revision such as "5-1" counts as 5
			out = append(out, n)
		}
		return out
	}
	x, y := num(a), num(b)
	for i := 0; i < len(x) || i < len(y); i++ {
		var p, q int
		if i < len(x) {
			p = x[i]
		}
		if i < len(y) {
			q = y[i]
		}
		if p != q {
			return p > q
		}
	}
	return false
}

// autoUpdateBlade queues an install when the policy allows it, a newer release exists and none
// was queued for this device in the last six hours. It never acts while protection is active.
func (s *Server) autoUpdateBlade(ctx context.Context, deviceID string, st *api.ThermalStatus) {
	if st == nil || st.BladeVersion == "" || st.Protecting {
		return
	}
	p, ok := s.thermalPolicy(ctx, deviceID)
	if !ok || !p.BladeAutoUpdate {
		return
	}
	latest := s.blade.newest(ctx)
	if latest == "" || !versionNewer(latest, st.BladeVersion) {
		return
	}
	s.blade.mu.Lock()
	if s.blade.sent == nil {
		s.blade.sent = map[string]time.Time{}
	}
	if time.Since(s.blade.sent[deviceID]) < 6*time.Hour {
		s.blade.mu.Unlock()
		return
	}
	s.blade.sent[deviceID] = time.Now()
	s.blade.mu.Unlock()
	if _, err := s.store.CreateCommand(ctx, deviceID, api.ActionBladeInstall, "", map[string]string{"confirm": "install", "by": "automatic update"}); err == nil {
		s.event(ctx, deviceID, "info", api.ActionBladeInstall, "Updating the Compute Blade agent from "+st.BladeVersion+" to "+latest+" (automatic updates are on)")
	}
}
