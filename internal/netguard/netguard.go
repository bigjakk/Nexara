// Package netguard provides defense-in-depth SSRF guards for outbound
// network code (Proxmox API client, SSH dial, fingerprint fetch).
//
// The host-policy gate in internal/api/handlers/url_policy.go runs at
// validation time, but the actual TCP connection happens later — and DNS
// is re-resolved at that point. A hostile authoritative DNS server can
// answer with a public IP during validation and a private/metadata IP at
// connection time (the "DNS rebinding" attack). DialControlSSRFGuard is a
// net.Dialer.Control callback that re-checks the post-resolution IP before
// any packet is sent, closing the rebinding window.
//
// The dial-time guard only enforces the *always-blocked* IP classes
// (cloud metadata, broadcast, Class E, multicast, unspecified). Private and
// loopback addresses are intentionally allowed because they are legitimate
// Proxmox / SSH targets in homelab deployments.
package netguard

import (
	"fmt"
	"net"
	"net/http"
	"slices"
	"syscall"
	"time"

	"github.com/bigjakk/nexara/internal/castore"
)

// cloudMetadataIPs are the cloud metadata services' addresses: the IPv4 one AWS,
// GCP, Azure, Oracle Cloud and most Hetzner/DO setups use, AWS's and GCP's IPv6
// ones (unique-local), Alibaba Cloud's (carrier-grade NAT), Azure's WireServer, Oracle
// Cloud's legacy one, and AWS's container credential endpoints (ECS, EKS Pod Identity).
var cloudMetadataIPs = []net.IP{
	net.IPv4(169, 254, 169, 254), net.ParseIP("fd00:ec2::254"), net.ParseIP("fd20:ce::254"), net.IPv4(100, 100, 100, 200),
	net.IPv4(168, 63, 129, 16), net.IPv4(192, 0, 0, 192),
	net.IPv4(169, 254, 170, 2), net.IPv4(169, 254, 170, 23), net.ParseIP("fd00:ec2::23"),
}

// nat64 is the NAT64 well-known prefix (RFC 6052, 64:ff9b::/96), whose last four
// bytes are the IPv4 address a NAT64 gateway connects to; nat64Local is RFC 8215's
// local-use prefix (64:ff9b:1::/48), private by definition.
var (
	nat64      = &net.IPNet{IP: net.ParseIP("64:ff9b::"), Mask: net.CIDRMask(96, 128)}
	nat64Local = &net.IPNet{IP: net.ParseIP("64:ff9b:1::"), Mask: net.CIDRMask(48, 128)}
)

// ViaNAT64 is the IPv4 address an IPv6 ip carries in its last four bytes when it is a
// form that hands it on to IPv4: NAT64's well-known prefix, its local-use prefix in the
// /96 form, an IPv4-compatible address (::a.b.c.d) or an IPv4-translated one
// (::ffff:0:a.b.c.d); ip itself otherwise. Every predicate here judges that address.
func ViaNAT64(ip net.IP) net.IP {
	ip16 := ip.To16()
	if ip16 == nil || ip.To4() != nil {
		return ip
	}
	zero := func(b []byte) bool { return !slices.ContainsFunc(b, func(x byte) bool { return x != 0 }) }
	compatible := zero(ip16[:12]) && ip16[12] != 0 // :: and ::1 are not IPv4 addresses
	translated := zero(ip16[:8]) && ip16[8] == 0xff && ip16[9] == 0xff && zero(ip16[10:12])
	if nat64.Contains(ip16) || nat64Local.Contains(ip16) || compatible || translated {
		return net.IPv4(ip16[12], ip16[13], ip16[14], ip16[15])
	}
	return ip
}

// IsCloudMetadataIP reports whether ip is a cloud metadata service's address
// (cloudMetadataIPs). The IPv6 fe80::a9fe:a9fe variant is covered by the
// link-local-unicast check (which is in the warn-and-confirm class).
func IsCloudMetadataIP(ip net.IP) bool {
	ip = ViaNAT64(ip)
	for _, m := range cloudMetadataIPs {
		if ip.Equal(m) {
			return true
		}
	}
	return false
}

