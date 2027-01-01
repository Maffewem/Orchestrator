package agent

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Maffewem/Orchestrator/internal/api"
)

// hostPath resolves a host file, honouring HostRoot when the agent runs in a container
// with the host filesystem mounted (e.g. -v /:/host:ro).
func (a *Agent) hostPath(p string) string {
	if a.cfg.HostRoot == "" {
		return p
	}
	return filepath.Join(a.cfg.HostRoot, p)
}

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.TrimRight(string(b), "\x00"))
}

// osRelease returns PRETTY_NAME from os-release, e.g. "Debian GNU/Linux 12 (bookworm)".
func osRelease(path string) string {
	for _, line := range strings.Split(readTrim(path), "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return ""
}

func (a *Agent) hostInfo() api.HostInfo {
	h := api.HostInfo{
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		CPUs:         runtime.NumCPU(),
		AgentVersion: Version,
		InContainer:  InContainer(),
		Capabilities: []string{api.CapBackup, api.CapUpdate, api.CapProxy, api.CapProxyDNS, api.CapPreview, api.CapStream, api.CapInspect, api.CapFileStore, api.CapFileFetch, api.CapCompose, api.CapTunnel, api.CapTunnelUpdate, api.CapDiscover, api.CapServerInstall, api.CapStats, api.CapFence, api.CapDisks, api.CapImages, api.CapLimits, api.CapDockerGC, api.CapHWMetrics, api.CapPower, api.CapThermal, api.CapBladeInstall, api.CapWorkspace, api.CapProtections},
		Server:       strings.TrimRight(a.server(), "/"),
	}
	if a.cfg.MonitorOnly {
		// Nothing that needs Docker, a proxy, backups or disks is offered, so the server never asks for it.
		h.MonitorOnly = true
		h.Capabilities = monitorCaps()
	}
	h.Capabilities = append(h.Capabilities, hardwareCaps()...)
	if meshSupported(runtime.GOOS, runtime.GOARCH) && !a.cfg.MonitorOnly {
		h.Capabilities = append(h.Capabilities, api.CapMesh)
	}
	if runtime.GOOS == "linux" && !h.InContainer && !a.cfg.MonitorOnly {
		// A dedicated address needs the agent to speak on the device's own LAN.
		h.Capabilities = append(h.Capabilities, api.CapDedicatedIP, api.CapDedicatedVLAN, api.CapDedicatedDHCPRaw, api.CapDedicatedRelease)
	}
	if a.cfg.HostRoot != "" {
		h.Hostname = readTrim(a.hostPath("/etc/hostname"))
	}
	if h.Hostname == "" {
		h.Hostname, _ = os.Hostname()
	}
	if runtime.GOOS == "linux" {
		h.Platform = osRelease(a.hostPath("/etc/os-release"))
		h.Kernel = readTrim("/proc/sys/kernel/osrelease")
		// Raspberry Pis (and most ARM boards) name themselves here.
		h.Model = readTrim("/proc/device-tree/model")
		h.MemoryTotal = meminfo()["MemTotal"]
	}
	h.Addresses = addresses()
	h.MeshIP = meshIP()
	h.ServerVia = a.serverVia()
	h.Network = a.network()
	h.Tunnel = a.tunnelInfo()
	h.Power = a.powerSource()
	h.Identify = a.identifyInfo()
	return h
}

// addresses lists the device's non-loopback IPv4 addresses (host networking only, when
// the agent runs in a container).
func addresses() []string {
	var out []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 ||
			strings.HasPrefix(ifc.Name, "docker") || strings.HasPrefix(ifc.Name, "br-") || strings.HasPrefix(ifc.Name, "veth") || strings.HasPrefix(ifc.Name, "orch-") || strings.HasPrefix(ifc.Name, meshIface) {
			// orch-* are the interfaces the agent manages itself (worker access, networks).
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
				out = append(out, ipn.IP.String())
			}
		}
	}
	return out
}
