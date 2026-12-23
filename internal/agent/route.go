package agent

import (
	"encoding/hex"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// parseDefaultRoute reads Linux's /proc/net/route and returns the interface and gateway of the
// lowest-metric default route. Addresses there are hexadecimal in the kernel's byte order.
func parseDefaultRoute(table string) (string, net.IP) {
	best, bestMetric := "", int64(-1)
	var gw net.IP
	for _, line := range strings.Split(table, "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err != nil || flags&0x3 != 0x3 { // route is up and uses a gateway
			continue
		}
		raw, err := hex.DecodeString(f[2])
		if err != nil || len(raw) != 4 {
			continue
		}
		metric, _ := strconv.ParseInt(f[6], 10, 64)
		if bestMetric < 0 || metric < bestMetric {
			best, bestMetric, gw = f[0], metric, net.IPv4(raw[3], raw[2], raw[1], raw[0])
		}
	}
	return best, gw
}

// parseRoutes returns the destination ranges in Linux's /proc/net/route, without the default route.
func parseRoutes(table string) []netip.Prefix {
	var out []netip.Prefix
	for _, line := range strings.Split(table, "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 8 || f[7] == "00000000" {
			continue
		}
		dst, err1 := hex.DecodeString(f[1])
		mask, err2 := hex.DecodeString(f[7])
		if err1 != nil || err2 != nil || len(dst) != 4 || len(mask) != 4 {
			continue
		}
		ones, _ := net.IPv4Mask(mask[3], mask[2], mask[1], mask[0]).Size()
		out = append(out, netip.PrefixFrom(netip.AddrFrom4([4]byte{dst[3], dst[2], dst[1], dst[0]}), ones).Masked())
	}
	return out
}
