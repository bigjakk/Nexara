package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
)

// cephHealthCodePattern is PUT /cluster/ceph/health-mute/{code}'s `code`
// (pve-manager PVE/API2/Cluster/Ceph.pm; the pattern is anchored by Proxmox).
var cephHealthCodePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]+$`)

// cephTTLUnits are Ceph's duration units as that file's $CEPH_TTL_UNITS lists
// them, longest spelling first only for readability: the pattern is anchored.
const cephTTLUnits = `s|sec|seconds?|m|min|minutes?|h|hr|hours?|d|days?|w|wk|weeks?|mo|months?|y|yr|years?`

// cephTTLPattern is the `ttl` pattern: amount and unit pairs, spaces and tabs
// only between them ("1d12h", "1d 12h").
var cephTTLPattern = regexp.MustCompile(`^\d+[ \t]*(?:` + cephTTLUnits + `)(?:[ \t]*\d+[ \t]*(?:` + cephTTLUnits + `))*$`)

// SetCephHealthMute mutes or unmutes one Ceph health check through
// PUT /cluster/ceph/health-mute/{code} (pve-manager 9.2.12; Sys.Modify on /).
// ttl and sticky are sent only when muting, and only when set: Proxmox's `ttl`
// is optional (no expiry) and `sticky` defaults to 0. Unmuting sends value=0
// alone. Ceph refuses a check it does not currently raise and a zero ttl; the
// answer is a parameter error that the caller relays.
func (c *Client) SetCephHealthMute(ctx context.Context, code string, mute bool, ttl string, sticky bool) error {
	if len(code) > 64 || !cephHealthCodePattern.MatchString(code) {
		return fmt.Errorf("%w: ceph health check code %q", ErrInvalidInput, code)
	}
	form := url.Values{}
	form.Set("value", "0")
	if mute {
		form.Set("value", "1")
		if ttl != "" {
			if !cephTTLPattern.MatchString(ttl) {
				return fmt.Errorf("%w: ttl %q is not a duration such as 2h or 1d12h", ErrInvalidInput, ttl)
			}
			form.Set("ttl", ttl)
		}
		if sticky {
			form.Set("sticky", "1")
		}
	}
	if err := c.doPut(ctx, "/cluster/ceph/health-mute/"+url.PathEscape(code), form, nil); err != nil {
		return fmt.Errorf("set ceph health mute %s=%v: %w", code, mute, err)
	}
	return nil
}
