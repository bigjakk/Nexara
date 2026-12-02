package proxmox

import (
	"context"
	"fmt"
)

// TermProxy requests a terminal ticket for the PBS host's shell
// (proxmox-backup src/api2/node/mod.rs, termproxy). PBS names its one node
// "localhost". The ticket is dialled with DialTerminal(ctx, "localhost", …,
// "", user): PBS gives a token the host's login prompt, as PVE does.
func (c *PBSClient) TermProxy(ctx context.Context) (*TermProxyResponse, error) {
	ctx, cancel := c.mintContext(ctx)
	defer cancel()
	var resp TermProxyResponse
	if err := c.doPost(ctx, "/nodes/localhost/termproxy", nil, &resp); err != nil {
		return nil, fmt.Errorf("PBS termproxy: %w", err)
	}
	return &resp, nil
}
