package handlers

import (
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/safeconv"
)

// A guest's aliases and IP sets are the cluster's routes on the guest's own
// firewall tree (/vms/:vm_id/firewall/{aliases,ipset}/**, :vm_id the Proxmox
// VMID): the same bodies, the same audit types, a different scope. The vms row
// gives the node and the kind, through resolveGuest.

// fwSetTarget is where one alias or IP set request lands: the cluster, the
// Proxmox tree and the way its objects are filed in the audit log.
type fwSetTarget struct {
	clusterID uuid.UUID
	scope     proxmox.FirewallScope
	// vmid is the guest's, 0 for the cluster's own tree.
	vmid int
}

// clusterSetTarget is the cluster's own firewall tree.
func clusterSetTarget(p *apischema.Params) (fwSetTarget, error) {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return fwSetTarget{}, err
	}
	return fwSetTarget{clusterID: clusterID, scope: proxmox.ClusterFirewallScope()}, nil
}

// guestSetTarget is the firewall tree of the guest :vm_id names.
func (h *NetworkHandler) guestSetTarget(c fiber.Ctx, p *apischema.Params) (fwSetTarget, error) {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return fwSetTarget{}, err
	}
	vmid := int(p.Int("vm_id"))
	nodeName, guestType, err := h.resolveGuest(c, clusterID, safeconv.Int32(vmid))
	if err != nil {
		return fwSetTarget{}, err
	}
	return fwSetTarget{
		clusterID: clusterID,
		scope:     proxmox.GuestFirewallScope(nodeName, guestType, vmid),
		vmid:      vmid,
	}, nil
}

// ListFirewallAliases serves the cluster's route of that name, ListGuestFirewallAliases the guest's.
func (h *NetworkHandler) ListFirewallAliases(c fiber.Ctx, p *apischema.Params) error {
	t, err := clusterSetTarget(p)
	if err != nil {
		return err
	}
	return h.listFirewallAliases(c, t)
}

func (h *NetworkHandler) ListGuestFirewallAliases(c fiber.Ctx, p *apischema.Params) error {
	t, err := h.guestSetTarget(c, p)
	if err != nil {
		return err
	}
	return h.listFirewallAliases(c, t)
}

// CreateFirewallAlias serves the cluster's route of that name, CreateGuestFirewallAlias the guest's.
func (h *NetworkHandler) CreateFirewallAlias(c fiber.Ctx, p *apischema.Params) error {
	t, err := clusterSetTarget(p)
	if err != nil {
		return err
	}
	return h.createFirewallAlias(c, p, t)
}

func (h *NetworkHandler) CreateGuestFirewallAlias(c fiber.Ctx, p *apischema.Params) error {
	t, err := h.guestSetTarget(c, p)
	if err != nil {
		return err
	}
	return h.createFirewallAlias(c, p, t)
}

// UpdateFirewallAlias serves the cluster's route of that name, UpdateGuestFirewallAlias the guest's.
func (h *NetworkHandler) UpdateFirewallAlias(c fiber.Ctx, p *apischema.Params) error {
	t, err := clusterSetTarget(p)
	if err != nil {
		return err
	}
	return h.updateFirewallAlias(c, p, t)
}

func (h *NetworkHandler) UpdateGuestFirewallAlias(c fiber.Ctx, p *apischema.Params) error {
	t, err := h.guestSetTarget(c, p)
	if err != nil {
		return err
	}
	return h.updateFirewallAlias(c, p, t)
}

// DeleteFirewallAlias serves the cluster's route of that name, DeleteGuestFirewallAlias the guest's.
func (h *NetworkHandler) DeleteFirewallAlias(c fiber.Ctx, p *apischema.Params) error {
	t, err := clusterSetTarget(p)
	if err != nil {
		return err
	}
	return h.deleteFirewallAlias(c, p, t)
}

func (h *NetworkHandler) DeleteGuestFirewallAlias(c fiber.Ctx, p *apischema.Params) error {
	t, err := h.guestSetTarget(c, p)
	if err != nil {
		return err
	}
	return h.deleteFirewallAlias(c, p, t)
}

// ListFirewallIPSets serves the cluster's route of that name, ListGuestFirewallIPSets the guest's.
func (h *NetworkHandler) ListFirewallIPSets(c fiber.Ctx, p *apischema.Params) error {
	t, err := clusterSetTarget(p)
	if err != nil {
		return err
	}
	return h.listFirewallIPSets(c, t)
}

func (h *NetworkHandler) ListGuestFirewallIPSets(c fiber.Ctx, p *apischema.Params) error {
	t, err := h.guestSetTarget(c, p)
	if err != nil {
		return err
	}
	return h.listFirewallIPSets(c, t)
}

