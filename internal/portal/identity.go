package portal

import "time"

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
}

// Guest is the vms row now holding the record's (cluster, vmid).
type Guest struct {
	UID       string
	CreatedAt time.Time
	Type      string
}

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
	if g == nil {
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
