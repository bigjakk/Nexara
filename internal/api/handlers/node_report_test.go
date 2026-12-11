package handlers

import (
	"strings"
	"testing"
)

// TestNodeReportFilename pins the sanitising of a node name that is about to
// be interpolated into a Content-Disposition header.
//
// The node name comes from the URL, so a name carrying a quote or a CRLF would
// otherwise break out of the quoted filename and append headers of the
// attacker's choosing to the response. The function folds everything outside
// [A-Za-z0-9._-] to "-", so the assertions below are written as "no character
// outside the safe set survives" rather than as a list of blocked characters —
// a new dangerous character in a future header spec is already covered.
func TestNodeReportFilename(t *testing.T) {
	tests := []struct {
		name     string
		node     string
		contains string // expected in the middle of the filename
	}{
		{name: "ordinary node name", node: "pve-01", contains: "pve-01"},
		{name: "dots and underscores survive", node: "pve_01.lab", contains: "pve_01.lab"},
		{name: "quote is folded", node: `pve"01`, contains: "pve-01"},
		{name: "CRLF header injection is folded", node: "pve\r\nX-Evil: 1", contains: "pve--X-Evil--1"},
		{name: "path traversal is folded", node: "../../etc/passwd", contains: "etc-passwd"},
		{name: "spaces are folded", node: "my node", contains: "my-node"},
		{name: "unicode is folded", node: "pve-ölnöde", contains: "pve-"},
		{name: "empty falls back", node: "", contains: "node"},
		{name: "all-unsafe falls back", node: "///", contains: "node"},
	}

	const safe = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_."

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := nodeReportFilename(tt.node)

			for _, r := range got {
				if !strings.ContainsRune(safe, r) {
					t.Errorf("nodeReportFilename(%q) = %q: contains unsafe rune %q", tt.node, got, r)
				}
			}
			if !strings.HasPrefix(got, "nexara-report-") {
				t.Errorf("nodeReportFilename(%q) = %q: want prefix nexara-report-", tt.node, got)
			}
			if !strings.HasSuffix(got, ".txt") {
				t.Errorf("nodeReportFilename(%q) = %q: want suffix .txt", tt.node, got)
			}
			if !strings.Contains(got, tt.contains) {
				t.Errorf("nodeReportFilename(%q) = %q: want it to contain %q", tt.node, got, tt.contains)
			}
		})
	}
}

// TestNodeReportFilenameHasTimestampSuffix guards the timestamp. Downloading
// the same node's report twice must not produce two files the browser silently
// overwrites — the second is usually the one being compared against the first.
// This asserts the suffix's shape, not that two calls differ: the format has
// second granularity, so two calls in the same second legitimately collide.
func TestNodeReportFilenameHasTimestampSuffix(t *testing.T) {
	got := nodeReportFilename("pve-01")
	parts := strings.Split(strings.TrimSuffix(got, ".txt"), "-")
	// nexara, report, pve, 01, <date>, <time>
	if len(parts) < 3 {
		t.Fatalf("nodeReportFilename = %q: expected a timestamp suffix", got)
	}
	stamp := parts[len(parts)-2] + "-" + parts[len(parts)-1]
	if len(stamp) != len("20060102-150405") {
		t.Errorf("nodeReportFilename = %q: timestamp %q is not YYYYMMDD-HHMMSS", got, stamp)
	}
}

// TestRedactPVEReport proves each rule masks its secret in its own command's
// output, and leaves the same words elsewhere (and the notes, for a manager).
func TestRedactPVEReport(t *testing.T) {
	t.Parallel()
	const ceph = "# ceph config dump\n" +
		"WHO     MASK  LEVEL     OPTION                  VALUE       RO\n" +
		"global        advanced  auth_service_key        cephsecret\n" +
		"global        advanced  osd_max_backfills       3\n"
	for _, tt := range []struct {
		name, in string
		manager  bool
		gone     []string
		kept     []string
	}{
		{"subscription", "# pvesubscription get\nkey: pve2c-0123456789\nserverid: 0123456789ABCDEF\nstatus: active\n# pveversion\nkey: kept",
			true, []string{"pve2c-0123456789", "0123456789ABCDEF"}, []string{"status: active", "key: kept"}},
		{"url credentials", "deb https://user:hunter2@repo.example.com/pve main", true, []string{"hunter2"}, []string{"repo.example.com"}},
		{"cipassword", "# cat /etc/pve/qemu-server/9001.conf\ncipassword: plainpw\ncores: 2", true, []string{"plainpw"}, []string{"cores: 2"}},
		{"cipassword after a note that reads as a header", "# cat /etc/pve/qemu-server/9001.conf\n# note\ncipassword: plainpw\n[snap]\n cipassword: snappw",
			true, []string{"plainpw", "snappw"}, nil},
		{"sdn tokens", "# cat /etc/pve/sdn/ipams.cfg\nphpipam: ipam01\n\ttoken ipamtoken\n\turl https://192.0.2.9\n# cat /etc/pve/sdn/dns.cfg\npowerdns: dns01\n\tkey dnskey\n",
			true, []string{"ipamtoken", "dnskey"}, []string{"url https://192.0.2.9"}},
		{"env and mount options", "# cat /etc/pve/lxc/9002.conf\nlxc.environment.db: DB_PASSWORD=envpw\nmp0: x,mountoptions=noatime;password=mountpw,size=1G",
			true, []string{"envpw", "mountpw"}, []string{"noatime", "size=1G"}},
		{"ceph options", ceph, true, []string{"cephsecret"}, []string{"osd_max_backfills"}},
		{"notes withheld", "# cat /etc/pve/datacenter.cfg\n#dc note\n#second\nkeyboard: en-us\n\n\n# cat /etc/pve/jobs.cfg\n#kept",
			false, []string{"dc note", "second"}, []string{"keyboard: en-us", "# cat /etc/pve/jobs.cfg", "#kept"}},
		{"notes shown to a manager", "# cat /etc/pve/datacenter.cfg\n#dc note\nkeyboard: en-us", true, nil, []string{"#dc note"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := redactPVEReport(tt.in, tt.manager)
			for _, leaked := range tt.gone {
				if strings.Contains(got, leaked) {
					t.Errorf("the report still holds %q:\n%s", leaked, got)
				}
			}
			for _, kept := range tt.kept {
				if !strings.Contains(got, kept) {
					t.Errorf("the report lost %q:\n%s", kept, got)
				}
			}
		})
	}
}
