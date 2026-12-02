package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerPBSStatusEndpoints declares the routes of a PBS server's status
// area: its RRD charts, task summary, power commands, subscription and system
// report. Every one is under /pbs-servers/:pbs_id.
func registerPBSStatusEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/rrd",
		Description: "Read a PBS server's own RRD series (CPU, load, memory, swap, network and the root " +
			"disk's usage, transfer rate, IOPS and io ticks), as PBS's Server Status charts do. Both " +
			"parameters are required, as in PBS. PBS needs Sys.Audit on /system/status for it. Requires " +
			"view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"timeframe": {
				Type:        apischema.String,
				Enum:        []string{"hour", "day", "week", "month", "year", "decade"},
				Typetext:    "<hour|day|week|month|year|decade>",
				Description: "RRD window to read.",
			},
			"cf": {
				Type:        apischema.String,
				Enum:        []string{"MAX", "AVERAGE"},
				Typetext:    "<MAX|AVERAGE>",
				Description: "RRD consolidation function.",
			},
		}),
		Handler: h.GetPBSNodeRRD,
	})
}
