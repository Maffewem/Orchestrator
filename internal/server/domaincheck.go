package server

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"syscall"
	"time"
)

type domainCheck struct {
	Hostname string `json:"hostname"`
	URL      string `json:"url"`
	OK       bool   `json:"ok"`
	Status   int    `json:"status,omitempty"`
	// Detail says what the answer, or the lack of one, means.
	Detail string `json:"detail"`
}

var errOtherAddress = errors.New("resolves to a private address that isn't this device")

// checkAddress asks for a hostname the way a visitor would. It connects only to public addresses
// and to the device's own, so the check can't be used to look around the server's network.
func checkAddress(ctx context.Context, host string, deviceIPs []string, schemes []string, tunnel bool) domainCheck {
	client := &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
			DialContext: (&net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
				ip, _, err := net.SplitHostPort(address)
				if err != nil {
					return err
				}
				if slices.Contains(deviceIPs, ip) {
					return nil
				}
				if p := net.ParseIP(ip); p == nil || !p.IsGlobalUnicast() || isPrivateIP(ip) {
					return errOtherAddress
				}
				return nil
			}}).DialContext,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	out := domainCheck{Hostname: host}
	for _, scheme := range schemes {
		out.URL = scheme + "://" + host
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, out.URL, nil)
		if err != nil {
			out.Detail = "That address can't be checked."
			return out
		}
		req.Header.Set("User-Agent", "Orchestrator address check")
		resp, err := client.Do(req)
		if err != nil {
			out.Status, out.Detail = 0, explainCheckError(err)
			continue
		}
		n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 1))
		resp.Body.Close()
		out.Status = resp.StatusCode
		switch {
		case resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout:
			out.Detail = "The address works, but the worker behind it isn't answering. Check that it is running and that the web port is right."
		case resp.StatusCode >= 520 && resp.StatusCode <= 530:
			out.Detail = "Cloudflare answered, but it couldn't reach the worker. Check that the device's tunnel is running."
		case resp.StatusCode >= 500:
			out.OK, out.Detail = true, "The worker answered, with an error page of its own."
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			out.OK, out.Detail = true, "It answers and asks visitors to sign in."
		case tunnel && resp.StatusCode == http.StatusNotFound && n == 0:
			// cloudflared answers a hostname it has no route for with an empty 404.
			out.Detail = "Cloudflare's tunnel answers \"not found\", so it probably doesn't have a route for this address yet. That can take a minute."
		case resp.StatusCode == http.StatusNotFound:
			out.OK, out.Detail = true, "It answers, but its front page doesn't exist. That is normal for some apps."
		default:
			out.OK, out.Detail = true, "It answers."
		}
		return out
	}
	return out
}

func explainCheckError(err error) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	switch {
	case errors.Is(err, errOtherAddress):
		return "The name points at a private address that isn't this device."
	case errors.As(err, &dns):
		return "The name isn't in DNS yet. New records can take a few minutes."
	case errors.As(err, &cert), strings.Contains(err.Error(), "tls:"):
		return "It answers, but without a valid certificate yet. A new certificate can take a few minutes."
	case errors.Is(err, syscall.ECONNREFUSED):
		return "The device refused the connection, so nothing is serving this address yet."
	}
	return "Nothing answered in time."
}

// handleCheckDomain checks one of a project's own addresses: POST /api/projects/{id}/domains/check.
func (s *Server) handleCheckDomain(w http.ResponseWriter, r *http.Request) {
	p, ok := s.lookupDeviceProject(w, r)
	if !ok {
		return
	}
	var req struct {
		Hostname string `json:"hostname"`
	}
	if !decode(w, r, &req) {
		return
	}
	v, err := s.domainsView(r.Context(), p)
	if err != nil {
		s.internal(w, err)
		return
	}
	tunnel, mine := false, false
	if v.Production != nil && v.Production.Enabled && v.Production.Hostname == req.Hostname {
		mine, tunnel = true, v.Production.Tunnel
	}
	for _, d := range v.Domains {
		if d.Hostname == req.Hostname {
			mine, tunnel = true, d.Access == "tunnel"
		}
	}
	if !mine {
		writeError(w, http.StatusNotFound, "that address doesn't belong to this project")
		return
	}
	schemes := []string{"https"}
	if !tunnel {
		schemes = append(schemes, "http")
	}
	writeJSON(w, http.StatusOK, checkAddress(r.Context(), req.Hostname, v.Addresses, schemes, tunnel))
}
