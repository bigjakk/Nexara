package proxmox

import (
	"context"
	"encoding/json"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"testing"
)

// A backup's configuration is asked of the node by its volid, sent as a query
// value; a volid that could name another path is refused unsent.
func TestExtractBackupConfig(t *testing.T) {
	t.Parallel()
	const volid = "store01:backup/vzdump-qemu-107-2026_11_20-01_00_04.vma.zst"
	srv, seen := newRecordingServer(t, `{"data":"boot: order=scsi0\nname: linux07\n"}`)
	config, err := newTestClient(t, srv.URL).ExtractBackupConfig(context.Background(), "pve-01", volid)
	if err != nil || config != "boot: order=scsi0\nname: linux07\n" {
		t.Fatalf("config = %q, %v; want the guest's configuration", config, err)
	}
	if len(*seen) != 1 || (*seen)[0].path != "/api2/json/nodes/pve-01/vzdump/extractconfig" ||
		(*seen)[0].query.Get("volume") != volid {
		t.Errorf("requests = %+v, want one GET of the node's extractconfig for the volid", *seen)
	}
	requireRefusedUnsent(t, func(c *Client) error {
		_, err := c.ExtractBackupConfig(context.Background(), "pve-01", "store01:backup/a?b=c")
		return err
	}, ErrInvalidInput)
}

// A job's guests are its included_volumes' children, the guests only: their
// volumes, whose ids are strings, are not decoded, and a guest removed but not
// purged comes as unknown with no name.
func TestBackupJobGuests(t *testing.T) {
	t.Parallel()
	srv, seen := newRecordingServer(t, `{"data":{"children":[
		{"id":101,"type":"qemu","name":"linux01","leaf":0,"children":[
			{"id":"101:scsi0","name":"store01:vm-101-disk-0","included":true,"reason":"backup=1","leaf":1}]},
		{"id":"102","type":"lxc","name":"linux02","leaf":1},
		{"id":109,"type":"unknown","leaf":1}]}}`)
	guests, err := newTestClient(t, srv.URL).BackupJobGuests(context.Background(), "backup-a1b2")
	if err != nil {
		t.Fatalf("BackupJobGuests: %v", err)
	}
	want := []BackupJobGuest{{101, "qemu", "linux01"}, {102, "lxc", "linux02"}, {109, "unknown", ""}}
	if !slices.Equal(guests, want) {
		t.Errorf("guests = %+v, want %+v", guests, want)
	}
	if len(*seen) != 1 || (*seen)[0].path != "/api2/json/cluster/backup/backup-a1b2/included_volumes" {
		t.Errorf("requests = %+v, want one GET of the job's included_volumes", *seen)
	}
}

// A job's read keeps the options Proxmox's editor does not show, in the shape
// the job list gives them (PVE/API2/Backup.pm index over jobs.cfg: numbers and
// booleans numified, exclude-path an array), and answers them on.
func TestListBackupJobsKeepsEveryOption(t *testing.T) {
	t.Parallel()
	const options = `"exclude-path":["/tmp/hz","/var/log/hz"],"ionice":5,"lockwait":30,"stopwait":0,"pigz":2,` +
		`"stdexcludes":0,"protected":1,"remove":0,"quiet":1,"stop":0,"tmpdir":"/var/tmp","dumpdir":"/mnt/dump",` +
		`"script":"/usr/local/bin/hook.pl"`
	srv, _ := newRecordingServer(t, `{"data":[{"id":"backup-a","type":"vzdump","schedule":"sat 02:00",`+options+`}]}`)
	jobs, err := newTestClient(t, srv.URL).ListBackupJobs(context.Background())
	if err != nil || len(jobs) != 1 {
		t.Fatalf("ListBackupJobs = %+v, %v; want the one job", jobs, err)
	}
	got, _ := json.Marshal(jobs[0])
	var answered, want map[string]any
	_ = json.Unmarshal(got, &answered)
	_ = json.Unmarshal([]byte(`{"id":"backup-a","type":"vzdump","schedule":"sat 02:00","exclude-path":["/tmp/hz","/var/log/hz"],`+
		`"ionice":5,"lockwait":30,"stopwait":0,"pigz":2,"stdexcludes":false,"protected":true,"remove":false,"quiet":true,`+
		`"stop":false,"tmpdir":"/var/tmp","dumpdir":"/mnt/dump","script":"/usr/local/bin/hook.pl"}`), &want)
	if !reflect.DeepEqual(answered, want) {
		t.Errorf("the job answers %s, want %v", got, want)
	}
}

// A create and an update send each field their params set — a zero number or a
// false flag included, an empty string never — under Proxmox's own key, and
// each excluded path as exclude-path repeated.
func TestBackupJobForm(t *testing.T) {
	t.Parallel()
	zero, two, no := 0, 2, false
	got := backupJobForm(BackupJobParams{
		Schedule: "sat 02:00", Storage: "store01", NotificationMode: "notification-system",
		NotesTemplate: `{{guestname}}\n{{vmid}}`, PruneBackups: "keep-last=3", Fleecing: "enabled=1,storage=local-lvm",
		Performance: "max-workers=8", PBSChangeDetectionMode: "metadata", BWLimit: &zero, Zstd: &two, RepeatMissed: &zero,
		ExcludePath: []string{"/tmp/hz", "/var/log/hz"}, IONice: &two, StopWait: &zero, Remove: &no,
		ID: "backup-a", Delete: []string{"mailto"},
	})
	want := url.Values{
		"schedule": {"sat 02:00"}, "storage": {"store01"}, "notification-mode": {"notification-system"},
		"notes-template": {`{{guestname}}\n{{vmid}}`}, "prune-backups": {"keep-last=3"},
		"fleecing": {"enabled=1,storage=local-lvm"}, "performance": {"max-workers=8"},
		"pbs-change-detection-mode": {"metadata"}, "bwlimit": {"0"}, "zstd": {"2"}, "repeat-missed": {"0"},
		"exclude-path": {"/tmp/hz", "/var/log/hz"}, "ionice": {"2"}, "stopwait": {"0"}, "remove": {"0"},
	}
	if !maps.EqualFunc(got, want, slices.Equal[[]string]) {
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
