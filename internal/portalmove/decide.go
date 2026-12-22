package portalmove

import "time"

// How long a move whose job is over is waited for. Before the first two, both clusters must
// have been read since the job ended, so that a long stop does not count against it.
const (
	window      = time.Hour
	underWayCap = 24 * time.Hour // while Proxmox still shows the migration going on: a restart ends the job, not the transfer
	giveUpCap   = 7 * 24 * time.Hour
	// A source read this long after a failed job still shows the guest: Proxmox may start the
	// transfer after its answer was lost.
	lateStart = 2 * time.Minute
)

// targetState is the decided identity and kind at the VMID sent, never a template.
type targetState int

const (
	targetAbsent   targetState = iota
	targetArriving             // locked migrate or create
	targetThere
)

// sourceState is the guest at the job's source.
type sourceState int

const (
	sourceGone    sourceState = iota // no row, another kind, or another identity
	sourceUnknown                    // no identity on the row, or not read since the job ended
	sourceMoving                     // locked migrate and running
	sourceLeft                       // locked migrate, not running
	sourceHere                       // any other state with the identity
)

// facts is what is known of a pending move whose job is over.
type facts struct {
	failed  bool // the job; else completed
	age     time.Duration
	changed string // why the record is not the one decided on; empty while it is
	target  targetState
	source  sourceState
	back    bool      // source is here and its row was made after the job ended
	backAt  time.Time // when that row was made
	// stillThere: a source that is here was read lateStart or more after the job ended.
	stillThere          bool
	readTarget, readSrc bool // the cluster's inventory was read since the job ended
	occupied, leaving   bool // another record holds the new place, and is itself on its way out
	restoreOpen         bool
}

type action int

const (
	actWait action = iota
	actMove
	actDrop
	actFail
)

type verdict struct {
	act    action
	reason string
}

// decide is what becomes of a pending move.
func decide(f facts) verdict {
	if f.changed != "" {
		return verdict{actFail, f.changed}
	}
	blocked := reasonNotFound // why a move that is waited for would be given up
	move := f.target == targetThere && (!f.failed || f.source == sourceGone || f.source == sourceLeft)
	switch {
	case move && f.occupied && !f.leaving:
		return verdict{actFail, reasonOccupied}
	case move && f.occupied:
		blocked = reasonOccupied
	case move && f.restoreOpen:
		blocked = reasonBusy
	case move:
		return verdict{act: actMove}
	case f.failed && f.target == targetThere && f.source == sourceHere:
		return verdict{actFail, reasonBothSides}
	// Arriving too: a transfer that breaks after the configuration arrived leaves a locked copy
	// that Proxmox never removes. (There is failed above.)
	case f.failed && f.source == sourceHere && f.stillThere:
		return verdict{actDrop, reasonNotMoved}
	// A source copy that staff unlocked is here too: only a new row says the guest came back.
	case !f.failed && f.source == sourceHere && f.back && f.readTarget && f.target == targetAbsent:
		return verdict{actDrop, reasonNotMoved}
	}
	read := f.readTarget && f.readSrc
	underWay := f.target == targetArriving || f.failed && f.source == sourceMoving
	switch {
	// A guest that is there is waited a day for a source that cannot be read, not a week.
	case f.age > giveUpCap, read && f.age > underWayCap, read && f.age > window && !underWay,
		f.target == targetThere && f.readTarget && f.age > underWayCap:
		return verdict{actFail, blocked}
	}
	return verdict{act: actWait}
}
