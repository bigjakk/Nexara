package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
)

// The PBS server's own administration: services, logs, the clock and apt. Every
// call is on "localhost", the one node a PBS has (src/api2/node/mod.rs).

// pbsNode is the node segment every PBS node route takes.
const pbsNode = "/nodes/localhost"

// PBSServiceCommands are the commands POST /nodes/localhost/services/{service}/{cmd}
// accepts (src/api2/node/services.rs).
var PBSServiceCommands = []string{"start", "stop", "restart", "reload"}

// PBSServices are the services PBS lists and its GUI offers actions on
// (src/api2/node/services.rs SERVICE_NAME_LIST). PBS runs systemctl on whatever
// unit it is given, so a service outside the list is refused here.
var PBSServices = []string{
	"proxmox-backup", "proxmox-backup-proxy", "sshd", "systemd-journald", "cron", "postfix", "chrony",
}

// GetServices reads GET /nodes/localhost/services: PBS's own services with
// their state, in the shape Proxmox VE's service list has (service, name, desc,
// state, unit-state). It needs Sys.Audit on /system/services.
func (c *PBSClient) GetServices(ctx context.Context) ([]NodeService, error) {
	var services []NodeService
	if err := c.do(ctx, pbsNode+"/services", &services); err != nil {
		return nil, fmt.Errorf("get PBS services: %w", err)
	}
	return services, nil
}

// RunServiceCommand starts, stops, restarts or reloads one service and returns
// the task's UPID: PBS runs the systemctl call as a worker (srvstart, srvstop,
// srvrestart or srvreload). It needs Sys.Modify on /system/services/{service}.
func (c *PBSClient) RunServiceCommand(ctx context.Context, service, cmd string) (string, error) {
	if err := validatePathSegment("service", service); err != nil {
		return "", err
	}
	if !slices.Contains(PBSServices, service) {
		return "", fmt.Errorf("%w: %q is not a service of a PBS server", ErrInvalidInput, service)
	}
	if !slices.Contains(PBSServiceCommands, cmd) {
		return "", fmt.Errorf("%w: %q is not a service command", ErrInvalidInput, cmd)
	}
	var upid string
	if err := c.doPost(ctx, pbsNode+"/services/"+url.PathEscape(service)+"/"+cmd, nil, &upid); err != nil {
		return "", fmt.Errorf("%s service %s: %w", cmd, service, err)
	}
	return upid, nil
}

// GetJournal reads GET /nodes/localhost/journal as text lines. The filters of
// opts (priority, service, unit, kernel, identifiers, units) are known from
// PBS 4.2.3 (CapPBSJournalFilters); an older server refuses them as unknown
// parameters, so the caller sends them only to one that has them.
func (c *PBSClient) GetJournal(ctx context.Context, opts JournalOptions) ([]string, error) {
	var lines []string
	if err := c.readPBSJournal(ctx, opts.query(false), &lines); err != nil {
		return nil, err
	}
	return lines, nil
}

// GetJournalRecords is GetJournal with structured=1 (PBS 4.2.3), decoded as
// Proxmox VE's structured journal is: both run mini-journalreader.
func (c *PBSClient) GetJournalRecords(ctx context.Context, opts JournalOptions) (*JournalRecords, error) {
	var raw []journalRecord
	if err := c.readPBSJournal(ctx, opts.query(true), &raw); err != nil {
		return nil, err
	}
	return foldJournalRecords(raw), nil
}

func (c *PBSClient) readPBSJournal(ctx context.Context, q url.Values, dst any) error {
	path := pbsNode + "/journal"
	if qs := q.Encode(); qs != "" {
		path += "?" + qs
	}
	if err := c.do(ctx, path, dst); err != nil {
		return fmt.Errorf("get PBS journal: %w", err)
	}
	return nil
}

// GetSyslog reads one page of GET /nodes/localhost/syslog and the total. since
// and until are PBS's local wall clock, YYYY-MM-DD[ HH:MM[:SS]]. A negative
// start asks for the newest page.
func (c *PBSClient) GetSyslog(ctx context.Context, start, limit int, since, until, service string) ([]SyslogEntry, int, error) {
	entries, total, err := c.readSyslog(ctx, pbsNode+"/syslog", start, limit, since, until, service)
	if err != nil {
		return nil, 0, fmt.Errorf("get PBS syslog: %w", err)
	}
	return entries, total, nil
}

// GetAptUpdates reads GET /nodes/localhost/apt/update: the pending updates. It
// needs Sys.Audit on /.
func (c *PBSClient) GetAptUpdates(ctx context.Context) ([]AptUpdate, error) {
	var updates []AptUpdate
	if err := c.do(ctx, pbsNode+"/apt/update", &updates); err != nil {
		return nil, fmt.Errorf("get PBS package updates: %w", err)
	}
	return updates, nil
}

