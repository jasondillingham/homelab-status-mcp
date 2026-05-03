package sslcheck

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSplitHostPort(t *testing.T) {
	cases := []struct {
		in       string
		wantHost string
		wantPort int
		wantErr  bool
	}{
		{"example.com", "example.com", 443, false},
		{"example.com:8443", "example.com", 8443, false},
		{"  example.com  ", "example.com", 443, false},
		{"localhost:8080", "localhost", 8080, false},
		{"", "", 0, true},
		{"example.com:not-a-port", "", 0, true},
		// IPv6 with brackets is supported by net.SplitHostPort
		{"[::1]:443", "::1", 443, false},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			host, port, err := SplitHostPort(c.in)
			if c.wantErr {
				if err == nil {
					t.Errorf("expected error for %q, got host=%q port=%d", c.in, host, port)
				}
				return
			}
			if err != nil {
				t.Fatalf("SplitHostPort(%q): %v", c.in, err)
			}
			if host != c.wantHost {
				t.Errorf("host = %q, want %q", host, c.wantHost)
			}
			if port != c.wantPort {
				t.Errorf("port = %d, want %d", port, c.wantPort)
			}
		})
	}
}

// TestCheckAgainstSelfSignedServer runs a real TLS handshake against an
// httptest.NewTLSServer (which uses a self-signed cert) and verifies our
// Check function captures the right details: cert chain populated, leaf
// expiry computed, IsSelfSigned correctly flagged.
func TestCheckAgainstSelfSignedServer(t *testing.T) {
	srv := httptest.NewTLSServer(nil)
	defer srv.Close()

	// Pull host:port out of the server URL.
	u := strings.TrimPrefix(srv.URL, "https://")
	host, portStr, err := net.SplitHostPort(u)
	if err != nil {
		t.Fatalf("split server URL: %v", err)
	}
	var port int
	if _, err := scanPort(portStr, &port); err != nil {
		t.Fatalf("parse port: %v", err)
	}

	result := Check(context.Background(), host, port)
	if !result.OK {
		t.Fatalf("Check failed: %s", result.Error)
	}
	if len(result.Certificates) == 0 {
		t.Fatal("expected at least one certificate in chain")
	}
	leaf := result.Certificates[0]
	if leaf.NotAfter == "" {
		t.Error("leaf NotAfter is empty")
	}
	if leaf.SignatureAlgo == "" {
		t.Error("leaf SignatureAlgo is empty")
	}
	if !leaf.IsSelfSigned {
		t.Error("httptest.NewTLSServer uses a self-signed cert; IsSelfSigned should be true")
	}
	if leaf.Expired {
		t.Error("the test cert isn't expired")
	}
	if result.LeafExpiryDays != leaf.DaysUntilExpiry {
		t.Errorf("LeafExpiryDays (%d) != leaf.DaysUntilExpiry (%d)", result.LeafExpiryDays, leaf.DaysUntilExpiry)
	}
}

// TestCheckExpiredCert generates a deliberately-expired cert, fronts it with
// a tls.Listener, and verifies our Check function flags it as Expired with
// the correct sign on DaysUntilExpiry (negative for past).
func TestCheckExpiredCert(t *testing.T) {
	ln, host, port := newTLSListenerWithExpiredCert(t)
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		// Force the handshake then close.
		_ = conn.(*tls.Conn).Handshake()
		conn.Close()
	}()

	result := Check(context.Background(), host, port)
	if !result.OK {
		t.Fatalf("Check failed (we use InsecureSkipVerify so even expired should connect): %s", result.Error)
	}
	if len(result.Certificates) == 0 {
		t.Fatal("expected a cert in the chain")
	}
	leaf := result.Certificates[0]
	if !leaf.Expired {
		t.Error("expected Expired=true on the past-NotAfter cert")
	}
	if leaf.DaysUntilExpiry >= 0 {
		t.Errorf("DaysUntilExpiry should be negative for an expired cert, got %d", leaf.DaysUntilExpiry)
	}
}

// TestCheckUnreachableHost confirms a dial failure produces an OK=false
// result with a populated Error (rather than panicking or hanging).
func TestCheckUnreachableHost(t *testing.T) {
	// 127.0.0.0/8 is loopback; 127.255.255.255 with an arbitrary high port
	// should refuse fast on most systems.
	result := Check(context.Background(), "127.255.255.255", 1)
	if result.OK {
		t.Errorf("expected OK=false on unreachable host; got %+v", result)
	}
	if result.Error == "" {
		t.Error("expected non-empty Error on unreachable host")
	}
}

// scanPort is a tiny string-to-int helper so the test file doesn't depend
// on importing strconv just for one Atoi.
func scanPort(s string, port *int) (int, error) {
	v := 0
	mult := 1
	for i := len(s) - 1; i >= 0; i-- {
		ch := s[i]
		if ch < '0' || ch > '9' {
			return 0, &portError{got: s}
		}
		v += int(ch-'0') * mult
		mult *= 10
	}
	*port = v
	return 1, nil
}

type portError struct{ got string }

func (e *portError) Error() string { return "invalid port: " + e.got }

// newTLSListenerWithExpiredCert spins up a TCP listener wrapped in TLS using
// a self-signed cert whose NotAfter is in the past. Returns the listener
// plus host and port so Check can be aimed at it.
func newTLSListenerWithExpiredCert(t *testing.T) (net.Listener, string, int) {
	t.Helper()

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(42),
		Subject:      pkix.Name{CommonName: "expired.test"},
		NotBefore:    time.Now().Add(-48 * time.Hour),
		NotAfter:     time.Now().Add(-24 * time.Hour), // expired yesterday
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost", "expired.test"},
	}
	derBytes, err := x509.CreateCertificate(rand.Reader, template, template, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}

	tlsCert := tls.Certificate{
		Certificate: [][]byte{derBytes},
		PrivateKey:  priv,
	}

	cfg := &tls.Config{Certificates: []tls.Certificate{tlsCert}}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatalf("tls.Listen: %v", err)
	}

	hp := ln.Addr().String()
	host, portStr, _ := net.SplitHostPort(hp)
	var port int
	scanPort(portStr, &port)
	return ln, host, port
}
