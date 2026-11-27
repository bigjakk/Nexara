package proxmox

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// replicationNodeTimeout bounds each node's status read, so one node that hangs
// (pveproxy forwarding to a host that is down) cannot stall the others' jobs.
const replicationNodeTimeout = 10 * time.Second

// GetNodeReplication reads GET /nodes/{node}/replication: the run state
// (last_sync, fail_count, error, …) of the jobs of the guests that node holds.
// /cluster/replication carries configuration only.
func (c *Client) GetNodeReplication(ctx context.Context, node string) ([]ReplicationJob, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	var jobs []ReplicationJob
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/replication", &jobs); err != nil {
		return nil, fmt.Errorf("get replication status on %s: %w", node, err)
	}
	return jobs, nil
}

// ReplicationJobsWithStatus is the cluster's job configuration with each job's
// run state from the nodes. A job no node reported (its node could not be read,
// or none holds the guest) keeps StatusKnown=false.
func (c *Client) ReplicationJobsWithStatus(ctx context.Context, nodes []string) ([]ReplicationJob, error) {
	jobs, err := c.GetReplicationJobs(ctx)
	if err != nil {
		return nil, err
	}
	if len(jobs) == 0 {
		// Most clusters have none, and each node read takes the replication.cfg lock.
		return jobs, nil
	}
	perNode := make([][]ReplicationJob, len(nodes))
	var wg sync.WaitGroup
	for i, node := range nodes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			nctx, cancel := context.WithTimeout(ctx, replicationNodeTimeout)
			defer cancel()
			st, err := c.GetNodeReplication(nctx, node)
			if err != nil {
				slog.Debug("replication status unreadable on a node", "node", node, "error", err)
				return
			}
			perNode[i] = st
		}()
	}
	wg.Wait()
	return mergeReplicationStatus(jobs, perNode), nil
}

// mergeReplicationStatus lays each node-reported job's run state over the
// configured job of the same id. An unread node contributes nothing.
func mergeReplicationStatus(jobs []ReplicationJob, perNode [][]ReplicationJob) []ReplicationJob {
	status := make(map[string]ReplicationJob)
	for _, node := range perNode {
		for _, st := range node {
			status[st.ID] = st
		}
	}
	out := make([]ReplicationJob, len(jobs))
	for i, j := range jobs {
		if st, ok := status[j.ID]; ok {
			j.Error = st.Error
			j.Duration = st.Duration
			j.FailCount = st.FailCount
			j.LastSync = st.LastSync
			j.LastTry = st.LastTry
			j.NextSync = st.NextSync
			j.PID = st.PID
			j.VMType = st.VMType
			// The node's view is current (after an HA recovery the config's is not).
			if st.Source != "" {
				j.Source = st.Source
			}
			if st.Target != "" {
				j.Target = st.Target
			}
			if j.RemoveJob == "" {
				j.RemoveJob = st.RemoveJob
			}
			j.StatusKnown = true
		}
		out[i] = j
	}
	return out
}

