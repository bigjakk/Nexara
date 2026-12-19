package portal

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// Code is the customer-facing answer of a refused restore (plan §7): a fixed code, text and status
// that name nothing of the backend.
type Code string

const (
	CodeBackupNotFound     Code = "backup_not_found"
	CodeMachineRunning     Code = "machine_running"
	CodeMachineBusy        Code = "machine_busy"
	CodeChangedSinceBackup Code = "changed_since_backup"
	CodeProviderSnapshots  Code = "provider_snapshots"
	CodeNeedsProvider      Code = "needs_provider"
	CodeUnavailableNow     Code = "unavailable_now"
	CodeBackupUnavailable  Code = "backup_unavailable"
	CodeCheckFailed        Code = "check_failed"
)

// HTTPStatus is the status the portal answers a Code with.
func (c Code) HTTPStatus() int {
	switch c {
	case CodeBackupNotFound:
		return 404
	case CodeCheckFailed:
		return 503
	}
	return 409
}

// The staff reasons: for the audit row, never the customer. Detail adds the keys involved.
const (
	ReasonStatusUnknown    = "status_unknown"
	ReasonConfigUnread     = "config_unread"
	ReasonRunning          = "running"
	ReasonLocked           = "locked"
	ReasonHibernated       = "hibernated"
	ReasonProtected        = "protected"
	ReasonHANotStopped     = "ha_not_stopped"
	ReasonPendingChanges   = "pending_changes"
	ReasonProviderSnapshot = "provider_snapshots"
	ReasonIdentity         = "identity_mismatch"
	ReasonGuestType        = "guest_type"
	ReasonTemplate         = "template"
	ReasonDisksChanged     = "disks_changed"
	ReasonCDROMChanged     = "cdrom_changed"
	ReasonCloudInit        = "cloudinit_changed"
	ReasonBackupFlag       = "backup_disabled"
	ReasonPassthrough      = "passthrough"
	ReasonMapStorage       = "map_storage_unknown"
	ReasonStorageChanged   = "storage_changed"
	ReasonSettingsChanged  = "settings_changed"
	ReasonLowSpace         = "low_space"
	ReasonSpaceUnknown     = "space_unknown"
	ReasonNoPlaceholder    = "placeholder_without_before"
	ReasonHAUnread         = "ha_unread"
	ReasonSnapshotsUnread  = "snapshots_unread"
)

// RestoreRefusal is the first check a restore failed.
type RestoreRefusal struct {
	Code   Code
	Reason string
	Detail string // keys involved, sorted: names of settings or drives, never values
}

// SpaceVerdict is the caller's answer for one storage: whether it keeps the snapshot floor after
// the restore.
type SpaceVerdict int

const (
	SpaceUnknown SpaceVerdict = iota // the zero value: an unread storage refuses
	SpaceOK
	SpaceShort
)

// RestoreSnapshot is one snapshot of the guest, other than "current".
type RestoreSnapshot struct {
	Name   string
	Portal bool // taken through the portal; the rest are the provider's
}

// RestoreHA is the guest's HA resource, if it is one.
type RestoreHA struct {
	Managed   bool
	Requested string
}

// RestoreInput is everything the checks read; the caller reads it, RestoreCheck decides.
type RestoreInput struct {
	Facts     BackupFacts      // of the backup, from backup_facts
	RecordUID string           // the portal record's pve_uid
	Status    string           // the guest's status: "stopped", "running", …
	Current   proxmox.VMConfig // the config read as it is
	Pending   proxmox.VMConfig // the config read with pending changes applied
	Snapshots []RestoreSnapshot
	// SnapshotsRead is false when the snapshot list could not be read: the check then fails.
	SnapshotsRead bool
	HA            *RestoreHA              // nil: the HA state could not be read
	Space         map[string]SpaceVerdict // storage → verdict, for TargetStorages
	// Before is the facts of the live config a failed restore replaced (FactsFromLive of the read
	// before it), used in place of the live config only while that is the placeholder.
	Before    *BackupFacts
	GuestType string // the record's guest type
}

