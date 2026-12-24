package portal_test

import (
	"slices"
	"testing"

	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// okInput is a restore that passes every check: the backup of backupText over the same machine, stopped.
func okInput(t *testing.T) portal.RestoreInput {
	t.Helper()
	cfg, err := portal.ParseBackupConfig(backupText)
	if err != nil {
		t.Fatal(err)
	}
	live := liveConfig(t)
	pending := proxmox.VMConfig{}
	for k, v := range live {
		pending[k] = v
	}
	return portal.RestoreInput{
		Facts: portal.FactsFromConfig(cfg, portal.GuestQemu), RecordUID: testUID, GuestType: portal.GuestQemu,
		Status: "stopped", HA: &portal.RestoreHA{}, SnapshotsRead: true, Current: live, Pending: pending,
		Space: map[string]portal.SpaceVerdict{"store01": portal.SpaceOK, "store02": portal.SpaceOK, "store03": portal.SpaceOK},
	}
}

// okContainer is the same for a container: the backup of ctText over the same machine.
func okContainer(t *testing.T) portal.RestoreInput {
	t.Helper()
	return portal.RestoreInput{
		Facts: ctFacts(t, ctText), RecordUID: testUID, GuestType: portal.GuestLXC, VMID: 101,
		Status: "stopped", HA: &portal.RestoreHA{}, SnapshotsRead: true, Current: ctConfig(t), Pending: ctConfig(t),
		Space: map[string]portal.SpaceVerdict{"store01": portal.SpaceOK, "store02": portal.SpaceOK},
	}
}

// both sets a key in the current and the pending read; nil deletes it.
func both(in *portal.RestoreInput, k string, v any) {
	for _, c := range []proxmox.VMConfig{in.Current, in.Pending} {
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
	}
}

func TestRestoreCheck(t *testing.T) {
	t.Parallel()
	disk := func(in *portal.RestoreInput, k string, f func(*portal.DiskFact)) {
		in.Facts.Disks[k] = withDisk(in.Facts.Disks[k], f)
	}
	type row struct {
		name   string
		mod    func(*portal.RestoreInput)
		code   portal.Code // "" = allowed
		reason string
		detail string
	}
	tests := []row{
		{"allowed: description, tags, digest, masked cipassword and JSON numbers differ", func(in *portal.RestoreInput) { both(in, "tags", "x;y") }, "", "", ""},
		{"another guest's backup", func(in *portal.RestoreInput) { in.Facts.UID = "bbbbbbbbbbbbbbbbbbbb" }, portal.CodeBackupUnavailable, portal.ReasonIdentity, ""},
		{"the guest's own uid differs", func(in *portal.RestoreInput) { both(in, "meta", "uid=bbbbbbbbbbbbbbbbbbbb") }, portal.CodeNeedsProvider, portal.ReasonIdentity, ""},
		{"template backup", func(in *portal.RestoreInput) { in.Facts.Template = true }, portal.CodeBackupUnavailable, portal.ReasonTemplate, ""},
		{"container backup", func(in *portal.RestoreInput) { in.Facts.GuestType = "lxc" }, portal.CodeBackupUnavailable, portal.ReasonGuestType, ""},
		{"facts of another version", func(in *portal.RestoreInput) { in.Facts.Version = 99 }, portal.CodeCheckFailed, portal.ReasonConfigUnread, ""},
		{"config unread", func(in *portal.RestoreInput) { in.Pending = nil }, portal.CodeCheckFailed, portal.ReasonConfigUnread, ""},
		{"1 running", func(in *portal.RestoreInput) { in.Status = "running" }, portal.CodeMachineRunning, portal.ReasonRunning, ""},
		{"1 status unknown", func(in *portal.RestoreInput) { in.Status = "" }, portal.CodeCheckFailed, portal.ReasonStatusUnknown, ""},
		{"1 locked", func(in *portal.RestoreInput) { both(in, "lock", "backup") }, portal.CodeMachineBusy, portal.ReasonLocked, "backup"},
		{"1 hibernated by lock", func(in *portal.RestoreInput) { both(in, "lock", "suspended") }, portal.CodeNeedsProvider, portal.ReasonHibernated, ""},
		{"1 hibernated by vmstate", func(in *portal.RestoreInput) { both(in, "vmstate", "store01:vm-100-state") }, portal.CodeNeedsProvider, portal.ReasonHibernated, ""},
		{"1 protected", func(in *portal.RestoreInput) { both(in, "protection", float64(1)) }, portal.CodeNeedsProvider, portal.ReasonProtected, ""},
		{"2 HA requests started", func(in *portal.RestoreInput) { in.HA = &portal.RestoreHA{Managed: true, Requested: "started"} }, portal.CodeNeedsProvider, portal.ReasonHANotStopped, ""},
		{"2 HA requests nothing", func(in *portal.RestoreInput) { in.HA = &portal.RestoreHA{Managed: true} }, portal.CodeNeedsProvider, portal.ReasonHANotStopped, ""},
		{"2 HA requests stopped", func(in *portal.RestoreInput) { in.HA = &portal.RestoreHA{Managed: true, Requested: "stopped"} }, "", "", ""},
		{"2 HA unread", func(in *portal.RestoreInput) { in.HA = nil }, portal.CodeCheckFailed, portal.ReasonHAUnread, ""},
		{"4 snapshots unread", func(in *portal.RestoreInput) { in.SnapshotsRead = false }, portal.CodeCheckFailed, portal.ReasonSnapshotsUnread, ""},
		{"3 pending setting", func(in *portal.RestoreInput) { in.Pending["cores"] = float64(4) }, portal.CodeNeedsProvider, portal.ReasonPendingChanges, ""},
		{"3 pending resize", func(in *portal.RestoreInput) { in.Pending["scsi0"] = "store01:vm-100-disk-0,iothread=1,size=64G" }, portal.CodeNeedsProvider, portal.ReasonPendingChanges, ""},
		{"4 provider snapshot", func(in *portal.RestoreInput) {
			in.Snapshots = []portal.RestoreSnapshot{{Name: "portal-1", Portal: true}, {Name: "before-upgrade"}}
		}, portal.CodeProviderSnapshots, portal.ReasonProviderSnapshot, ""},
		{"5 a drive added", func(in *portal.RestoreInput) { both(in, "scsi2", "store01:vm-100-disk-2,size=8G") }, portal.CodeChangedSinceBackup, portal.ReasonDisksChanged, "scsi2"},
		{"5 a drive removed", func(in *portal.RestoreInput) { both(in, "scsi1", nil) }, portal.CodeChangedSinceBackup, portal.ReasonDisksChanged, "scsi1"},
		{"5 a drive resized", func(in *portal.RestoreInput) { both(in, "scsi1", "store02:vm-100-disk-1,size=128G") }, portal.CodeChangedSinceBackup, portal.ReasonDisksChanged, "scsi1"},
		{"5 a drive's option", func(in *portal.RestoreInput) { both(in, "scsi0", "store01:vm-100-disk-0,iothread=0,size=32G") }, portal.CodeChangedSinceBackup, portal.ReasonDisksChanged, "scsi0"},
		{"5 another disc", func(in *portal.RestoreInput) { both(in, "ide2", "store01:iso/other.iso,media=cdrom,size=1M") }, "", "", ""},
		{"5 a CD-ROM drive removed, and from the boot order", func(in *portal.RestoreInput) {
			both(in, "ide2", nil)
			both(in, "boot", "order=scsi0;net0")
		}, "", "", ""},
		{"5 a removed CD-ROM drive waits for the VM to stop", func(in *portal.RestoreInput) {
			delete(in.Pending, "ide2")
			in.Pending["boot"] = "order=scsi0;net0"
		}, "", "", ""},
		{"5 a CD-ROM drive added, and to the boot order", func(in *portal.RestoreInput) {
			both(in, "ide3", "none,media=cdrom")
			both(in, "boot", "order=ide3;scsi0;ide2;net0")
		}, "", "", ""},
		{"5 a disk in the CD-ROM drive's place", func(in *portal.RestoreInput) { both(in, "ide2", "store01:vm-100-disk-2,size=8G") }, portal.CodeChangedSinceBackup, portal.ReasonDisksChanged, "ide2"},
		{"5 the host's own drive", func(in *portal.RestoreInput) { both(in, "ide2", "cdrom,media=cdrom") }, portal.CodeChangedSinceBackup, portal.ReasonDisksChanged, "ide2"},
		{"6 the boot order of the disks", func(in *portal.RestoreInput) { both(in, "boot", "order=net0;ide2;scsi0") }, portal.CodeChangedSinceBackup, portal.ReasonSettingsChanged, "boot"},
		{"5 cloud-init storage", func(in *portal.RestoreInput) { both(in, "ide0", "store02:vm-100-cloudinit,media=cdrom,size=4M") }, portal.CodeChangedSinceBackup, portal.ReasonCloudInit, "ide0"},
		{"5 cloud-init gone", func(in *portal.RestoreInput) { both(in, "ide0", nil) }, portal.CodeChangedSinceBackup, portal.ReasonDisksChanged, "ide0"},
		{"5 backup=0", func(in *portal.RestoreInput) {
			in.Facts.Disks["scsi1"] = withDisk(in.Facts.Disks["scsi1"], func(d *portal.DiskFact) { d.Backup = false })
		}, portal.CodeNeedsProvider, portal.ReasonBackupFlag, "scsi1"},
		{"5 passthrough", func(in *portal.RestoreInput) {
			in.Facts.Disks["scsi1"] = withDisk(in.Facts.Disks["scsi1"], func(d *portal.DiskFact) { d.Path = true })
		}, portal.CodeNeedsProvider, portal.ReasonPassthrough, "scsi1"},
		{"5 empty map storage", func(in *portal.RestoreInput) {
			in.Facts.Disks["scsi0"] = withDisk(in.Facts.Disks["scsi0"], func(d *portal.DiskFact) { d.MapStorage = "" })
		}, portal.CodeNeedsProvider, portal.ReasonMapStorage, "scsi0"},
		{"5 disks on two storages that differ from the map", func(in *portal.RestoreInput) {
			both(in, "scsi0", "store03:vm-100-disk-0,iothread=1,size=32G")
		}, portal.CodeNeedsProvider, portal.ReasonStorageChanged, "scsi0,scsi1"},
		{"5 every disk moved to one storage: it is sent", func(in *portal.RestoreInput) {
			both(in, "scsi0", "store01:vm-100-disk-0,iothread=1,size=32G")
			both(in, "scsi1", "store01:vm-100-disk-1,size=64G")
		}, "", "", ""},
		{"5 moved to one storage, cloud-init elsewhere", func(in *portal.RestoreInput) {
			both(in, "scsi0", "store03:vm-100-disk-0,iothread=1,size=32G")
			both(in, "scsi1", "store03:vm-100-disk-1,size=64G")
		}, portal.CodeNeedsProvider, portal.ReasonStorageChanged, "ide0"},
		{"6 a setting changed", func(in *portal.RestoreInput) { both(in, "net0", "virtio=02:00:00:00:00:01,bridge=vmbr0,tag=20") }, portal.CodeChangedSinceBackup, portal.ReasonSettingsChanged, "net0"},
		{"6 a setting added", func(in *portal.RestoreInput) { both(in, "serial0", "socket") }, portal.CodeChangedSinceBackup, portal.ReasonSettingsChanged, "serial0"},
		{"6 cipassword removed", func(in *portal.RestoreInput) { both(in, "cipassword", nil) }, portal.CodeChangedSinceBackup, portal.ReasonSettingsChanged, "cipassword"},
		{"7 space short", func(in *portal.RestoreInput) { in.Space["store02"] = portal.SpaceShort }, portal.CodeUnavailableNow, portal.ReasonLowSpace, ""},
		{"7 space unknown", func(in *portal.RestoreInput) { delete(in.Space, "store01") }, portal.CodeCheckFailed, portal.ReasonSpaceUnknown, ""},
		{"7 a storage the restore does not use may be short", func(in *portal.RestoreInput) { in.Space["store03"] = portal.SpaceShort }, "", "", ""},
	}
	containers := []row{
		{"allowed", func(in *portal.RestoreInput) { both(in, "tags", "x;y") }, "", "", ""},
		{"a VM's backup", func(in *portal.RestoreInput) { in.Facts.GuestType = "qemu" }, portal.CodeBackupUnavailable, portal.ReasonGuestType, ""},
		{"running", func(in *portal.RestoreInput) { in.Status = "running" }, portal.CodeMachineRunning, portal.ReasonRunning, ""},
		{"what a failed restore's clean-up left", func(in *portal.RestoreInput) {
			in.Current = proxmox.VMConfig{"lock": "create", "meta": "uid=" + testUID}
			in.Pending = in.Current
		}, portal.CodeMachineBusy, portal.ReasonLocked, "create"},
		{"the VM's placeholder is none", func(in *portal.RestoreInput) {
			before := portal.FactsFromLive(in.Current, portal.GuestLXC)
			in.Before, in.Current = &before, proxmox.VMConfig{"memory": "128", "meta": "uid=" + testUID}
			in.Pending = in.Current
		}, portal.CodeChangedSinceBackup, portal.ReasonDisksChanged, "mp0,rootfs"},
		{"an unused volume", func(in *portal.RestoreInput) { both(in, "unused0", "store01:subvol-101-disk-9") }, portal.CodeNeedsProvider, portal.ReasonUnusedVolume, "unused0"},
		{"another guest's volume", func(in *portal.RestoreInput) {
			both(in, "mp0", "store01:subvol-102-disk-0,mp=/data,backup=1,size=16G")
		}, portal.CodeNeedsProvider, portal.ReasonForeignVolume, "mp0"},
		{"another guest's volume, on a file storage", func(in *portal.RestoreInput) {
			both(in, "mp0", "store01:102/data.raw,mp=/data,backup=1,size=16G")
		}, portal.CodeNeedsProvider, portal.ReasonForeignVolume, "mp0"},
		{"a linked clone's own volumes", func(in *portal.RestoreInput) {
			both(in, "rootfs", "store01:basevol-900-disk-0/subvol-101-disk-0,size=8G")
			both(in, "mp0", "store01:900/base-900-disk-0.raw/101/vm-101-disk-1.raw,mp=/data,backup=1,size=16G")
		}, "", "", ""},
		{"a mount point left out of backups now", func(in *portal.RestoreInput) {
			both(in, "mp0", "store01:subvol-101-disk-1,mp=/data,size=16G")
		}, portal.CodeNeedsProvider, portal.ReasonMountNotInBackup, "mp0"},
		{"a mount point the backup left out", func(in *portal.RestoreInput) {
			disk(in, "mp0", func(d *portal.DiskFact) { d.Backup = false })
		}, portal.CodeNeedsProvider, portal.ReasonMountNotInBackup, "mp0"},
		{"a new mount point left out of backups", func(in *portal.RestoreInput) {
			both(in, "mp1", "store01:subvol-101-disk-2,mp=/srv,size=1G")
		}, portal.CodeNeedsProvider, portal.ReasonMountNotInBackup, "mp1"},
		{"a bind mount now", func(in *portal.RestoreInput) { both(in, "mp1", "/export/data,mp=/srv") }, portal.CodeNeedsProvider, portal.ReasonHostMount, "mp1"},
		{"a device mount in the backup", func(in *portal.RestoreInput) {
			disk(in, "mp1", func(d *portal.DiskFact) { d.Path = true })
		}, portal.CodeNeedsProvider, portal.ReasonHostMount, "mp1"},
		{"a raw line now", func(in *portal.RestoreInput) { both(in, "lxc", []any{[]any{"lxc.init.uid", "0"}}) }, portal.CodeNeedsProvider, portal.ReasonRawLXC, ""},
		{"a raw line in the backup", func(in *portal.RestoreInput) { in.Facts.RawLXC = true }, portal.CodeNeedsProvider, portal.ReasonRawLXC, ""},
		{"volumes on two storages", func(in *portal.RestoreInput) {
			both(in, "mp0", "store02:subvol-101-disk-1,mp=/data,backup=1,size=16G")
		}, portal.CodeNeedsProvider, portal.ReasonSeveralStorages, "mp0,rootfs"},
		{"a resized volume", func(in *portal.RestoreInput) { both(in, "rootfs", "store01:subvol-101-disk-0,size=9G") }, portal.CodeChangedSinceBackup, portal.ReasonDisksChanged, "rootfs"},
		{"a volume of no stated size", func(in *portal.RestoreInput) {
			both(in, "rootfs", "store01:subvol-101-disk-0")
			disk(in, "rootfs", func(d *portal.DiskFact) { d.Size = 0 })
		}, portal.CodeNeedsProvider, portal.ReasonVolumeSize, "rootfs"},
		{"a changed setting", func(in *portal.RestoreInput) { both(in, "features", "nesting=1,keyctl=1") }, portal.CodeChangedSinceBackup, portal.ReasonSettingsChanged, "features"},
		{"its storage is short", func(in *portal.RestoreInput) { in.Space["store01"] = portal.SpaceShort }, portal.CodeUnavailableNow, portal.ReasonLowSpace, ""},
	}
	check := func(name string, base func(*testing.T) portal.RestoreInput, tc row) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in := base(t)
			tc.mod(&in)
			d := portal.RestoreCheck(in)
			switch {
			case tc.code == "" && d.Refusal != nil:
				t.Fatalf("refused: %v", d.Refusal)
			case tc.code != "" && d.Refusal == nil:
				t.Fatalf("allowed, want %s/%s", tc.code, tc.reason)
			case tc.code != "" && (d.Refusal.Code != tc.code || d.Refusal.Reason != tc.reason || d.Refusal.Detail != tc.detail):
				t.Fatalf("refused %v, want %s/%s/%s", d.Refusal, tc.code, tc.reason, tc.detail)
			}
		})
	}
	for _, tc := range tests {
		check(tc.name, okInput, tc)
	}
	for _, tc := range containers {
		check("container: "+tc.name, okContainer, tc)
	}
}

