package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// registerCephHealthEndpoints declares the Ceph health-check routes.
func registerCephHealthEndpoints(reg *Registry, h *handlers.CephHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   cephScope + "/health-mute/:code",
		Description: "Mute or unmute one Ceph health check, as Proxmox's Mute and Unmute do (Proxmox VE 9.2.12). " +
			"A muted check stays listed but no longer counts towards the cluster's health. value=true mutes, " +
			"false unmutes; ttl (Ceph's durations, such as 2h or 1d12h; omitted means no expiry) and sticky " +
			"(keep the mute although the check gets worse) apply to a mute only and are not sent for an unmute. " +
			"Ceph refuses a check it does not currently raise and a zero duration, relayed as 400. The token " +
			"needs Sys.Modify on /, and the node behind the cluster's API address must run Ceph.",
		Group:       "Ceph",
		Permissions: clusterCheck("manage", "ceph"),
		Parameters: clusterParams(apischema.Properties{
			"code": {
				Type:      apischema.String,
				MaxLength: apischema.Ptr(64),
				Typetext:  "<CHECK_CODE>",
				Description: "The health check's code as Ceph reports it, capital letters, digits and underscores " +
					"(OSDMAP_FLAGS); another spelling is refused with 400.",
			},
			"value": {
				Type:        apischema.Boolean,
				Typetext:    "<boolean>",
				Description: "true mutes the check, false unmutes it.",
			},
			"ttl": optString(64, "<duration>",
				"How long the mute lasts, in Ceph's units (2h, 3d, 1d12h). Omitted: no expiry. Muting only."),
			"sticky": optTristateBool("Keep the mute although the check gets worse. Muting only."),
		}),
		Handler: h.SetHealthMute,
	})

	// The global OSD flags.
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   cephScope + "/flags",
		Description: "Read the global OSD flags the cluster's API node lists, each with its name, " +
			"Proxmox's description and whether it is set (flags, in Proxmox's order); noautoscale is listed " +
			"only by a node on Proxmox VE 9.2.23 or later. rolling_update_running says whether a rolling update " +
			"is running on the cluster, which holds noout itself; it is sent only to a caller who may view rolling " +
			"updates. The token needs Sys.Audit on /.",
		Group:       "Ceph",
		Permissions: clusterCheck("view", "ceph"),
		Parameters:  clusterParams(nil),
		Handler:     h.GetFlags,
	})
	flagParams := apischema.Properties{}
	for _, name := range proxmox.CephOSDFlagNames {
		flagParams[name] = optTristateBool("true sets the " + name + " flag, false clears it; omitted leaves it as it is.")
	}
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   cephScope + "/flags",
		Description: "Set or clear global OSD flags, only the ones named; a flag left out stays as it is, and Proxmox " +
			"skips one already in the state asked for. At least one is required. Flags have cluster-wide effect: " +
			"pause stops all client reads and writes, and noout, noin, nodown, noup, nobackfill, norebalance and " +
			"norecover hold back Ceph's own recovery and failure handling. Proxmox runs it as a task (cephsetflags), " +
			"so the answer is 202 with the UPID. noautoscale needs Proxmox VE 9.2.23 on the API node; an older " +
			"node refuses it. The token needs Sys.Modify on /.",
		Group:       "Ceph",
		Permissions: clusterCheck("manage", "ceph"),
		Parameters:  clusterParams(flagParams),
		Handler:     h.SetFlags,
	})
}
