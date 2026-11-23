package proxmox

import (
	"encoding/json"
	"maps"
	"net/url"
	"testing"
)

// A create and an update send each field their params set — a zero number
// included, an empty string never — under Proxmox's own key.
func TestBackupJobForm(t *testing.T) {
	t.Parallel()
	zero, two := 0, 2
	got := backupJobForm(BackupJobParams{
		Schedule: "sat 02:00", Storage: "store01", NotificationMode: "notification-system",
		NotesTemplate: `{{guestname}}\n{{vmid}}`, PruneBackups: "keep-last=3", Fleecing: "enabled=1,storage=local-lvm",
		Performance: "max-workers=8", PBSChangeDetectionMode: "metadata", BWLimit: &zero, Zstd: &two, RepeatMissed: &zero,
		ID: "backup-a", Delete: []string{"mailto"},
	})
	want := url.Values{
		"schedule": {"sat 02:00"}, "storage": {"store01"}, "notification-mode": {"notification-system"},
		"notes-template": {`{{guestname}}\n{{vmid}}`}, "prune-backups": {"keep-last=3"},
		"fleecing": {"enabled=1,storage=local-lvm"}, "performance": {"max-workers=8"},
		"pbs-change-detection-mode": {"metadata"}, "bwlimit": {"0"}, "zstd": {"2"}, "repeat-missed": {"0"},
	}
	if !maps.EqualFunc(got, want, func(a, b []string) bool { return len(a) == 1 && len(b) == 1 && a[0] == b[0] }) {
		t.Errorf("backupJobForm = %v, want %v (id and delete are the create's and the update's own)", got, want)
	}
	if empty := backupJobForm(BackupJobParams{}); len(empty) != 0 {
		t.Errorf("backupJobForm of nothing = %v, want an empty form", empty)
	}
}

// A job's property strings are read back as objects, each value as its text;
// the string itself is taken too, and anything else is no value rather than a
// failed job list.
func TestPropertyObjectDecodes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		raw  string
		want PropertyObject
	}{
		{`{"keep-last":3,"keep-daily":"7","keep-all":false,"x":null,"y":[1]}`,
			PropertyObject{"keep-last": "3", "keep-daily": "7", "keep-all": "0"}},
		{`{"enabled":true,"storage":"store01"}`, PropertyObject{"enabled": "1", "storage": "store01"}},
		{`"max-workers=8,pbs-entries-max=1048576"`, PropertyObject{"max-workers": "8", "pbs-entries-max": "1048576"}},
		{`"1,storage=store01"`, nil},
		{`[1,2]`, nil},
		{`{}`, nil},
	} {
		var job BackupJob
		if err := json.Unmarshal([]byte(`{"id":"backup-a","performance":`+tc.raw+`}`), &job); err != nil {
			t.Errorf("%s: the job did not decode: %v", tc.raw, err)
			continue
		}
		if !maps.Equal(job.Performance, tc.want) || (tc.want == nil) != (job.Performance == nil) {
			t.Errorf("%s: performance = %#v, want %#v", tc.raw, job.Performance, tc.want)
		}
	}
}