func (c *Client) GetReplicationJobs(ctx context.Context) ([]ReplicationJob, error) {
	var jobs []ReplicationJob
	if err := c.do(ctx, "/cluster/replication", &jobs); err != nil {
		return nil, fmt.Errorf("get replication jobs: %w", err)
	}
	return jobs, nil
}
func (c *Client) CreateReplicationJob(ctx context.Context, params CreateReplicationJobParams) error {
	form := url.Values{}
	form.Set("id", params.ID)
	form.Set("type", params.Type)
	form.Set("target", params.Target)
	if params.Schedule != "" {
		form.Set("schedule", params.Schedule)
	}
	if params.Rate != "" {
		form.Set("rate", params.Rate)
	}
	if params.Comment != "" {
		form.Set("comment", params.Comment)
	}
	if params.Disable != nil {
		form.Set("disable", strconv.Itoa(*params.Disable))
	}
	if params.SkipFreezeFS != nil {
		form.Set("skip-freeze-fs", boolToPVE(*params.SkipFreezeFS))
	}
	if err := c.doPost(ctx, "/cluster/replication", form, nil); err != nil {
		return fmt.Errorf("create replication job %s: %w", params.ID, err)
	}
	return nil
}
func (c *Client) GetReplicationJob(ctx context.Context, id string) (*ReplicationJob, error) {
	path := "/cluster/replication/" + url.PathEscape(id)
	var job ReplicationJob
	if err := c.do(ctx, path, &job); err != nil {
		return nil, fmt.Errorf("get replication job %s: %w", id, err)
	}
	return &job, nil
}
func (c *Client) UpdateReplicationJob(ctx context.Context, id string, params UpdateReplicationJobParams) error {
	form := url.Values{}
	if params.Schedule != "" {
		form.Set("schedule", params.Schedule)
	}
	if params.Rate != "" {
		form.Set("rate", params.Rate)
	}
	if params.Comment != "" {
		form.Set("comment", params.Comment)
	}
	if params.Disable != nil {
		form.Set("disable", strconv.Itoa(*params.Disable))
	}
	if params.SkipFreezeFS != nil {
		form.Set("skip-freeze-fs", boolToPVE(*params.SkipFreezeFS))
	}
	if params.RemoveJob != "" {
		form.Set("remove_job", params.RemoveJob)
	}
	if len(params.Delete) > 0 {
		form.Set("delete", strings.Join(params.Delete, ","))
	}
	if params.Digest != "" {
		form.Set("digest", params.Digest)
	}
	path := "/cluster/replication/" + url.PathEscape(id)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update replication job %s: %w", id, err)
	}
	return nil
}
func (c *Client) DeleteReplicationJob(ctx context.Context, id string, params DeleteReplicationJobParams) error {
	path := "/cluster/replication/" + url.PathEscape(id) + params.query()
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete replication job %s: %w", id, err)
	}
	return nil
}
func (c *Client) TriggerReplication(ctx context.Context, node, id string) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	path := "/nodes/" + url.PathEscape(node) + "/replication/" + url.PathEscape(id) + "/schedule_now"
	var upid string
	if err := c.doPost(ctx, path, nil, &upid); err != nil {
		return "", fmt.Errorf("trigger replication %s on %s: %w", id, node, err)
	}
	return upid, nil
}

// GetReplicationStatus reads one job on the node holding its guest (GET
// /nodes/{node}/replication/{id}/status, PVE/API2/Replication.pm job_status):
// its configuration with its run state, as the node list's, so StatusKnown is
// set. Any other node answers "no such replication job".
func (c *Client) GetReplicationStatus(ctx context.Context, node, id string) (*ReplicationJob, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	path := "/nodes/" + url.PathEscape(node) + "/replication/" + url.PathEscape(id) + "/status"
	var job ReplicationJob
	if err := c.do(ctx, path, &job); err != nil {
		return nil, fmt.Errorf("get replication status %s on %s: %w", id, node, err)
	}
	job.StatusKnown = true
	return &job, nil
}

// GetReplicationLog reads a page of a job's log on node, which holds its last
// run only: limit lines from start, each sent only when positive, and the log's
// line count (pve-common dump_logfile, set as the reply's total).
func (c *Client) GetReplicationLog(ctx context.Context, node, id string, start, limit int) ([]ReplicationLogEntry, int, error) {
	if err := validateNodeName(node); err != nil {
		return nil, 0, err
	}
	path := "/nodes/" + url.PathEscape(node) + "/replication/" + url.PathEscape(id) + "/log"
	q := url.Values{}
	if start > 0 {
		q.Set("start", strconv.Itoa(start))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var entries []ReplicationLogEntry
	total, err := c.doWithTotal(ctx, path, &entries)
	if err != nil {
		return nil, 0, fmt.Errorf("get replication log %s on %s: %w", id, node, err)
	}
	return entries, total, nil
}
