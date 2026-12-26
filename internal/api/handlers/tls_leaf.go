package handlers

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/castore"
	"github.com/bigjakk/nexara/internal/netguard"
)

// tlsLeafInfo is the certificate a TLS endpoint serves right now, as an
// unpinned handshake saw it.
type tlsLeafInfo struct {
	// Fingerprint is the leaf's SHA-256 in Proxmox's uppercase colon-separated form.
	Fingerprint string
	NotBefore   time.Time
	NotAfter    time.Time
	Subject     string
	Issuer      string
	// HostVerified is whether the CAs Nexara trusts (castore) vouch for the leaf as the
	// certificate of the host dialled, its name checked and the chain's intermediates
	// used: whether a client with no pinned fingerprint would accept it.
	HostVerified bool
	// PublicVerified is HostVerified by the system's CAs alone, which a Proxmox node has too.
	PublicVerified bool
}

// tlsLeaf opens a TLS connection to apiURL and reads the leaf certificate
// without trusting it: the handshake skips verification so that a certificate
// no CA vouches for can still be looked at, and the caller decides what to do
// with what it saw. It is the one dial behind the cluster fingerprint fetch and
// re-verify (dialLeafFingerprint) and the PBS server's pinned-certificate check.
//
// The caller is responsible for having already run the URL through
// validateURLFormat and enforceURLAddressPolicy — this dials whatever it is
// given. Errors come back as fiber errors ready to return.
func tlsLeaf(ctx context.Context, apiURL string) (tlsLeafInfo, error) {
	u, _ := url.Parse(apiURL)
	// url.Port(), not a colon scan: a bracketed IPv6 literal such as
	// "[2001:db8::1]" is full of colons but carries no port, so the naive
	// check never appended one and the dial failed. VerifyCertificate reaches
	// this with a stored address rather than one a human just typed, so the
	// case is no longer hypothetical.
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "443")
	}

	// Connect with InsecureSkipVerify to get the certificate regardless of CA trust.
	// The Control hook re-checks the resolved IP against the always-block set
	// so a hostile DNS authority can't redirect us to cloud metadata between
	// validation and dial.
	dialer := &tls.Dialer{
		NetDialer: &net.Dialer{
			Timeout: 10 * time.Second,
			Control: netguard.DialControlSSRFGuard,
		},
		Config: &tls.Config{
			InsecureSkipVerify: true, //nolint:gosec // Intentional: we're fetching the certificate for user verification
			MinVersion:         tls.VersionTLS12,
		},
	}
	// The dial and the handshake share one bound, as tls.DialWithDialer's timeout did.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, dialErr := dialer.DialContext(ctx, "tcp", host)
	if dialErr != nil {
		slog.Warn("fingerprint fetch: TLS dial failed", "host", u.Host, "error", dialErr)
		return tlsLeafInfo{}, fiber.NewError(fiber.StatusBadGateway, fmt.Sprintf("Failed to connect to %s (connection or TLS handshake failed)", u.Host))
	}
	defer func() { _ = conn.Close() }()

	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		return tlsLeafInfo{}, fiber.NewError(fiber.StatusBadGateway, "Server presented no TLS certificates")
	}
	certs := tlsConn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return tlsLeafInfo{}, fiber.NewError(fiber.StatusBadGateway, "Server presented no TLS certificates")
	}
	leaf := certs[0]

	return tlsLeafInfo{
		Fingerprint:  castore.Fingerprint(leaf),
		NotBefore:    leaf.NotBefore,
		NotAfter:     leaf.NotAfter,
		Subject:      leaf.Subject.String(),
		Issuer:       leaf.Issuer.String(),
		HostVerified: chainVerifiesForHost(certs, castore.Roots(), u.Hostname()),

		PublicVerified: chainVerifiesForHost(certs, nil, u.Hostname()),
	}, nil
}

// chainVerifiesForHost reports whether certs (the leaf first, then what the
// server sent after it) chain to roots as the certificate of host: the name is
// checked and the intermediates the server sent are used. A nil roots is the system's.
func chainVerifiesForHost(certs []*x509.Certificate, roots *x509.CertPool, host string) bool {
	if len(certs) == 0 {
		return false
	}
	inter := x509.NewCertPool()
	for _, c := range certs[1:] {
		inter.AddCert(c)
	}
	_, err := certs[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter, DNSName: host})
	return err == nil
}
