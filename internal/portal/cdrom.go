package portal

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// A customer's restore or rollback does not compare the VM's CD-ROM drives: a disc the provider
// swapped, or a drive they added or removed, is no reason to refuse one. Both bring the old
// configuration back whole, so the drives are put back as they are now once it has ended (CDROMs).
// Proxmox takes no drive with a restore, so they cannot be sent along with it.

// emptyCDROM is a CD-ROM drive without a disc.
const emptyCDROM = "none,media=cdrom"

// isCDROM reports a CD-ROM drive, with a disc or empty. A cloud-init drive is none, nor is the host's
// own drive passed through, which only root may write back: both are compared like a disk.
func isCDROM(key, value string) bool {
	return isDriveKey(key) && driveFact(key, value).CDROM
}

// bootOrder is a boot setting whose order keeps only the devices keep holds for, "" when none is left.
func bootOrder(boot string, keep func(device string) bool) string {
	order, ok := strings.CutPrefix(boot, "order=")
	if !ok {
		return boot
	}
	kept := slices.DeleteFunc(strings.Split(order, ";"), func(d string) bool { return !keep(d) })
	if len(kept) == 0 {
		return ""
	}
	return "order=" + strings.Join(kept, ";")
}

// withoutCDROMs is a configuration without its CD-ROM drives, in the boot order either.
func withoutCDROMs(cfg proxmox.VMConfig) proxmox.VMConfig {
	cd := CDROMsOf(cfg)
	out := maps.Clone(cfg)
	for k := range cd.Drives {
		delete(out, k)
	}
	if boot := bootOrder(cd.Boot, func(d string) bool { return out[d] != nil }); boot != "" {
		out["boot"] = boot
	} else {
		delete(out, "boot")
	}
	return out
}

// WithoutCDROMs is the facts without the CD-ROM drives. Their boot order never counts them (factsOf).
func (f BackupFacts) WithoutCDROMs() BackupFacts {
	f.Disks = maps.Clone(f.Disks)
	maps.DeleteFunc(f.Disks, func(_ string, d DiskFact) bool { return d.CDROM })
	return f
}

// CDROMs are a VM's CD-ROM drives, as its configuration writes them, and its boot order.
type CDROMs struct {
	Drives map[string]string `json:"drives"`
	Boot   string            `json:"boot"`
}

// CDROMsOf reads them from a configuration. The boot order is without the devices the configuration
// does not hold: Proxmox leaves a drive there that was unplugged from a running VM, and refuses to
// have one written.
func CDROMsOf(cfg proxmox.VMConfig) CDROMs {
	out := CDROMs{Drives: map[string]string{}}
	for k, v := range cfg {
		if s := valueString(v); isCDROM(k, s) {
			out.Drives[k] = s
		}
	}
	if v, ok := cfg["boot"]; ok {
		out.Boot = bootOrder(valueString(v), func(d string) bool { return cfg[d] != nil })
	}
	return out
}

// discChanges give the VM cfg describes c's drives, and take the disc out of any other. A key that
// holds a disk now is left alone.
func (c CDROMs) discChanges(cfg proxmox.VMConfig) map[string]string {
	now, fields := CDROMsOf(cfg).Drives, map[string]string{}
	for k, have := range now {
		if _, ok := c.Drives[k]; !ok && !strings.HasPrefix(have, "none,") {
			fields[k] = emptyCDROM
		}
	}
	for k, want := range c.Drives {
		have, isCD := now[k]
		if cfg[k] != nil && !isCD {
			continue
		}
		if !isCD || ConfigValue(k, have, KeepCDROMVolume) != ConfigValue(k, want, KeepCDROMVolume) {
			fields[k] = want
		}
	}
	return fields
}

// driveRemovals take away the CD-ROM drives c does not have.
func (c CDROMs) driveRemovals(cfg proxmox.VMConfig) map[string]string {
	gone := CDROMsOf(cfg).Drives
	maps.DeleteFunc(gone, func(k, _ string) bool { _, ok := c.Drives[k]; return ok })
	if len(gone) == 0 {
		return nil
	}
	return map[string]string{"delete": strings.Join(slices.Sorted(maps.Keys(gone)), ",")}
}

// bootChange gives the VM c's boot order.
func (c CDROMs) bootChange(cfg proxmox.VMConfig) map[string]string {
	switch now := CDROMsOf(cfg).Boot; {
	case now == c.Boot:
		return nil
	case c.Boot == "":
		return map[string]string{"delete": "boot"}
	}
	return map[string]string{"boot": c.Boot}
}

// ErrEditedMeanwhile is a put-back that found a value which is neither the old configuration's nor the
// one to put back: somebody's edit since, which stays.
var ErrEditedMeanwhile = errors.New("the configuration was edited meanwhile")

// editedSince reports a drive, or an order of the other devices, that the VM cfg describes has from
// neither c nor over. One of over's that is empty and that c has not is PutBack's own first step.
func (c CDROMs) editedSince(over CDROMs, cfg proxmox.VMConfig) bool {
	now := CDROMsOf(cfg)
	is := func(k string, in CDROMs) bool {
		have, has := now.Drives[k]
		want, wanted := in.Drives[k]
		return has == wanted && ConfigValue(k, have, KeepCDROMVolume) == ConfigValue(k, want, KeepCDROMVolume)
	}
	for _, drives := range []map[string]string{now.Drives, c.Drives, over.Drives} {
		for k := range drives {
			_, wanted := c.Drives[k]
			_, brought := over.Drives[k]
			ejected := brought && !wanted && strings.HasPrefix(now.Drives[k], "none,")
			if !is(k, c) && !is(k, over) && !ejected {
				return true
			}
		}
	}
	others := func(boot string) string {
		return bootOrder(boot, func(d string) bool { return now.Drives[d] == "" && c.Drives[d] == "" && over.Drives[d] == "" })
	}
	return others(now.Boot) != others(c.Boot)
}

// PutBack gives the VM c's drives and boot order. over, when given, is what the old configuration
// brought: a value that is neither is ErrEditedMeanwhile, so a later try writes over nobody. Three writes at most: a running VM loses a disc at
// once but an IDE or SATA drive only when it stops, and Proxmox changes the boot order itself when a
// drive comes or goes. read is the configuration with pending changes in it. Each write carries the
// digest of the read it was compared with, so one made meanwhile is never overwritten.
func (c CDROMs) PutBack(over *CDROMs, read func() (proxmox.VMConfig, error), write func(fields map[string]string) error) error {
	for _, changes := range []func(proxmox.VMConfig) map[string]string{c.discChanges, c.driveRemovals, c.bootChange} {
		cfg, err := read()
		if err != nil {
			return fmt.Errorf("read the CD-ROM drives: %w", err)
		}
		if over != nil && c.editedSince(*over, cfg) {
			return ErrEditedMeanwhile
		}
		fields := changes(cfg)
		if len(fields) == 0 {
			continue
		}
		if d, ok := cfg["digest"].(string); ok && d != "" {
			fields["digest"] = d
		}
		if err := write(fields); err != nil {
			return fmt.Errorf("put back the CD-ROM drives: %w", err)
		}
	}
	return nil
}
