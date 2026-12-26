package logonce

import (
	"testing"
	"time"
)

// A key is due once an interval, and no more than so many are remembered at once.
func TestLimiter_Due(t *testing.T) {
	t.Parallel()
	start := time.Unix(0, 0)
	now := start
	l := New(time.Hour, 2)
	l.now = func() time.Time { return now }
	for _, step := range []struct {
		advance time.Duration
		key     string
		want    bool
	}{
		{0, "a", true},
		{time.Minute, "a", false}, // within the hour
		{0, "b", true},
		{30 * time.Minute, "c", false}, // two remembered, both within the hour: no room
		{30 * time.Minute, "a", true},  // an hour after a was due, not after the full map was seen
		{0, "c", true},                 // a and b aged out, so c has room
	} {
		now = now.Add(step.advance)
		if got := l.Due(step.key); got != step.want {
			t.Errorf("at +%v, %s: due %t, want %t", now.Sub(start), step.key, got, step.want)
		}
	}
}
