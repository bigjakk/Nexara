package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerPBSShellEndpoints declares the one route that opens a PBS server's
// shell: it mints the token /ws/console takes for type pbs_shell.
func registerPBSShellEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/console-token",
		Description: "Mint a 60-second token locked to the shell of one PBS server (/ws/console, type pbs_shell), " +
			"and audit the mint. The shell is PBS's login prompt on the host. Requires console:pbs on the server's " +
			"cluster, or the instance-wide console:pbs when it is standalone, deliberately not view:pbs, which every " +
			"built-in Viewer holds. Only an interactive session may mint one, and the shell stays open only while " +
			"that session does. PBS grants an API token a shell from 4.0.20.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.MintPBSShellToken,

		InteractiveOnly: "opens an interactive shell on the PBS host: a leaked key must not be able to type into it",
	})
}
