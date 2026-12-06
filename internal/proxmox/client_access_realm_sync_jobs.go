package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// A realm sync job is a scheduled sync of an LDAP or AD realm (pve-access-control
// API2/Jobs/RealmSync.pm, kept in jobs.cfg): its options are the ones of the sync
// itself, which POST /access/domains/{realm}/sync takes.

// realmSyncJobIDPattern is pve-configid (pve-common JSONSchema.pm CONFIGID_RE), at
// most 64 long (Job/Registry.pm).
var realmSyncJobIDPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]+$`)

// DeletableRealmSyncJobKeys are the options an edit may clear: schedule and scope
// are required and realm is fixed.
var DeletableRealmSyncJobKeys = []string{"comment", "enable-new", "remove-vanished", "enabled"}

// RealmSyncJob is one job as Proxmox lists it. Enabled is true unless the job says
// otherwise (Job/Registry.pm fills it in).
type RealmSyncJob struct {
	ID             string    `json:"id"`
	Enabled        *FlexBool `json:"enabled"`
	Realm          string    `json:"realm"`
	Schedule       string    `json:"schedule"`
	Scope          string    `json:"scope,omitempty"`
	EnableNew      *FlexBool `json:"enable-new,omitempty"`
	RemoveVanished string    `json:"remove-vanished,omitempty"`
	Comment        string    `json:"comment,omitempty"`
	LastRun        *int64    `json:"last-run,omitempty"`
	NextRun        *int64    `json:"next-run,omitempty"`
}

// IsEnabled reports whether the job runs on its schedule.
func (j RealmSyncJob) IsEnabled() bool { return j.Enabled == nil || bool(*j.Enabled) }

func (j *RealmSyncJob) normalize() {
	enabled := FlexBool(j.IsEnabled())
	j.Enabled = &enabled
}

// RealmSyncJobParams are the options of a create or an edit; a nil or empty field
// is not sent.
type RealmSyncJobParams struct {
	Realm          string // create only: fixed after
	Schedule       string
	Scope          string
	Comment        string
	RemoveVanished string
	Enabled        *bool
	EnableNew      *bool
	Delete         []string // edit only
}

func validateRealmSyncJobID(id string) error {
	if len(id) > 64 || !realmSyncJobIDPattern.MatchString(id) {
		return fmt.Errorf("%w: a job id starts with a letter and holds letters, digits, - and _ (2 to 64)", ErrInvalidInput)
	}
	return nil
}

func (p RealmSyncJobParams) form(create bool) (url.Values, error) {
	form := url.Values{}
	set := func(key, value string) {
		if value != "" {
			form.Set(key, value)
		}
	}
	if create {
		set("realm", p.Realm)
	}
	set("schedule", p.Schedule)
	set("comment", p.Comment)
	switch p.Scope {
	case "":
	case "users", "groups", "both":
		form.Set("scope", p.Scope)
	default:
		return nil, fmt.Errorf("%w: scope must be users, groups or both", ErrInvalidInput)
	}
	if p.RemoveVanished != "" {
		if !realmRemoveVanishedPattern.MatchString(p.RemoveVanished) {
			return nil, fmt.Errorf("%w: remove-vanished must be a semicolon-separated list of acl, properties and entry, or none", ErrInvalidInput)
		}
		form.Set("remove-vanished", p.RemoveVanished)
	}
	if p.Enabled != nil {
		form.Set("enabled", boolToPVE(*p.Enabled))
	}
	if p.EnableNew != nil {
		form.Set("enable-new", boolToPVE(*p.EnableNew))
	}
	for _, key := range p.Delete {
		if form.Has(key) {
			return nil, fmt.Errorf("%w: %s is both set and deleted", ErrInvalidInput, key)
		}
	}
	if len(p.Delete) > 0 {
		form.Set("delete", strings.Join(p.Delete, ","))
	}
	return form, nil
}

// GetRealmSyncJobs lists the cluster's realm sync jobs, with their last and next run.
func (c *Client) GetRealmSyncJobs(ctx context.Context) ([]RealmSyncJob, error) {
	var jobs []RealmSyncJob
	if err := c.do(ctx, "/cluster/jobs/realm-sync", &jobs); err != nil {
		return nil, fmt.Errorf("get realm sync jobs: %w", err)
	}
	for i := range jobs {
		jobs[i].normalize()
	}
	return jobs, nil
}

// GetRealmSyncJob reads one job's definition.
func (c *Client) GetRealmSyncJob(ctx context.Context, id string) (*RealmSyncJob, error) {
	if err := validateRealmSyncJobID(id); err != nil {
		return nil, err
	}
	var job RealmSyncJob
	if err := c.do(ctx, "/cluster/jobs/realm-sync/"+url.PathEscape(id), &job); err != nil {
		return nil, fmt.Errorf("get realm sync job %s: %w", id, err)
	}
	job.ID = id
	job.normalize()
	return &job, nil
}

// CreateRealmSyncJob adds a job for an LDAP or AD realm.
func (c *Client) CreateRealmSyncJob(ctx context.Context, id string, p RealmSyncJobParams) error {
	if err := validateRealmSyncJobID(id); err != nil {
		return err
	}
	if err := validateRealm(p.Realm); err != nil {
		return err
	}
	form, err := p.form(true)
	if err != nil {
		return err
	}
	if err := c.doPost(ctx, "/cluster/jobs/realm-sync/"+url.PathEscape(id), form, nil); err != nil {
		return fmt.Errorf("create realm sync job %s: %w", id, err)
	}
	return nil
}

// UpdateRealmSyncJob changes a job: the options named, and delete clears.
func (c *Client) UpdateRealmSyncJob(ctx context.Context, id string, p RealmSyncJobParams) error {
	if err := validateRealmSyncJobID(id); err != nil {
		return err
	}
	form, err := p.form(false)
	if err != nil {
		return err
	}
	if err := c.doPut(ctx, "/cluster/jobs/realm-sync/"+url.PathEscape(id), form, nil); err != nil {
		return fmt.Errorf("update realm sync job %s: %w", id, err)
	}
	return nil
}

// DeleteRealmSyncJob removes a job and its run state.
func (c *Client) DeleteRealmSyncJob(ctx context.Context, id string) error {
	if err := validateRealmSyncJobID(id); err != nil {
		return err
	}
	if err := c.doDelete(ctx, "/cluster/jobs/realm-sync/"+url.PathEscape(id), nil); err != nil {
		return fmt.Errorf("delete realm sync job %s: %w", id, err)
	}
	return nil
}
