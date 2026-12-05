package api

import (
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// agentActions is each parameterless agent action: the permission Nexara asks
// (Proxmox asks VM.GuestAgent.FileSystemMgmt for the filesystem three and
// VM.PowerMgmt for the rest) and what it does to the guest.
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
	agentActions := []struct {
		command, action, effect string
		handler                 func(fiber.Ctx, *apischema.Params) error
	}{
		{"fsfreeze-freeze", "manage", "Freeze the guest's filesystems: every write in the guest blocks until they are thawed.", h.AgentFreeze},
		{"fsfreeze-thaw", "manage", "Thaw the guest's frozen filesystems.", h.AgentThaw},
		{"fstrim", "manage", "Trim the guest's mounted filesystems.", h.AgentTrim},
		{"shutdown", "execute", "Shut the guest down through its agent.", h.AgentShutdown},
		{"suspend-disk", "execute", "Suspend the guest to disk through its agent.", h.AgentSuspendDisk},
		{"suspend-hybrid", "execute", "Suspend the guest to disk and RAM through its agent.", h.AgentSuspendHybrid},
		{"suspend-ram", "execute", "Suspend the guest to RAM through its agent.", h.AgentSuspendRAM},
	}
	for _, a := range agentActions {
		reg.Register(Endpoint{
			Method:      fiber.MethodPost,
			Path:        clusterScope + "/vms/:vm_id/agent/" + a.command,
			Description: a.effect + " Proxmox's agent/" + a.command + "; refuses a container; answers {running, result}.",
			Group:       "Virtual Machines",
			Permissions: clusterCheck(a.action, "vm"),
			Parameters:  vmParams(nil),
			Handler:     a.handler,
		})
	}
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/vms/:vm_id/agent/set-user-password",
		Description: "Set a guest user's password through the guest agent. The password is write-only: it is " +
			"never answered, audited or logged. With crypted=true it is a crypt() hash. A guest login is as " +
			"powerful as its console, so this also needs console:vm.",
		Group: "Virtual Machines",
		Permissions: Permissions{AllOf: []Check{
			{Action: "manage", Resource: "vm", Scope: ScopeCluster},
			{Action: "console", Resource: "vm", Scope: ScopeCluster},
		}},
		Parameters: vmParams(apischema.Properties{
			"username": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(256),
				Typetext:    "<user>",
				Description: "The guest user to set the password for.",
			},
			// Proxmox's own bounds (minLength 5, maxLength 1024).
			"password": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(5),
				MaxLength:   apischema.Ptr(1024),
				Typetext:    "<password>",
				Description: "The new password, 5 to 1024 characters.",
			},
			"crypted": {
				Type:        apischema.Boolean,
				Optional:    true,
				Description: "True when password is already a crypt() hash.",
			},
		}),
		Handler: h.SetGuestUserPassword,
	})
}
