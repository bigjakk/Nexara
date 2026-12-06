package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// GetStorageRRDData returns a storage's RRD history (Datastore.Audit or
// Datastore.AllocateSpace on /storage/{storage}): the total and used bytes its
// Summary page charts as Usage.
func (c *Client) GetStorageRRDData(ctx context.Context, node, storage, timeframe, cf string) ([]RRDStep, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if !volumeStorageIDPattern.MatchString(storage) {
		return nil, fmt.Errorf("%w: storage id %q", ErrInvalidInput, storage)
	}
	steps, err := c.getRRD(ctx, "/nodes/"+url.PathEscape(node)+"/storage/"+url.PathEscape(storage), timeframe, cf)
	if err != nil {
		return nil, fmt.Errorf("get storage %s rrddata on %s: %w", storage, node, err)
	}
	return steps, nil
}
