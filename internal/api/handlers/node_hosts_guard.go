package handlers

import (
	"net/netip"
	"slices"
	"strings"
)

// hostsLocalNames are the names that mean the host itself; a line giving one
// another address is as sensitive as a loopback address.
var hostsLocalNames = []string{"localhost", "localhost.localdomain", "ip6-localhost", "ip6-loopback"}

// hostsSensitiveLines is the lines of an /etc/hosts text that decide where a
// cluster member or the host itself resolves: a loopback address, or any line
// naming a member (its name, or a name under it, which is its FQDN). Each is
// normalised (comment cut off, fields joined by one space), sorted, and a
// comment-only or unrelated line is left out.
func hostsSensitiveLines(text string, members []string) []string {
	var out []string
	for line := range strings.SplitSeq(text, "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sensitive := false
		if addr, err := netip.ParseAddr(fields[0]); err == nil && addr.Unmap().IsLoopback() {
			sensitive = true
		}
		for _, name := range fields[1:] {
			name = strings.ToLower(strings.TrimSuffix(name, "."))
			if slices.Contains(hostsLocalNames, name) {
				sensitive = true
			}
			for _, m := range members {
				if m = strings.ToLower(m); name == m || strings.HasPrefix(name, m+".") {
					sensitive = true
				}
			}
		}
		if sensitive {
			out = append(out, strings.Join(fields, " "))
		}
	}
	slices.Sort(out)
	return out
}

// hostsTouchMembers reports whether the edit adds, removes or changes a line
// naming a cluster member or a loopback address.
func hostsTouchMembers(before, after string, members []string) bool {
	return !slices.Equal(hostsSensitiveLines(before, members), hostsSensitiveLines(after, members))
}
