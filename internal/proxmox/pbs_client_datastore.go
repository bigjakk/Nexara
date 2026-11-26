package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// GetDatastoreConfig returns the full configuration of a PBS datastore, and
// the digest of the file it is in.
//
// /config/datastore/{store}, not /admin/datastore/{store}: the latter is a
// directory-only router node with no GET of its own, so it answers with the
// list of subdirs below it — [{"subdir":"catalog"},{"subdir":"gc"},…]. Decoding
// that array into this struct failed on "cannot unmarshal array", which
// mapProxmoxError has no case for, so it surfaced as a 500 and the datastore
// config card rendered nothing.
//
// Every other admin/datastore call here names a leaf below the node (or, for
// GetDatastores, the collection above it). This is the only config read, and
// datastore.cfg is not served from /admin.
func (c *PBSClient) GetDatastoreConfig(ctx context.Context, store string) (*PBSDatastoreConfig, error) {
	if store == "" {
		return nil, fmt.Errorf("store name is required")
	}
	path := "/config/datastore/" + url.PathEscape(store)
	var config PBSDatastoreConfig
	digest, err := c.doWithDigest(ctx, path, &config)
	if err != nil {
		return nil, fmt.Errorf("get datastore config for %s: %w", store, err)
	}
	config.Digest = digest
	return &config, nil
}

// UpdateDatastoreConfig changes a datastore's options: form holds those to
// set, under PBS's names, the ones to clear as delete, and the digest of the
// read the change was made from. PBS merges it into the datastore's section.
func (c *PBSClient) UpdateDatastoreConfig(ctx context.Context, store string, form url.Values) error {
	if store == "" {
		return fmt.Errorf("store name is required")
	}
	if err := c.doPut(ctx, "/config/datastore/"+url.PathEscape(store), form, nil); err != nil {
		return fmt.Errorf("update datastore config for %s: %w", store, err)
	}
	return nil
}

// GetGCStatus returns a datastore's garbage collection status, read from the
// leaf whose POST starts one (TriggerGC).
func (c *PBSClient) GetGCStatus(ctx context.Context, store string) (*PBSGarbageCollectionStatus, error) {
	if store == "" {
		return nil, fmt.Errorf("store name is required")
	}
	var status PBSGarbageCollectionStatus
	if err := c.do(ctx, "/admin/datastore/"+url.PathEscape(store)+"/gc", &status); err != nil {
		return nil, fmt.Errorf("get GC status for %s: %w", store, err)
	}
	return &status, nil
}
