package proxmox

import (
	"encoding/json"
	"net/url"
	"strconv"
)

// PBSDatastore is one datastore of GET /api2/json/admin/datastore, pbs-api-types'
// DataStoreListItem (src/api2/admin/datastore.rs get_datastore_list), which
// carries no path.
type PBSDatastore struct {
	Name string `json:"store"`
	// Comment is the first non-empty line of the datastore's notes.
	Comment string `json:"comment,omitempty"`
	// MountStatus is mounted or notmounted for a removable datastore and
	// nonremovable for any other (PBS 3.3).
	MountStatus string `json:"mount-status,omitempty"`
	// Maintenance is the maintenance mode as stored, type=…[,message="…"];
	// absent for none.
	Maintenance string `json:"maintenance,omitempty"`
	// BackendType is filesystem or s3 (PBS 4.0).
	BackendType string `json:"backend-type,omitempty"`
}

// PBSDatastoreStatus is one datastore of GET /api2/json/status/datastore-usage,
// pbs-api-types' DataStoreStatusListItem (src/api2/status/mod.rs datastore_status).
type PBSDatastoreStatus struct {
	Store string `json:"store"`
	// Total, Used and Avail are absent for a datastore PBS cannot size (an
	// unmounted removable store, an offline or erroring one, one the token may
	// not read). They are pointers without omitempty so Nexara serves null
	// rather than a 0 that reads as an empty disk.
	Total       *int64 `json:"total"`
	Used        *int64 `json:"used"`
	Avail       *int64 `json:"avail"`
	Error       string `json:"error,omitempty"`
	MountStatus string `json:"mount-status,omitempty"`
	// History is a month of usage, used over total, a sample every
	// HistoryDelta seconds from HistoryStart (Unix seconds), null where the RRD
	// holds none. EstimatedFullDate is when PBS's regression over at least
	// seven of them reaches full, in Unix seconds; 0, or a time already past,
	// is never. PBS sends neither for a datastore it did not size.
	History           []*float64 `json:"history,omitempty"`
	HistoryStart      *int64     `json:"history-start,omitempty"`
	HistoryDelta      *int64     `json:"history-delta,omitempty"`
	EstimatedFullDate *int64     `json:"estimated-full-date,omitempty"`
	// GCStatus is the last garbage collection's figures, the chunks still
	// marked bad among them (still-bad).
	GCStatus *PBSGarbageCollectionStatus `json:"gc-status,omitempty"`
	// BackendType is filesystem or s3 (PBS 4.0).
	BackendType string `json:"backend-type,omitempty"`
}

// Sized reports whether PBS gave all three sizes.
func (s PBSDatastoreStatus) Sized() bool {
	return s.Total != nil && s.Used != nil && s.Avail != nil
}

// PBSGCStatus represents the garbage collection status.
type PBSGCStatus struct {
	UPID string `json:"upid,omitempty"`
}

// PBSBackupGroup represents a backup group from GET /api2/json/admin/datastore/{store}/groups.
type PBSBackupGroup struct {
	BackupType  string `json:"backup-type"`
	BackupID    string `json:"backup-id"`
	LastBackup  int64  `json:"last-backup"`
	BackupCount int    `json:"backup-count"`
	Owner       string `json:"owner,omitempty"`
}

// PBSSnapshot represents a snapshot from GET /api2/json/admin/datastore/{store}/snapshots.
type PBSSnapshot struct {
	BackupType   string                 `json:"backup-type"`
	BackupID     string                 `json:"backup-id"`
	BackupTime   int64                  `json:"backup-time"`
	Size         int64                  `json:"size,omitempty"`
	Verification *PBSVerificationStatus `json:"verification,omitempty"`
	Protected    bool                   `json:"protected,omitempty"`
	Comment      string                 `json:"comment,omitempty"`
	Owner        string                 `json:"owner,omitempty"`
	Files        []PBSSnapshotFile      `json:"files,omitempty"`
	// Fingerprint is that of the key that encrypted or signed the snapshot,
	// 32 bytes in hex joined by ":"; PBS's GUI names a key by the first eight.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// PBSSnapshotFile is one archive of a snapshot (pbs-api-types BackupContent).
// PBS's schema calls the items plain names while it sends objects, so a bare
// name is read as one without a crypt mode rather than failing the listing.
type PBSSnapshotFile struct {
	Filename  string `json:"filename"`
	CryptMode string `json:"crypt-mode,omitempty"`
	// Size is in bytes; PBS has none for a file its manifest does not list
	// (src/tools/mod.rs get_all_snapshot_files).
	Size *int64 `json:"size,omitempty"`
}

// UnmarshalJSON takes the object PBS sends, or a bare file name.
func (f *PBSSnapshotFile) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &f.Filename)
	}
	type plain PBSSnapshotFile
	return json.Unmarshal(b, (*plain)(f))
}

