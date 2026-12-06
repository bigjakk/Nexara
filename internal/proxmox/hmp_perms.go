package proxmox

import (
	"fmt"
	"strings"
)

// HMPClass is what Proxmox VE asks of a caller before it runs a QEMU monitor
// (HMP) command: the class its qemu-server assigns the command's name.
type HMPClass int

const (
	// HMPUnknown is a name Proxmox does not list. Proxmox VE 9.0.3 and later
	// limit an unlisted command to root@pam ("non-existent or not assigned a
	// required permission yet"); older ones have no classes at all, so on
	// them Nexara's refusal is the only barrier.
	HMPUnknown HMPClass = iota
	// HMPNone is help, ? and info: nothing beyond the monitor route's own
	// Sys.Audit or Sys.Modify.
	HMPNone
	// HMPModify is a command that changes the VM or the monitor's state;
	// Proxmox asks Sys.Modify on "/" for it.
	HMPModify
	// HMPRoot is root@pam only: a command that reads or writes an arbitrary
	// host path or socket, or reaches the host (device_add, migrate, change,
	// drive_mirror, screendump, qom-set ...).
	HMPRoot
)

// hmpCommandPerms is qemu-server's `$hmp_command_perms`, transcribed from
// src/PVE/API2/Qemu/HMPPerms.pm (pve-qemu-server git of 2026-11-25, PVE 9.3):
// 3 none, 68 Sys.Modify, 48 root (119 names). Only the first whitespace-delimited word of
// a command is looked up, as Proxmox does; a name with a "/" (x/4x) is another
// name and so unlisted. Do not add a name Proxmox does not list.
var hmpCommandPerms = map[string]HMPClass{
	"help":                            HMPNone,
	"?":                               HMPNone,
	"info":                            HMPNone,
	"backup":                          HMPRoot,
	"block_stream":                    HMPRoot,
	"change":                          HMPRoot,
	"chardev-add":                     HMPRoot,
	"chardev-change":                  HMPRoot,
	"chardev-remove":                  HMPRoot,
	"client_migrate_info":             HMPRoot,
	"device_add":                      HMPRoot,
	"device_del":                      HMPRoot,
	"drive_add":                       HMPRoot,
	"drive_backup":                    HMPRoot,
	"drive_del":                       HMPRoot,
	"drive_mirror":                    HMPRoot,
	"dump-guest-memory":               HMPRoot,
	"dumpdtb":                         HMPRoot,
	"gdbserver":                       HMPRoot,
	"gpa2hpa":                         HMPRoot,
	"gpa2hva":                         HMPRoot,
	"hostfwd_add":                     HMPRoot,
	"hostfwd_remove":                  HMPRoot,
	"i":                               HMPRoot,
	"logfile":                         HMPRoot,
	"mce":                             HMPRoot,
	"memsave":                         HMPRoot,
	"migrate":                         HMPRoot,
	"migrate_incoming":                HMPRoot,
	"migrate_recover":                 HMPRoot,
	"nbd_server_add":                  HMPRoot,
	"nbd_server_remove":               HMPRoot,
	"nbd_server_start":                HMPRoot,
	"nbd_server_stop":                 HMPRoot,
	"netdev_add":                      HMPRoot,
	"netdev_del":                      HMPRoot,
	"nmi":                             HMPRoot,
	"o":                               HMPRoot,
	"object_add":                      HMPRoot,
	"object_del":                      HMPRoot,
	"pcie_aer_inject_error":           HMPRoot,
	"pmemsave":                        HMPRoot,
	"qom-set":                         HMPRoot,
	"savevm-end":                      HMPRoot,
	"savevm-start":                    HMPRoot,
	"screendump":                      HMPRoot,
	"snapshot_blkdev":                 HMPRoot,
	"watchdog_action":                 HMPRoot,
	"wavcapture":                      HMPRoot,
	"xen-event-inject":                HMPRoot,
	"xen-event-list":                  HMPRoot,
	"announce_self":                   HMPModify,
	"backup_cancel":                   HMPModify,
	"balloon":                         HMPModify,
	"block_job_cancel":                HMPModify,
	"block_job_complete":              HMPModify,
	"block_job_pause":                 HMPModify,
	"block_job_resume":                HMPModify,
	"block_job_set_speed":             HMPModify,
	"block_resize":                    HMPModify,
	"block_set_io_throttle":           HMPModify,
	"boot_set":                        HMPModify,
	"calc_dirty_rate":                 HMPModify,
	"cancel_vcpu_dirty_limit":         HMPModify,
	"chardev-send-break":              HMPModify,
	"closefd":                         HMPModify,
	"commit":                          HMPModify,
	"cont":                            HMPModify,
	"c":                               HMPModify,
	"cpu":                             HMPModify,
	"delvm":                           HMPModify,
	"eject":                           HMPModify,
	"exit_preconfig":                  HMPModify,
	"expire_password":                 HMPModify,
	"getfd":                           HMPModify,
	"gva2gpa":                         HMPModify,
	"loadvm":                          HMPModify,
	"log":                             HMPModify,
	"migrate_cancel":                  HMPModify,
	"migrate_continue":                HMPModify,
	"migrate_pause":                   HMPModify,
	"migrate_set_capability":          HMPModify,
	"migrate_set_parameter":           HMPModify,
	"migrate_start_postcopy":          HMPModify,
	"mouse_button":                    HMPModify,
	"mouse_move":                      HMPModify,
	"mouse_set":                       HMPModify,
	"one-insn-per-tb":                 HMPModify,
	"print":                           HMPModify,
	"p":                               HMPModify,
	"qemu-io":                         HMPModify,
	"qom-get":                         HMPModify,
	"qom-list":                        HMPModify,
	"quit":                            HMPModify,
	"q":                               HMPModify,
	"replay_break":                    HMPModify,
	"replay_delete_break":             HMPModify,
	"replay_seek":                     HMPModify,
	"ringbuf_read":                    HMPModify,
	"ringbuf_write":                   HMPModify,
	"savevm":                          HMPModify,
	"sendkey":                         HMPModify,
	"set_link":                        HMPModify,
	"set_password":                    HMPModify,
	"set_vcpu_dirty_limit":            HMPModify,
	"snapshot_blkdev_internal":        HMPModify,
	"snapshot_delete_blkdev_internal": HMPModify,
	"stopcapture":                     HMPModify,
	"stop":                            HMPModify,
	"s":                               HMPModify,
	"sum":                             HMPModify,
	"sync-profile":                    HMPModify,
	"system_powerdown":                HMPModify,
	"system_reset":                    HMPModify,
	"system_wakeup":                   HMPModify,
	"trace-event":                     HMPModify,
	"x":                               HMPModify,
	"x_colo_lost_heartbeat":           HMPModify,
	"xp":                              HMPModify,
}