// UpdateAptDatabase runs apt-get update (POST /nodes/localhost/apt/update) and
// returns the task's UPID. notify and quiet are sent only when set. It needs
// Sys.Modify on /.
func (c *PBSClient) UpdateAptDatabase(ctx context.Context, opts AptUpdateOptions) (string, error) {
	var form url.Values
	for key, on := range map[string]bool{"notify": opts.Notify, "quiet": opts.Quiet} {
		if on {
			if form == nil {
				form = url.Values{}
			}
			form.Set(key, "1")
		}
	}
	var upid string
	if err := c.doPost(ctx, pbsNode+"/apt/update", form, &upid); err != nil {
		return "", fmt.Errorf("refresh PBS package lists: %w", err)
	}
	return upid, nil
}

// GetAptVersions reads GET /nodes/localhost/apt/versions: the installed
// versions of PBS's important packages, ExtraInfo naming the running kernel
// and server version. It needs Sys.Audit on /.
func (c *PBSClient) GetAptVersions(ctx context.Context) ([]AptPackageVersion, error) {
	var versions []AptPackageVersion
	if err := c.do(ctx, pbsNode+"/apt/versions", &versions); err != nil {
		return nil, fmt.Errorf("get PBS package versions: %w", err)
	}
	return versions, nil
}

// GetAptChangelog reads GET /nodes/localhost/apt/changelog: a package's
// changelog as text (PBS's schema says UPID, but the body is the text, as
// apt_get_changelog returns it). It needs Sys.Modify on /.
func (c *PBSClient) GetAptChangelog(ctx context.Context, name, version string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("%w: package name is required", ErrInvalidInput)
	}
	q := url.Values{}
	q.Set("name", name)
	if version != "" {
		q.Set("version", version)
	}
	var text string
	if err := c.do(ctx, pbsNode+"/apt/changelog?"+q.Encode(), &text); err != nil {
		return "", fmt.Errorf("get PBS changelog of %s: %w", name, err)
	}
	return text, nil
}

// GetAptUpdateChangelogs reads GET /nodes/localhost/apt/update-changelogs: the
// changelog entries of every pending update, grouped by source package. It
// needs Sys.Modify on /, and a PBS that has the call (PBS_FEATURES.UPDATE_CHANGELOGS);
// an older one answers 404 or 501, which is ErrNotFound or ErrNotImplemented.
func (c *PBSClient) GetAptUpdateChangelogs(ctx context.Context) ([]AptChangelogGroup, error) {
	var groups []AptChangelogGroup
	if err := c.do(ctx, pbsNode+"/apt/update-changelogs", &groups); err != nil {
		return nil, fmt.Errorf("get the changelogs of the pending PBS updates: %w", err)
	}
	return groups, nil
}

// GetAptRepositories reads GET /nodes/localhost/apt/repositories. It needs
// Sys.Audit on /.
func (c *PBSClient) GetAptRepositories(ctx context.Context) (*AptRepositoryResponse, error) {
	var resp AptRepositoryResponse
	if err := c.do(ctx, pbsNode+"/apt/repositories", &resp); err != nil {
		return nil, fmt.Errorf("get PBS apt repositories: %w", err)
	}
	return &resp, nil
}

// AddAptStandardRepository adds one of the standard repositories by handle
// (PUT /nodes/localhost/apt/repositories). digest, when given, makes PBS refuse
// the change if the files changed since the read. It needs Sys.Modify on /.
func (c *PBSClient) AddAptStandardRepository(ctx context.Context, handle, digest string) error {
	form := url.Values{}
	form.Set("handle", handle)
	if digest != "" {
		form.Set("digest", digest)
	}
	if err := c.doPut(ctx, pbsNode+"/apt/repositories", form, nil); err != nil {
		return fmt.Errorf("add standard PBS apt repository %q: %w", handle, err)
	}
	return nil
}

// SetAptRepository enables or disables one entry (POST
// /nodes/localhost/apt/repositories): the file's path and the entry's index in
// it, as the read reports them. enabled nil leaves the entry as it is. It needs Sys.Modify on /.
func (c *PBSClient) SetAptRepository(ctx context.Context, path string, index int, enabled *bool, digest string) error {
	form := url.Values{}
	form.Set("path", path)
	form.Set("index", strconv.Itoa(index))
	if enabled != nil {
		form.Set("enabled", strconv.FormatBool(*enabled))
	}
	if digest != "" {
		form.Set("digest", digest)
	}
	if err := c.doPost(ctx, pbsNode+"/apt/repositories", form, nil); err != nil {
		return fmt.Errorf("set PBS apt repository: %w", err)
	}
	return nil
}