// VerifyState is the snapshot's last verification, ok or failed, and "" when
// it was never verified.
func (s PBSSnapshot) VerifyState() string {
	if s.Verification == nil {
		return ""
	}
	return s.Verification.State
}

// CryptMode is the snapshot's crypt mode as PBS's Content view sums its files
// (www/datastore/Content.js, PBS.Utils.calculateCryptMode): index.json.blob is
// never encrypted and not counted; any mixed file is mixed; every file
// encrypted is encrypt, every one signed sign-only; neither signed nor
// encrypted is none; anything else mixed.
func (s PBSSnapshot) CryptMode() string {
	var count, encrypted, signed, mixed int
	for _, f := range s.Files {
		if f.Filename == "index.json.blob" {
			continue
		}
		switch f.CryptMode {
		case "none":
		case "encrypt":
			encrypted++
		case "sign-only":
			signed++
		case "mixed":
			mixed++
		default:
			continue
		}
		count++
	}
	switch {
	case mixed > 0:
		return "mixed"
	case encrypted > 0 && encrypted == count:
		return "encrypt"
	case signed > 0 && signed == count:
		return "sign-only"
	case signed+encrypted == 0:
		return "none"
	}
	return "mixed"
}

// PBSVerificationStatus represents snapshot verification info.
type PBSVerificationStatus struct {
	State string `json:"state"`
	UPID  string `json:"upid,omitempty"`
}

// PBSSyncJob represents a sync job from GET /api2/json/admin/sync.
type PBSSyncJob struct {
	ID             string `json:"id"`
	Store          string `json:"store"`
	Remote         string `json:"remote,omitempty"`
	RemoteStore    string `json:"remote-store,omitempty"`
	Schedule       string `json:"schedule,omitempty"`
	LastRunState   string `json:"last-run-state,omitempty"`
	LastRunEndtime int64  `json:"last-run-endtime,omitempty"`
	LastRunUpid    string `json:"last-run-upid,omitempty"`
	NextRun        int64  `json:"next-run,omitempty"`
	Comment        string `json:"comment,omitempty"`
	// Config is the whole job as PBS answered it, less its run state
	// (pbsJobConfig): every option, in PBS's own names.
	Config json.RawMessage `json:"-"`
}

// UnmarshalJSON reads the job's fields and keeps its whole configuration.
func (j *PBSSyncJob) UnmarshalJSON(b []byte) error {
	type plain PBSSyncJob
	if err := json.Unmarshal(b, (*plain)(j)); err != nil {
		return err
	}
	cfg, err := pbsJobConfig(b)
	j.Config = cfg
	return err
}

// PBSVerifyJob represents a verify job from GET /api2/json/admin/verify.
type PBSVerifyJob struct {
	ID             string `json:"id"`
	Store          string `json:"store"`
	Schedule       string `json:"schedule,omitempty"`
	LastRunState   string `json:"last-run-state,omitempty"`
	LastRunEndtime int64  `json:"last-run-endtime,omitempty"`
	LastRunUpid    string `json:"last-run-upid,omitempty"`
	NextRun        int64  `json:"next-run,omitempty"`
	Comment        string `json:"comment,omitempty"`
	// Config is PBSSyncJob's, for a verify job.
	Config json.RawMessage `json:"-"`
}

// UnmarshalJSON reads the job's fields and keeps its whole configuration.
func (j *PBSVerifyJob) UnmarshalJSON(b []byte) error {
	type plain PBSVerifyJob
	if err := json.Unmarshal(b, (*plain)(j)); err != nil {
		return err
	}
	cfg, err := pbsJobConfig(b)
	j.Config = cfg
	return err
}

