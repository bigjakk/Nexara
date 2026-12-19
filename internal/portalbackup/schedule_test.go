package portalbackup

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNextRun(t *testing.T) {
	t.Parallel()
	at := func(y int, m time.Month, d, h, min int) time.Time { return time.Date(y, m, d, h, min, 0, 0, time.UTC) }
	// 2026-12-19 is a Saturday (6).
	tests := []struct {
		name     string
		schedule string
		weekday  int
		hour     int
		minute   int
		after    time.Time
		want     time.Time
	}{
		{"daily, before the hour", "daily", 0, 3, 17, at(2026, 12, 19, 1, 0), at(2026, 12, 19, 3, 17)},
		{"daily, after the hour", "daily", 0, 3, 17, at(2026, 12, 19, 4, 0), at(2026, 12, 20, 3, 17)},
		{"daily, exactly at it: strictly after", "daily", 0, 3, 17, at(2026, 12, 19, 3, 17), at(2026, 12, 20, 3, 17)},
		{"daily, month end", "daily", 0, 3, 17, at(2026, 12, 31, 5, 0), at(2027, 1, 1, 3, 17)},
		{"daily, leap day", "daily", 0, 0, 0, at(2028, 2, 28, 12, 0), at(2028, 2, 29, 0, 0)},
		{"weekly, later this week", "weekly", 1, 3, 17, at(2026, 12, 14, 12, 0), at(2026, 12, 21, 3, 17)},
		{"weekly, the day itself before the hour", "weekly", 6, 3, 17, at(2026, 12, 19, 1, 0), at(2026, 12, 19, 3, 17)},
		{"weekly, the day itself after the hour", "weekly", 6, 3, 17, at(2026, 12, 19, 4, 0), at(2026, 12, 26, 3, 17)},
		{"weekly, across the week end (Sunday after Saturday)", "weekly", 0, 3, 17, at(2026, 12, 19, 4, 0), at(2026, 12, 20, 3, 17)},
		{"weekly, year end", "weekly", 5, 23, 59, at(2026, 12, 31, 23, 59), at(2027, 1, 1, 23, 59)},
		{"weekly, month end", "weekly", 3, 0, 5, at(2026, 11, 30, 9, 0), at(2026, 12, 2, 0, 5)},
		{"a time zone other than UTC is read as UTC", "daily", 0, 3, 17, time.Date(2026, 12, 19, 22, 0, 0, 0, time.FixedZone("x", -5*3600)), at(2026, 12, 20, 3, 17)},
		{"off", "", 0, 3, 17, at(2026, 12, 19, 1, 0), time.Time{}},
		{"hour out of range", "daily", 0, 24, 0, at(2026, 12, 19, 1, 0), time.Time{}},
		{"weekday out of range", "weekly", 7, 3, 0, at(2026, 12, 19, 1, 0), time.Time{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := NextRun(tc.schedule, tc.weekday, tc.hour, tc.minute, tc.after); !got.Equal(tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestScheduleMinute(t *testing.T) {
	t.Parallel()
	seen := map[int]bool{}
	for range 200 {
		id := uuid.New()
		m := ScheduleMinute(id)
		if m < 0 || m > 59 || m != ScheduleMinute(id) {
			t.Fatalf("minute %d for %s", m, id)
		}
		seen[m] = true
	}
	if len(seen) < 30 {
		t.Errorf("200 machines fall on only %d minutes", len(seen))
	}
}

// The statuses of the refusals are the plan's table (PLAN-P4 Decision 13).
func TestRefusalStatuses(t *testing.T) {
	t.Parallel()
	want := map[string]int{
		CodeBackupsOff: http.StatusConflict, CodeBackupRunning: http.StatusConflict, CodeRestoreRunning: http.StatusConflict,
		CodeMachineBusy: http.StatusConflict, CodeUnavailableNow: http.StatusConflict, CodeTooManyBackups: http.StatusTooManyRequests,
		CodeBackupsBusy: http.StatusTooManyRequests, CodeBackupNotFound: http.StatusNotFound, CodeNotPortalBackup: http.StatusConflict,
		CodeBackupProtected: http.StatusConflict, CodeBackupDeleting: http.StatusConflict, CodeCheckFailed: http.StatusServiceUnavailable,
	}
	for code, status := range want {
		if got := refuse(code, "x").Status; got != status {
			t.Errorf("%s answers %d, want %d", code, got, status)
		}
	}
}
