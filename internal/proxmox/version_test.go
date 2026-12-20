package proxmox

import "testing"

func TestParseVersion(t *testing.T) {
	tests := []struct {
		in                 string
		wMaj, wMin, wPatch int
		wOK                bool
	}{
		{"9.1.2", 9, 1, 2, true},
		{"9.1", 9, 1, 0, true},
		{"9", 9, 0, 0, true},
		{"  9.2.0  ", 9, 2, 0, true},
		{"9.1.2-3", 9, 1, 2, true}, // trailing build suffix ignored
		{"", 0, 0, 0, false},
		{"abc", 0, 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			maj, min, patch, ok := ParseVersion(tt.in)
			if maj != tt.wMaj || min != tt.wMin || patch != tt.wPatch || ok != tt.wOK {
				t.Errorf("ParseVersion(%q) = (%d,%d,%d,%v), want (%d,%d,%d,%v)",
					tt.in, maj, min, patch, ok, tt.wMaj, tt.wMin, tt.wPatch, tt.wOK)
			}
		})
	}
}

func TestVersionAtLeast(t *testing.T) {
	tests := []struct {
		name    string
		current string
		min     string
		want    bool
	}{
		{"equal major.minor", "9.1", "9.1", true},
		{"patch ge", "9.1.2", "9.1", true},
		{"patch lt", "9.1.2", "9.1.3", false},
		{"major gt", "9.0", "8.4", true},
		{"major lt", "8.4.1", "9.0", false},
		{"minor gt", "9.2", "9.1", true},
		{"minor lt", "9.1.8", "9.2", false},
		{"crs dynamic on 9.2.0", "9.2.0", CapCRSDynamic, true},
		{"crs dynamic on 9.1.8", "9.1.8", CapCRSDynamic, false},
		{"ha rules on 9.0", "9.0", CapHARules, true},
		{"empty current", "", "9.0", false},
		{"garbage current", "not-a-version", "9.0", false},
		{"full release vs minor", "9.2.1", "9.2", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := VersionAtLeast(tt.current, tt.min); got != tt.want {
				t.Errorf("VersionAtLeast(%q, %q) = %v, want %v", tt.current, tt.min, got, tt.want)
			}
		})
	}
}

// A node's stored version is the pveversion string, which VersionAtLeast alone
// cannot parse; the floors compare its pve-manager release, at patch precision.
func TestNodeVersionAtLeast(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		stored, min string
		want        bool
	}{
		{"pve-manager/9.2.30/0123abcd", CapNodeMigrateSkipConfigCheck, false},
		{"pve-manager/9.2.31/0123abcd", CapNodeMigrateSkipConfigCheck, true},
		{"pve-manager/9.3.1/0123abcd", CapNodeMigrateSkipConfigCheck, true},
		{"9.3.1", CapNodeMigrateSkipConfigCheck, true},
		{"pve-manager/8.4.14/0123abcd", CapNodeMigrateConntrack, false},
		{"", CapNodeMigrateConntrack, false},
		{"pve-manager/9.2.33/1a2b3c4d", CapNodeGuestIdentity, true},
		{"pve-manager/9.2.32/1a2b3c4d", CapNodeGuestIdentity, false},
		{"pve-manager/9.1.14/1a2b3c4d", CapCustomCPUModels, false},
		{"pve-manager/9.1.15/1a2b3c4d", CapCustomCPUModels, true},
		{"pve-manager/9.2.30/1a2b3c4d", CapNodeHAMigrateOptions, false},
		{"pve-manager/9.2.31/1a2b3c4d", CapNodeHAMigrateOptions, true},
	} {
		if got := NodeVersionAtLeast(tt.stored, tt.min); got != tt.want {
			t.Errorf("NodeVersionAtLeast(%q, %q) = %v, want %v", tt.stored, tt.min, got, tt.want)
		}
	}
}

// The rule Proxmox's bulk migrate applies without a uid: a target known to be
// older than 9.2.33 is refused unless the source is known to be older too.
func TestIdentityRefusesTarget(t *testing.T) {
	t.Parallel()
	const (
		old = "pve-manager/9.2.32/0123abcd"
		now = "pve-manager/9.3.1/0123abcd"
	)
	for _, tt := range []struct {
		name, source, target string
		want                 bool
	}{
		{"new source, old target", now, old, true},
		{"old source, old target", old, old, false},
		{"old source, new target", old, now, false},
		{"new source, new target", now, "pve-manager/9.2.33/0123abcd", false},
		{"unknown source, old target", "", old, true},
		{"new source, unknown target", now, "", false},
	} {
		if got := IdentityRefusesTarget(tt.source, tt.target); got != tt.want {
			t.Errorf("%s: IdentityRefusesTarget(%q, %q) = %v, want %v", tt.name, tt.source, tt.target, got, tt.want)
		}
	}
}
