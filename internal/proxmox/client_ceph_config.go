package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// CephConfigEntry is one row of GET /nodes/{node}/ceph/cfg/db, Ceph's
// `config dump` (pve-manager PVE/API2/Ceph/Cfg.pm). Value is the raw value as
// Ceph holds it: the caller masks a credential before it goes anywhere.
type CephConfigEntry struct {
	Section            string   `json:"section"`
	Name               string   `json:"name"`
	Value              string   `json:"value"`
	Level              string   `json:"level,omitempty"`
	CanUpdateAtRuntime FlexBool `json:"can_update_at_runtime"`
	Mask               string   `json:"mask,omitempty"`
}

// GetCephConfigRaw reads GET /nodes/{node}/ceph/cfg/raw: the text of the
// cluster's ceph.conf (Sys.Audit or Datastore.Audit on /).
func (c *Client) GetCephConfigRaw(ctx context.Context, node string) (string, error) {
	return c.cephNodeText(ctx, node, "cfg/raw")
}

// GetCephCrush reads GET /nodes/{node}/ceph/crush: the CRUSH map in crushtool's
// text form.
func (c *Client) GetCephCrush(ctx context.Context, node string) (string, error) {
	return c.cephNodeText(ctx, node, "crush")
}

func (c *Client) cephNodeText(ctx context.Context, node, route string) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	var text string
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/ceph/"+route, &text); err != nil {
		return "", fmt.Errorf("get ceph %s on %s: %w", route, node, err)
	}
	return text, nil
}

// GetCephConfigDB reads GET /nodes/{node}/ceph/cfg/db, the configuration
// database. can_update_at_runtime is 1 or 0 (Cfg.pm), which FlexBool reads.
func (c *Client) GetCephConfigDB(ctx context.Context, node string) ([]CephConfigEntry, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	var entries []CephConfigEntry
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/ceph/cfg/db", &entries); err != nil {
		return nil, fmt.Errorf("get ceph config db on %s: %w", node, err)
	}
	return entries, nil
}
