package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// CreatePBSDatastore adds a datastore to the server as a task and returns its UPID
// (src/api2/config/datastore.rs create_datastore): form holds name, path and what
// else is set, under PBS's names — backend for an S3 datastore, backing-device
// for a removable one, reuse-datastore and overwrite-in-use, the schedules and
// keep-* options PBS turns into a prune job, and the option keys. PBS checks an
// S3 bucket first, so a bucket it cannot reach is the call's refusal, not a task.
func (c *PBSClient) CreatePBSDatastore(ctx context.Context, form url.Values) (string, error) {
	var upid optionalUPID
	if err := c.doPost(ctx, "/config/datastore", form, &upid); err != nil {
		return "", fmt.Errorf("create PBS datastore %s: %w", form.Get("name"), err)
	}
	return string(upid), nil
}

// PBSDatastoreRemoval is what removing a datastore asks PBS (delete_datastore).
type PBSDatastoreRemoval struct {
	// DestroyData deletes the datastore's contents as well; for an S3 datastore
	// the bucket's objects and the local cache.
	DestroyData bool
	// KeepJobConfigs keeps the verify, sync, prune and tape jobs and the
	// /datastore/{name} ACL entries PBS otherwise removes with the datastore.
	KeepJobConfigs bool
	// Digest is datastore.cfg's digest the caller read; "" for none.
	Digest string
}

// DeletePBSDatastore removes a datastore's configuration, and with DestroyData its
// contents, as a task, and returns the UPID. Without KeepJobConfigs PBS removes
// the store's jobs and ACL entries before it starts the task.
func (c *PBSClient) DeletePBSDatastore(ctx context.Context, name string, req PBSDatastoreRemoval) (string, error) {
	if err := validatePathSegment("datastore name", name); err != nil {
		return "", err
	}
	q := url.Values{}
	if req.DestroyData {
		q.Set("destroy-data", "true")
	}
	if req.KeepJobConfigs {
		q.Set("keep-job-configs", "true")
	}
	if req.Digest != "" {
		q.Set("digest", req.Digest)
	}
	path := "/config/datastore/" + url.PathEscape(name)
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var upid optionalUPID
	if err := c.doDelete(ctx, path, &upid); err != nil {
		return "", fmt.Errorf("delete PBS datastore %s: %w", name, err)
	}
	return string(upid), nil
}

// PBSTapeBackupJob is a tape backup job as far as removing a datastore cares:
// PBS removes those of the store with it.
type PBSTapeBackupJob struct {
	ID    string `json:"id"`
	Store string `json:"store"`
}

// GetTapeBackupJobs lists the tape backup jobs the token may audit
// (src/api2/tape/backup.rs list_tape_backup_jobs).
func (c *PBSClient) GetTapeBackupJobs(ctx context.Context) ([]PBSTapeBackupJob, error) {
	var jobs []PBSTapeBackupJob
	if err := c.do(ctx, "/tape/backup", &jobs); err != nil {
		return nil, fmt.Errorf("get PBS tape backup jobs: %w", err)
	}
	return jobs, nil
}
