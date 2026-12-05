package handlers

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// guestAgentReadResponse is one agent read: running=false when no agent
// answers, else the agent's own result, untouched.
type guestAgentReadResponse struct {
	Running bool            `json:"running"`
	Result  json.RawMessage `json:"result,omitempty"`
}

// requireQemuAgentGuest refuses a container: only a QEMU VM has a guest agent.
func requireQemuAgentGuest(vmType string) error {
	if vmType != "qemu" {
		return fiber.NewError(fiber.StatusBadRequest, "Only a QEMU VM has a guest agent")
	}
	return nil
}

// agentNeeds9214 are the reads Proxmox added in qemu-server 9.2.14; an older
// node answers 501 for them (no floor constant: the answer is the check).
var agentNeeds9214 = map[string]bool{"get-load": true, "get-cpustats": true, "get-diskstats": true, "get-disks": true}

// agentNoAnswerMessage is the answer to an agent action Proxmox did not answer.
const agentNoAnswerMessage = "The guest agent did not answer in time; the action may still be running. Check the guest."

// mapAgentError is mapProxmoxError for an agent command: a command the agent
// refused is the guest's answer (502, in its words), and a read an older node
// does not have is 422 naming the version.
func mapAgentError(command string, err error) error {
	var refused *proxmox.AgentRefusedError
	if errors.As(err, &refused) {
		return fiber.NewError(fiber.StatusBadGateway, refused.Error())
	}
	var apiErr *proxmox.APIError
	if agentNeeds9214[command] && errors.As(err, &apiErr) && apiErr.StatusCode == fiber.StatusNotImplemented {
		return fiber.NewError(fiber.StatusUnprocessableEntity,
			command+" needs qemu-server 9.2.14 or newer on the VM's node")
	}
	return mapProxmoxError(err)
}

// ReadGuestAgent handles GET /api/v1/clusters/:cluster_id/vms/:vm_id/agent/:command.
// The command is the route's enum, one of proxmox.GuestAgentReadCommands.
func (h *VMHandler) ReadGuestAgent(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	vm, node, _, px, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	if err := requireQemuAgentGuest(vm.Type); err != nil {
		return err
	}
	command := p.String("command")
	result, err := px.GuestAgentRead(c.Context(), node.Name, int(vm.Vmid), command)
	if err != nil {
		return mapAgentError(command, err)
	}
	if result == nil {
		return c.JSON(guestAgentReadResponse{})
	}
	return c.JSON(guestAgentReadResponse{Running: true, Result: result})
}

// guestAgentActionAudit names the audit row of each agent action: the
// command with its dashes as underscores, under "agent_".
func guestAgentActionAudit(command string) string {
	return "agent_" + strings.ReplaceAll(command, "-", "_")
}

// guestAgentAction runs one of proxmox.GuestAgentActionCommands for the route's VM and
// audits it by command.
func (h *VMHandler) guestAgentAction(c fiber.Ctx, p *apischema.Params, command string) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	vm, node, cluster, px, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	if err := requireQemuAgentGuest(vm.Type); err != nil {
		return err
	}
	result, err := px.GuestAgentAction(c.Context(), node.Name, int(vm.Vmid), command)
	if err != nil {
		// No answer is not a failure: a freeze or fstrim outlasts pveproxy's 30 s
		// and a suspend that worked is never answered, so the action may be
		// running. That attempt is audited, as no answer. A refusal, by the agent
		// or by Proxmox, did nothing: no row.
		if proxmox.IsAgentNoAnswer(err) {
			details, _ := json.Marshal(map[string]string{"command": command, "outcome": "no answer"})
			AuditLog(c, h.queries, h.eventPub, ClusterUUID(cluster.ID), "vm", vm.ID.String(), guestAgentActionAudit(command), details)
			return fiber.NewError(fiber.StatusGatewayTimeout, agentNoAnswerMessage)
		}
		return mapAgentError(command, err)
	}
	details, _ := json.Marshal(map[string]string{"command": command})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(cluster.ID), "vm", vm.ID.String(), guestAgentActionAudit(command), details)
	return c.JSON(guestAgentReadResponse{Running: true, Result: result})
}

// One method per route: the registry's guards walk a handler by its declaration.

// AgentFreeze handles POST …/vms/:vm_id/agent/fsfreeze-freeze.
func (h *VMHandler) AgentFreeze(c fiber.Ctx, p *apischema.Params) error {
	return h.guestAgentAction(c, p, "fsfreeze-freeze")
}

// AgentThaw handles POST …/vms/:vm_id/agent/fsfreeze-thaw.
func (h *VMHandler) AgentThaw(c fiber.Ctx, p *apischema.Params) error {
	return h.guestAgentAction(c, p, "fsfreeze-thaw")
}

// AgentTrim handles POST …/vms/:vm_id/agent/fstrim.
func (h *VMHandler) AgentTrim(c fiber.Ctx, p *apischema.Params) error {
	return h.guestAgentAction(c, p, "fstrim")
}

// AgentShutdown handles POST …/vms/:vm_id/agent/shutdown.
func (h *VMHandler) AgentShutdown(c fiber.Ctx, p *apischema.Params) error {
	return h.guestAgentAction(c, p, "shutdown")
}

// AgentSuspendDisk handles POST …/vms/:vm_id/agent/suspend-disk.
func (h *VMHandler) AgentSuspendDisk(c fiber.Ctx, p *apischema.Params) error {
	return h.guestAgentAction(c, p, "suspend-disk")
}

// AgentSuspendHybrid handles POST …/vms/:vm_id/agent/suspend-hybrid.
func (h *VMHandler) AgentSuspendHybrid(c fiber.Ctx, p *apischema.Params) error {
	return h.guestAgentAction(c, p, "suspend-hybrid")
}

// AgentSuspendRAM handles POST …/vms/:vm_id/agent/suspend-ram.
func (h *VMHandler) AgentSuspendRAM(c fiber.Ctx, p *apischema.Params) error {
	return h.guestAgentAction(c, p, "suspend-ram")
}

// SetGuestUserPassword handles POST …/vms/:vm_id/agent/set-user-password. The
// password goes to Proxmox and nowhere else: not into the audit row, which
// names the user only, and not into an error (the client scrubs it).
func (h *VMHandler) SetGuestUserPassword(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	username := p.String("username")
	password := p.String("password")
	crypted, _ := p.OptBool("crypted")

	vm, node, cluster, px, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	if err := requireQemuAgentGuest(vm.Type); err != nil {
		return err
	}
	if err := px.GuestAgentSetUserPassword(c.Context(), node.Name, int(vm.Vmid), username, password, crypted); err != nil {
		return mapAgentError("set-user-password", err)
	}
	details, _ := json.Marshal(map[string]any{"username": username, "crypted": crypted})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(cluster.ID), "vm", vm.ID.String(), "agent_set_user_password", details)
	return c.JSON(fiber.Map{"status": "ok"})
}
