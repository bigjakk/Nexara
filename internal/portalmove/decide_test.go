package portalmove

import (
	"testing"
	"time"
)

func TestDecide(t *testing.T) {
	t.Parallel()
	const m, h, d = time.Minute, time.Hour, 24 * time.Hour
	wait, move := verdict{act: actWait}, verdict{act: actMove}
	drop := verdict{actDrop, reasonNotMoved}
	fail := func(reason string) verdict { return verdict{actFail, reason} }
	read := func(f facts) facts { f.readTarget, f.readSrc = true, true; return f }
	for name, tt := range map[string]struct {
		in   facts
		want verdict
	}{
		"completed, there":                  {facts{target: targetThere, source: sourceHere}, move},
		"completed, came back":              {read(facts{source: sourceHere, back: true}), drop},
		"completed, back but target unread": {facts{source: sourceHere, back: true}, wait},
		"completed, back and arriving":      {read(facts{target: targetArriving, source: sourceHere, back: true}), wait},
		"completed, a copy staff unlocked":  {read(facts{source: sourceHere, stillThere: true}), wait},
		"failed, there and gone":            {facts{failed: true, target: targetThere, source: sourceGone}, move},
		"failed, there and left":            {facts{failed: true, target: targetThere, source: sourceLeft}, move},
		"failed, on both sides":             {facts{failed: true, target: targetThere, source: sourceHere}, fail(reasonBothSides)},
		"failed, there and moving":          {facts{failed: true, target: targetThere, source: sourceMoving}, wait},
		"failed, there and unknown":         {facts{failed: true, target: targetThere, source: sourceUnknown}, wait},
		"failed, never left":                {facts{failed: true, source: sourceHere, stillThere: true}, drop},
		"failed, only just":                 {facts{failed: true, source: sourceHere}, wait},
		"failed, a broken copy left locked": {facts{failed: true, target: targetArriving, source: sourceHere, stillThere: true}, drop},
		"a day, there and source unread":    {facts{failed: true, age: 25 * h, target: targetThere, source: sourceUnknown, readTarget: true}, fail(reasonNotFound)},
		"failed, gone and not there":        {facts{failed: true, source: sourceGone}, wait},
		"changed":                           {facts{changed: reasonChanged, target: targetThere}, fail(reasonChanged)},
		"occupied":                          {facts{target: targetThere, occupied: true}, fail(reasonOccupied)},
		"occupied but leaving":              {read(facts{target: targetThere, occupied: true, leaving: true}), wait},
		"occupant never left":               {read(facts{age: 2 * h, target: targetThere, occupied: true, leaving: true}), fail(reasonOccupied)},
		"a restore is open":                 {read(facts{age: m, target: targetThere, restoreOpen: true}), wait},
		"a restore stays open":              {read(facts{age: 2 * h, target: targetThere, restoreOpen: true}), fail(reasonBusy)},
		"an hour, not there":                {read(facts{age: 2 * h}), fail(reasonNotFound)},
		"an hour, a cluster unread":         {facts{age: 2 * h, readTarget: true}, wait},
		"an hour, still arriving":           {read(facts{age: 2 * h, target: targetArriving}), wait},
		"an hour, failed and still moving":  {read(facts{failed: true, age: 2 * h, source: sourceMoving}), wait},
		"an hour, completed, source locked": {read(facts{age: 2 * h, source: sourceMoving}), fail(reasonNotFound)},
		"a day, still arriving":             {read(facts{age: 25 * h, target: targetArriving}), fail(reasonNotFound)},
		"a day, a cluster unread":           {facts{age: 25 * h, readSrc: true}, wait},
		"a week, nothing read":              {facts{age: 8 * d}, fail(reasonNotFound)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := decide(tt.in); got != tt.want {
				t.Errorf("decide = %+v, want %+v", got, tt.want)
			}
		})
	}
}
