package proxmox

import "testing"

// Read as pve-guest-common reads them: a malformed or repeated uid is none, and
// a backup's last meta line before any section counts.
func TestGuestUID(t *testing.T) {
	t.Parallel()
	const a, b = "aaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbb"
	for _, tt := range []struct{ meta, want string }{
		{"creation-qemu=9.2.0,ctime=1700000000,rtime=1700000000000,uid=" + a, a},
		{"ctime=1700000000", ""},
		{"uid=ABCDEFGHIJKLMNOPQRST", ""},
		{"uid=" + a + ",uid=" + a, ""},
	} {
		if got := GuestUID(tt.meta); got != tt.want {
			t.Errorf("GuestUID(%q) = %q, want %q", tt.meta, got, tt.want)
		}
	}
	for _, tt := range []struct{ config, want string }{
		{"meta: uid=" + b + "\nname: linux01\nmeta: uid=" + a + "\n", a},
		{"name: linux01\n[snap1]\nmeta: uid=" + a + "\n", ""},
	} {
		if got := BackupGuestUID(tt.config); got != tt.want {
			t.Errorf("BackupGuestUID(%q) = %q, want %q", tt.config, got, tt.want)
		}
	}
}
