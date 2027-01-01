package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Cloudflare Mesh (formerly WARP Connector) gives each device a private address in 100.96.0.0/12
// that the other joined devices can reach wherever they are. It runs as a container on the host
// network, so the device's own services and published worker ports answer on that address.

const (
	meshName  = "orchestrator-mesh"
	meshImage = "cloudflare/mesh:latest"
	meshIface = "CloudflareWARP" // the interface the Cloudflare client creates
)

// Timings of the check made after joining; tests shorten them.
var (
	meshJoinTimeout = 90 * time.Second
	meshJoinPoll    = 3 * time.Second
)

// meshSupported reports whether Cloudflare publishes a Mesh client for this platform.
func meshSupported(goos, arch string) bool {
	return goos == "linux" && (arch == "amd64" || arch == "arm64")
}

// meshIP is this device's Mesh address, or "" when it has not joined.
var meshIP = func() string {
	ifc, err := net.InterfaceByName(meshIface)
	if err != nil || ifc.Flags&net.FlagUp == 0 {
		return ""
	}
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
			return ipn.IP.String()
		}
	}
	return ""
}

// syncMesh joins the Mesh network with the given node token, or leaves it when the token is empty.
//
// Joining changes the device's routing, so it is only kept if the device ends up with a Mesh
// address and can still reach the server over new connections. Otherwise the container is removed,
// which puts the device's networking back as it was.
func (a *Agent) syncMesh(ctx context.Context, token string) (string, error) {
	id, err := a.docker.ContainerByName(ctx, meshName)
	if err != nil {
		return "", err
	}
	if token == "" {
		if id == "" {
			return "", nil
		}
		return "", a.docker.RemoveIfExists(ctx, id)
	}
	if id == "" && meshIP() != "" {
		return "", errors.New("this device already runs a Cloudflare client of its own; remove it before joining from Orchestrator")
	}
	// Pull first: a failed download leaves the device untouched.
	if err := a.docker.Pull(ctx, meshImage, func(string) {}); err != nil {
		return "", fmt.Errorf("pull %s: %w", meshImage, err)
	}
	if id != "" {
		if err := a.docker.RemoveIfExists(ctx, id); err != nil {
			return "", err
		}
	}
	var out struct {
		ID string `json:"Id"`
	}
	if err := a.docker.call(ctx, http.MethodPost, "/containers/create", url.Values{"name": {meshName}}, meshContainer(token), &out); err != nil {
		return "", err
	}
	err = a.docker.Start(ctx, out.ID)
	var ip string
	if err == nil {
		ip, err = a.waitForMesh(ctx)
	}
	if err != nil {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if rerr := a.docker.RemoveIfExists(cctx, out.ID); rerr != nil {
			return "", fmt.Errorf("%w; removing %s also failed: %v", err, meshName, rerr)
		}
		return "", err
	}
	return ip, nil
}

// meshContainer is the container definition. SRCNAT_ENABLED must stay false: when on, the image
// adds NAT rules to the network namespace, which here is the device's own, and would rewrite the
// source of everything leaving eth0. Orchestrator routes no subnets, so it needs no NAT.
func meshContainer(token string) map[string]any {
	return map[string]any{
		"Image":  meshImage,
		"Env":    []string{"MESH_NODE_TOKEN=" + token, "SRCNAT_ENABLED=false"},
		"Labels": map[string]string{"orchestrator.role": "mesh"},
		"HostConfig": map[string]any{
			"NetworkMode":   "host",
			"CapAdd":        []string{"NET_ADMIN", "NET_RAW"},
			"Devices":       []map[string]string{{"PathOnHost": "/dev/net/tun", "PathInContainer": "/dev/net/tun", "CgroupPermissions": "rwm"}},
			"RestartPolicy": map[string]string{"Name": "unless-stopped"},
		},
	}
}

// waitForMesh waits for the Mesh address to appear, then confirms the server still answers.
func (a *Agent) waitForMesh(ctx context.Context) (string, error) {
	deadline := time.Now().Add(meshJoinTimeout)
	good := 0
	var serverErr error
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(meshJoinPoll):
		}
		ip := meshIP()
		serverErr = a.reachServer(ctx)
		if ip != "" && serverErr == nil {
			// Several in a row: routes keep settling for a few seconds after the address appears.
			if good++; good >= 3 {
				return ip, nil
			}
			continue
		}
		good = 0
		if time.Now().After(deadline) {
			if serverErr != nil {
				return "", fmt.Errorf("the server stopped answering after joining, so the join was undone: %v", serverErr)
			}
			return "", errors.New("no Mesh address appeared, so the join was undone; check `docker logs` for the token or device profile, and that /dev/net/tun exists")
		}
	}
}

// reachServer asks the server's health endpoint over a new connection, so that an already open
// one cannot hide a broken route.
func (a *Agent) reachServer(ctx context.Context) error {
	var tr *http.Transport
	if t, ok := a.http.Transport.(*http.Transport); ok {
		tr = t.Clone()
	} else {
		tr = http.DefaultTransport.(*http.Transport).Clone()
	}
	tr.DisableKeepAlives = true
	c := &http.Client{Transport: tr, Timeout: 8 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(a.server(), "/")+"/api/health", nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server answered %s", resp.Status)
	}
	return nil
}
