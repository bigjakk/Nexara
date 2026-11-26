package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// A sync job's configuration (proxmox-backup src/api2/config/sync.rs) and the
// remotes a job syncs with (src/api2/config/remote.rs). A job is addressed by
// its id, a remote and a remote's datastore by theirs, each a path segment.

// GetSyncJob reads one sync job's configuration, and the digest of sync.cfg,
// which PBS answers beside it. The job's Config is the whole object, in PBS's
// names, as the collector stores it from /admin/sync less the run state.
func (c *PBSClient) GetSyncJob(ctx context.Context, id string) (*PBSSyncJob, string, error) {
	if id == "" {
		return nil, "", fmt.Errorf("sync job id is required")
	}
	var job PBSSyncJob
	digest, err := c.doWithDigest(ctx, "/config/sync/"+url.PathEscape(id), &job)
	if err != nil {
		return nil, "", fmt.Errorf("get sync job %s: %w", id, err)
	}
	return &job, digest, nil
}

// CreateSyncJob creates a sync job: form holds its id and options, under PBS's
// names, a list as repeated keys.
func (c *PBSClient) CreateSyncJob(ctx context.Context, form url.Values) error {
	if form.Get("id") == "" {
		return fmt.Errorf("sync job id is required")
	}
	if err := c.doPost(ctx, "/config/sync", form, nil); err != nil {
		return fmt.Errorf("create sync job %s: %w", form.Get("id"), err)
	}
	return nil
}

// UpdateSyncJob changes a sync job: form holds the options to set, those to
// clear as delete, and the digest of the read the change was made from. PBS
// merges it into the job.
func (c *PBSClient) UpdateSyncJob(ctx context.Context, id string, form url.Values) error {
	if id == "" {
		return fmt.Errorf("sync job id is required")
	}
	if err := c.doPut(ctx, "/config/sync/"+url.PathEscape(id), form, nil); err != nil {
		return fmt.Errorf("update sync job %s: %w", id, err)
	}
	return nil
}

// DeleteSyncJob removes a sync job, refused by PBS when digest is set and
// sync.cfg has changed since the read it came from.
func (c *PBSClient) DeleteSyncJob(ctx context.Context, id, digest string) error {
	if id == "" {
		return fmt.Errorf("sync job id is required")
	}
	path := "/config/sync/" + url.PathEscape(id)
	if digest != "" {
		path += "?" + url.Values{"digest": {digest}}.Encode()
	}
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete sync job %s: %w", id, err)
	}
	return nil
}

// GetRemotes lists the remotes the token may see (Remote.Audit), without
// their passwords (PBSRemote).
func (c *PBSClient) GetRemotes(ctx context.Context) ([]PBSRemote, error) {
	var remotes []PBSRemote
	if err := c.do(ctx, "/config/remote", &remotes); err != nil {
		return nil, fmt.Errorf("get PBS remotes: %w", err)
	}
	return remotes, nil
}

// ScanRemoteDatastores lists a remote's datastores, which the PBS reads from
// the remote itself, signing in with the remote's credentials.
func (c *PBSClient) ScanRemoteDatastores(ctx context.Context, remote string) ([]PBSDatastore, error) {
	if remote == "" {
		return nil, fmt.Errorf("remote is required")
	}
	var stores []PBSDatastore
	if err := c.do(ctx, "/config/remote/"+url.PathEscape(remote)+"/scan", &stores); err != nil {
		return nil, fmt.Errorf("scan datastores of remote %s: %w", remote, err)
	}
	return stores, nil
}

// ScanRemoteNamespaces lists the namespaces of a remote's datastore.
func (c *PBSClient) ScanRemoteNamespaces(ctx context.Context, remote, store string) ([]PBSNamespace, error) {
	if remote == "" || store == "" {
		return nil, fmt.Errorf("remote and store are required")
	}
	path := "/config/remote/" + url.PathEscape(remote) + "/scan/" + url.PathEscape(store) + "/namespaces"
	var namespaces []PBSNamespace
	if err := c.do(ctx, path, &namespaces); err != nil {
		return nil, fmt.Errorf("scan namespaces of %s on remote %s: %w", store, remote, err)
	}
	return namespaces, nil
}

// ScanRemoteGroups lists the backup groups of one namespace ("" the root) of a
// remote's datastore. PBS names the namespace "namespace" here, not "ns", and
// is sent it only when it names one.
func (c *PBSClient) ScanRemoteGroups(ctx context.Context, remote, store, ns string) ([]PBSBackupGroup, error) {
	if remote == "" || store == "" {
		return nil, fmt.Errorf("remote and store are required")
	}
	path := "/config/remote/" + url.PathEscape(remote) + "/scan/" + url.PathEscape(store) + "/groups"
	if ns != "" {
		path += "?" + url.Values{"namespace": {ns}}.Encode()
	}
	var groups []PBSBackupGroup
	if err := c.do(ctx, path, &groups); err != nil {
		return nil, fmt.Errorf("scan backup groups of %s on remote %s: %w", store, remote, err)
	}
	return groups, nil
}
