package handlers

import (
	"path"
	"strings"

	"github.com/gofiber/fiber/v3"
)

// pbsDatastoreForbiddenRoots are hostSystemRoots (host_path.go) and PBS's own
// state directory: PBS's create chowns an existing directory to its backup user
// with its root worker, following links, and counts a directory holding only
// dot-entries or lost+found as empty. /var and /home are in the list, so
// /var/lib/proxmox-backup is covered twice and named for the message.
var pbsDatastoreForbiddenRoots = append([]string{"/var/lib/proxmox-backup"}, hostSystemRoots...)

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
	if why := hostPathProblem(p, pbsDatastoreForbiddenRoots, "PBS would take over that directory"); why != "" {
		return bad(why)
	}
	if s3 && strings.Count(p, "/") == 1 {
		return bad("an S3 datastore's local cache cannot be a top-level directory; use a subdirectory such as " + p + "/cache")
	}
	return nil
}
