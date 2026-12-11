package handlers

import (
	"testing"
	"time"
)

// SendVMKey's audit admits one row per key and clock minute: the minute's later
// calls write none, another key or the next minute does.
func TestMinuteGateAdmitsTheFirstCallOfEachMinute(t *testing.T) {
	t.Parallel()
	var g minuteGate
	start := time.Date(2026, 1, 1, 10, 0, 5, 0, time.UTC)
	for _, tt := range []struct {
		key  string
		at   time.Duration
		want bool
	}{
		{"alice/vm1", 0, true},
		{"alice/vm1", 40 * time.Second, false},
		{"alice/vm2", 41 * time.Second, true},
		{"bob/vm1", 42 * time.Second, true},
		{"alice/vm1", 56 * time.Second, true},
	} {
		if got := g.first(tt.key, start.Add(tt.at)); got != tt.want {
			t.Errorf("%s at +%s: admitted %v, want %v", tt.key, tt.at, got, tt.want)
		}
	}
}
