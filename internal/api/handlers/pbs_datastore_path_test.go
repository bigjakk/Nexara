package handlers

import (
	"net/http"
	"testing"
)

// The path is held to what PBS does not check itself: clean, absolute (or
// relative to the device), not / and not a system directory, and an S3 cache is
// not a top-level directory. Create refuses them with 400 before PBS is asked.
func TestValidatePBSDatastorePath(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		path, device string
		s3, ok       bool
	}{
		{"/mnt/datastore/datastore01", "", false, true},
		{"/mnt", "", false, true},
		{"/mnt/cache01", "", true, true},
		{"/mnt", "", true, false},
		{"/var/lib/cache01", "", true, false},
		{"/var/run/cache01", "", true, false},
		{"/home/alice/cache", "", true, false},
		{"/var/run/sshd", "", false, false},
		{"/home/alice", "", false, false},
		{"/", "", false, false},
		{"/..", "", false, false},
		{"/mnt/../mnt/datastore/datastore01", "", false, false},
		{"/mnt/./datastore01", "", false, false},
		{"/mnt//datastore01", "", false, false},
		{"/mnt/datastore01/", "", false, false},
		{"mnt/datastore01", "", false, false},
		{"/etc", "", false, false},
		{"/etc/pbs/store", "", false, false},
		{"/var/lib/proxmox-backup/store", "", false, false},
		{"/var/lib/other/store", "", false, false},
		{"/usrlocal/store", "", false, true},
		{"backups/ds01", "00000000-0000-4000-8000-000000000001", false, true},
		{"/backups", "00000000-0000-4000-8000-000000000001", false, false},
		{"../backups", "00000000-0000-4000-8000-000000000001", false, false},
		{"backups/../ds01", "00000000-0000-4000-8000-000000000001", false, false},
		{"", "00000000-0000-4000-8000-000000000001", false, false},
	} {
		if err := validatePBSDatastorePath(tt.path, tt.device, tt.s3); (err == nil) != tt.ok {
			t.Errorf("path %q device %q s3 %v: error %v, want accepted %v", tt.path, tt.device, tt.s3, err, tt.ok)
		}
	}
	h := newPBSHarness(t)
	mountPBSDatastoreAdmin(t, h)
	h.answer(http.MethodPost, "/config/datastore", pbsData(`"`+pbsUPIDSample+`"`))
	for _, body := range []string{
		`{"name":"datastore01","path":"/mnt/../etc"}`,
		`{"name":"datastore01","path":"/tmp","backend":"type=s3,client=endpoint01,bucket=bucket01"}`,
		// PBS unquotes values, so a backend spelled this way is S3 too.
		`{"name":"datastore01","path":"/var/lock/x","backend":"type=\"s3\",client=endpoint01,bucket=bucket01"}`,
	} {
		if status, out := h.call(t, http.MethodPost, "/datastores", body); status != http.StatusBadRequest {
			t.Errorf("%s = %d %s, want 400", body, status, out)
		}
	}
	for _, call := range h.capture.received() {
		if call.Method == http.MethodPost {
			t.Errorf("PBS was sent %v for a refused path", call)
		}
	}
}

// Reusing a datastore wipes its .chunks and overwriting the in-use marker takes a
// bucket over: both need delete:backup beyond manage:pbs.
func TestCreatePBSDatastoreReuseNeedsDeleteBackup(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, body string
		grants     []string
		want       int
	}{
		{"plain create", `{"name":"datastore01","path":"/mnt/datastore01"}`, []string{"manage:pbs"}, http.StatusOK},
		{"reuse", `{"name":"datastore01","path":"/mnt/datastore01","reuse-datastore":true}`, []string{"manage:pbs"}, http.StatusForbidden},
		{"overwrite", `{"name":"datastore01","path":"/mnt/datastore01","overwrite-in-use":true}`, []string{"manage:pbs"}, http.StatusForbidden},
		{"reuse with delete:backup", `{"name":"datastore01","path":"/mnt/datastore01","reuse-datastore":true}`, []string{"manage:pbs", "delete:backup"}, http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			h.engine = newGrantEngine(tt.grants...)
			mountPBSDatastoreAdmin(t, h)
			h.answer(http.MethodPost, "/config/datastore", pbsData(`"`+pbsUPIDSample+`"`))
			if status, out := h.call(t, http.MethodPost, "/datastores", tt.body); status != tt.want {
				t.Fatalf("%s = %d %s, want %d", tt.name, status, out, tt.want)
			}
		})
	}
}

// Removing without keep-job-configs takes the store's jobs and its ACL subtree
// with it, and PBS lists only what its token may audit, so the counts prove
// nothing: delete:backup and manage:access are always asked, whatever Nexara saw.
func TestDeletePBSDatastoreCleanupNeedsItsPermissions(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, url string
		grants    []string
		want      int
	}{
		{"nothing seen to remove", "/datastores/datastore01", []string{"delete:pbs"}, http.StatusForbidden},
		{"delete:backup alone", "/datastores/datastore01", []string{"delete:pbs", "delete:backup"}, http.StatusForbidden},
		{"manage:access alone", "/datastores/datastore01", []string{"delete:pbs", "manage:access"}, http.StatusForbidden},
		{"both held", "/datastores/datastore01", []string{"delete:pbs", "delete:backup", "manage:access"}, http.StatusOK},
		{"jobs kept", "/datastores/datastore01?keep-job-configs=true", []string{"delete:pbs"}, http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			h.engine = newGrantEngine(tt.grants...)
			mountPBSDatastoreAdmin(t, h)
			for _, path := range []string{"/admin/sync", "/admin/verify", "/admin/prune", "/tape/backup", "/access/acl"} {
				h.answer(http.MethodGet, path, pbsData("[]"))
			}
			h.answer(http.MethodDelete, "/config/datastore/datastore01", pbsData(`"`+pbsUPIDSample+`"`))
			if status, out := h.call(t, http.MethodDelete, tt.url, ""); status != tt.want {
				t.Fatalf("%s = %d %s, want %d", tt.name, status, out, tt.want)
			}
		})
	}
}
