package handlers

import (
	"path"
	"strings"

	"github.com/gofiber/fiber/v3"
)

// hostSystemRoots are the system directories a path Proxmox or PBS will act on
// must not sit in or under. PBS's datastore create chowns an existing directory
// to its backup user, following links; a directory mapping gives a guest's
// virtiofs the whole directory. Either hands the host's files over, so a path
// under one of these is refused whatever the backend. /var and /home are in
// the list on purpose: /var/run is /run, and a home directory of dotfiles
// passes PBS's emptiness check.
var hostSystemRoots = []string{
	"/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/root", "/boot", "/proc", "/sys", "/dev", "/run",
	"/var", "/home",
}

// hostPathProblem says why p cannot be a host directory to hand over, or "".
// The path must already be the clean one: neither PBS nor Proxmox resolves
// ".." before it acts. consequence ends the sentence about a system root,
// naming what would happen there.
func hostPathProblem(p string, roots []string, consequence string) string {
	switch {
	case !strings.HasPrefix(p, "/"):
		return "it must be an absolute path"
	case p == "/":
		return "it cannot be /"
	case path.Clean(p) != p:
		return "it must be a clean absolute path, without . or .. segments, doubled or trailing slashes"
	}
	for _, root := range roots {
		if p == root || strings.HasPrefix(p, root+"/") {
			return "it cannot be " + root + " or inside it: " + consequence
		}
	}
	return ""
}

// validateHostPath refuses a host directory a guest would be given: absolute,
// clean, not /, and not in or under a system directory (hostSystemRoots).
func validateHostPath(p string) error {
	if why := hostPathProblem(p, hostSystemRoots, "the guest would be given that directory"); why != "" {
		return fiber.NewError(fiber.StatusBadRequest, "path: "+why)
	}
	return nil
}
