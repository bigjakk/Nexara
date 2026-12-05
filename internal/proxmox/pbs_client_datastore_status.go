package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// PBSTypeCounts is the groups of one backup type that hold snapshots, and
// those snapshots (pbs-api-types TypeCounts).
type PBSTypeCounts struct {
	Groups    int64 `json:"groups"`
	Snapshots int64 `json:"snapshots"`
}

// PBSBackupCounts is the per-type counts of a verbose status. PBS leaves out a
// type that has no group with a snapshot, so each is a pointer Nexara leaves
// out in turn, never a 0 that reads as a type PBS counted.
type PBSBackupCounts struct {
	CT    *PBSTypeCounts `json:"ct,omitempty"`
	Host  *PBSTypeCounts `json:"host,omitempty"`
	VM    *PBSTypeCounts `json:"vm,omitempty"`
	Other *PBSTypeCounts `json:"other,omitempty"`
}

// PBSDatastoreStatusDetail is GET /admin/datastore/{store}/status
// (pbs-api-types DataStoreStatus). Counts and GCStatus come with verbose, and
// the sizes are 0 for a caller without Datastore.Audit or Backup.
type PBSDatastoreStatusDetail struct {
	Total        int64                       `json:"total"`
	Used         int64                       `json:"used"`
	Avail        int64                       `json:"avail"`
	GCStatus     *PBSGarbageCollectionStatus `json:"gc-status,omitempty"`
	Counts       *PBSBackupCounts            `json:"counts,omitempty"`
	BackendType  string                      `json:"backend-type,omitempty"`
	S3Statistics *PBSS3Statistics            `json:"s3-statistics,omitempty"`
}

// PBSActiveOperations is the tasks PBS counts as running on a datastore, which
// maintenance modes wait on (offline and unmount wait on both, read-only on
// writes).
type PBSActiveOperations struct {
	Read  int64 `json:"read"`
	Write int64 `json:"write"`
}

// GetDatastoreStatusDetail reads a datastore's status. verbose adds the counts
// of groups holding snapshots, in every namespace the token may see, and the
// last garbage collection; it walks the datastore, so only a caller that needs
// the counts sets it.
func (c *PBSClient) GetDatastoreStatusDetail(ctx context.Context, store string, verbose bool) (*PBSDatastoreStatusDetail, error) {
	if err := validatePathSegment("datastore name", store); err != nil {
		return nil, err
	}
	path := "/admin/datastore/" + url.PathEscape(store) + "/status"
	if verbose {
		path += "?" + url.Values{"verbose": {"1"}}.Encode()
	}
	var status PBSDatastoreStatusDetail
	if err := c.do(ctx, path, &status); err != nil {
		return nil, fmt.Errorf("get status of PBS datastore %s: %w", store, err)
	}
	return &status, nil
}

// GetDatastoreActiveOperations reads the tasks running on a datastore.
func (c *PBSClient) GetDatastoreActiveOperations(ctx context.Context, store string) (*PBSActiveOperations, error) {
	if err := validatePathSegment("datastore name", store); err != nil {
		return nil, err
	}
	var ops PBSActiveOperations
	if err := c.do(ctx, "/admin/datastore/"+url.PathEscape(store)+"/active-operations", &ops); err != nil {
		return nil, fmt.Errorf("get active operations of PBS datastore %s: %w", store, err)
	}
	return &ops, nil
}
