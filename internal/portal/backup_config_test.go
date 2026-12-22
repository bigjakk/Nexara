package portal_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

const testUID = "aaaaaaaaaaaaaaaaaaaa"

// backupText models a VM backup's configuration (plan §17), placeholders only: two scsi disks,
// cloud-init on ide0, a CD-ROM, one NIC, a plain-text cipassword, a snapshot section after.
const backupText = "#linux01 web\n#second line\n" +
	"boot: order=scsi0;ide2;net0\ncipassword: plainsecret\nciuser: alice\ncores: 2\n" +
	"ide0: store01:vm-100-cloudinit,media=cdrom,size=4M\nide2: store01:iso/example.iso,media=cdrom,size=366M\n" +
	"ipconfig0: ip=192.0.2.10/24,gw=192.0.2.1\nmemory: 1048576\nmeta: creation-qemu=9.0.0,ctime=1700000000,uid=" + testUID + "\n" +
	"name: linux01\nnet0: virtio=02:00:00:00:00:01,bridge=vmbr0,firewall=1\n" +
	"scsi0: store01:vm-100-disk-0,iothread=1,size=32G\nscsi1: store02:vm-100-disk-1,size=64G\nscsihw: virtio-scsi-single\n" +
	"vmgenid: 11111111-2222-3333-4444-555555555555\n" +
	"#qmdump#map:scsi0:drive-scsi0:store01:raw:\n#qmdump#map:scsi1:drive-scsi1:store02:raw:\n" +
	"\n[snap1]\nmemory: 1\nmeta: uid=bbbbbbbbbbbbbbbbbbbb\ncores: 9\n"

func TestParseBackupConfig(t *testing.T) {
	t.Parallel()
	cfg, err := portal.ParseBackupConfig(strings.ReplaceAll(backupText, "\n", "\r\n") + "garbage line\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Description != "linux01 web\nsecond line" || cfg.UID != testUID || cfg.Template {
		t.Errorf("description %q uid %q template %v", cfg.Description, cfg.UID, cfg.Template)
	}
	if cfg.Settings["cores"] != "2" || cfg.Settings["scsi1"] != "store02:vm-100-disk-1,size=64G" {
		t.Errorf("settings: %v", cfg.Settings)
	}
	if _, in := cfg.Settings["cores9"]; in || cfg.Settings["memory"] != "1048576" { // the [snap1] section is not read
		t.Errorf("the snapshot section leaked: %v", cfg.Settings)
	}
	if got := cfg.DiskMap["scsi1"]; got != (portal.DiskMapEntry{Devname: "drive-scsi1", Storage: "store02", Format: "raw"}) || len(cfg.DiskMap) != 2 {
		t.Errorf("disk map: %v", cfg.DiskMap)
	}
	for _, f := range []string{"%v", "%+v", "%#v", "%s"} {
		if s := fmt.Sprintf(f, cfg); strings.Contains(s, "plainsecret") {
			t.Errorf("%s prints the config: %s", f, s)
		}
	}
	if cfg.Settings["cipassword"] != portal.MaskedCipassword {
		t.Errorf("cipassword leaves the parser as %v", cfg.Settings["cipassword"])
	}
	same, _ := portal.ParseBackupConfig(backupText)
	other, _ := portal.ParseBackupConfig(strings.Replace(backupText, "plainsecret", "another", 1))
	if other.RawSHA256 != same.RawSHA256 || same.RawSHA256 == "" {
		t.Error("the raw hash depends on the password")
	}
	if c, _ := portal.ParseBackupConfig("memory: 1\nide0: store01:cloudinit,media=cdrom\n"); portal.FactsFromConfig(c, "qemu").Disks["ide0"].CDROM {
		t.Error("an unprefixed cloudinit volume is read as a CD-ROM")
	}
	if _, err := portal.ParseBackupConfig("#only a description\n[snap]\nmemory: 1\n"); err == nil || strings.Contains(err.Error(), "description") {
		t.Errorf("no settings: err = %v", err)
	}
	if c, _ := portal.ParseBackupConfig("template: 1\nmemory: 1\n"); !c.Template {
		t.Error("template flag not read")
	}
}

