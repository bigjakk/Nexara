package proxmox

import (
	"context"
	"reflect"
	"testing"
)

// Guests come sorted by VMID and a disk's id is its key without the "<vmid>:" Proxmox prefixes. The whole tree is kept: disks with their included flag (1/0 or boolean) and
// reason, a guest removed but not purged as unknown with no name or disks.
func TestBackupJobVolumes(t *testing.T) {
	t.Parallel()
	srv, seen := newRecordingServer(t, `{"data":{"children":[
		{"id":109,"type":"unknown","leaf":1},
		{"id":101,"type":"qemu","name":"linux01","leaf":0,"children":[
			{"id":"101:scsi0","name":"store01:vm-101-disk-0","included":1,"reason":"backup=yes","leaf":1},
			{"id":"101:scsi1","name":"store01:vm-101-disk-1","included":false,"reason":"backup=no","leaf":1}]}]}}`)
	tree, err := newTestClient(t, srv.URL).BackupJobVolumes(context.Background(), "backup-a1b2")
	if err != nil {
		t.Fatalf("BackupJobVolumes: %v", err)
	}
	want := &BackupJobVolumeTree{Children: []BackupJobVolumeGuest{
		{VMID: 101, Type: "qemu", Name: "linux01", Children: []BackupJobVolumeEntry{
			{"scsi0", "store01:vm-101-disk-0", true, "backup=yes"},
			{"scsi1", "store01:vm-101-disk-1", false, "backup=no"}}},
		{VMID: 109, Type: "unknown"}}}
	if !reflect.DeepEqual(tree, want) {
		t.Errorf("tree = %+v, want %+v", tree, want)
	}
	if len(*seen) != 1 || (*seen)[0].path != "/api2/json/cluster/backup/backup-a1b2/included_volumes" {
		t.Errorf("requests = %+v, want one GET of the job's included_volumes", *seen)
	}
}
