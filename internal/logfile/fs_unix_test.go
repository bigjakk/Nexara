//go:build linux || darwin || freebsd

package logfile

import (
	"strings"
	"syscall"
	"testing"
	"time"
)

// Some network volumes have no working locks. A replica's own open file must not depend on
// one: compressing it would send every later line to a file that is gone.
func TestLog_TidyLeavesItsOpenFileAloneWithoutLocks(t *testing.T) {
	t.Parallel()
	l := newLog(t.TempDir(), serverKind, Options{}, false)
	l.write([]byte(serverLine(time.Now(), "before")))
	if err := syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	l.segmentBytes = 1 // full, so nothing but its being open keeps it from being compressed
	l.tidy()
	segs, _ := l.segments()
	l.segmentBytes = fullSegment
	l.write([]byte(serverLine(time.Now(), "after")))
	l.closeSegment()
	if got := copied(t, l, time.Time{}); len(segs) != 1 || segs[0].compressed || !strings.Contains(got, `"after"`) {
		t.Errorf("segments = %+v, log:\n%s", segs, got)
	}
}
