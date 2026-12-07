package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
)

// ociRepoPattern is pve-manager's pattern of query-oci-repo-tags' reference
// (API2/Nodes.pm): a repository with an optional registry host, and no tag.
var ociRepoPattern = regexp.MustCompile(`^(?:(?:[a-zA-Z\d]|[a-zA-Z\d][a-zA-Z\d-]*[a-zA-Z\d])` +
	`(?:\.(?:[a-zA-Z\d]|[a-zA-Z\d][a-zA-Z\d-]*[a-zA-Z\d]))*(?::\d+)?/)?[a-z\d]+` +
	`(?:(?:[._]|__|[-]*)[a-z\d]+)*(?:/[a-z\d]+(?:(?:[._]|__|[-]*)[a-z\d]+)*)*$`)

// QueryOCIRepoTags lists the tags of an OCI repository
// (GET /nodes/{node}/query-oci-repo-tags, Sys.AccessNetwork on the node):
// the node runs skopeo against the registry the reference names.
func (c *Client) QueryOCIRepoTags(ctx context.Context, node, reference string) ([]string, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if len(reference) > 512 || !ociRepoPattern.MatchString(reference) {
		return nil, fmt.Errorf("%w: OCI repository reference %q", ErrInvalidInput, reference)
	}
	q := url.Values{}
	q.Set("reference", reference)
	var tags []string
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/query-oci-repo-tags?"+q.Encode(), &tags); err != nil {
		return nil, fmt.Errorf("query OCI tags of %s on %s: %w", reference, node, err)
	}
	return tags, nil
}

// taskUPIDPattern is widget-toolkit's parse_task_upid (src/Utils.js): PVE's
// UPID:node:pid:pstart:starttime:type:id:user: and PBS's, which has a task id
// before the start time. Group 1 is the start time, in hex seconds.
var taskUPIDPattern = regexp.MustCompile(
	`^UPID:[^\s:]+:[0-9A-Fa-f]{8}:[0-9A-Fa-f]{8,9}:(?:[0-9A-Fa-f]{8,16}:)?([0-9A-Fa-f]{8}):[^:\s]+:[^:\s]*:[^:\s]+:$`)

// UPIDStartTime is the start time (epoch seconds) a task's UPID carries, and
// false for a string that is not a UPID.
func UPIDStartTime(upid string) (int64, bool) {
	m := taskUPIDPattern.FindStringSubmatch(upid)
	if m == nil {
		return 0, false
	}
	t, err := strconv.ParseInt(m[1], 16, 64)
	return t, err == nil
}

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

// StorageIdentity is what Proxmox says a storage is: its type and a unique id
// whose format the plugin decides. For a PBS storage the id is the server's
// instance id (libpve-storage-perl 9.1.3).
type StorageIdentity struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

// GetStorageIdentity reads GET /nodes/{node}/storage/{storage}/identity
// (Datastore.Audit or Datastore.AllocateSpace on /storage/{storage}). A plugin
// without an identity, and a node that predates the route, answer with an error.
func (c *Client) GetStorageIdentity(ctx context.Context, node, storage string) (StorageIdentity, error) {
	if err := validateNodeName(node); err != nil {
		return StorageIdentity{}, err
	}
	if !volumeStorageIDPattern.MatchString(storage) {
		return StorageIdentity{}, fmt.Errorf("%w: storage id %q", ErrInvalidInput, storage)
	}
	var out StorageIdentity
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/storage/"+url.PathEscape(storage)+"/identity", &out); err != nil {
		return StorageIdentity{}, fmt.Errorf("get storage %s identity on %s: %w", storage, node, err)
	}
	return out, nil
}
