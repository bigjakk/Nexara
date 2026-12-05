package handlers

import (
	"path"
	"strings"

	"github.com/gofiber/fiber/v3"
)

// pbsDatastoreForbiddenRoots are the system directories a datastore must not
// sit in or under. PBS's create chowns an existing directory to its backup user
// with its root worker, following links, and counts a directory holding only
// dot-entries or lost+found as empty: /var/run/sshd is /run/sshd, and a home
// directory of dotfiles passes. A path under one of these would hand the host's
// files to PBS, so /var and /home are refused whatever the backend.
var pbsDatastoreForbiddenRoots = []string{
	"/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/root", "/boot", "/proc", "/sys", "/dev", "/run",
	"/var/lib/proxmox-backup", "/var", "/home",
}

// validatePBSDatastorePath refuses a datastore path PBS would act on where it
// should not. PBS itself refuses only "/", and it resolves ".." (ensure_not_nested
// then compares unresolved text), so the path must already be the clean one.
//   - with a backing device it is relative to the device: clean, no "..";
//   - otherwise it is absolute and clean, not "/", and not in or under a system
//     directory;
//   - an S3 datastore's cache (s3 is true for any backend named, however it is
//     spelled: PBS unquotes values, so the parse fails closed) is not a top-level
//     directory either, since PBS skips its emptiness check for it.
func validatePBSDatastorePath(p, backingDevice string, s3 bool) error {
	bad := func(why string) error {
		return fiber.NewError(fiber.StatusBadRequest, "path: "+why)
	}
	if backingDevice != "" {
		switch {
		case p == "" || strings.HasPrefix(p, "/"):
			return bad("a removable datastore's path is relative to its device, so it cannot start with /")
		case path.Clean(p) != p || p == "." || p == ".." || strings.HasPrefix(p, "../"):
			return bad("it must be a clean relative path, without . or .. segments or doubled slashes")
		}
		return nil
	}
	switch {
	case !strings.HasPrefix(p, "/"):
		return bad("it must be an absolute path")
	case p == "/":
		return bad("it cannot be /")
	case path.Clean(p) != p:
		return bad("it must be a clean absolute path, without . or .. segments, doubled or trailing slashes")
	}
	for _, root := range pbsDatastoreForbiddenRoots {
		if p == root || strings.HasPrefix(p, root+"/") {
			return bad("it cannot be " + root + " or inside it: PBS would take over that directory")
		}
	}
	if s3 && strings.Count(p, "/") == 1 {
		return bad("an S3 datastore's local cache cannot be a top-level directory; use a subdirectory such as " + p + "/cache")
	}
	return nil
}
