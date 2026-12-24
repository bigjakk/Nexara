package portal

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// FactsVersion is the layout of BackupFacts in backup_facts.facts. A row of another version is
// read again, never interpreted.
const FactsVersion = 2

// Guest types as the portal's eligibility and checks know them.
const (
	GuestQemu = "qemu"
	GuestLXC  = "lxc"
)

func knownGuest(t string) bool { return t == GuestQemu || t == GuestLXC }

// PBSBackupType is the type Proxmox Backup Server files a guest's backups under.
func PBSBackupType(guestType string) string {
	if guestType == GuestLXC {
		return "ct"
	}
	return "vm"
}

// BackupFacts is what the restore checks and the listing need of a backup's configuration, or of a
// live one, with nothing of it left readable: values are hashes, and the raw text never arrives.
type BackupFacts struct {
	Version   int    `json:"v"`
	UID       string `json:"uid"`
	GuestType string `json:"guest_type"`
	Template  bool   `json:"template"`
	// Settings is key → SHA-256 of the normalized value, for every key that is not a drive, not
	// ignored and not cipassword.
	Settings map[string]string   `json:"settings"`
	Disks    map[string]DiskFact `json:"disks"` // by drive key: scsi0, ide2, efidisk0, rootfs, mp0, …
	// CipasswordPresent is all that is kept of cipassword: a live read masks it, so only presence
	// compares.
	CipasswordPresent bool `json:"cipassword_present"`
	// RawLXC is all that is kept of a container's raw lxc.* lines and environment, which a restore as
	// an API token drops: they can hold secrets, so neither a value nor a hash of one is here. A backup
	// with some is never restored here, so its Settings and ConfigSHA256 are left out as well.
	RawLXC bool `json:"raw_lxc,omitempty"`
	// ConfigSHA256 is the hash of the backup's whole text, cipassword masked; empty for a live read.
	ConfigSHA256 string `json:"config_sha256,omitempty"`
}

// DiskFact is one drive line: a VM's drive, or a container's rootfs or mount point.
type DiskFact struct {
	Size       int64  `json:"size"`                  // bytes, from size=; 0 when absent
	Mapped     bool   `json:"mapped"`                // a #qmdump#map line names it (backups only)
	MapStorage string `json:"map_storage,omitempty"` // the storage that line names; empty means "local"
	Backup     bool   `json:"backup"`                // false for backup=0; a container's mount point is in only with backup=1
	CDROM      bool   `json:"cdrom"`                 // media=cdrom, neither cloud-init nor the host's own drive
	Volume     string `json:"volume,omitempty"`      // a CD-ROM's volume ("none" for an empty drive)
	CloudInit  bool   `json:"cloudinit"`
	Storage    string `json:"storage,omitempty"` // the storage of the volume: a cloud-init drive's, a disk's current
	Path       bool   `json:"path"`              // an absolute path: a passthrough disk, a bind or device mount; or "cdrom", the host's own drive
	OptionsSHA string `json:"options_sha256"`    // the options, volume and size= left out (a CD-ROM's volume kept)
}

var (
	cloudInitFileRE = regexp.MustCompile(`[:/](?:vm-\d+-)?cloudinit(?:\.[a-z0-9]+)?$`)
	sizeRE          = regexp.MustCompile(`^(\d+(?:\.\d+)?)([KMGT]?)$`)
)

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// pveBool reads a Proxmox boolean as the config file spells it.
func pveBool(s string) bool {
	switch strings.ToLower(s) {
	case "1", "yes", "on", "true":
		return true
	}
	return false
}

// parseSize reads a size= value ("32G", "528K", "4194304") as bytes, 0 when it is not one.
func parseSize(s string) int64 {
	m := sizeRE.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	mult := map[string]float64{"": 1, "K": 1 << 10, "M": 1 << 20, "G": 1 << 30, "T": 1 << 40}[m[2]]
	return int64(n * mult)
}

// isDriveKey is a key whose value is a drive: unused volumes are not drives.
func isDriveKey(k string) bool { return DiskKeyRE.MatchString(k) && !UnusedKeyRE.MatchString(k) }

// isRawLXCKey is a key a container's raw lines or environment are read under.
func isRawLXCKey(k string) bool { return k == "lxc" || k == "env" || strings.HasPrefix(k, "lxc.") }

// ContainerVolume splits a rootfs or mount point value as PVE parses it: the volume is the part
// without "=", or the value of volume=, wherever it stands; the rest are the options.
func ContainerVolume(value string) (volume string, options []string) {
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		switch k, v, hasValue := strings.Cut(part, "="); {
		case part == "":
		case !hasValue:
			volume = part
		case k == "volume":
			volume = v
		default:
			options = append(options, part)
		}
	}
	return volume, options
}

// volumeOwnerREs find the VMID a volume is named for: the folder of a file-based storage
// ("101/vm-101-disk-0.raw"), else the number in the name. A linked clone's name comes after its base's
// ("basevol-900-disk-0/subvol-101-disk-0").
var volumeOwnerREs = []*regexp.Regexp{
	regexp.MustCompile(`(?:^|/)(\d+)/[^/]+$`),
	regexp.MustCompile(`(?:^|/)(?:vm|base|subvol|basevol)-(\d+)-[^/]+$`),
}

