package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// A PBS server's job configuration: /config/<section>/{id}, a job's options
// under PBS's own names, sent as a form, as PBS's GUI sends them (proxmox-backup
// src/api2/config/{verify,prune}.rs). PBS merges a change into the job, clears
// what delete names, and refuses one whose digest is stale.

// GetVerifyJobConfig reads one verify job and the digest of verification.cfg.
func (c *PBSClient) GetVerifyJobConfig(ctx context.Context, id string) (*PBSJobConfig, error) {
	return c.getJobConfig(ctx, "verify", id)
}

// CreateVerifyJob adds a verify job: form holds its id, store and options.
func (c *PBSClient) CreateVerifyJob(ctx context.Context, form url.Values) error {
	if err := c.doPost(ctx, "/config/verify", form, nil); err != nil {
		return fmt.Errorf("create verify job %s: %w", form.Get("id"), err)
	}
	return nil
}

// UpdateVerifyJob changes a verify job: form holds the options to set, those
// to clear as delete, and the digest of the read the change was made from.
func (c *PBSClient) UpdateVerifyJob(ctx context.Context, id string, form url.Values) error {
	return c.updateJob(ctx, "verify", id, form)
}

// DeleteVerifyJob removes a verify job; digest, when set, is that of the read
// the removal was decided from.
func (c *PBSClient) DeleteVerifyJob(ctx context.Context, id, digest string) error {
	return c.deleteJob(ctx, "verify", id, digest)
}

// GetPruneJobConfig reads one prune job and the digest of prune.cfg.
func (c *PBSClient) GetPruneJobConfig(ctx context.Context, id string) (*PBSJobConfig, error) {
	return c.getJobConfig(ctx, "prune", id)
}

// CreatePruneJob adds a prune job: form holds its id, store, schedule and
// options.
func (c *PBSClient) CreatePruneJob(ctx context.Context, form url.Values) error {
	if err := c.doPost(ctx, "/config/prune", form, nil); err != nil {
		return fmt.Errorf("create prune job %s: %w", form.Get("id"), err)
	}
	return nil
}

// UpdatePruneJob changes a prune job, as UpdateVerifyJob a verify job.
func (c *PBSClient) UpdatePruneJob(ctx context.Context, id string, form url.Values) error {
	return c.updateJob(ctx, "prune", id, form)
}

// DeletePruneJob removes a prune job, as DeleteVerifyJob a verify job.
func (c *PBSClient) DeletePruneJob(ctx context.Context, id, digest string) error {
	return c.deleteJob(ctx, "prune", id, digest)
}

// RunPruneJob runs a prune job now, a disabled one too, as PBS's Run now does,
// and returns its task's UPID: run_prune_job answers it although the schema
// says null (src/api2/admin/prune.rs).
func (c *PBSClient) RunPruneJob(ctx context.Context, id string) (string, error) {
	if id == "" {
		return "", fmt.Errorf("job ID is required")
	}
	var upid string
	if err := c.doPost(ctx, "/admin/prune/"+url.PathEscape(id)+"/run", nil, &upid); err != nil {
		return "", fmt.Errorf("run prune job %s: %w", id, err)
	}
	return upid, nil
}

func (c *PBSClient) getJobConfig(ctx context.Context, section, id string) (*PBSJobConfig, error) {
	if id == "" {
		return nil, fmt.Errorf("job ID is required")
	}
	cfg := PBSJobConfig{}
	digest, err := c.doWithDigest(ctx, "/config/"+section+"/"+url.PathEscape(id), &cfg.Config)
	if err != nil {
		return nil, fmt.Errorf("get %s job %s: %w", section, id, err)
	}
	cfg.Digest = digest
	return &cfg, nil
}

func (c *PBSClient) updateJob(ctx context.Context, section, id string, form url.Values) error {
	if id == "" {
		return fmt.Errorf("job ID is required")
	}
	if err := c.doPut(ctx, "/config/"+section+"/"+url.PathEscape(id), form, nil); err != nil {
		return fmt.Errorf("update %s job %s: %w", section, id, err)
	}
	return nil
}

func (c *PBSClient) deleteJob(ctx context.Context, section, id, digest string) error {
	if id == "" {
		return fmt.Errorf("job ID is required")
	}
	path := "/config/" + section + "/" + url.PathEscape(id)
	if digest != "" {
		path += "?" + url.Values{"digest": {digest}}.Encode()
	}
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete %s job %s: %w", section, id, err)
	}
	return nil
}
