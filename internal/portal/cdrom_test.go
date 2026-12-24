package portal_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// What comes back after a restore or rollback is the provider's drives and boot order, whatever Proxmox
// did to the order meanwhile: it appends an added CD-ROM drive and takes a removed one out.
func TestCDROMsPutBack(t *testing.T) {
	t.Parallel()
	const disk, isoA, isoB = "store01:vm-100-disk-0,size=32G", "store01:iso/a.iso,media=cdrom,size=366M", "store01:iso/b.iso,media=cdrom"
	for name, tc := range map[string]struct {
		before, after proxmox.VMConfig
		writes        int
	}{
		"the same drives":                   {proxmox.VMConfig{"boot": "order=scsi0;ide2", "ide2": isoA}, proxmox.VMConfig{"boot": "order=scsi0;ide2", "ide2": "store01:iso/a.iso,media=cdrom"}, 0},
		"another disc":                      {proxmox.VMConfig{"ide2": isoB}, proxmox.VMConfig{"ide2": isoA}, 1},
		"an ejected disc":                   {proxmox.VMConfig{"ide2": "none,media=cdrom"}, proxmox.VMConfig{"ide2": isoA}, 1},
		"a removed drive":                   {proxmox.VMConfig{"boot": "order=scsi0"}, proxmox.VMConfig{"boot": "order=ide3;scsi0", "ide3": isoA}, 2},
		"an added drive that boots first":   {proxmox.VMConfig{"boot": "order=ide2;scsi0", "ide2": isoB}, proxmox.VMConfig{"boot": "order=scsi0"}, 2},
		"a disk in the drive's place stays": {proxmox.VMConfig{"scsi1": isoA}, proxmox.VMConfig{"scsi1": "store01:vm-100-disk-1"}, 0},
		"a cloud-init drive is none":        {proxmox.VMConfig{}, proxmox.VMConfig{"ide0": "store01:vm-100-cloudinit,media=cdrom"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			before, cfg := proxmox.VMConfig{"scsi0": disk}, proxmox.VMConfig{"scsi0": disk, "digest": "d1"}
			maps.Copy(before, tc.before)
			maps.Copy(cfg, tc.after)
			over, writes := portal.CDROMsOf(cfg), 0
			err := portal.CDROMsOf(before).PutBack(&over, func() (proxmox.VMConfig, error) { return cfg, nil }, func(f map[string]string) error {
				writes++
				if f["digest"] != "d1" {
					t.Errorf("write %v carries no digest", f)
				}
				boot, _ := cfg["boot"].(string)
				for k, v := range f {
					switch _, had := cfg[k]; {
					case k == "delete":
						for _, d := range strings.Split(v, ",") {
							if cfg[d] != "none,media=cdrom" { // a running VM would keep the disc until it stops
								t.Errorf("%s removed with %v in it", d, cfg[d])
							}
							delete(cfg, d)
							boot = strings.Replace(strings.Replace(boot, d+";", "", 1), ";"+d, "", 1)
						}
						cfg["boot"] = boot
						continue
					case !had && boot != "":
						cfg["boot"] = boot + ";" + k
					}
					cfg[k] = v
				}
				return nil
			})
			got, want := portal.CDROMsOf(cfg), portal.CDROMsOf(before)
			if name == "a disk in the drive's place stays" {
				want.Drives = map[string]string{}
			}
			if err != nil || writes != tc.writes || got.Boot != want.Boot || !slices.Equal(slices.Sorted(maps.Keys(got.Drives)), slices.Sorted(maps.Keys(want.Drives))) {
				t.Errorf("%d writes, %v; left %+v, want %+v after %d", writes, err, got, want, tc.writes)
			}
			for k, v := range want.Drives {
				if portal.ConfigValue(k, got.Drives[k], portal.KeepCDROMVolume) != portal.ConfigValue(k, v, portal.KeepCDROMVolume) {
					t.Errorf("%s = %q, want %q", k, got.Drives[k], v)
				}
			}
		})
	}
	refused := errors.New("refused")
	if err := portal.CDROMsOf(proxmox.VMConfig{"ide2": isoA}).PutBack(nil, func() (proxmox.VMConfig, error) { return proxmox.VMConfig{}, nil },
		func(map[string]string) error { return refused }); !errors.Is(err, refused) {
		t.Errorf("a refused write = %v", err)
	}
}

// Only what is still the old configuration's is written over: anything else is an edit made since.
func TestCDROMsPutBackLeavesAnEditAlone(t *testing.T) {
	t.Parallel()
	const isoA, isoB, isoC = "store01:iso/a.iso,media=cdrom", "store01:iso/b.iso,media=cdrom", "store01:iso/c.iso,media=cdrom"
	want := portal.CDROMsOf(proxmox.VMConfig{"scsi0": "store01:vm-100-disk-0", "net0": "virtio", "boot": "order=scsi0;net0", "ide2": isoB})
	over := portal.CDROMsOf(proxmox.VMConfig{"scsi0": "store01:vm-100-disk-0", "net0": "virtio", "boot": "order=scsi0;ide3;net0", "ide2": isoA, "ide3": isoA})
	for name, tc := range map[string]struct {
		now    proxmox.VMConfig
		edited bool
	}{
		"as the old configuration left it":    {proxmox.VMConfig{"boot": "order=scsi0;ide3;net0", "ide2": isoA, "ide3": isoA}, false},
		"half put back: ejected, not removed": {proxmox.VMConfig{"boot": "order=scsi0;ide3;net0", "ide2": isoB, "ide3": "none,media=cdrom"}, false},
		"put back":                            {proxmox.VMConfig{"boot": "order=scsi0;net0", "ide2": isoB}, false},
		"another disc":                        {proxmox.VMConfig{"boot": "order=scsi0;ide3;net0", "ide2": isoC, "ide3": isoA}, true},
		"a disc in the drive that goes":       {proxmox.VMConfig{"boot": "order=scsi0;ide3;net0", "ide2": isoB, "ide3": isoC}, true},
		"an empty drive added":                {proxmox.VMConfig{"boot": "order=scsi0;net0", "ide2": isoB, "sata0": "none,media=cdrom"}, true},
		"a third drive":                       {proxmox.VMConfig{"boot": "order=scsi0;net0", "ide2": isoB, "sata0": isoC}, true},
		"the order of the other devices":      {proxmox.VMConfig{"boot": "order=net0;scsi0", "ide2": isoB}, true},
	} {
		cfg := proxmox.VMConfig{"scsi0": "store01:vm-100-disk-0", "net0": "virtio"}
		maps.Copy(cfg, tc.now)
		wrote := false
		err := want.PutBack(&over, func() (proxmox.VMConfig, error) { return cfg, nil }, func(map[string]string) error { wrote = true; return nil })
		if errors.Is(err, portal.ErrEditedMeanwhile) != tc.edited || tc.edited && wrote {
			t.Errorf("%s: %v, wrote %v", name, err, wrote)
		}
	}
}