// RestoreDecision is RestoreCheck's answer.
type RestoreDecision struct {
	Refusal *RestoreRefusal // nil: restore may go ahead
	// Storage is the "storage" parameter to send, empty for none (plan §8.2 item 5).
	Storage string
	// PortalSnapshots is how many of the customer's own snapshots the restore deletes.
	PortalSnapshots int
	// OverPlaceholder is true when the guest holds the placeholder of a failed restore and Before
	// stood in for its config.
	OverPlaceholder bool
}

func refuse(code Code, reason string, keys ...string) RestoreDecision {
	slices.Sort(keys)
	return RestoreDecision{Refusal: &RestoreRefusal{Code: code, Reason: reason, Detail: strings.Join(keys, ",")}}
}

// isPlaceholder reports whether a config is what Proxmox leaves after a restore failed past its
// point of no return: memory 128 and nothing else of a setting or drive.
func isPlaceholder(cfg proxmox.VMConfig) bool {
	n := 0
	for k, v := range cfg {
		if _, skip := ConfigIgnored[k]; skip || UnusedKeyRE.MatchString(k) {
			continue
		}
		if k != "memory" || valueString(v) != "128" {
			return false
		}
		n++
	}
	return n == 1
}

// IsPlaceholder is isPlaceholder for the restore engine's failure classification.
func IsPlaceholder(cfg proxmox.VMConfig) bool { return isPlaceholder(cfg) }

// pendingDiffers reports whether the pending view differs from the current one in anything but the
// file's digest: a pending resize or volume change counts, which ConfigChanged's normalization
// would hide.
func pendingDiffers(cur, pend proxmox.VMConfig) bool {
	view := func(c proxmox.VMConfig) map[string]string {
		out := make(map[string]string, len(c))
		for k, v := range c {
			if k != "digest" && k != "pending" {
				out[k] = valueString(v)
			}
		}
		return out
	}
	return !maps.Equal(view(cur), view(pend))
}

// TargetStorages are the storages whose free space RestoreCheck reads: every one a restore could
// allocate on, the backup's map and the guest's current ones (over the placeholder, those of
// before). A superset is fine.
func TargetStorages(facts BackupFacts, current proxmox.VMConfig, before *BackupFacts) []string {
	set := map[string]bool{}
	for _, d := range facts.Disks {
		set[d.MapStorage], set[d.Storage] = true, true
	}
	live := FactsFromLive(current, facts.GuestType)
	if before != nil && isPlaceholder(current) {
		live = *before
	}
	for _, d := range live.Disks {
		set[d.Storage] = true
	}
	delete(set, "")
	out := slices.Sorted(maps.Keys(set))
	return out
}