// volumeOwner is the VMID of the guest a volume belongs to, "" when its name does not tell.
func volumeOwner(volume string) string {
	_, name, _ := strings.Cut(volume, ":")
	for _, re := range volumeOwnerREs {
		if m := re.FindStringSubmatch(name); m != nil {
			return m[1]
		}
	}
	return ""
}

// containerDriveFact reads a container's rootfs or mount point. A backup always holds the rootfs, a
// mount point only with backup=1 (pve-container's mountpoint_backup_enabled).
func containerDriveFact(key, val string) DiskFact {
	volume, options := ContainerVolume(val)
	d := DiskFact{Path: strings.HasPrefix(volume, "/"), Backup: key == "rootfs"}
	kept := make([]string, 0, len(options)+1)
	for _, o := range options {
		switch k, v, _ := strings.Cut(o, "="); k {
		case "size":
			d.Size = parseSize(v)
			continue
		case "backup":
			d.Backup = d.Backup || pveBool(v)
		}
		kept = append(kept, o)
	}
	if d.Path {
		kept = append(kept, volume)
	} else if s, _, ok := strings.Cut(volume, ":"); ok {
		d.Storage = s
	}
	slices.Sort(kept)
	d.OptionsSHA = sha(strings.Join(kept, ","))
	return d
}

func driveFact(key, val string) DiskFact {
	parts := strings.Split(val, ",")
	file, opts := parts[0], map[string]string{}
	for _, o := range parts[1:] {
		k, v, _ := strings.Cut(o, "=")
		opts[k] = v
	}
	bv, hasBackup := opts["backup"]
	d := DiskFact{
		Size:       parseSize(opts["size"]),
		Backup:     !hasBackup || pveBool(bv),
		CloudInit:  cloudInitFileRE.MatchString(file),
		Path:       strings.HasPrefix(file, "/") || file == "cdrom",
		OptionsSHA: sha(ConfigValue(key, val, KeepCDROMVolume)),
	}
	d.CDROM = opts["media"] == "cdrom" && !d.CloudInit && !d.Path
	if d.CDROM {
		d.Volume = file
	}
	if !d.Path {
		if s, _, ok := strings.Cut(file, ":"); ok {
			d.Storage = s
		}
	}
	return d
}

// factsOf builds the facts of a configuration whose values are already text.
func factsOf(settings map[string]string, guestType string) BackupFacts {
	f := BackupFacts{
		Version: FactsVersion, GuestType: guestType, Template: pveBool(settings["template"]),
		Settings: map[string]string{}, Disks: map[string]DiskFact{},
	}
	for k, v := range settings {
		if k == "boot" { // CD-ROM drives, and devices that are gone, do not count
			if v = bootOrder(v, func(d string) bool { return settings[d] != "" && !isCDROM(d, settings[d]) }); v == "" {
				continue
			}
		}
		switch {
		case k == "cipassword":
			f.CipasswordPresent = v != ""
		case isDriveKey(k) && guestType == GuestLXC:
			f.Disks[k] = containerDriveFact(k, v)
		case isDriveKey(k):
			f.Disks[k] = driveFact(k, v)
		case UnusedKeyRE.MatchString(k):
		default:
			if _, skip := ConfigIgnored[k]; !skip {
				f.Settings[k] = sha(ConfigValue(k, v))
			}
		}
	}
	return f
}

// FactsFromConfig is the facts of a parsed backup configuration: the uid it carries, the drives
// with the storages its map names, and the hashes of the rest. guestType is the inventory's.
func FactsFromConfig(c BackupConfig, guestType string) BackupFacts {
	settings := make(map[string]string, len(c.Settings))
	for k, v := range c.Settings {
		settings[k] = valueString(v)
	}
	f := factsOf(settings, guestType)
	f.UID, f.Template, f.ConfigSHA256, f.RawLXC = c.UID, c.Template, c.RawSHA256, c.RawLXC
	if c.RawLXC {
		f.Settings, f.ConfigSHA256 = map[string]string{}, ""
	}
	for key, m := range c.DiskMap {
		if d, ok := f.Disks[key]; ok {
			d.Mapped, d.MapStorage = true, m.Storage
			f.Disks[key] = d
		}
	}
	return f
}

// FactsFromLive is the same facts of a live configuration read, normalized the same way. The live
// read masks cipassword as "**********", which counts as present. Drives have no map. A container's
// raw lines come as a list under "lxc", its environment as "env".
func FactsFromLive(cfg proxmox.VMConfig, guestType string) BackupFacts {
	settings := make(map[string]string, len(cfg))
	raw := false
	for k, v := range cfg {
		if isRawLXCKey(k) {
			lines, isList := v.([]any)
			raw = raw || (v != nil && v != "" && (!isList || len(lines) > 0))
			continue
		}
		settings[k] = valueString(v)
	}
	f := factsOf(settings, guestType)
	f.UID, f.RawLXC = proxmox.GuestUID(settings["meta"]), raw
	return f
}
