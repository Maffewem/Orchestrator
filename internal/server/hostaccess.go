package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

// Host-level options let a container reach beyond itself: a bind mount of a host folder
// (including the Docker socket or the device's root filesystem), the host or another
// container's network namespace, and any Compose file (which can ask for privileged mode,
// added capabilities, devices, pid/ipc host and bind mounts). Anyone who can set them can
// take over the device, so changing them needs an administrator. The same goes for what such a
// project runs (image, source, command, variables). Operators keep deploying, restarting and
// rolling back.

const errHostAccessAdmin = "only administrators can change host-level options (host folder mounts, host or shared networking, reserved labels, Compose files) or a worker's own network address: the first give a container control of the device, and an own address can place a worker on another VLAN or on an address the network trusts. Operators can still deploy, restart and roll back"

// dedicatedAccessPrefix starts the host-access strings that describe own network addresses.
const dedicatedAccessPrefix = "Dedicated network address"

// namedVolumeRe matches a Docker named volume; anything else in a volume source is a host path.
var namedVolumeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// hostAccessOf lists the host-level options a project uses, in a stable order. The strings are
// shown to people, and also compared so an operator can save a project without touching them.
func hostAccessOf(src store.Source, rt store.Runtime) []string {
	var out []string
	for _, v := range rt.Volumes {
		if src.Type == store.SourceCompose {
			break // a stack's volumes come from its file
		}
		source, _, _ := strings.Cut(strings.TrimSpace(v), ":")
		if !namedVolumeRe.MatchString(source) {
			out = append(out, "Host folder mount "+v)
		} else if ownVolume(source) {
			out = append(out, "Orchestrator's own volume "+v)
		}
	}
	if rt.Privileged {
		out = append(out, "Privileged mode")
	}
	if n := strings.TrimSpace(rt.Network); n == "host" || strings.HasPrefix(n, "container:") {
		out = append(out, "Network mode "+n)
	} else if strings.HasPrefix(n, "orch-") {
		// Networks Orchestrator makes for one project or AI workspace. Joining one reaches what it
		// isolates, such as a workspace's Docker sidecar.
		out = append(out, "Private network "+n)
	}
	// Labels in these namespaces tell Orchestrator and Docker Compose which containers are theirs
	// (projects, the proxy, the tunnel, build sandboxes). A worker must not claim them.
	for k := range rt.Labels {
		if lk := strings.ToLower(k); strings.HasPrefix(lk, "orchestrator.") || strings.HasPrefix(lk, "com.docker.") {
			out = append(out, "Reserved container label "+k)
		}
	}
	if d := rt.Dedicated; d != nil {
		out = append(out, dedicatedAccessPrefix+" ("+d.Mode+" "+d.IP+" "+d.HostIP+")")
	}
	copies := make([]string, 0, len(rt.CopyAddresses))
	for dev, d := range rt.CopyAddresses {
		if d != nil {
			copies = append(copies, dedicatedAccessPrefix+" for another copy ("+dev+" "+d.Mode+" "+d.IP+" "+d.HostIP+")")
		}
	}
	out = append(out, copies...)
	if src.Type == store.SourceCompose {
		if src.Repo != "" {
			out = append(out, "Compose file "+src.ComposeFile+" from "+src.Repo)
		} else {
			sum := sha256.Sum256([]byte(src.Compose))
			out = append(out, "Compose file (inline, "+hex.EncodeToString(sum[:4])+")")
		}
	}
	sort.Strings(out)
	return out
}

// ownVolume reports whether a named volume is Orchestrator's own. The server's holds its database,
// secret key and backups, so an app that mounts it can take over the server.
func ownVolume(name string) bool { return strings.Contains(strings.ToLower(name), "orchestrator") }

// ownContainer reports whether a container is part of Orchestrator (server, proxy, tunnel). The
// server's first log lines hold the admin token and its volume the database and secret key.
func ownContainer(name string, volumes []string) bool {
	return strings.HasPrefix(name, "orchestrator") || slices.ContainsFunc(volumes, ownVolume)
}

const errOwnContainer = "this is one of Orchestrator's own containers, and its logs and data can hold the server's secrets, so only administrators can read or back it up"

const errHostAppAdmin = "this app has access to the device itself, so only administrators can change what it runs: its image, repository, branch, build, command or variables. Operators can still deploy, restart and roll back"

const errHostRedeploy = "this app now has access to the device, and that deployment is from before it did. Only an administrator can run it again; deploy the current version instead"