func withDisk(d portal.DiskFact, f func(*portal.DiskFact)) portal.DiskFact {
	f(&d)
	return d
}

func TestRestoreCheckDecision(t *testing.T) {
	t.Parallel()
	t.Run("portal snapshots are counted and a moved storage is sent", func(t *testing.T) {
		t.Parallel()
		in := okInput(t)
		both(&in, "scsi0", "store01:vm-100-disk-0,iothread=1,size=32G")
		both(&in, "scsi1", "store01:vm-100-disk-1,size=64G")
		in.Snapshots = []portal.RestoreSnapshot{{Name: "portal-1", Portal: true}, {Name: "portal-2", Portal: true}}
		d := portal.RestoreCheck(in)
		if d.Refusal != nil || d.Storage != "store01" || d.PortalSnapshots != 2 || d.OverPlaceholder {
			t.Errorf("%+v %v", d, d.Refusal)
		}
		if got := portal.RestoreCheck(okInput(t)); got.Storage != "" {
			t.Errorf("storage %q sent although the map matches", got.Storage)
		}
	})
	t.Run("a retry over the placeholder compares with the config before", func(t *testing.T) {
		t.Parallel()
		in := okInput(t)
		before := portal.FactsFromLive(in.Current, portal.GuestQemu)
		in.Before = &before
		in.Current = proxmox.VMConfig{"memory": "128", "meta": "uid=" + testUID}
		in.Pending = proxmox.VMConfig{"memory": "128", "meta": "uid=" + testUID}
		if d := portal.RestoreCheck(in); d.Refusal != nil || !d.OverPlaceholder {
			t.Errorf("%+v %v", d, d.Refusal)
		}
		// A storage to send: the space reads follow before's disks, not the placeholder's.
		moved := before
		moved.Disks = map[string]portal.DiskFact{"scsi0": withDisk(before.Disks["scsi0"], func(d *portal.DiskFact) { d.Storage = "store03" })}
		if got := portal.TargetStorages(in.Facts, in.Current, &moved); !slices.Contains(got, "store03") {
			t.Errorf("targets %v", got)
		}
		for _, k := range []string{"scsi0", "scsi1"} {
			before.Disks[k] = withDisk(before.Disks[k], func(d *portal.DiskFact) { d.Storage = "store01" })
		}
		if d := portal.RestoreCheck(in); d.Refusal != nil || d.Storage != "store01" {
			t.Errorf("sent storage: %+v %v", d, d.Refusal)
		}
		in.Before = nil
		if d := portal.RestoreCheck(in); d.Refusal == nil || d.Refusal.Reason != portal.ReasonNoPlaceholder {
			t.Errorf("no before: %v", d.Refusal)
		}
	})
	t.Run("a pending change on the placeholder is refused", func(t *testing.T) {
		t.Parallel()
		in := okInput(t)
		before := portal.FactsFromLive(in.Current, portal.GuestQemu)
		in.Before = &before
		in.Current = proxmox.VMConfig{"memory": "128", "meta": "uid=" + testUID}
		in.Pending = proxmox.VMConfig{"memory": "128", "meta": "uid=" + testUID, "cores": float64(4)}
		if d := portal.RestoreCheck(in); d.Refusal == nil || d.Refusal.Reason != portal.ReasonPendingChanges {
			t.Errorf("%v", d.Refusal)
		}
	})
	t.Run("a config of 128 MiB with disks is not the placeholder", func(t *testing.T) {
		t.Parallel()
		in := okInput(t)
		both(&in, "memory", "128")
		if d := portal.RestoreCheck(in); d.OverPlaceholder || d.Refusal == nil || d.Refusal.Reason != portal.ReasonSettingsChanged {
			t.Errorf("%+v %v", d, d.Refusal)
		}
	})
	t.Run("a container's own storage is always sent, whatever the backup names", func(t *testing.T) {
		t.Parallel()
		if d := portal.RestoreCheck(okContainer(t)); d.Refusal != nil || d.Storage != "store01" {
			t.Errorf("%+v %v", d, d.Refusal)
		}
		in := okContainer(t)
		both(&in, "rootfs", "store02:subvol-101-disk-0,size=8G")
		both(&in, "mp0", "store02:subvol-101-disk-1,mp=/data,backup=1,size=16G")
		if d := portal.RestoreCheck(in); d.Refusal != nil || d.Storage != "store02" {
			t.Errorf("moved: %+v %v", d, d.Refusal)
		}
		if got := portal.TargetStorages(in.Facts, in.Current, nil); !slices.Equal(got, []string{"store02"}) {
			t.Errorf("targets %v", got)
		}
	})
	t.Run("target storages", func(t *testing.T) {
		t.Parallel()
		in := okInput(t)
		if got := portal.TargetStorages(in.Facts, in.Current, nil); len(got) != 2 || got[0] != "store01" || got[1] != "store02" {
			t.Errorf("%v", got)
		}
	})
}