func TestFactsFromConfig(t *testing.T) {
	t.Parallel()
	cfg, err := portal.ParseBackupConfig(backupText)
	if err != nil {
		t.Fatal(err)
	}
	f := portal.FactsFromConfig(cfg, portal.GuestQemu)
	if f.Version != portal.FactsVersion || f.UID != testUID || f.GuestType != "qemu" || !f.CipasswordPresent || f.ConfigSHA256 == "" {
		t.Errorf("facts: %+v", f)
	}
	if _, in := f.Settings["cipassword"]; in || f.Settings["name"] == "" || len(f.Settings) != 8 { // boot ciuser cores ipconfig0 memory name net0 scsihw
		t.Errorf("settings: %v", f.Settings)
	}
	d := f.Disks
	if d["scsi0"].Size != 32<<30 || !d["scsi0"].Mapped || d["scsi0"].MapStorage != "store01" || d["scsi0"].Storage != "store01" || !d["scsi0"].Backup {
		t.Errorf("scsi0: %+v", d["scsi0"])
	}
	if !d["ide0"].CloudInit || d["ide0"].CDROM || d["ide0"].Storage != "store01" || d["ide0"].Size != 4<<20 {
		t.Errorf("ide0: %+v", d["ide0"])
	}
	if !d["ide2"].CDROM || d["ide2"].Volume != "store01:iso/example.iso" {
		t.Errorf("ide2: %+v", d["ide2"])
	}
	// The live read has the same numbers as JSON floats, a masked cipassword and no map: it hashes alike.
	live := portal.FactsFromLive(liveConfig(t), portal.GuestQemu)
	if live.UID != testUID || !live.CipasswordPresent {
		t.Errorf("live: uid %q cipassword %v", live.UID, live.CipasswordPresent)
	}
	for k, h := range f.Settings {
		if live.Settings[k] != h {
			t.Errorf("setting %s hashes differently live", k)
		}
	}
	if live.Disks["scsi0"].OptionsSHA != d["scsi0"].OptionsSHA || live.Disks["ide2"].OptionsSHA != d["ide2"].OptionsSHA {
		t.Error("drive options hash differently live")
	}
	// Stored rows are compared with new reads: a VM's facts change only with FactsVersion.
	raw, _ := json.Marshal(f)
	liveRaw, _ := json.Marshal(live)
	const want = "6bdee5c21a2be14d87acbe4dcc6d3a153400053bc27de6809cfb75feefbb02ca"
	if h := sha256.Sum256(append(raw, liveRaw...)); hex.EncodeToString(h[:]) != want {
		t.Errorf("a VM's facts changed without a new FactsVersion: %x\n%s", h, raw)
	}
}

// ctText models a container backup's configuration, placeholders only: a mount point in the backup, both
// volumes on one storage.
const ctText = "#linux02 web\nfeatures: nesting=1\nhostname: linux02\nmemory: 1024\nmeta: ctime=1700000000,uid=" + testUID + "\n" +
	"mp0: store01:subvol-101-disk-1,mp=/data,backup=1,size=16G\nnet0: name=eth0,bridge=vmbr0,hwaddr=02:00:00:00:00:02,type=veth\n" +
	"rootfs: store01:subvol-101-disk-0,size=8G\nunprivileged: 1\n"

func ctFacts(t *testing.T, text string) portal.BackupFacts {
	t.Helper()
	cfg, err := portal.ParseBackupConfig(text)
	if err != nil {
		t.Fatal(err)
	}
	return portal.FactsFromConfig(cfg, portal.GuestLXC)
}

// ctConfig is the container's config as the API answers it for ctText's machine.
func ctConfig(t *testing.T) proxmox.VMConfig {
	t.Helper()
	cfg, err := portal.ParseBackupConfig(ctText)
	if err != nil {
		t.Fatal(err)
	}
	live := cfg.Settings
	live["memory"], live["unprivileged"], live["digest"] = float64(1024), float64(1), "abc"
	return live
}