// pbsJobRunKeys are what /admin/sync and /admin/verify add to a job's
// configuration: its last run and next (pbs-api-types JobScheduleStatus).
var pbsJobRunKeys = []string{"last-run-state", "last-run-upid", "last-run-endtime", "next-run"}

// pbsJobConfig is a job object less its run state.
func pbsJobConfig(job []byte) (json.RawMessage, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(job, &keys); err != nil {
		return nil, err
	}
	for _, k := range pbsJobRunKeys {
		delete(keys, k)
	}
	return json.Marshal(keys)
}

// PBSPruneJob represents a prune job from GET /api2/json/admin/prune.
//
// Prune is not part of a datastore's own configuration on any currently
// supported PBS: 2.2 moved it out of datastore.cfg into datastore-independent
// jobs in prune.cfg. A datastore can therefore be pruned on a schedule while
// its own config reports no prune-schedule and no keep-* values at all, which
// is what made the datastore config card claim "Prune Schedule: Not set" on a
// datastore that prunes daily.
//
// Read from /admin/prune rather than /config/prune: the two return the same
// jobs, but /admin adds last-run-state, last-run-endtime, last-run-upid and
// next-run. That is the same split PBSSyncJob and PBSVerifyJob already use.
type PBSPruneJob struct {
	ID       string `json:"id"`
	Store    string `json:"store"`
	Schedule string `json:"schedule,omitempty"`
	Comment  string `json:"comment,omitempty"`
	// Disable is PBS's own spelling: a job is disabled when this is true.
	Disable bool `json:"disable,omitempty"`
	// Namespace and MaxDepth scope the job within the datastore: empty is the
	// root namespace, nil every level below it. A pointer, so that a job of
	// one namespace alone keeps its max-depth 0 in the list Nexara answers.
	Namespace string `json:"ns,omitempty"`
	MaxDepth  *int   `json:"max-depth,omitempty"`

	KeepLast    int `json:"keep-last,omitempty"`
	KeepHourly  int `json:"keep-hourly,omitempty"`
	KeepDaily   int `json:"keep-daily,omitempty"`
	KeepWeekly  int `json:"keep-weekly,omitempty"`
	KeepMonthly int `json:"keep-monthly,omitempty"`
	KeepYearly  int `json:"keep-yearly,omitempty"`

	LastRunState   string `json:"last-run-state,omitempty"`
	LastRunEndtime int64  `json:"last-run-endtime,omitempty"`
	LastRunUpid    string `json:"last-run-upid,omitempty"`
	NextRun        int64  `json:"next-run,omitempty"`
}

// PBSTask represents a task from GET /api2/json/nodes/localhost/tasks.
type PBSTask struct {
	UPID      string `json:"upid"`
	Node      string `json:"node"`
	PID       int    `json:"pid"`
	StartTime int64  `json:"starttime"`
	EndTime   int64  `json:"endtime,omitempty"`
	Status    string `json:"status,omitempty"`
	Type      string `json:"worker_type"`
	// WorkerID names what the task works on: a datastore, or a job's own colon-joined id.
	WorkerID string `json:"worker_id"`
	User     string `json:"user"`
}

// PBSTaskStatus represents a detailed task status.
type PBSTaskStatus struct {
	UPID       string `json:"upid"`
	Status     string `json:"status"`
	ExitStatus string `json:"exitstatus,omitempty"`
	Type       string `json:"type"`
	StartTime  int64  `json:"starttime"`
	EndTime    int64  `json:"endtime,omitempty"`
}