// RestoreCheck is plan §8.2. The first refusal wins; the checks of the identity and the backup's
// own kind come before item 1. All of it is pure: what a check could not read refuses, as
// check_failed.
func RestoreCheck(in RestoreInput) RestoreDecision {
	// The backup itself: Proxmox checks identity inside the task; the portal refuses before.
	switch {
	case in.Facts.Version != FactsVersion:
		return refuse(CodeCheckFailed, ReasonConfigUnread)
	case in.Facts.UID == "" || in.RecordUID == "" || in.Facts.UID != in.RecordUID:
		return refuse(CodeBackupUnavailable, ReasonIdentity)
	case in.Facts.GuestType != GuestQemu || in.GuestType != GuestQemu:
		return refuse(CodeBackupUnavailable, ReasonGuestType)
	case in.Facts.Template:
		return refuse(CodeBackupUnavailable, ReasonTemplate)
	case len(in.Current) == 0 || len(in.Pending) == 0:
		return refuse(CodeCheckFailed, ReasonConfigUnread)
	}
	cur, pend := in.Current, in.Pending
	live := FactsFromLive(cur, GuestQemu)
	if live.UID != in.RecordUID {
		return refuse(CodeNeedsProvider, ReasonIdentity)
	}

	// 1. State.
	switch in.Status {
	case "stopped":
	case "":
		return refuse(CodeCheckFailed, ReasonStatusUnknown)
	default:
		return refuse(CodeMachineRunning, ReasonRunning)
	}
	lock := ""
	if v, ok := cur["lock"]; ok && v != nil {
		lock = valueString(v)
	}
	switch {
	case lock == "suspended": // a hibernated guest holds this lock until it is resumed
		return refuse(CodeNeedsProvider, ReasonHibernated)
	case lock != "":
		return refuse(CodeMachineBusy, ReasonLocked, lock)
	case cur["vmstate"] != nil:
		return refuse(CodeNeedsProvider, ReasonHibernated)
	case cur["protection"] != nil && pveBool(valueString(cur["protection"])):
		return refuse(CodeNeedsProvider, ReasonProtected)
	}

	// The retry over a failed restore's placeholder compares against what the restore replaced.
	d := RestoreDecision{}
	if isPlaceholder(cur) {
		if in.Before == nil || in.Before.Version != FactsVersion {
			return refuse(CodeNeedsProvider, ReasonNoPlaceholder)
		}
		live = *in.Before
		d.OverPlaceholder = true
	}

	// 2. HA.
	if in.HA == nil {
		return refuse(CodeCheckFailed, ReasonHAUnread)
	}
	if in.HA.Managed && !slices.Contains([]string{"stopped", "disabled", "ignored"}, in.HA.Requested) {
		return refuse(CodeNeedsProvider, ReasonHANotStopped)
	}
	// 3. Pending changes.
	if pendingDiffers(cur, pend) {
		return refuse(CodeNeedsProvider, ReasonPendingChanges)
	}
	// 4. Snapshots.
	if !in.SnapshotsRead {
		return refuse(CodeCheckFailed, ReasonSnapshotsUnread)
	}
	for _, s := range in.Snapshots {
		if !s.Portal {
			return refuse(CodeProviderSnapshots, ReasonProviderSnapshot)
		}
		d.PortalSnapshots++
	}
	// 5. Disks. 6. Settings. 7. Free space.
	if r := checkDisks(in.Facts, live, &d); r != nil {
		return *r
	}
	if r := checkSettings(in.Facts, live); r != nil {
		return *r
	}
	targets := restoreTargets(in.Facts, live, d.Storage)
	for _, st := range targets {
		switch in.Space[st] {
		case SpaceOK:
		case SpaceShort:
			return refuse(CodeUnavailableNow, ReasonLowSpace)
		default:
			return refuse(CodeCheckFailed, ReasonSpaceUnknown)
		}
	}
	return d
}

// diffKeys lists the drive keys for which bad holds, sorted.
func diffKeys(keys []string, bad func(k string) bool) []string {
	var out []string
	for _, k := range keys {
		if bad(k) {
			out = append(out, k)
		}
	}
	return out
}

