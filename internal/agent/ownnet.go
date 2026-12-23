package agent

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Maffewem/Orchestrator/internal/api"
)

// A network per project. Containers on Docker's default bridge can reach every port of every other
// container there, published or not. A container on a bridge of its own can't: Docker drops traffic
// between bridges. Published ports, domains and tunnels keep working because they go through the
// device's own address.

// ownNetPrefix names the networks made for one project each.
const ownNetPrefix = "orch-net-"

func ownNetwork(service string) string { return ownNetPrefix + service }

// wantsOwnNetwork reports whether spec asks for a network of its own. A named, host or dedicated
// network is a more specific choice and wins.
func wantsOwnNetwork(spec api.DeploySpec) bool {
	return spec.Protections != nil && spec.Protections.OwnNetwork && spec.Network == "" && spec.Dedicated == nil && spec.Compose == nil
}

// bridgePools are the ranges project networks are cut from. Docker's own defaults allow only about
// thirty networks and include 192.168.0.0/16, which home networks and VLANs use.
var bridgePools = []string{"10.201.0.0/16", "10.202.0.0/16", "172.29.0.0/16"}

// bridgeBits is the size of one project network: a /26 holds 61 containers.
const bridgeBits = 26

// ensureOwnNetwork creates the project's own bridge when it does not exist yet and returns its name.
func (d *Docker) ensureOwnNetwork(ctx context.Context, service string) (string, error) {
	name := ownNetwork(service)
	err := d.call(ctx, http.MethodGet, "/networks/"+url.PathEscape(name), nil, nil, nil)
	if err == nil {
		return name, nil
	}
	if !isStatus(err, http.StatusNotFound) {
		return "", err
	}
	if err := d.createBridge(ctx, name); err != nil {
		return "", fmt.Errorf("create the worker's own network: %w", err)
	}
	return name, nil
}

// removeOwnNetwork deletes a project's own network once its container is gone. It is best effort:
// Docker refuses while a running container uses the network.
func (d *Docker) removeOwnNetwork(ctx context.Context, service string) {
	d.call(context.WithoutCancel(ctx), http.MethodDelete, "/networks/"+url.PathEscape(ownNetwork(service)), nil, nil, nil)
}

// networkGrace leaves alone networks that a deployment may have made just now for a container it is
// about to create.
const networkGrace = 10 * time.Minute

// pruneOwnNetworks deletes project networks that no container uses any more, such as after a project
// was renamed or a first deployment failed. Docker itself only counts running containers as users,
// and a stopped one could not start again without its network, so stopped ones are checked here.
func (d *Docker) pruneOwnNetworks(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)
	var nets []struct {
		Name    string
		Created time.Time
	}
	if d.call(ctx, http.MethodGet, "/networks", nil, nil, &nets) != nil {
		return
	}
	var all []struct {
		HostConfig      struct{ NetworkMode string }
		NetworkSettings struct{ Networks map[string]any }
	}
	if d.call(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"1"}}, nil, &all) != nil {
		return
	}
	used := map[string]bool{}
	for _, c := range all {
		used[c.HostConfig.NetworkMode] = true
		for n := range c.NetworkSettings.Networks {
			used[n] = true
		}
	}
	for _, n := range nets {
		if strings.HasPrefix(n.Name, ownNetPrefix) && !used[n.Name] && time.Since(n.Created) > networkGrace {
			d.removeOwnNetwork(ctx, strings.TrimPrefix(n.Name, ownNetPrefix))
		}
	}
}

// createBridge makes a bridge network on a range nothing on the device uses.
func (d *Docker) createBridge(ctx context.Context, name string) error {
	body := map[string]any{"Name": name, "Driver": "bridge", "Labels": map[string]string{"orchestrator.managed": "1"}}
	used, err := d.usedRanges(ctx)
	if err != nil {
		return err
	}
	var last error
	// Another network may take the range between the look and the create, so try a few.
	for range 5 {
		sub, ok := freeRange(used, bridgePools, bridgeBits)
		if !ok {
			break
		}
		body["IPAM"] = map[string]any{"Driver": "default", "Config": []map[string]string{{"Subnet": sub.String()}}}
		if last = d.call(ctx, http.MethodPost, "/networks/create", nil, body, nil); last == nil {
			return nil
		}
		if m := strings.ToLower(last.Error()); !strings.Contains(m, "overlap") {
			return last
		}
		used = append(used, sub)
	}
	delete(body, "IPAM") // nothing free in our ranges: let Docker choose
	if err := d.call(ctx, http.MethodPost, "/networks/create", nil, body, nil); err != nil {
		return err
	}
	return nil
}

// usedRanges lists the ranges of Docker's networks, the device's interfaces and its routes.
func (d *Docker) usedRanges(ctx context.Context) ([]netip.Prefix, error) {
	var out []netip.Prefix
	add := func(s string) {
		if p, err := netip.ParsePrefix(s); err == nil && p.Addr().Is4() && p.Bits() > 0 {
			out = append(out, p.Masked())
		}
	}
	var nets []struct {
		IPAM struct {
			Config []struct{ Subnet string }
		}
	}
	if err := d.call(ctx, http.MethodGet, "/networks", nil, nil, &nets); err != nil {
		return nil, fmt.Errorf("list Docker networks: %w", err)
	}
	for _, n := range nets {
		for _, c := range n.IPAM.Config {
			add(c.Subnet)
		}
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		add(a.String())
	}
	if b, err := os.ReadFile("/proc/net/route"); err == nil {
		out = append(out, parseRoutes(string(b))...)
	}
	return out, nil
}

// freeRange returns the first range of the given size in pools that overlaps nothing in used.
func freeRange(used []netip.Prefix, pools []string, bits int) (netip.Prefix, bool) {
	for _, pool := range pools {
		p := netip.MustParsePrefix(pool)
		base := p.Addr().As4()
		start := uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3])
	next:
		for i := uint32(0); i < 1<<(bits-p.Bits()); i++ {
			n := start + i<<(32-bits)
			c := netip.PrefixFrom(netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}), bits)
			for _, u := range used {
				if u.Overlaps(c) {
					continue next
				}
			}
			return c, true
		}
	}
	return netip.Prefix{}, false
}