// UnmarshalJSON reads the task type from "type", which is what PBS sends for a
// task's status, and falls back to "worker_type", the key of the task list.
func (s *PBSTaskStatus) UnmarshalJSON(b []byte) error {
	type plain PBSTaskStatus
	aux := struct {
		*plain
		WorkerType string `json:"worker_type"`
	}{plain: (*plain)(s)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if s.Type == "" {
		s.Type = aux.WorkerType
	}
	return nil
}

// PBSTaskLogEntry represents a single log line from a PBS task.
type PBSTaskLogEntry struct {
	N int    `json:"n"`
	T string `json:"t"`
}

// PBSVersion is GET /version. PBS reports major.minor as Version and the patch
// level as Release, so 3.4.1 arrives as "3.4" and "1".
type PBSVersion struct {
	Version string `json:"version"`
	Release string `json:"release"`
	RepoID  string `json:"repoid"`
}

// Full is the whole version, "major.minor.patch".
func (v PBSVersion) Full() string {
	if v.Release == "" {
		return v.Version
	}
	return v.Version + "." + v.Release
}

// PBSNodeStatus is GET /nodes/localhost/status (proxmox-backup
// src/api2/node/status.rs get_status). It needs Sys.Audit on /system/status.
// CurrentKernel and BootInfo came with PBS 3.1, so an older server sends neither.
type PBSNodeStatus struct {
	CPU           float64        `json:"cpu"`
	Wait          float64        `json:"wait"`
	Memory        PBSMemoryUsage `json:"memory"`
	Swap          PBSMemoryUsage `json:"swap"`
	Root          PBSRootUsage   `json:"root"`
	Uptime        int64          `json:"uptime"`
	LoadAvg       []float64      `json:"loadavg"`
	KVersion      string         `json:"kversion"`
	CurrentKernel *PBSKernel     `json:"current-kernel,omitempty"`
	CPUInfo       PBSCPUInfo     `json:"cpuinfo"`
	Info          struct {
		Fingerprint string `json:"fingerprint"`
	} `json:"info"`
	BootInfo *PBSBootInfo `json:"boot-info,omitempty"`
}

// PBSMemoryUsage is the memory and swap counters, in bytes.
type PBSMemoryUsage struct {
	Total int64 `json:"total"`
	Used  int64 `json:"used"`
	Free  int64 `json:"free"`
}

// PBSRootUsage is the root file system, in bytes.
type PBSRootUsage struct {
	Total int64 `json:"total"`
	Used  int64 `json:"used"`
	Avail int64 `json:"avail"`
}

// PBSKernel is uname, as PBS 3.1 and later report it.
type PBSKernel struct {
	Sysname string `json:"sysname"`
	Release string `json:"release"`
	Version string `json:"version"`
	Machine string `json:"machine"`
}

// PBSCPUInfo is the CPU model and its counts.
type PBSCPUInfo struct {
	Model   string `json:"model"`
	Sockets int    `json:"sockets"`
	CPUs    int    `json:"cpus"`
}

// PBSBootInfo is how the server booted: "efi" or "legacy-bios".
type PBSBootInfo struct {
	Mode       string `json:"mode"`
	SecureBoot bool   `json:"secureboot"`
}

// PBSPruneParams holds parameters for a prune operation.
type PBSPruneParams struct {
	NS          string `json:"ns"` // the group's namespace, "" the root
	BackupType  string `json:"backup_type"`
	BackupID    string `json:"backup_id"`
	DryRun      bool   `json:"dry_run"`
	KeepLast    int    `json:"keep_last"`
	KeepHourly  int    `json:"keep_hourly"`
	KeepDaily   int    `json:"keep_daily"`
	KeepWeekly  int    `json:"keep_weekly"`
	KeepMonthly int    `json:"keep_monthly"`
	KeepYearly  int    `json:"keep_yearly"`
}

// PBSPruneResult represents a single entry from a prune operation result.
type PBSPruneResult struct {
	BackupType string `json:"backup-type"`
	BackupID   string `json:"backup-id"`
	BackupTime int64  `json:"backup-time"`
	Keep       bool   `json:"keep"`
	Protected  bool   `json:"protected,omitempty"`
}

// PBSDatastoreRRDEntry represents a single RRD data point from a PBS datastore.
type PBSDatastoreRRDEntry struct {
	Time       float64  `json:"time"`
	Total      *float64 `json:"total,omitempty"`
	Used       *float64 `json:"used,omitempty"`
	Available  *float64 `json:"available,omitempty"`
	ReadBytes  *float64 `json:"read_bytes,omitempty"`
	WriteBytes *float64 `json:"write_bytes,omitempty"`
	ReadIOs    *float64 `json:"read_ios,omitempty"`
	WriteIOs   *float64 `json:"write_ios,omitempty"`
	IOTicks    *float64 `json:"io_ticks,omitempty"`
	// The S3 series of an S3 datastore (PBS 4.1.7), under the RRD's own names:
	// the rate in bytes per second, and the totals since the counters were reset.
	S3Uploaded        *float64 `json:"s3/uploaded,omitempty"`
	S3Downloaded      *float64 `json:"s3/downloaded,omitempty"`
	S3TotalUploaded   *float64 `json:"s3/total/uploaded,omitempty"`
	S3TotalDownloaded *float64 `json:"s3/total/downloaded,omitempty"`
	S3TotalGet        *float64 `json:"s3/total/get,omitempty"`
	S3TotalPut        *float64 `json:"s3/total/put,omitempty"`
	S3TotalPost       *float64 `json:"s3/total/post,omitempty"`
	S3TotalHead       *float64 `json:"s3/total/head,omitempty"`
	S3TotalDelete     *float64 `json:"s3/total/delete,omitempty"`
}

// RestoreParams holds parameters for restoring a VM/CT from a PBS backup.
type RestoreParams struct {
	VMID    int    `json:"vmid"`
	Archive string `json:"archive"`
	Storage string `json:"storage,omitempty"`
	Unique  bool   `json:"unique,omitempty"`
	Force   bool   `json:"force,omitempty"`
	// Start has Proxmox start the guest at the end of the restore task, as
	// create_vm's "start" does for qemu and lxc alike.
	Start bool `json:"start,omitempty"`
	// AllowIdentityMismatch overwrites a guest whose uid differs from the
	// backup's, which then keeps its own (allow-identity-mismatch). Only a node
	// at CapNodeGuestIdentity or later knows the key: set it only for one.
	AllowIdentityMismatch bool `json:"allow_identity_mismatch,omitempty"`
	// BWLimit, when set, is the restore's I/O limit in KiB/s; 0 lifts every
	// limit. Proxmox applies none to a restore from Proxmox Backup Server.
	BWLimit *int `json:"bwlimit,omitempty"`
	// LiveRestore starts a VM at once while its disks are restored from PBS in
	// the background (live-restore), which takes the place of Start.
	LiveRestore bool `json:"live_restore,omitempty"`
	// Unprivileged, when set, restores a container unprivileged or privileged;
	// nil keeps the backup's.
	Unprivileged *bool `json:"unprivileged,omitempty"`
	// Name, Memory (MiB), Cores and Sockets override the backup's when set, as
	// Proxmox's Restore window sends them: a container's Name is its hostname,
	// and a container has no sockets.
	Name    string `json:"name,omitempty"`
	Memory  int    `json:"memory,omitempty"`
	Cores   int    `json:"cores,omitempty"`
	Sockets int    `json:"sockets,omitempty"`
}

// vmForm is the body of RestoreVM's POST /nodes/{node}/qemu.
func (p RestoreParams) vmForm() url.Values {
	form := url.Values{}
	form.Set("vmid", strconv.Itoa(p.VMID))
	form.Set("archive", p.Archive)
	p.setCommon(form)
	if p.Name != "" {
		form.Set("name", p.Name)
	}
	if p.Sockets > 0 {
		form.Set("sockets", strconv.Itoa(p.Sockets))
	}
	if p.LiveRestore {
		form.Set("live-restore", "1")
	}
	return form
}

// ctForm is the body of RestoreCT's POST /nodes/{node}/lxc.
func (p RestoreParams) ctForm() url.Values {
	form := url.Values{}
	form.Set("vmid", strconv.Itoa(p.VMID))
	form.Set("ostemplate", p.Archive)
	form.Set("restore", "1")
	p.setCommon(form)
	if p.Name != "" {
		form.Set("hostname", p.Name)
	}
	if p.Unprivileged != nil {
		form.Set("unprivileged", boolToPVE(*p.Unprivileged))
	}
	return form
}

// setCommon sets what qemu and lxc restores share.
func (p RestoreParams) setCommon(form url.Values) {
	if p.Storage != "" {
		form.Set("storage", p.Storage)
	}
	if p.Unique {
		form.Set("unique", "1")
	}
	if p.Force {
		form.Set("force", "1")
	}
	// A live restore starts the VM itself; Proxmox's window never sends both.
	if p.Start && !p.LiveRestore {
		form.Set("start", "1")
	}
	if p.AllowIdentityMismatch {
		form.Set("allow-identity-mismatch", "1")
	}
	if p.BWLimit != nil {
		form.Set("bwlimit", strconv.Itoa(*p.BWLimit))
	}
	if p.Memory > 0 {
		form.Set("memory", strconv.Itoa(p.Memory))
	}
	if p.Cores > 0 {
		form.Set("cores", strconv.Itoa(p.Cores))
	}
}
