package proxmox

import (
	"regexp"
	"strings"
)

// A guest's identity from pve-manager 9.2.33 (pve-guest-common GuestIdentity.pm):
// a uid in the meta property of its config. A restore over a guest whose uid is
// not the backup's fails in its task unless allow-identity-mismatch is set.

var guestUIDRe = regexp.MustCompile(`^[a-z2-7]{20}$`)

// GuestUID is the uid in a meta property string as parse_identity reads it: ""
// when there is none, when it is not 20 base32 characters, or when it is given
// more than once.
func GuestUID(meta string) string {
	uid, seen := "", false
	for _, part := range strings.Split(meta, ",") {
		key, value, ok := strings.Cut(part, "=")
		if !ok || key != "uid" {
			continue
		}
		if seen {
			return ""
		}
		uid, seen = value, true
	}
	if !guestUIDRe.MatchString(uid) {
		return ""
	}
	return uid
}

// BackupGuestUID is the uid in a backup's configuration as extractconfig
// answers it, read as parse_identity_from_raw_config does: the last meta line
// before the first section counts.
func BackupGuestUID(config string) string {
	meta := ""
	for _, line := range strings.Split(config, "\n") {
		if strings.HasPrefix(line, "[") {
			break
		}
		if rest, ok := strings.CutPrefix(line, "meta:"); ok && rest != "" {
			meta = strings.TrimSpace(rest)
		}
	}
	return GuestUID(meta)
}
