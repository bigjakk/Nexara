// Package castore holds the CA certificates an administrator imported (Admin > Trusted CAs),
// which every TLS connection Nexara opens trusts beside the system's own: a directory, an SSO
// provider, a mail server, a webhook or a Proxmox node whose certificate a private CA issued.
//
// The pool is the process's, as the system's is: a client sets RootCAs to Roots(), and one kept
// for longer than a request goes through NewTransport, which follows a change. A client that sets
// neither trusts the system's CAs alone; TestGuard_EveryTLSClientTrustsTheImportedCAs finds it.
package castore

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// maxPerImport bounds what one import stores and audits.
const maxPerImport = 100

// refreshEvery is how soon a change made through another replica is followed here.
const refreshEvery = time.Minute

var (
	roots atomic.Pointer[x509.CertPool]
	// loaded is whether the CAs were set before: the first time, at the start, is no change.
	loaded atomic.Bool
	// loading keeps a slower, older read from replacing a newer one's result.
	loading sync.Mutex
)

// Roots is what to set as a tls.Config's RootCAs: the system's CAs and the imported ones, or
// nil, which Go reads as the system's, while none is imported. The pointer changes only when the
// certificates do, so a holder compares it to learn of a change.
func Roots() *x509.CertPool { return roots.Load() }

// Set makes certs the imported CAs.
func Set(certs []*x509.Certificate) {
	var pool *x509.CertPool
	if len(certs) > 0 {
		var err error
		if pool, err = x509.SystemCertPool(); err != nil {
			slog.Warn("the system's CA certificates could not be read; only the imported ones are trusted", "error", err)
			pool = x509.NewCertPool()
		}
		for _, c := range certs {
			pool.AddCert(c)
		}
	}
	msg := "trusted CA certificates changed"
	if !loaded.Swap(true) {
		msg = "trusted CA certificates loaded"
	}
	if cur := roots.Load(); cur == nil && pool == nil || cur != nil && pool != nil && cur.Equal(pool) {
		return
	}
	roots.Store(pool)
	slog.Info(msg, "imported", len(certs))
}

// Load makes the certificates list answers, each in PEM, the imported CAs. On an error the ones
// trusted now stay.
func Load(ctx context.Context, list func(context.Context) ([]string, error)) error {
	loading.Lock()
	defer loading.Unlock()
	pems, err := list(ctx)
	if err != nil {
		return fmt.Errorf("read the trusted CA certificates: %w", err)
	}
	certs := make([]*x509.Certificate, 0, len(pems))
	for _, p := range pems {
		block, _ := pem.Decode([]byte(p))
		if block == nil {
			slog.Error("a stored CA certificate is not PEM and is not trusted")
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			slog.Error("a stored CA certificate cannot be read and is not trusted", "error", err)
			continue
		}
		certs = append(certs, c)
	}
	Set(certs)
	return nil
}

// Follow loads the certificates list answers, then again every minute until ctx ends: how a
// change made through another replica gets here, and a first read that failed is made good.
func Follow(ctx context.Context, list func(context.Context) ([]string, error), logger *slog.Logger) {
	load := func() {
		readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := Load(readCtx, list); err != nil && ctx.Err() == nil {
			logger.Warn("trusted CA certificates not refreshed; the ones loaded before stay in use", "error", err)
		}
	}
	load()
	go func() {
		ticker := time.NewTicker(refreshEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				load()
			}
		}
	}()
}

