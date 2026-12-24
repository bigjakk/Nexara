// Package portal is the self-service portal's permission core: its permission
// vocabulary, the grant rules, the check that a handed-over record still names
// the same guest, and the portal's settings. Pure logic over a small Querier;
// no HTTP.
package portal

import (
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
)

// Permission is one entry of the portal's own vocabulary (PORTAL-PLAN.md §5).
// It is stored per member as text and validated here, never against RBAC.
type Permission string

const (
	// MachineRead is held by every member and never stored.
	MachineRead Permission = "machine.read"

	ControlConsole Permission = "control.console"
	ControlStart   Permission = "control.start"
	ControlStop    Permission = "control.stop"
	ControlRestart Permission = "control.restart"

	SnapshotRead     Permission = "snapshot.read"
	SnapshotCreate   Permission = "snapshot.create"
	SnapshotRollback Permission = "snapshot.rollback"
	SnapshotDelete   Permission = "snapshot.delete"

	BackupRead    Permission = "backup.read"
	BackupCreate  Permission = "backup.create"
	BackupRestore Permission = "backup.restore"
	BackupDelete  Permission = "backup.delete"

	SettingsPassword Permission = "settings.password"

	UserRead   Permission = "user.read"
	UserCreate Permission = "user.create"
	UserUpdate Permission = "user.update"
	UserDelete Permission = "user.delete"

	ActivityRead Permission = "activity.read"
)

var checkbox = []Permission{
	ControlConsole, ControlStart, ControlStop, ControlRestart,
	SnapshotRead, SnapshotCreate, SnapshotRollback, SnapshotDelete,
	BackupRead, BackupCreate, BackupRestore, BackupDelete,
	SettingsPassword,
	UserRead, UserCreate, UserUpdate, UserDelete,
	ActivityRead,
}

// Checkbox returns the 18 permissions a person can be given, in the order of
// the permissions table of PORTAL-PLAN.md §5.
func Checkbox() []Permission { return slices.Clone(checkbox) }

// Known reports whether p is in the vocabulary: machine.read or a checkbox
// permission. The registry's Portal kind accepts nothing else.
func Known(p Permission) bool { return p == MachineRead || slices.Contains(checkbox, p) }

// IsRead reports whether p only reads: those stay available on a suspended or
// unavailable machine.
func IsRead(p Permission) bool {
	switch p {
	case MachineRead, SnapshotRead, BackupRead, UserRead, ActivityRead:
		return true
	}
	return false
}

func implied(p Permission) Permission {
	switch p {
	case SnapshotCreate, SnapshotRollback, SnapshotDelete:
		return SnapshotRead
	case BackupCreate, BackupRestore, BackupDelete:
		return BackupRead
	case UserCreate, UserUpdate, UserDelete:
		return UserRead
	}
	return ""
}

// closure returns the checkbox permissions in set plus what they imply, in
// Checkbox order; entries that are not checkbox permissions are dropped.
func closure(set map[Permission]bool) []Permission {
	for p := range set {
		if r := implied(p); r != "" {
			set[r] = true
		}
	}
	out := make([]Permission, 0, len(set))
	for _, p := range checkbox {
		if set[p] {
			out = append(out, p)
		}
	}
	return out
}

// Normalize validates a requested set: it refuses an unknown string and
// machine.read, drops duplicates, adds the implied reads and returns the set in
// Checkbox order.
func Normalize(in []Permission) ([]Permission, error) {
	set := make(map[Permission]bool, len(in))
	for _, p := range in {
		if !slices.Contains(checkbox, p) {
			return nil, fmt.Errorf("unknown portal permission %q", p)
		}
		set[p] = true
	}
	return closure(set), nil
}

// normalizeStored reads a stored set. It never fails: an entry it does not
// know grants nothing.
func normalizeStored(in []string) []Permission {
	set := make(map[Permission]bool, len(in))
	for _, s := range in {
		set[Permission(s)] = slices.Contains(checkbox, Permission(s))
	}
	return closure(set)
}