// controlsHost reports whether a project's container can reach beyond itself. An own network
// address is admin-only too but gives no control of the device, so it does not count.
func controlsHost(p *store.Project) bool {
	for _, h := range hostAccessOf(p.Source, p.Runtime) {
		if !strings.HasPrefix(h, dedicatedAccessPrefix) {
			return true
		}
	}
	return false
}

// changesWhatRuns reports whether in would make the project's container run something else. Host
// access is granted to an app, not to whatever is later put in its place.
func changesWhatRuns(p *store.Project, in *projectInput) bool {
	// Compared as they are stored: a caller may send an empty list where nothing was set.
	same := func(a, b any) bool {
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		return string(x) == string(y)
	}
	src := func(v store.Source) store.Source {
		v.Watch, v.AutoDeploy = store.Watch{}, false // when to deploy, not what
		return v
	}
	env := func(e []string) []string { return append([]string{}, store.EnvAssignments(e)...) }
	return !same(src(p.Source), src(in.Source)) ||
		!same(append([]string{}, p.Runtime.Command...), append([]string{}, in.Runtime.Command...)) ||
		!same(env(p.Runtime.Env), env(in.Runtime.Env)) ||
		p.Runtime.Container != in.Runtime.Container ||
		p.DeviceID != in.DeviceID
}

// ranWithHostAccess reports whether a past deployment already had access to the device. One from
// before an administrator granted it may hold an image or commit somebody else chose.
func ranWithHostAccess(d *store.Deployment) bool {
	src := store.Source{Type: store.SourceImage}
	if d.Spec.Compose != nil {
		return true
	}
	return controlsHost(&store.Project{Source: src, Runtime: store.Runtime{Volumes: d.Spec.Volumes, Network: d.Spec.Network, Privileged: d.Spec.Privileged}})
}

// projectCopy is a deep copy, for comparing with after a request was decoded over the original.
func projectCopy(p *store.Project) *store.Project {
	var c store.Project
	b, _ := json.Marshal(p)
	json.Unmarshal(b, &c)
	return &c
}

// noteMissingProtections records in the activity log that a device's agent is too old to apply the
// protections a project asks for. The deployment still runs: an outage would be worse.
func (s *Server) noteMissingProtections(ctx context.Context, d *store.Device, spec *api.DeploySpec) {
	if spec.Protections != nil && !hasCap(d, api.CapProtections) {
		spec.Protections = nil
		s.event(ctx, d.ID, "info", "deployment.unprotected", fmt.Sprintf("%s is deployed without its container protections until the agent on %s is updated", spec.Service, d.Name))
	}
}

// mayUseHostAccess reports whether the caller is an administrator.
func mayUseHostAccess(r *http.Request) bool {
	id := identityFrom(r)
	return id != nil && id.Role == store.RoleAdmin
}

// hostAccessAllowed decides whether the caller may save a project that uses want, given what
// the stored project already uses. Operators may keep what is already there but not add or change any.
func hostAccessAllowed(r *http.Request, had, want []string) bool {
	if mayUseHostAccess(r) {
		return true
	}
	have := map[string]bool{}
	for _, h := range had {
		have[h] = true
	}
	for _, w := range want {
		if !have[w] {
			return false
		}
	}
	return true
}

// networkAccessLines lists each copy's own address in plain words, naming the copy by its device,
// for example "Claude (main): own address 192.168.5.2, device access address 192.168.5.250".
func (s *Server) networkAccessLines(ctx context.Context, p *store.Project) []string {
	line := func(deviceID, role string, d *api.DedicatedIP) string {
		name := "A removed device"
		if dev, err := s.store.GetDevice(ctx, deviceID); err == nil {
			name = dev.Name
		}
		own := "own address from DHCP"
		if d.Mode == api.DedicatedStatic {
			own = "own address " + d.IP
		}
		out := fmt.Sprintf("%s (%s): %s", name, role, own)
		if d.HostIP != "" {
			out += ", device access address " + d.HostIP
		}
		if d.VLAN > 0 {
			out += fmt.Sprintf(", VLAN %d", d.VLAN)
		}
		return out
	}
	var out []string
	if d := p.Runtime.Dedicated; d != nil {
		out = append(out, line(p.DeviceID, "main", d))
	}
	var ids []string
	for id, d := range p.Runtime.CopyAddresses {
		if d != nil {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		out = append(out, line(id, "replica", p.Runtime.CopyAddresses[id]))
	}
	return out
}
