package api

import (
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

func registerGuestAgentEndpoints(reg *Registry, h *handlers.VMHandler) {
	reads := make([]string, 0, len(proxmox.GuestAgentReadCommands))
	for command := range proxmox.GuestAgentReadCommands {
		reads = append(reads, command)
	}
	slices.Sort(reads)
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/vms/:vm_id/agent/:command",
		Description: "Run one read-only guest agent command (Proxmox's agent/<command>; ping and fsfreeze-status " +
			"are POST there) and answer its result as the agent sent it: {running, result}. Answers running=false " +
			"when no agent answers, 502 with the agent's words when it refuses the command (a frozen agent refuses most). " +
			"Refuses a container. get-load, get-cpustats, get-diskstats and get-disks need qemu-server 9.2.14 on the node " +
			"(422 otherwise).",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "vm"),
		Parameters: vmParams(apischema.Properties{
			"command": {
				Type:        apischema.String,
				Enum:        reads,
				Typetext:    "<agent command>",
				Description: "The agent command to read.",
			},
		}),
		Handler: h.ReadGuestAgent,
	})
}