// CreateFirewallIPSet serves the cluster's route of that name, CreateGuestFirewallIPSet the guest's.
func (h *NetworkHandler) CreateFirewallIPSet(c fiber.Ctx, p *apischema.Params) error {
	t, err := clusterSetTarget(p)
	if err != nil {
		return err
	}
	return h.createFirewallIPSet(c, p, t)
}

func (h *NetworkHandler) CreateGuestFirewallIPSet(c fiber.Ctx, p *apischema.Params) error {
	t, err := h.guestSetTarget(c, p)
	if err != nil {
		return err
	}
	return h.createFirewallIPSet(c, p, t)
}

// UpdateFirewallIPSet serves the cluster's route of that name, UpdateGuestFirewallIPSet the guest's.
func (h *NetworkHandler) UpdateFirewallIPSet(c fiber.Ctx, p *apischema.Params) error {
	t, err := clusterSetTarget(p)
	if err != nil {
		return err
	}
	return h.updateFirewallIPSet(c, p, t)
}

func (h *NetworkHandler) UpdateGuestFirewallIPSet(c fiber.Ctx, p *apischema.Params) error {
	t, err := h.guestSetTarget(c, p)
	if err != nil {
		return err
	}
	return h.updateFirewallIPSet(c, p, t)
}

// DeleteFirewallIPSet serves the cluster's route of that name, DeleteGuestFirewallIPSet the guest's.
func (h *NetworkHandler) DeleteFirewallIPSet(c fiber.Ctx, p *apischema.Params) error {
	t, err := clusterSetTarget(p)
	if err != nil {
		return err
	}
	return h.deleteFirewallIPSet(c, p, t)
}

func (h *NetworkHandler) DeleteGuestFirewallIPSet(c fiber.Ctx, p *apischema.Params) error {
	t, err := h.guestSetTarget(c, p)
	if err != nil {
		return err
	}
	return h.deleteFirewallIPSet(c, p, t)
}

// ListFirewallIPSetEntries serves the cluster's route of that name, ListGuestFirewallIPSetEntries the guest's.
func (h *NetworkHandler) ListFirewallIPSetEntries(c fiber.Ctx, p *apischema.Params) error {
	t, err := clusterSetTarget(p)
	if err != nil {
		return err
	}
	return h.listFirewallIPSetEntries(c, p, t)
}

func (h *NetworkHandler) ListGuestFirewallIPSetEntries(c fiber.Ctx, p *apischema.Params) error {
	t, err := h.guestSetTarget(c, p)
	if err != nil {
		return err
	}
	return h.listFirewallIPSetEntries(c, p, t)
}

// AddFirewallIPSetEntry serves the cluster's route of that name, AddGuestFirewallIPSetEntry the guest's.
func (h *NetworkHandler) AddFirewallIPSetEntry(c fiber.Ctx, p *apischema.Params) error {
	t, err := clusterSetTarget(p)
	if err != nil {
		return err
	}
	return h.addFirewallIPSetEntry(c, p, t)
}

func (h *NetworkHandler) AddGuestFirewallIPSetEntry(c fiber.Ctx, p *apischema.Params) error {
	t, err := h.guestSetTarget(c, p)
	if err != nil {
		return err
	}
	return h.addFirewallIPSetEntry(c, p, t)
}

// UpdateFirewallIPSetEntry serves the cluster's route of that name, UpdateGuestFirewallIPSetEntry the guest's.
func (h *NetworkHandler) UpdateFirewallIPSetEntry(c fiber.Ctx, p *apischema.Params) error {
	t, err := clusterSetTarget(p)
	if err != nil {
		return err
	}
	return h.updateFirewallIPSetEntry(c, p, t)
}

func (h *NetworkHandler) UpdateGuestFirewallIPSetEntry(c fiber.Ctx, p *apischema.Params) error {
	t, err := h.guestSetTarget(c, p)
	if err != nil {
		return err
	}
	return h.updateFirewallIPSetEntry(c, p, t)
}

// DeleteFirewallIPSetEntry serves the cluster's route of that name, DeleteGuestFirewallIPSetEntry the guest's.
func (h *NetworkHandler) DeleteFirewallIPSetEntry(c fiber.Ctx, p *apischema.Params) error {
	t, err := clusterSetTarget(p)
	if err != nil {
		return err
	}
	return h.deleteFirewallIPSetEntry(c, p, t)
}

func (h *NetworkHandler) DeleteGuestFirewallIPSetEntry(c fiber.Ctx, p *apischema.Params) error {
	t, err := h.guestSetTarget(c, p)
	if err != nil {
		return err
	}
	return h.deleteFirewallIPSetEntry(c, p, t)
}
