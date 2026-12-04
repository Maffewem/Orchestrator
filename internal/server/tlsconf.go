package server

import (
	"crypto/tls"
	"os"
	"strings"
)

// hardenTLS applies the server's TLS policy to a config: TLS 1.3 only (ORCH_TLS_MIN_VERSION=1.2
// relaxes this for old clients) and no CurvePreferences override.
//
// CurvePreferences is deliberately left unset. Go's default key-exchange list leads with the
// hybrid post-quantum group X25519MLKEM768 (ML-KEM-768, FIPS 203, combined with X25519) and
// falls back to classical curves only for clients that don't offer it. Setting the field would
// silently drop the hybrid groups, so tlsconf_test.go fails if that ever happens.
func hardenTLS(c *tls.Config) *tls.Config {
	c.MinVersion = tls.VersionTLS13
	if strings.TrimSpace(os.Getenv("ORCH_TLS_MIN_VERSION")) == "1.2" {
		c.MinVersion = tls.VersionTLS12
	}
	return c
}
