package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// PBSPowerCommand is what POST /nodes/localhost/status takes (proxmox-backup
// src/api2/node/status.rs NodePowerCommand).
const (
	PBSPowerReboot   = "reboot"
	PBSPowerShutdown = "shutdown"
)

// PowerCommand reboots or shuts the server down. PBS needs Sys.PowerManagement
// on /system/status and answers null at once: it is not a task, and the server
// goes away a moment later.
func (c *PBSClient) PowerCommand(ctx context.Context, command string) error {
	if command != PBSPowerReboot && command != PBSPowerShutdown {
		return fmt.Errorf("PBS power command %q is not reboot or shutdown", command)
	}
	form := url.Values{}
	form.Set("command", command)
	if err := c.doPost(ctx, "/nodes/localhost/status", form, nil); err != nil {
		return fmt.Errorf("PBS %s: %w", command, err)
	}
	return nil
}
