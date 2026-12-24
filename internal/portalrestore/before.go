package portalrestore

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// Before is what a portal restore row's `before` column holds (plan §5): the guest as the checks
// read it, right before the call. Nothing in it is a plain secret: the settings are hashes, and
// the description, tags, CD-ROM drives and firewall are staff's own data, put back
// after the task.
type Before struct {
	Facts       portal.BackupFacts `json:"facts"` // portal.FactsFromLive of the pre-restore configuration
	Description string             `json:"description"`
	Tags        string             `json:"tags"`
	Digest      string             `json:"digest"` // the configuration's digest, for the last look
	Firewall    *Firewall          `json:"firewall"`
	Volumes     map[string]string  `json:"volumes,omitempty"` // a container's (ContainerVolumes)
	CDROMs      *portal.CDROMs     `json:"cdroms,omitempty"`  // a VM's, to put back; nil in a row from before they were kept
}

// ContainerVolumes are the volumes of a container's root file system and mount points. A restore
// makes every one anew, so finding the same ones after it failed proves it touched none of them.
func ContainerVolumes(cfg proxmox.VMConfig) map[string]string {
	out := map[string]string{}
	for k, v := range cfg {
		if s, ok := v.(string); ok && portal.DiskKeyRE.MatchString(k) {
			out[k], _ = portal.ContainerVolume(s)
		}
	}
	return out
}

// ParseBefore reads a row's before. One without its firewall cannot be put back or compared, so
// it is an error: the engine settles such a row as finalize_failed rather than guess.
func ParseBefore(raw json.RawMessage) (Before, error) {
	var b Before
	if err := json.Unmarshal(raw, &b); err != nil {
		return Before{}, fmt.Errorf("read before: %w", err)
	}
	if b.Firewall == nil {
		return Before{}, errors.New("before holds no firewall")
	}
	return b, nil
}

// SettingsDiff names the settings and drives whose facts differ between the guest now and before,
// sorted. Names only, never values: a name is no secret, a hash is only a hash. CD-ROM drives are left
// out: a restore brings back the backup's, and they are put back afterwards.
func SettingsDiff(now, before portal.BackupFacts) []string {
	otherLayout := now.Version != before.Version
	now, before = now.WithoutCDROMs(), before.WithoutCDROMs()
	var keys []string
	for k, v := range now.Settings {
		if bv, ok := before.Settings[k]; !ok || bv != v {
			keys = append(keys, k)
		}
	}
	for k := range before.Settings {
		if _, ok := now.Settings[k]; !ok {
			keys = append(keys, k)
		}
	}
	for k, v := range now.Disks {
		if bv, ok := before.Disks[k]; !ok || bv != v {
			keys = append(keys, k)
		}
	}
	for k := range before.Disks {
		if _, ok := now.Disks[k]; !ok {
			keys = append(keys, k)
		}
	}
	if now.CipasswordPresent != before.CipasswordPresent {
		keys = append(keys, "cipassword")
	}
	if now.RawLXC != before.RawLXC {
		keys = append(keys, "lxc")
	}
	if otherLayout { // a before from an older Nexara hashed the boot order with the CD-ROM drives in it
		keys = slices.DeleteFunc(keys, func(k string) bool { return k == "boot" })
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}
