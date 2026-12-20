package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// GuestState is a guest's live status and lock, in the words the inventory stores them.
type GuestState struct {
	Status string // "running", "stopped", or "suspended" for a paused VM (EffectiveStatus)
	Lock   string
}

// GetGuestState reads one guest's state from its node (status/current). The inventory's row
// trails it by up to a poll: a guest started seconds ago is still "stopped" there.
func (c *Client) GetGuestState(ctx context.Context, node string, container bool, vmid int) (GuestState, error) {
	if err := validateNodeName(node); err != nil {
		return GuestState{}, err
	}
	if err := validateVMID(vmid); err != nil {
		return GuestState{}, err
	}
	kind := "qemu"
	if container {
		kind = "lxc"
	}
	var raw struct {
		Status    string `json:"status"`
		QMPStatus string `json:"qmpstatus"`
		Lock      string `json:"lock"`
	}
	path := "/nodes/" + url.PathEscape(node) + "/" + kind + "/" + strconv.Itoa(vmid) + "/status/current"
	if err := c.do(ctx, path, &raw); err != nil {
		return GuestState{}, fmt.Errorf("get %s %d status on %s: %w", kind, vmid, node, err)
	}
	status := raw.Status
	if !container {
		status = VirtualMachine{Status: raw.Status, QMPStatus: raw.QMPStatus}.EffectiveStatus()
	}
	return GuestState{Status: status, Lock: raw.Lock}, nil
}
