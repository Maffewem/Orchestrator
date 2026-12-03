package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"
)

func testCert(t *testing.T) tls.Certificate {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"localhost"}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}
}

// handshake connects a client with the given config to a server using conf and returns the
// negotiated state.
func handshake(t *testing.T, conf *tls.Config, client *tls.Config) (tls.ConnectionState, error) {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", conf)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		c.(*tls.Conn).Handshake()
	}()
	client.InsecureSkipVerify = true
	c, err := tls.Dial("tcp", ln.Addr().String(), client)
	if err != nil {
		return tls.ConnectionState{}, err
	}
	defer c.Close()
	return c.ConnectionState(), nil
}

func TestDashboardTLSNegotiatesHybridPostQuantumKeyExchange(t *testing.T) {
	t.Setenv("ORCH_TLS_MIN_VERSION", "")
	conf := hardenTLS(&tls.Config{Certificates: []tls.Certificate{testCert(t)}})
	if len(conf.CurvePreferences) != 0 {
		t.Fatal("CurvePreferences must stay unset so Go's hybrid post-quantum default applies")
	}
	// A client that offers only the hybrid group must succeed, and that group must be used.
	st, err := handshake(t, conf, &tls.Config{CurvePreferences: []tls.CurveID{tls.X25519MLKEM768}})
	if err != nil {
		t.Fatalf("hybrid-only client failed: %v", err)
	}
	if st.CurveID != tls.X25519MLKEM768 || st.Version != tls.VersionTLS13 {
		t.Fatalf("got curve %v version %x, want X25519MLKEM768 over TLS 1.3", st.CurveID, st.Version)
	}
	// A default client (what browsers and the agent use) must pick the hybrid group too.
	st, err = handshake(t, conf, &tls.Config{})
	if err != nil || st.CurveID != tls.X25519MLKEM768 {
		t.Fatalf("default client: curve %v err %v", st.CurveID, err)
	}
}

func TestDashboardTLSRejectsOldVersions(t *testing.T) {
	t.Setenv("ORCH_TLS_MIN_VERSION", "")
	conf := hardenTLS(&tls.Config{Certificates: []tls.Certificate{testCert(t)}})
	if _, err := handshake(t, conf, &tls.Config{MaxVersion: tls.VersionTLS12}); err == nil {
		t.Fatal("a TLS 1.2 client should be refused")
	}
	t.Setenv("ORCH_TLS_MIN_VERSION", "1.2")
	conf = hardenTLS(&tls.Config{Certificates: []tls.Certificate{testCert(t)}})
	if _, err := handshake(t, conf, &tls.Config{MaxVersion: tls.VersionTLS12}); err != nil {
		t.Fatalf("ORCH_TLS_MIN_VERSION=1.2 should allow TLS 1.2: %v", err)
	}
}
