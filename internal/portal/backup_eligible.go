package portal

import (
	"slices"
	"time"

	"github.com/google/uuid"
)

// BackupClockSkew is how far past the tenure start a backup must have been taken, as for snapshots:
// a node's clock may run ahead of Nexara's.
const BackupClockSkew = 2 * time.Minute

// MaxListedBackups is the most backups one listing answers.
const MaxListedBackups = 100

// The state of a backup_facts row.
const (
	FactsOK         = "ok"
	FactsUnreadable = "unreadable"
	FactsTimedOut   = "timed_out"
)

// BackupStatus is what the portal is told of a listed backup.
type BackupStatus string

const (
	BackupAvailable   BackupStatus = "available"
	BackupUnavailable BackupStatus = "unavailable"
)

// BackupKey identifies one backup in the inventories and in backup_facts.
type BackupKey struct {
	ClusterID uuid.UUID
	Node      string
	Volid     string
	Ctime     int64
	Size      int64
}

// FactsRow is the part of a backup_facts row eligibility reads.
type FactsRow struct {
	State     string
	UID       string
	GuestType string
	Template  bool
}

// BackupCandidate is a backup of the machine's VMID found in an inventory.
type BackupCandidate struct {
	Key          BackupKey
	Storage      string
	GuestType    string // the inventory's
	Time         time.Time
	Shared       bool // on a shared storage, or a PBS datastore: restorable from any node
	Node         string
	VerifyFailed bool
	Facts        *FactsRow // nil: not read yet
}

// EligibleInput is the machine and the candidates its listing starts from.
type EligibleInput struct {
	GuestType      string // the record's
	PVEUID         string
	TenureStarted  time.Time
	MovedAt        time.Time       // zero unless the machine moved between clusters
	MachineNode    string          // the guest's current node
	ChosenStorages map[string]bool // the cluster's chosen backup storages
	Candidates     []BackupCandidate
}

// ListedBackup is a backup the machine is shown.
type ListedBackup struct {
	Key    BackupKey
	Time   time.Time
	Size   int64
	Status BackupStatus
}

// EligibleResult is the listing: newest first, at most MaxListedBackups, and how many backups
// that could still be eligible have no facts yet.
type EligibleResult struct {
	Backups       []ListedBackup
	CheckingCount int
	// NoIdentity: the record has no uid yet (or no tenure start), so nothing can be shown: the
	// listing answers "Ask your provider".
	NoIdentity bool
}

// EligibleBackups applies plan §8.1: a backup is shown when it lies on a chosen storage and, unless
// shared, on the machine's node; is of the machine's kind and taken at least BackupClockSkew after
// the tenure began; and its facts row is ok with a uid equal to the (set) uid of the record, the same
// kind and no template flag. A backup without facts is only counted. A failed verification shows it
// as unavailable. The filters on storage and node live here, not in the query.
func EligibleBackups(in EligibleInput) EligibleResult {
	var res EligibleResult
	if in.PVEUID == "" || in.TenureStarted.IsZero() || !knownGuest(in.GuestType) {
		res.NoIdentity = true
		return res
	}
	seen := map[BackupKey]bool{}
	for _, c := range in.Candidates {
		switch {
		case seen[c.Key], !in.ChosenStorages[c.Storage], !c.Shared && c.Node != in.MachineNode,
			c.GuestType != in.GuestType, c.Time.Before(in.TenureStarted.Add(BackupClockSkew)):
			continue
		}
		seen[c.Key] = true
		f := c.Facts
		if f == nil {
			// The VMID on this cluster was another guest's before the move: what is unread
			// from then is not counted as the customer's.
			if !c.Time.Before(in.MovedAt.Add(BackupClockSkew)) {
				res.CheckingCount++
			}
			continue
		}
		if f.State != FactsOK || f.UID == "" || f.UID != in.PVEUID || f.GuestType != in.GuestType || f.Template {
			continue
		}
		st := BackupAvailable
		if c.VerifyFailed {
			st = BackupUnavailable
		}
		res.Backups = append(res.Backups, ListedBackup{Key: c.Key, Time: c.Time, Size: c.Key.Size, Status: st})
	}
	slices.SortStableFunc(res.Backups, func(a, b ListedBackup) int { return b.Time.Compare(a.Time) })
	if len(res.Backups) > MaxListedBackups {
		res.Backups = res.Backups[:MaxListedBackups]
	}
	return res
}
