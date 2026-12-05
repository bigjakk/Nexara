package handlers

import (
	"context"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// What a directory path may be: the same roots PBS's datastore path refuses
// (validatePBSDatastorePath keeps its own table), and a clean absolute path.
func TestValidateHostPath(t *testing.T) {
	t.Parallel()
	for path, ok := range map[string]bool{
		"/mnt/share": true, "/srv/a b": true, "/usrlocal/x": true,
		"/": false, "/etc": false, "/etc/x": false, "/var/lib/x": false, "/home/alice": false, "/run/x": false,
		"/mnt/../etc": false, "/mnt//x": false, "/mnt/x/": false, "mnt/x": false, "": false,
	} {
		if err := validateHostPath(path); (err == nil) != ok {
			t.Errorf("validateHostPath(%q) = %v, want accepted %v", path, err, ok)
		}
	}
}

func dirMappingFake() *mappingFakeClient {
	return &mappingFakeClient{dirListing: []proxmox.DirMapping{{
		ID: "share01", Digest: "d1", Map: []string{"node=pve-01,path=/home/legacy", "node=pve-02,path=/mnt/b"},
	}}}
}

// The update checks every entry before anything is sent: a path in a system
// directory, a key smuggled through a path, two entries for a node and a node
// outside the cluster are refused; an entry the mapping already holds is kept
// even in /home, so its comment can still be edited; Proxmox's own refusals
// keep their statuses.
func TestUpdateDirMappingRequest(t *testing.T) {
	t.Parallel()
	member := memberOf("pve-01", "pve-02")
	for _, tt := range []struct {
		name      string
		entries   []string
		updateErr error
		want      int // 0 is written
	}{
		{"kept entry in /home and an edit", []string{"node=pve-01,path=/home/legacy", "node=pve-02,path=/mnt/c"}, nil, 0},
		{"a new entry in /home", []string{"node=pve-01,path=/home/legacy", "node=pve-02,path=/home/alice"}, nil, fiber.StatusBadRequest},
		{"a changed path in /etc", []string{"node=pve-01,path=/etc/x"}, nil, fiber.StatusBadRequest},
		{"a key smuggled through the path", []string{"node=pve-02,path=/mnt/b,node=pve-01"}, nil, fiber.StatusBadRequest},
		{"two entries for one node", []string{"node=pve-02,path=/mnt/b", "node=pve-02,path=/mnt/c"}, nil, fiber.StatusBadRequest},
		{"a node outside the cluster", []string{"node=pve-09,path=/mnt/b"}, nil, fiber.StatusNotFound},
		{"a stale digest", []string{"node=pve-02,path=/mnt/b"},
			mappingAPIError("update directory mapping failed: detected modified configuration"), fiber.StatusConflict},
		{"a path Proxmox cannot find", []string{"node=pve-02,path=/mnt/b"},
			mappingAPIError("Path /mnt/b does not exist\n"), fiber.StatusBadRequest},
		{"a mapping that is gone", []string{"node=pve-02,path=/mnt/b"},
			mappingAPIError("update directory mapping failed: dir ID 'share01' does not exist"), fiber.StatusNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := dirMappingFake()
			f.updateErr = tt.updateErr
			written, err := updateDirMappingRequest(context.Background(), f, member, "share01",
				proxmox.UpdateDirMappingParams{Map: tt.entries, Digest: "d1"})
			if tt.want == 0 {
				if err != nil || len(f.dirUpdated) != 1 || len(written) != len(tt.entries) {
					t.Fatalf("err = %v, updates = %d, written = %v, want one write", err, len(f.dirUpdated), written)
				}
				return
			}
			wantStatus(t, err, tt.want)
			if tt.updateErr == nil && len(f.dirUpdated) != 0 {
				t.Errorf("sent %v to Proxmox despite refusing", f.dirUpdated)
			}
		})
	}
}

// The listing merges the node checks onto the plain read, and the delete
// compares the listing's digest, over the dir view.
func TestDirMappingFlowsRideTheSharedOnes(t *testing.T) {
	t.Parallel()
	f := dirMappingFake()
	f.nodes = onlineNodes("pve-01", "pve-02")
	f.dirChecked = map[string][]proxmox.DirMapping{
		"pve-01": {{ID: "share01", Digest: "d1", Checks: []proxmox.MappingCheck{{Severity: "error", Message: "Invalid configuration: Path /home/legacy does not exist"}}}},
		"pve-02": {{ID: "share01", Digest: "d1"}},
	}
	got, err := listClusterDirMappings(context.Background(), f)
	if err != nil || len(got) != 1 || len(got[0].NodeChecks["pve-01"]) != 1 || len(got[0].NodeChecks["pve-02"]) != 0 || len(got[0].Unchecked) != 0 {
		t.Fatalf("listing = %+v, %v, want pve-01 with one check and pve-02 clean", got, err)
	}

	_, err = deleteDirMapping(context.Background(), f, "share01", "stale")
	wantStatus(t, err, fiber.StatusConflict)
	out, err := deleteDirMapping(context.Background(), f, "share01", "d1")
	if err != nil || out.action != "deleted" || out.snapshot == nil {
		t.Errorf("delete = %+v, %v, want a deletion with its snapshot", out, err)
	}
}