// MonitorRefusedError is a monitor command Nexara will not send: a root-only
// or unlisted one (Proxmox VE 9.0.3 and later refuse an API token those too;
// on older versions this refusal is the only barrier), or a string that is
// not one command line. Message is Proxmox's own sentence where
// it has one.
type MonitorRefusedError struct{ Message string }

func (e *MonitorRefusedError) Error() string { return e.Message }

// maxMonitorNameEcho bounds how much of a caller's command name a refusal repeats.
const maxMonitorNameEcho = 64

// ClassifyHMPCommand names a monitor command and says what Proxmox asks for it.
// The name is the first word, split on ASCII whitespace only (QEMU's own
// parser splits there; Proxmox's `^\s*(\S+)` splits at least there, so a
// name with another space in it is unlisted and refused); a blank command, or one with a
// control character (a second line), is refused, since QEMU runs one line.
// A root-only or unlisted command is not an error here: the caller decides
// (the route refuses both; the class is what the permission follows).
func ClassifyHMPCommand(command string) (string, HMPClass, error) {
	for _, r := range command {
		if r < ' ' && r != '\t' || r == 0x7f {
			return "", HMPUnknown, &MonitorRefusedError{Message: "the monitor command must be one line of text"}
		}
	}
	fields := strings.FieldsFunc(command, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\v' || r == '\f' || r == '\r'
	})
	if len(fields) == 0 {
		return "", HMPUnknown, &MonitorRefusedError{Message: "no command specified"}
	}
	name := fields[0]
	return name, hmpCommandPerms[name], nil
}

// RefuseHMPClass is the refusal of a class Nexara never sends, in Proxmox's words.
func RefuseHMPClass(name string, class HMPClass) error {
	shown := strings.ToValidUTF8(name, "")
	if len(shown) > maxMonitorNameEcho {
		shown = strings.ToValidUTF8(shown[:maxMonitorNameEcho], "") + "..."
	}
	switch class {
	case HMPRoot:
		return &MonitorRefusedError{Message: fmt.Sprintf("root-only command '%s'", shown)}
	case HMPUnknown:
		return &MonitorRefusedError{Message: fmt.Sprintf(
			"command '%s' non-existent or not assigned a required permission yet, limiting to root user", shown)}
	case HMPNone, HMPModify:
		return nil
	}
	return nil
}
