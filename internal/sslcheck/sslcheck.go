// Package sslcheck dials a TLS endpoint, reads the server's certificate
// chain, and returns expiry / subject / issuer info. Designed for "is
// anything about to break?" homelab observability — NOT for security
// validation. We deliberately use InsecureSkipVerify=true so the dial
// completes even on expired or self-signed certs (those are exactly the
// cases an operator wants to know about).
package sslcheck

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"strings"
	"time"
)

// CertInfo summarizes one certificate from the chain.
type CertInfo struct {
	Subject          string   `json:"subject"`
	Issuer           string   `json:"issuer"`
	SerialNumber     string   `json:"serial_number,omitempty"`
	NotBefore        string   `json:"not_before"`
	NotAfter         string   `json:"not_after"`
	DaysUntilExpiry  int      `json:"days_until_expiry"`
	DNSNames         []string `json:"dns_names,omitempty"`
	IsCA             bool     `json:"is_ca,omitempty"`
	IsSelfSigned     bool     `json:"is_self_signed,omitempty"`
	SignatureAlgo    string   `json:"signature_algorithm,omitempty"`
	Expired          bool     `json:"expired,omitempty"`
	NotYetValid      bool     `json:"not_yet_valid,omitempty"`
}

// HostResult bundles one target's check outcome.
type HostResult struct {
	Host        string     `json:"host"`
	Port        int        `json:"port"`
	OK          bool       `json:"ok"`
	Error       string     `json:"error,omitempty"`
	Certificates []CertInfo `json:"certificates,omitempty"`
	// LeafExpiry is the leaf cert's days_until_expiry — pulled to the top
	// level so callers can scan a list of HostResults at a glance without
	// digging into the chain.
	LeafExpiryDays int `json:"leaf_expiry_days,omitempty"`
}

// Check dials host:port via TLS and returns the cert chain summary. The
// dial timeout is short (8s) so a list of N hosts doesn't take minutes
// when one is unreachable.
func Check(ctx context.Context, host string, port int) HostResult {
	if port == 0 {
		port = 443
	}
	out := HostResult{Host: host, Port: port}

	dialer := &net.Dialer{Timeout: 8 * time.Second}
	addr := fmt.Sprintf("%s:%d", host, port)

	// InsecureSkipVerify=true so the handshake completes on expired /
	// self-signed / hostname-mismatched certs. We're observing, not
	// trusting — those are exactly the cases that warrant a finding.
	cfg := &tls.Config{
		InsecureSkipVerify: true,
		ServerName:         host,
	}
	conn, err := tls.DialWithDialer(dialer, "tcp", addr, cfg)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	defer conn.Close()

	state := conn.ConnectionState()
	now := time.Now().UTC()
	for _, cert := range state.PeerCertificates {
		days := int(cert.NotAfter.Sub(now).Hours() / 24)
		ci := CertInfo{
			Subject:         cert.Subject.String(),
			Issuer:          cert.Issuer.String(),
			SerialNumber:    cert.SerialNumber.String(),
			NotBefore:       cert.NotBefore.UTC().Format(time.RFC3339),
			NotAfter:        cert.NotAfter.UTC().Format(time.RFC3339),
			DaysUntilExpiry: days,
			DNSNames:        cert.DNSNames,
			IsCA:            cert.IsCA,
			IsSelfSigned:    isSelfSigned(cert),
			SignatureAlgo:   cert.SignatureAlgorithm.String(),
			Expired:         now.After(cert.NotAfter),
			NotYetValid:     now.Before(cert.NotBefore),
		}
		out.Certificates = append(out.Certificates, ci)
	}

	if len(out.Certificates) > 0 {
		out.LeafExpiryDays = out.Certificates[0].DaysUntilExpiry
		out.OK = true
	}
	return out
}

// isSelfSigned reports whether a cert's issuer matches its own subject.
func isSelfSigned(c *x509.Certificate) bool {
	return c.Subject.String() == c.Issuer.String()
}

// SplitHostPort parses an input like "example.com" or "example.com:8443"
// or "host:port:weird" into host + port. Returns an error if the port
// isn't a valid number. Default port 443 if no colon is present.
func SplitHostPort(input string) (string, int, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", 0, fmt.Errorf("empty input")
	}
	if !strings.Contains(input, ":") {
		return input, 443, nil
	}
	host, portStr, err := net.SplitHostPort(input)
	if err != nil {
		return "", 0, fmt.Errorf("invalid host:port %q: %w", input, err)
	}
	var port int
	if _, err := fmt.Sscanf(portStr, "%d", &port); err != nil {
		return "", 0, fmt.Errorf("invalid port %q: %w", portStr, err)
	}
	return host, port, nil
}