// cgnat is RFC 6598 carrier-grade NAT space (100.64.0.0/10): not private under
// Go's IsPrivate, but ISP-internal infrastructure.
var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}

// ipv6SiteLocal is RFC 3879's deprecated site-local space (fec0::/10), which some
// legacy IPv6 networks still use: treated as unique-local is.
var ipv6SiteLocal = &net.IPNet{IP: net.ParseIP("fec0::"), Mask: net.CIDRMask(10, 128)}

// IsCGNAT reports whether ip is in carrier-grade NAT space.
func IsCGNAT(ip net.IP) bool { return cgnat.Contains(ViaNAT64(ip)) }

// IsPrivateOrReserved reports an address no public-facing service should reach
// without the operator's confirmation: loopback, RFC 1918, IPv6 unique-local
// (fc00::/7), link-local unicast and multicast, carrier-grade NAT (100.64/10),
// IPv6 site-local (fec0::/10) and the local-use NAT64 prefix, or one of them carried
// in an IPv6 address (ViaNAT64). The one predicate every outbound policy asks.
func IsPrivateOrReserved(ip net.IP) bool {
	if nat64Local.Contains(ip) {
		return true // local use, whatever IPv4 address it carries
	}
	ip = ViaNAT64(ip)
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		cgnat.Contains(ip) || ipv6SiteLocal.Contains(ip)
}

// IsAlwaysBlocked reports whether ip belongs to a class that is never
// allowed as an outbound target: cloud metadata, IPv4 limited broadcast,
// IPv4 Class E (240.0.0.0/4), multicast, or unspecified. These have no
// legitimate Proxmox/SSH use case and are blocked even when the user
// explicitly opts into private addresses.
func IsAlwaysBlocked(ip net.IP) bool {
	if ip == nil {
		return false
	}
	ip = ViaNAT64(ip)
	if IsCloudMetadataIP(ip) {
		return true
	}
	if ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		// Limited broadcast 255.255.255.255.
		if ip4[0] == 255 && ip4[1] == 255 && ip4[2] == 255 && ip4[3] == 255 {
			return true
		}
		// Class E reserved: 240.0.0.0/4.
		if ip4[0]&0xf0 == 0xf0 {
			return true
		}
	}
	return false
}

// DialControlSSRFGuard is a net.Dialer.Control callback that fails the dial
// before any TCP packet is sent if the post-resolution IP belongs to an
// always-blocked class. Use it on every outbound dialer that operates on a
// user-influenced host name to defeat DNS rebinding.
func DialControlSSRFGuard(_ string, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		// Address came in without a port — let the dialer surface the error.
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return nil
	}
	if IsAlwaysBlocked(ip) {
		return fmt.Errorf("blocked SSRF target: %s", ip)
	}
	return nil
}

// NewHTTPClient builds an *http.Client for fetching from a fixed external
// upstream (a security feed, an upstream release index). Two properties matter
// beyond the timeout:
//
//   - Redirects are NOT followed. CheckRedirect returns ErrUseLastResponse, so
//     the caller sees the 3xx itself. For a feed that is a fail-closed signal —
//     the one host we expect to talk to should not be bouncing us elsewhere.
//     For a caller that reads the redirect deliberately (virtio-win's
//     stable-virtio/ pointer is a 301 naming the current version) it is the
//     only way to see the Location header at all.
//   - The dial-control hook re-checks the resolved IP at TCP-connect time and
//     refuses the always-blocked classes, closing the DNS-rebinding window
//     between validation and connection.
//
// The transport is built fresh rather than reusing http.DefaultTransport so the
// dial guard applies only to these outbound fetches, not to the whole binary.
// Share one client per long-lived caller: each re-fetch otherwise discards the
// keep-alive connection and pays a fresh TLS handshake.
func NewHTTPClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   DialControlSSRFGuard,
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: castore.NewTransport(transport),
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
