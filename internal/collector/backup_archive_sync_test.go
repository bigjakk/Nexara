package collector

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Finishing a task that can change a backup storage asks for an early pass;
// any other task does not.
func TestFinalizeTaskTriggersTheArchivePass(t *testing.T) {
	t.Parallel()
	for upid, want := range map[string]bool{
		"UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:vzdump:107:alice@pve:":               true,
		"UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:imgdel:107@store01:alice@pve:":       true,
		"UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:prunebackups:107@store01:alice@pve:": true,
		"UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:qmstart:107:alice@pve:":              false,
		"UPID:pve-01:0000A1B2:00C3D4E5:6742A1B0:vzdump::alice@pve:":                  true, // a job of several guests
	} {
		s := newTestSyncer(newMockQueries())
		trigger := NewInventoryTrigger()
		s.SetBackupArchiveTrigger(trigger)
		s.finalizeTask(context.Background(), db.Cluster{ID: uuid.New()}, upid, "completed", "OK", time.Now())
		select {
		case <-trigger.C():
			if !want {
				t.Errorf("%s fired the archive pass", upid)
			}
		default:
			if want {
				t.Errorf("%s did not fire the archive pass", upid)
			}
		}
	}
}
