package proxmox

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// cephECKeys is $ec_format of pve-manager PVE/API2/Ceph/Pool.pm: k and m are
// required integers (minimum 2 and 1), the other three optional strings.
var cephECKeys = map[string]struct {
	integer bool
	minimum int
}{
	"k":              {integer: true, minimum: 2},
	"m":              {integer: true, minimum: 1},
	"failure-domain": {},
	"device-class":   {},
	"profile":        {},
}

// pveIntegerRe is PVE's integer check (PVE::JSONSchema).
var pveIntegerRe = regexp.MustCompile(`^[+-]?\d+$`)

// ValidateCephErasureCoding checks an erasure-coding property string the way
// pve-common's parse_property_string does against $ec_format: split on commas
// (no quoting), blank parts skipped, a newline in a part refused, each part
// "key=value" with nothing trimmed and a non-empty value, known keys only,
// each once, k and m present and within their minimum. Whether a named
// profile exists is Proxmox's to answer.
func ValidateCephErasureCoding(s string) error {
	seen := map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		if strings.Contains(part, "\n") {
			return fmt.Errorf("%w: erasure-coding: a newline is not allowed", ErrInvalidInput)
		}
		key, value, ok := strings.Cut(part, "=")
		if !ok || key == "" || value == "" {
			return fmt.Errorf("%w: erasure-coding: unable to parse %q, expected key=value", ErrInvalidInput, part)
		}
		spec, known := cephECKeys[key]
		if !known {
			return fmt.Errorf("%w: erasure-coding: invalid key %q", ErrInvalidInput, key)
		}
		if seen[key] {
			return fmt.Errorf("%w: erasure-coding: duplicate key %q", ErrInvalidInput, key)
		}
		seen[key] = true
		if !spec.integer {
			continue
		}
		if !pveIntegerRe.MatchString(value) {
			return fmt.Errorf("%w: erasure-coding: %s is not an integer", ErrInvalidInput, key)
		}
		if n, err := strconv.Atoi(value); err != nil || n < spec.minimum {
			return fmt.Errorf("%w: erasure-coding: %s must be at least %d", ErrInvalidInput, key, spec.minimum)
		}
	}
	for _, key := range []string{"k", "m"} {
		if !seen[key] {
			return fmt.Errorf("%w: erasure-coding: property %q is missing", ErrInvalidInput, key)
		}
	}
	return nil
}