// ParseStored reads a member's stored set the way Load does: an entry outside the
// vocabulary grants nothing, and the result is closed and in Checkbox order.
func ParseStored(in []string) []Permission { return normalizeStored(in) }

// NormalizeDenied validates the set a provider turns off for a machine. The closure runs the other
// way than Normalize's: a read that is off takes with it everything that needs it.
func NormalizeDenied(in []Permission) ([]Permission, error) {
	names := make([]string, len(in))
	for i, p := range in {
		if !slices.Contains(checkbox, p) {
			return nil, fmt.Errorf("unknown portal permission %q", p)
		}
		names[i] = string(p)
	}
	out := []Permission{}
	for _, p := range checkbox {
		if Denied(names, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

// Denied reports whether p is off on a machine whose stored set is denied: p itself, or the read
// it needs.
func Denied(denied []string, p Permission) bool {
	read := implied(p)
	return slices.Contains(denied, string(p)) || read != "" && slices.Contains(denied, string(read))
}

// Held is what a person holds on a machine: the owner every checkbox permission, a member their
// stored set, both less what the provider turned off for the machine. Everything that asks what
// someone may do or pass on starts here, so the owner is held to it like anyone else.
func Held(isOwner bool, stored, denied []string) []Permission {
	set := checkbox
	if !isOwner {
		set = normalizeStored(stored)
	}
	out := make([]Permission, 0, len(set))
	for _, p := range set {
		if !Denied(denied, p) {
			out = append(out, p)
		}
	}
	return out
}

// MayGrant reports whether someone may hand out requested: only what they hold themselves (Held).
func MayGrant(granter, requested []Permission) bool { return subset(requested, granter) }

// MayManage reports whether an editor may change or remove a person holding
// target: an owner any member, a member only someone whose set is within
// theirs. Nobody manages the owner. Editing oneself is the handler's check.
func MayManage(editorIsOwner bool, editor, target []Permission, targetIsOwner bool) bool {
	if targetIsOwner {
		return false
	}
	return editorIsOwner || subset(target, editor)
}

func subset(sub, super []Permission) bool {
	for _, p := range sub {
		if !slices.Contains(super, p) {
			return false
		}
	}
	return true
}

var (
	// ErrForbidden: the person does not hold the permission.
	ErrForbidden = errors.New("portal: permission not held")
	// ErrSuspended: staff suspended the machine; only reads are allowed.
	ErrSuspended = errors.New("portal: machine suspended")
	// ErrUnavailable: the guest cannot be confirmed right now; only reads are allowed.
	ErrUnavailable = errors.New("portal: machine unavailable")
	// ErrNoAccess: no such machine for this person, or it was detached. Handlers
	// answer 404 and never reveal which.
	ErrNoAccess = errors.New("portal: no access")
	// ErrDetached is ErrNoAccess for the one request whose update detached the
	// record: that request writes the audit row. Load returns a *DetachedError,
	// which is both.
	ErrDetached = fmt.Errorf("%w: detached", ErrNoAccess)
)

// DetachedError is what Load returns to the request that detached a record. It
// carries what the audit row needs and a portal user must never see; Access
// itself stays free of any of it.
type DetachedError struct {
	MachineID uuid.UUID
	ClusterID uuid.UUID
	Vmid      int32
	Rule      string // RuleTypeChanged or RuleUIDChanged
	OldUID    string
	NewUID    string
	OldType   string
	NewType   string
}

// AuditDetails is the detach audit row's details: what changed, which rule fired
// and who asked. The one shape both the API and the console watcher write.
func (e *DetachedError) AuditDetails(requestedBy uuid.UUID) map[string]any {
	return map[string]any{
		"vmid": e.Vmid, "reason": "guest_changed", "rule": e.Rule,
		"old_uid": e.OldUID, "new_uid": e.NewUID, "old_type": e.OldType, "new_type": e.NewType,
		"requested_by": requestedBy.String(), "via": "portal",
	}
}

func (e *DetachedError) Error() string { return ErrDetached.Error() }

// Is makes the error satisfy errors.Is for ErrDetached and ErrNoAccess.
func (e *DetachedError) Is(target error) bool { return target == ErrDetached || target == ErrNoAccess }
