package handlers

import (
	"encoding/json"
	"errors"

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
