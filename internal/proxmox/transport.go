package proxmox

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/bigjakk/nexara/internal/castore"
	"github.com/bigjakk/nexara/internal/netguard"
)

// NormalizeFingerprint puts a certificate fingerprint into the form the TLS
// verifier compares: lowercase hex with any colon separators removed.
//
// Both shapes are in circulation. Proxmox reports and stores fingerprints as
// uppercase colon-separated hex ("AA:BB:…") — that is what reaches
// clusters.tls_fingerprint and nodes.ssl_fingerprint — while
// formatFingerprint derives "aabb…" in memory from the presented certificate.
// Exported so anything asking "are these the same certificate?" asks it the
// way buildHTTPClient's verifier does, rather than reimplementing the rule and
// drifting from it.
//
// Deliberately no TrimSpace: the verifier does not trim either, and a health
// check that is more forgiving than the code that actually rejects the
// connection would report agreement where the handshake will still fail.
func NormalizeFingerprint(fp string) string {
	return strings.ToLower(strings.ReplaceAll(fp, ":", ""))
}

// buildHTTPClient constructs the hardened HTTP client every Proxmox client
// shares: the SSRF dial guard (through guardedDialer), TLS fingerprint pinning
// with session tickets disabled, and redirect refusal.
//
// This is the SOLE owner of those settings. Constructing a second
// http.Transport or http.Client elsewhere in this package would silently fork
// the hardening — the next person to tighten one copy would not know the other
// existed. TestGuard_SingleTransportConstructor pins that invariant.
//
// The returned *tls.Config is the same one installed on the transport; callers
// keep it because the console websocket dialer needs to reuse it.
//
// dialTimeout bounds the TCP connect alone; zero gives it timeout, the whole
// request's bound, which is what every client but the cached PVE ones keeps
// (see cachedDialTimeout).
func buildHTTPClient(tlsFingerprint string, timeout, dialTimeout time.Duration) (*http.Client, *tls.Config) {
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	if dialTimeout == 0 {
		dialTimeout = timeout
	}

	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    castore.Roots(),
	}

	if tlsFingerprint != "" {
		expected := NormalizeFingerprint(tlsFingerprint)

		tlsCfg.InsecureSkipVerify = true //nolint:gosec // Custom VerifyPeerCertificate provides fingerprint verification
		// Disable TLS session tickets to ensure VerifyPeerCertificate is called on every connection.
		// Without this, resumed sessions could bypass fingerprint verification (gosec G123).
		tlsCfg.SessionTicketsDisabled = true
		tlsCfg.VerifyPeerCertificate = func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return fmt.Errorf("proxmox: server presented no certificates")
			}
			actual := formatFingerprint(rawCerts[0])
			if actual != expected {
				return fmt.Errorf("proxmox: TLS fingerprint mismatch: got %s, want %s", actual, expected)
			}
			return nil
		}
	}

	transport := &http.Transport{
		TLSClientConfig:     tlsCfg,
		DialContext:         guardedDialer(dialTimeout).DialContext,
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     90 * time.Second,
	}

	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		// Surface any redirect as a caller-visible error rather than
		// silently following. Proxmox API endpoints don't legitimately
		// 3xx — a redirect almost certainly means a misconfigured
		// reverse-proxy or a hostile upstream; either way the safe
		// posture is to stop. Go's stdlib already strips Authorization
		// on cross-host redirects, but turning the redirect into a
		// caller error also defeats the case where a redirect lands on
		// a same-host different-path endpoint that would still observe
		// the bearer.
		//
		// This matters more for ticketAuth than it ever did for tokenAuth:
		// a PVE ticket rides in a Cookie header, and cookies are the one
		// credential class where "just don't follow it" is the only
		// defence we control.
		CheckRedirect: refuseRedirect,
		// Jar stays nil deliberately. A cookie jar would outlive the
		// request and could re-attach a PVE ticket to a host it was
		// never minted for.
		Jar: nil,
	}, tlsCfg
}

// VerifiedFingerprint is the SHA-256 of the certificate the host at baseURL serves now, in
// Proxmox's own form, once a CA Nexara trusts has vouched for it. It is for handing to a Proxmox
// node that is to connect there itself: the node does not know the CAs imported into Nexara. No
// credential is sent.
func VerifiedFingerprint(ctx context.Context, baseURL string) (string, error) {
	client, _ := buildHTTPClient("", 15*time.Second, cachedDialTimeout)
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/api2/json/version", nil)
	if err != nil {
		return "", fmt.Errorf("proxmox: read the served certificate: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("proxmox: read the served certificate: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
		return "", fmt.Errorf("proxmox: %s served no certificate", req.URL.Host)
	}
	return castore.Fingerprint(resp.TLS.PeerCertificates[0]), nil
}

// guardedDialer is the net.Dialer every connection this package opens is made
// with, and the sole owner of the SSRF dial guard: buildHTTPClient's transport
// connects through it, and so does the console websocket dialer
// (consoleDialer, console.go). A third way of connecting that built its own
// dialer would skip the guard without anything saying so.
// TestGuard_SingleTransportConstructor catches the shapes one would most
// likely take — a dialer, transport or client built here, a type declared
// around one, a default client or a standard-library dial function used here —
// but it reads syntax, not types, so it is a tripwire rather than a proof.
// timeout bounds the connect alone; zero leaves it to the context the dial is
// given.
func guardedDialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
		// Block dialing to cloud metadata, multicast, broadcast, Class E,
		// or unspecified IPs even if DNS resolves to one (rebinding defence).
		Control: netguard.DialControlSSRFGuard,
	}
}

// requestAuth injects credentials into one outbound Proxmox request.
//
// Implementations must be safe for concurrent use: a cached *Client is shared
// across every goroutine serving a cluster. The two long-lived implementations
// (tokenAuth, noAuth) are immutable values, which satisfies that trivially.
type requestAuth interface {
	apply(req *http.Request)
}

// tokenAuth is the API-token mode used by every cached client: a static
// Authorization header, identical to what this package has always sent.
type tokenAuth struct {
	header string
}

func (t tokenAuth) apply(req *http.Request) {
	req.Header.Set("Authorization", t.header)
}

// ticketAuth is the PVEAuthCookie mode, used only by BootstrapClient during
// cluster onboarding. POST /access/ticket sets `allowtoken => 0` in the PVE
// source, so minting a token has no API-token alternative — a ticket is the
// only way in.
type ticketAuth struct {
	ticket string
	csrf   string
}

func (t ticketAuth) apply(req *http.Request) {
	// AddCookie rather than a raw Header.Set, and no cookie Jar on the
	// client: the ticket must not outlive this request.
	//
	// gosec G124 wants Secure/HttpOnly/SameSite here, but those are
	// Set-Cookie directives a server sends to a browser. This is an outbound
	// request cookie, where they carry no meaning and net/http would not emit
	// them. Confidentiality comes from the pinned TLS transport; refuseRedirect
	// is what stops the ticket reaching a host it was never minted for.
	req.AddCookie(&http.Cookie{Name: "PVEAuthCookie", Value: t.ticket}) //nolint:gosec // G124: outbound request cookie, not a Set-Cookie response

	// PVE requires CSRFPreventionToken on every state-changing request made
	// with cookie auth. Deciding it here, from req.Method, rather than in
	// each do* helper means a future helper cannot forget it.
	switch req.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
	default:
		req.Header.Set("CSRFPreventionToken", t.csrf)
	}
}

// noAuth carries the single unauthenticated request this package makes:
// POST /access/ticket itself, which is what produces a ticketAuth.
type noAuth struct{}

func (noAuth) apply(*http.Request) {}