// Parse reads the certificates of a PEM text an administrator wants trusted, each once. problem,
// when set, says for them why nothing of it can be taken.
//
// Besides a CA's, it takes a certificate that names itself as its issuer: a server with a
// self-signed one has no CA to import, and trusting it vouches for that server alone. That holds
// for version 3 only: Go lets a version 1 certificate, which cannot say whether it is a CA's, sign
// for any host, so none is taken. One a CA issued to a server is refused, since that is the file
// people have at hand and it would stop working when the server renews it.
func Parse(text string, now time.Time) (certs []*x509.Certificate, problem string) {
	seen := map[[sha256.Size]byte]bool{}
	n := 0
	for rest := []byte(text); ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		if strings.Contains(block.Type, "PRIVATE KEY") {
			return nil, "This holds a private key. Import the certificate alone: Nexara never needs a CA's key."
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		n++
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Sprintf("Certificate %d cannot be read (%v). A .p7b or .pfx file does not work: export the certificate as .cer.", n, err)
		}
		if n > maxPerImport {
			return nil, fmt.Sprintf("This holds more than %d certificates. Import only your own CAs.", maxPerImport)
		}
		if c.Version != 3 {
			return nil, fmt.Sprintf("%q is an X.509 version %d certificate, which does not say what it may be used for. Issue it again as version 3.",
				Name(c), c.Version)
		}
		if !IsCA(c) && !bytes.Equal(c.RawSubject, c.RawIssuer) {
			return nil, fmt.Sprintf("%q is not a CA certificate: it was issued to a server by %q. Import the certificate of %q instead.",
				Name(c), c.Issuer.String(), c.Issuer.String())
		}
		if now.After(c.NotAfter) {
			return nil, fmt.Sprintf("%q expired on %s.", Name(c), c.NotAfter.UTC().Format("2 January 2006"))
		}
		if sum := sha256.Sum256(c.Raw); !seen[sum] {
			seen[sum] = true
			certs = append(certs, c)
		}
	}
	if len(certs) == 0 {
		return nil, "No certificate found. Use a PEM or DER certificate (.pem, .crt or .cer); a .p7b or .pfx file does not work."
	}
	return certs, ""
}

// IsCA is whether c may vouch for other certificates; false for a server's self-signed one.
func IsCA(c *x509.Certificate) bool { return c.BasicConstraintsValid && c.IsCA }

// Name is what to call a certificate: its common name, or the whole subject when it has none, or
// the first name it is for when that is empty too, as Active Directory can issue a domain
// controller's.
func Name(c *x509.Certificate) string {
	if name := cmp.Or(c.Subject.CommonName, c.Subject.String()); name != "" {
		return name
	}
	if len(c.DNSNames) > 0 {
		return c.DNSNames[0]
	}
	return "a certificate with no name"
}

// Fingerprint is a certificate's SHA-256 as Proxmox and openssl write it, AA:BB:….
func Fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return strings.ReplaceAll(fmt.Sprintf("% X", sum[:]), " ", ":")
}

// Explain says, for an administrator testing a connection, what was wrong with the server's
// certificate, or "" when err is about something else. It reads the text: go-ldap keeps nothing
// else of a failed StartTLS.
func Explain(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	switch {
	case strings.Contains(text, "insecure algorithm"):
		return "The server's certificate, or its CA's, is signed with an algorithm too weak to trust, such as SHA-1. Issue it again with SHA-256."
	case strings.Contains(text, "x509: certificate signed by unknown authority"):
		return "Nexara does not trust the CA that issued the server's certificate. Import that CA's certificate under Admin > Trusted CAs."
	case strings.Contains(text, "x509: certificate has expired"):
		return "The server's certificate, or its CA's, has expired or is not valid yet."
	case strings.Contains(text, "x509: certificate is valid for"),
		strings.Contains(text, "x509: certificate is not valid for any names"),
		strings.Contains(text, "x509: certificate relies on legacy Common Name"),
		strings.Contains(text, "x509: cannot validate certificate for"):
		return "The server's certificate does not list the host in the URL among its subject alternative names. Use a name it lists."
	}
	if _, why, refused := strings.Cut(text, "tls: failed to verify certificate: "); refused {
		// In Go's words, as not every caller logs them. go-ldap puts them in brackets.
		return fmt.Sprintf("Nexara cannot verify the server's certificate (%s).", strings.TrimSuffix(why, ")"))
	}
	return ""
}

// Transport is an http.Transport for a client kept for longer than a request: it is built anew,
// and its idle connections closed, when the trusted CAs change.
type Transport struct {
	base *http.Transport

	mu   sync.Mutex
	cur  *http.Transport
	with *x509.CertPool // what cur trusts
}

// NewTransport wraps base, which is only ever copied.
func NewTransport(base *http.Transport) *Transport { return &Transport{base: base} }

func (t *Transport) current() *http.Transport {
	want := Roots()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cur == nil || t.with != want {
		if t.cur != nil {
			t.cur.CloseIdleConnections()
		}
		t.cur, t.with = t.base.Clone(), want
		if t.cur.TLSClientConfig == nil {
			t.cur.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		t.cur.TLSClientConfig.RootCAs = want
	}
	return t.cur
}

// RoundTrip implements http.RoundTripper.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.current().RoundTrip(req)
}

// CloseIdleConnections is what http.Client.CloseIdleConnections calls.
func (t *Transport) CloseIdleConnections() { t.current().CloseIdleConnections() }
