package portal

import (
	"time"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// State is what the identity check concluded about a machine's guest.
type State string

const (
	Available    State = "available"
	Unavailable  State = "unavailable"
	ReviewNeeded State = "review_needed"
)

// Record is the part of a portal_machines row the identity check reads.
type Record struct {
	PveUID         string
	GuestFirstSeen time.Time
	GuestType      string
	ReviewNeeded   bool
	RestoreOpen    bool   // a restore of the machine is under way
	RestoreFlagged bool   // one waits for staff (restore_attention_at)
	RestoreOutcome string // how the latest one ended
}

// lost reports a container that a failed restore removed from Proxmox, or may have, until staff resolve that
// restore: whatever holds its VMID meanwhile is not the customer's yet, the container staff restored there included.
func (r Record) lost() bool {
	return r.GuestType == GuestLXC && r.RestoreFlagged && (r.RestoreOutcome == "failed_gone" || r.RestoreOutcome == "failed_unknown")
}

// Guest is the vms row now holding the record's (cluster, vmid).
type Guest struct {
	UID       string
	CreatedAt time.Time
	Type      string
	Lock      string // the lock Proxmox lists it with
}

// GuestOf is what the identity check reads of a vms row.
func GuestOf(vm db.Vm) *Guest {
	return &Guest{UID: vm.Uid, CreatedAt: vm.CreatedAt, Type: vm.Type, Lock: vm.LockState}
}

// lockCreate is the lock of a guest that is still being made or restored. Unless it is restored in place, its
// uid is a temporary one: a restore to a free VMID takes the backup's as its last step.
const lockCreate = "create"

// Decision is Decide's verdict and the one side effect it asks for.
type Decision struct {
	State      State
	Detach     bool   // a different guest: end the record
	Rule       string // with Detach: which identity rule fired (RuleTypeChanged, RuleUIDChanged)
	AdoptUID   string // record the guest's uid, once
	Reanchor   bool   // move guest_first_seen to the guest's created_at
	MarkReview bool   // set review_needed_at
}

// The identity rules that detach a record, for the audit row.
const (
	RuleTypeChanged = "type_changed"
	RuleUIDChanged  = "uid_changed"
)

// Decide checks that a record still names the guest on its VMID
// (PORTAL-PLAN.md §7.1). g is nil when there is no vms row. The rules apply in
// this order and the first that matches wins.
func Decide(rec Record, g *Guest) Decision {
	if g == nil || rec.lost() {
		return Decision{State: Unavailable}
	}
	// Neither a uid that is not the guest's own yet, nor what holds the VMID while a restore of a container is
	// under way or waits for staff (it can have removed the container), tells another guest from the record's.
	own := g.Type == rec.GuestType && rec.PveUID != "" && g.UID == rec.PveUID
	if !own && (g.Lock == lockCreate || rec.GuestType == GuestLXC && (rec.RestoreOpen || rec.RestoreFlagged)) {
		return Decision{State: Unavailable}
	}
	if g.Type != rec.GuestType {
		return Decision{Detach: true, Rule: RuleTypeChanged}
	}
	if rec.PveUID != "" && g.UID != "" && rec.PveUID != g.UID {
		return Decision{Detach: true, Rule: RuleUIDChanged}
	}
	if rec.ReviewNeeded {
		return Decision{State: ReviewNeeded}
	}
	sameAge := g.CreatedAt.Equal(rec.GuestFirstSeen)
	switch {
	case rec.PveUID != "" && g.UID != "": // equal, by the rule above
		return Decision{State: Available, Reanchor: !sameAge}
	case rec.PveUID == "":
		if !sameAge {
			return Decision{State: ReviewNeeded, MarkReview: true}
		}
		return Decision{State: Available, AdoptUID: g.UID}
	default:
		// The record has a uid and the row has none. A re-inserted row always
		// gets a new created_at, so a matching one means the uid was blanked on
		// the same row (a reused VMID on an older node). Not sticky: when the
		// uid returns, rules 3 and 5 decide.
		return Decision{State: Unavailable}
	}
}
