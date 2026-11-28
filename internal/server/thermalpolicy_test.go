package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Maffewem/Orchestrator/internal/api"
)

func TestValidateThermal(t *testing.T) {
	good := api.ThermalPolicy{FanMode: "curve", MinPct: 30, Curve: []api.CurvePoint{{C: 40, Pct: 30}, {C: 80, Pct: 100}},
		Protect: api.ThermalProtect{Enabled: true, TempC: 75, ForSeconds: 60, ResumeBelowC: 65, FanFull: true, Stop: []string{" a ", "a", "b"}}, Critical: []string{"c"}}
	p, err := validateThermal(good, 85)
	if err != nil || len(p.Protect.Stop) != 2 {
		t.Fatalf("good policy rejected: %v %v", err, p.Protect.Stop)
	}
	cases := map[string]func(*api.ThermalPolicy){
		"minimum below safe":     func(p *api.ThermalPolicy) { p.MinPct = 10 },
		"curve not reaching 100": func(p *api.ThermalPolicy) { p.Curve[1].Pct = 90 },
		"curve past critical":    func(p *api.ThermalPolicy) { p.Curve[1].C = 90 },
		"falling curve": func(p *api.ThermalPolicy) {
			p.Curve = []api.CurvePoint{{C: 40, Pct: 60}, {C: 50, Pct: 40}, {C: 80, Pct: 100}}
		},
		"no hysteresis": func(p *api.ThermalPolicy) { p.Protect.ResumeBelowC = 74 },
		"too short":     func(p *api.ThermalPolicy) { p.Protect.ForSeconds = 5 },
		"no action":     func(p *api.ThermalPolicy) { p.Protect.FanFull, p.Protect.Stop = false, nil },
		"bad mode":      func(p *api.ThermalPolicy) { p.FanMode = "turbo" },
	}
	for name, mut := range cases {
		c := good
		c.Curve = append([]api.CurvePoint(nil), good.Curve...)
		mut(&c)
		if _, err := validateThermal(c, 85); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestThermalRoundTrip(t *testing.T) {
	h := newHarness(t)
	reg := h.register("blade-1")
	hb := api.HeartbeatRequest{Host: api.HostInfo{Capabilities: []string{api.CapThermal}}}
	var res api.HeartbeatResponse
	h.do("POST", "/api/agent/heartbeat", reg.AgentToken, hb, &res)
	if res.Thermal != nil {
		t.Fatal("no policy yet")
	}
	pol := api.ThermalPolicy{FanMode: "manual", FanManual: 60, MinPct: 30,
		Protect: api.ThermalProtect{Enabled: true, TempC: 75, ForSeconds: 60, ResumeBelowC: 65, Stop: []string{"batch"}}}
	if code := h.do("PUT", "/api/devices/"+reg.DeviceID+"/thermal", adminToken, pol, nil); code != 200 {
		t.Fatalf("save: %d", code)
	}
	// Only admins may change it.
	if code := h.do("PUT", "/api/devices/"+reg.DeviceID+"/thermal", h.makeUser("operator1", "operator"), pol, nil); code != 403 {
		t.Fatalf("operator got %d", code)
	}
	h.do("POST", "/api/agent/heartbeat", reg.AgentToken, hb, &res)
	if res.Thermal == nil || res.Thermal.FanMode != "manual" || res.Thermal.CritC != 85 || res.Thermal.Rev == 0 {
		t.Fatalf("agent policy: %+v", res.Thermal)
	}
	// The agent reports protection active: it shows as a critical issue and its actions land in Activity.
	hb.Thermal = &api.ThermalStatus{Protecting: true, Stopped: []string{"batch"}, Events: []api.ThermalEvent{{At: time.Now(), Level: "critical", Message: "Stopped worker batch to cool the device"}}}
	h.do("POST", "/api/agent/heartbeat", reg.AgentToken, hb, nil)
	var d struct {
		Health string   `json:"health"`
		Issues []string `json:"issues"`
	}
	h.do("GET", "/api/devices/"+reg.DeviceID, adminToken, nil, &d)
	if d.Health != "critical" || !strings.Contains(strings.Join(d.Issues, "|"), "stopped batch") {
		t.Fatalf("issues: %+v", d)
	}
	var ev []struct{ Kind, Message string }
	h.do("GET", "/api/events?device="+reg.DeviceID, adminToken, nil, &ev)
	found := false
	for _, e := range ev {
		found = found || e.Kind == "thermal.action"
	}
	if !found {
		t.Fatalf("no thermal event in Activity: %+v", ev)
	}
}

func TestBladeInstallRequestIsGuarded(t *testing.T) {
	h := newHarness(t)
	reg := h.register("blade-2")
	path := "/api/devices/" + reg.DeviceID + "/blade/install"
	hb := api.HeartbeatRequest{Host: api.HostInfo{Capabilities: []string{api.CapBladeInstall}}}
	h.do("POST", "/api/agent/heartbeat", reg.AgentToken, hb, nil)
	if code := h.do("POST", path, h.makeUser("operator2", "operator"), map[string]string{"confirm": "blade-2"}, nil); code != 403 {
		t.Fatalf("operator got %d", code)
	}
	if code := h.do("POST", path, adminToken, map[string]string{"confirm": "nope"}, nil); code != 400 {
		t.Fatalf("wrong name got %d", code)
	}
	var cmd api.Command
	if code := h.do("POST", path, adminToken, map[string]string{"confirm": "blade-2"}, &cmd); code != 202 || cmd.Action != api.ActionBladeInstall || cmd.Args["confirm"] != "install" {
		t.Fatalf("install: %d %+v", code, cmd)
	}
	var res api.HeartbeatResponse
	h.do("POST", "/api/agent/heartbeat", reg.AgentToken, hb, &res)
	if len(res.Commands) != 1 || res.Commands[0].Action != api.ActionBladeInstall {
		t.Fatalf("agent did not get the command: %+v", res.Commands)
	}
}

func TestBladeAutoUpdate(t *testing.T) {
	for a, b := range map[string]string{"0.11.6": "0.11.5", "0.12.0": "0.11.9", "1.0": "0.99.9", "0.11.10": "0.11.9"} {
		if !versionNewer(a, b) || versionNewer(b, a) {
			t.Errorf("%s vs %s", a, b)
		}
	}
	if versionNewer("0.11.5", "0.11.5") || versionNewer("v0.11.5", "0.11.5-1") {
		t.Error("equal versions are not newer")
	}
	h := newHarness(t)
	rel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v0.12.0"}`))
	}))
	defer rel.Close()
	h.srv.blade.url = rel.URL
	reg := h.register("blade-3")
	hb := api.HeartbeatRequest{Host: api.HostInfo{Capabilities: []string{api.CapThermal, api.CapBladeInstall}}, Thermal: &api.ThermalStatus{BladeVersion: "0.11.5"}}
	count := func() int {
		var res api.HeartbeatResponse
		h.do("POST", "/api/agent/heartbeat", reg.AgentToken, hb, &res)
		n := 0
		for _, c := range res.Commands {
			if c.Action == api.ActionBladeInstall {
				n++
			}
		}
		return n
	}
	if count() != 0 {
		t.Fatal("updated without being switched on")
	}
	pol := api.ThermalPolicy{FanMode: "auto", MinPct: 30, BladeAutoUpdate: true}
	h.do("PUT", "/api/devices/"+reg.DeviceID+"/thermal", adminToken, pol, nil)
	if n := count(); n != 1 {
		t.Fatalf("expected one automatic update, got %d", n)
	}
	if n := count(); n != 0 {
		t.Fatalf("queued a second update inside six hours: %d", n)
	}
	h.srv.blade.sent = nil
	hb.Thermal.Protecting = true
	if n := count(); n != 0 {
		t.Fatalf("updated while thermal protection was active: %d", n)
	}
}

func TestBladeFlagIsKept(t *testing.T) {
	h := newHarness(t)
	reg := h.register("blade-4")
	pol := api.ThermalPolicy{FanMode: "auto", MinPct: 30, IsBlade: true}
	if code := h.do("PUT", "/api/devices/"+reg.DeviceID+"/thermal", adminToken, pol, nil); code != 200 {
		t.Fatalf("save: %d", code)
	}
	var v thermalView
	h.do("GET", "/api/devices/"+reg.DeviceID+"/thermal", adminToken, nil, &v)
	if !v.Policy.IsBlade {
		t.Fatal("the Compute Blade flag was not stored")
	}
}