func checkDisks(backup, live BackupFacts, d *RestoreDecision) *RestoreDecision {
	// Same drive keys, CD-ROMs included.
	var only []string
	for k := range backup.Disks {
		if _, ok := live.Disks[k]; !ok {
			only = append(only, k)
		}
	}
	for k := range live.Disks {
		if _, ok := backup.Disks[k]; !ok {
			only = append(only, k)
		}
	}
	if len(only) > 0 {
		r := refuse(CodeChangedSinceBackup, ReasonDisksChanged, only...)
		return &r
	}
	keys := slices.Sorted(maps.Keys(live.Disks))
	fail := func(code Code, reason string, bad func(b, l DiskFact) bool) *RestoreDecision {
		if ks := diffKeys(keys, func(k string) bool { return bad(backup.Disks[k], live.Disks[k]) }); len(ks) > 0 {
			r := refuse(code, reason, ks...)
			return &r
		}
		return nil
	}
	checks := []*RestoreDecision{}
	add := func(r *RestoreDecision) { checks = append(checks, r) }
	// Each regular drive: same size and options. Then CD-ROMs: same drive and volume. Then cloud-init.
	add(fail(CodeChangedSinceBackup, ReasonDisksChanged, func(b, l DiskFact) bool {
		if b.CDROM || l.CDROM || b.CloudInit || l.CloudInit {
			return false
		}
		return b.Size != l.Size || b.OptionsSHA != l.OptionsSHA
	}))
	add(fail(CodeChangedSinceBackup, ReasonCDROMChanged, func(b, l DiskFact) bool {
		return (b.CDROM || l.CDROM) && (b.CDROM != l.CDROM || b.Volume != l.Volume || b.OptionsSHA != l.OptionsSHA)
	}))
	add(fail(CodeChangedSinceBackup, ReasonCloudInit, func(b, l DiskFact) bool {
		return (b.CloudInit || l.CloudInit) && (b.CloudInit != l.CloudInit || b.Storage != l.Storage || b.OptionsSHA != l.OptionsSHA)
	}))
	add(fail(CodeNeedsProvider, ReasonBackupFlag, func(b, l DiskFact) bool { return !b.Backup || !l.Backup }))
	add(fail(CodeNeedsProvider, ReasonPassthrough, func(b, l DiskFact) bool { return b.Path || l.Path }))
	for _, r := range checks {
		if r != nil {
			return r
		}
	}

	// Storage: the backup's map decides where the volumes go, unless one storage is sent.
	var data []string
	for _, k := range keys {
		if l := live.Disks[k]; !l.CDROM && !l.CloudInit {
			data = append(data, k)
		}
	}
	if ks := diffKeys(data, func(k string) bool { b := backup.Disks[k]; return !b.Mapped || b.MapStorage == "" }); len(ks) > 0 {
		r := refuse(CodeNeedsProvider, ReasonMapStorage, ks...)
		return &r
	}
	if len(diffKeys(data, func(k string) bool { return backup.Disks[k].MapStorage != live.Disks[k].Storage })) == 0 {
		return nil
	}
	one := live.Disks[data[0]].Storage
	if len(diffKeys(data, func(k string) bool { return live.Disks[k].Storage != one })) > 0 || one == "" {
		r := refuse(CodeNeedsProvider, ReasonStorageChanged, data...)
		return &r
	}
	// A storage sent moves the cloud-init drive too.
	if ks := diffKeys(keys, func(k string) bool { l := live.Disks[k]; return l.CloudInit && l.Storage != one }); len(ks) > 0 {
		r := refuse(CodeNeedsProvider, ReasonStorageChanged, ks...)
		return &r
	}
	d.Storage = one
	return nil
}

func checkSettings(backup, live BackupFacts) *RestoreDecision {
	var bad []string
	for k, h := range backup.Settings {
		if live.Settings[k] != h {
			bad = append(bad, k)
		}
	}
	for k := range live.Settings {
		if _, ok := backup.Settings[k]; !ok {
			bad = append(bad, k)
		}
	}
	if backup.CipasswordPresent != live.CipasswordPresent {
		bad = append(bad, "cipassword")
	}
	if len(bad) == 0 {
		return nil
	}
	r := refuse(CodeChangedSinceBackup, ReasonSettingsChanged, slices.Compact(slices.Sorted(slices.Values(bad)))...)
	return &r
}

// restoreTargets are the storages the restore allocates on, whose space must hold.
func restoreTargets(backup, live BackupFacts, param string) []string {
	set := map[string]bool{}
	for k, l := range live.Disks {
		switch {
		case l.CDROM:
		case param != "":
			set[param] = true
		case l.CloudInit:
			set[l.Storage] = true
		default:
			set[backup.Disks[k].MapStorage] = true
		}
	}
	delete(set, "")
	return slices.Sorted(maps.Keys(set))
}

// String is a refusal for a log line: codes and key names only.
func (r RestoreRefusal) String() string {
	return fmt.Sprintf("%s: %s (%s)", r.Code, r.Reason, r.Detail)
}
