package portal

import (
	"errors"
	"log/slog"
	"regexp"
	"strings"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// DiskMapEntry is one "#qmdump#map:<virtdev>:<devname>:<storeid>:<format>:" line of a VM backup:
// the storage a restore allocates the drive's new volume on. An empty Storage makes Proxmox
// allocate on "local".
type DiskMapEntry struct {
	Devname string
	Storage string
	Format  string
}

// BackupConfig is the main section of a backup's configuration as extractconfig answers it.
// The parser masks every cipassword value (which can be plain text in a backup) and a container's
// raw lines, so none leaves it; a BackupConfig is still parsed, turned into BackupFacts and
// dropped, never stored or logged (it prints as redacted).
type BackupConfig struct {
	Settings    proxmox.VMConfig // key → string value
	Description string           // the leading "#" lines, as written
	DiskMap     map[string]DiskMapEntry
	UID         string
	Template    bool
	RawLXC      bool // a container's raw lxc.* lines, its environment among them
	// RawSHA256 is the SHA-256 of the whole text with every cipassword value and raw line masked.
	RawSHA256 string
}

// String, GoString and LogValue keep a BackupConfig, whatever formats it, out of logs and errors.
func (BackupConfig) String() string   { return "portal.BackupConfig{redacted}" }
func (BackupConfig) GoString() string { return "portal.BackupConfig{redacted}" }

// LogValue implements slog.LogValuer.
func (BackupConfig) LogValue() slog.Value { return slog.StringValue("redacted") }

var (
	backupMapLineRE = regexp.MustCompile(`^#qmdump#map:(\S+):(\S+):(\S*):(\S*):$`)
	backupKeyLineRE = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_.-]*):\s*(.*?)\s*$`)
	cipasswordRE    = regexp.MustCompile(`(?m)^(cipassword:[ \t]*)[^\r\n]*\S`)
	// rawLXCLineRE is a raw line of a container's configuration: pve-container reads "lxc.x: v" and
	// "lxc.x = v", and writes the environment as lxc.environment.runtime lines. Any of them can hold a
	// secret, so the whole line goes. No line of a VM's configuration looks like one.
	rawLXCLineRE = regexp.MustCompile(`(?m)^[ \t]*(?:lxc\.|env[ \t]*[:=])[^\r\n]*`)
)

// rawLXCMask stands in for every raw line, so neither the settings nor RawSHA256 depend on one.
const rawLXCMask = "lxc.*"

// MaskedCipassword is how a live read shows cipassword; the parser masks the backup's the same way.
const MaskedCipassword = "**********"

// ErrNoBackupSettings is ParseBackupConfig's only error: the text held no "key: value" line.
var ErrNoBackupSettings = errors.New("backup configuration holds no settings")

// ParseBackupConfig reads the main section of a backup's configuration: it stops at the first
// line starting with "[" (a snapshot section). Leading "#" lines are the description, the
// "#qmdump#map" lines a VM's disk map, "key: value" lines the settings, a container's raw lines
// only noted. Unknown keys, blank and garbage lines, and CRLF are tolerated. Its error never quotes
// the text.
func ParseBackupConfig(raw string) (BackupConfig, error) {
	raw = cipasswordRE.ReplaceAllString(raw, "${1}"+MaskedCipassword)
	raw = rawLXCLineRE.ReplaceAllString(raw, rawLXCMask)
	cfg := BackupConfig{Settings: proxmox.VMConfig{}, DiskMap: map[string]DiskMapEntry{}}
	var descr []string
	leading := true
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "[") {
			break
		}
		if strings.HasPrefix(line, "#") {
			if m := backupMapLineRE.FindStringSubmatch(line); m != nil {
				cfg.DiskMap[m[1]] = DiskMapEntry{Devname: m[2], Storage: m[3], Format: m[4]}
			} else if leading && !strings.HasPrefix(line, "#qmdump#") {
				descr = append(descr, line[1:])
			}
			continue
		}
		if line == rawLXCMask {
			cfg.RawLXC, leading = true, false
			continue
		}
		if m := backupKeyLineRE.FindStringSubmatch(line); m != nil {
			cfg.Settings[m[1]] = m[2]
			leading = false
		}
	}
	if len(cfg.Settings) == 0 {
		return BackupConfig{}, ErrNoBackupSettings
	}
	cfg.Description = strings.Join(descr, "\n")
	cfg.RawSHA256 = sha(raw)
	cfg.UID = proxmox.BackupGuestUID(raw)
	cfg.Template = pveBool(valueString(cfg.Settings["template"]))
	return cfg, nil
}