func TestContainerFacts(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		line string // of the backup's configuration
		want portal.DiskFact
	}{
		{"rootfs: store01:subvol-101-disk-0,size=8G", portal.DiskFact{Size: 8 << 30, Backup: true, Storage: "store01"}},
		{"rootfs: size=8G,volume=store01:subvol-101-disk-0", portal.DiskFact{Size: 8 << 30, Backup: true, Storage: "store01"}},
		{"mp0: store02:101/vm-101-disk-1.raw,mp=/data,backup=yes,size=512M", portal.DiskFact{Size: 512 << 20, Backup: true, Storage: "store02"}},
		{"mp0: store02:subvol-101-disk-1,mp=/data,size=16G", portal.DiskFact{Size: 16 << 30, Storage: "store02"}},
		{"mp0: store02:subvol-101-disk-1,mp=/data,backup=0,size=16G", portal.DiskFact{Size: 16 << 30, Storage: "store02"}},
		{"mp0: /export/data,mp=/data", portal.DiskFact{Path: true}},
		{"mp0: mp=/data,volume=/dev/sdb1", portal.DiskFact{Path: true}},
	} {
		key, value, _ := strings.Cut(tt.line, ": ")
		got, live := ctFacts(t, tt.line+"\n").Disks[key], portal.FactsFromLive(proxmox.VMConfig{key: value}, portal.GuestLXC).Disks[key]
		if got != live {
			t.Errorf("%s: the backup's fact %+v, the live one %+v", tt.line, got, live)
		}
		if got.OptionsSHA = ""; got != tt.want {
			t.Errorf("%s = %+v, want %+v", tt.line, got, tt.want)
		}
	}

	// Raw lines and the environment: that there are any, and nothing of what they hold, not in a hash either.
	plain := ctFacts(t, ctText)
	secret := ctFacts(t, ctText+"lxc.environment.runtime: TOKEN=raw-secret\nlxc.init.uid = 0\n")
	other := ctFacts(t, ctText+"lxc.environment.runtime: TOKEN=another\nlxc.init.uid = 7\n")
	if plain.RawLXC || plain.ConfigSHA256 == "" || !secret.RawLXC || secret.ConfigSHA256 != "" || len(secret.Settings) != 0 {
		t.Errorf("without raw lines %+v, with some %+v", plain, secret)
	}
	a, _ := json.Marshal(secret)
	b, _ := json.Marshal(other)
	if string(a) != string(b) {
		t.Errorf("the facts depend on what a raw line holds:\n%s\n%s", a, b)
	}
	for _, live := range []struct {
		key  string
		v    any
		want bool
	}{
		{"lxc", []any{[]any{"lxc.init.uid", "0"}}, true},
		{"env", "TOKEN=raw-secret", true},
		{"lxc", []any{}, false},
		{"env", "", false},
	} {
		cfg := ctConfig(t)
		cfg[live.key] = live.v
		f := portal.FactsFromLive(cfg, portal.GuestLXC)
		if _, in := f.Settings[live.key]; in || f.RawLXC != live.want {
			t.Errorf("live %s=%v: raw_lxc %v, a setting %v", live.key, live.v, f.RawLXC, in)
		}
	}
}

// liveConfig is the guest's config as the API answers it for backupText's machine.
func liveConfig(t *testing.T) proxmox.VMConfig {
	t.Helper()
	cfg, err := portal.ParseBackupConfig(backupText)
	if err != nil {
		t.Fatal(err)
	}
	live := proxmox.VMConfig{}
	for k, v := range cfg.Settings {
		live[k] = v
	}
	live["cores"], live["memory"] = float64(2), float64(1048576)
	live["cipassword"], live["digest"], live["description"] = "**********", "abc", "something else"
	return live
}

func TestConfigValueKeepsCDROMVolumeOnRequest(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		key, val string
		opts     []portal.CompareOption
		want     string
	}{
		{"ide2", "store01:iso/a.iso,media=cdrom,size=366M", nil, "media=cdrom"},
		{"ide2", "store01:iso/a.iso,media=cdrom,size=366M", []portal.CompareOption{portal.KeepCDROMVolume}, "media=cdrom,store01:iso/a.iso"},
		{"ide2", "none,media=cdrom", []portal.CompareOption{portal.KeepCDROMVolume}, "media=cdrom,none"},
		{"scsi0", "store01:vm-1-disk-0,size=8G,ssd=1", []portal.CompareOption{portal.KeepCDROMVolume}, "ssd=1"},
	} {
		if got := portal.ConfigValue(tc.key, tc.val, tc.opts...); got != tc.want {
			t.Errorf("%s %q %v = %q, want %q", tc.key, tc.val, tc.opts, got, tc.want)
		}
	}
	if got := portal.ConfigValue("memory", float64(1048576)); got != "1048576" {
		t.Errorf("a JSON number = %q", got)
	}
}
