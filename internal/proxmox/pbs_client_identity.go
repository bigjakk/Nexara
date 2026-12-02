package proxmox

import (
	"context"
	"fmt"
)

// GetIdentity reads the server's instance id (GET /nodes/localhost/identity,
// proxmox-backup src/api2/node/mod.rs get_identity): derived from the machine
// id, open to any authenticated caller, and offered from PBS 4.1.10
// (CapPBSIdentity).
func (c *PBSClient) GetIdentity(ctx context.Context) (string, error) {
	var out struct {
		InstanceID string `json:"pbs-instance-id"`
	}
	if err := c.do(ctx, "/nodes/localhost/identity", &out); err != nil {
		return "", fmt.Errorf("get PBS identity: %w", err)
	}
	return out.InstanceID, nil
}
