package proxmox

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// BlockJob is one of a running VM's QEMU block jobs: a mirror (a disk move, a
// live migration with local disks, a clone of a running VM), a stream (a live
// restore from PBS, or removing a snapshot on Proxmox VE 9's volume-chain
// storage), a commit, or a backup. Device is QEMU's job id, which PVE names
// after the drive (e.g. mirror-scsi0).
type BlockJob struct {
	Type       string `json:"type"`
	Device     string `json:"device"`
	Completed  int64  `json:"completed"`
	Total      int64  `json:"total"`
	SpeedLimit int64  `json:"speed_limit"`
}

// BlockJobs is a VM's block jobs as QEMU's `info block-jobs` lists them.
// Unparsed keeps any line in a shape this does not know, verbatim, so a
// change in QEMU's wording shows as such instead of reading as "no jobs".
type BlockJobs struct {
	Jobs     []BlockJob `json:"jobs"`
	Unparsed []string   `json:"unparsed"`
}

// The two line shapes of QEMU's hmp_info_block_jobs
// (block/monitor/block-hmp-cmds.c); with no job it prints "No active jobs".
// Lines in any other shape are kept, up to a bound a misbehaving answer
// cannot blow past.
const (
	maxUnparsedLines     = 32
	maxUnparsedLineBytes = 512
)

var (
	blockJobLine = regexp.MustCompile(
		`^Type (\S+), device (.+?): Completed (\d+) of (\d+) bytes, speed limit (\d+) bytes/s$`)
	streamJobLine = regexp.MustCompile(
		`^Streaming device (.+?): Completed (\d+) of (\d+) bytes, speed limit (\d+) bytes/s$`)
)

func parseBlockJobs(out string) BlockJobs {
	res := BlockJobs{Jobs: []BlockJob{}, Unparsed: []string{}}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "No active jobs" {
			continue
		}
		var job BlockJob
		var nums []string
		if m := blockJobLine.FindStringSubmatch(line); m != nil {
			job.Type, job.Device, nums = m[1], m[2], m[3:]
		} else if m := streamJobLine.FindStringSubmatch(line); m != nil {
			job.Type, job.Device, nums = "stream", m[1], m[2:]
		} else {
			res.Unparsed = keepUnparsed(res.Unparsed, line)
			continue
		}
		var err error
		for i, dst := range []*int64{&job.Completed, &job.Total, &job.SpeedLimit} {
			if *dst, err = strconv.ParseInt(nums[i], 10, 64); err != nil {
				break
			}
		}
		if err != nil {
			res.Unparsed = keepUnparsed(res.Unparsed, line)
			continue
		}
		res.Jobs = append(res.Jobs, job)
	}
	return res
}

func keepUnparsed(kept []string, line string) []string {
	if len(kept) >= maxUnparsedLines {
		return kept
	}
	if len(line) > maxUnparsedLineBytes {
		line = strings.ToValidUTF8(line[:maxUnparsedLineBytes], "")
	}
	return append(kept, line)
}

// GetBlockJobs reads a running VM's QEMU block jobs through PVE's monitor
// endpoint, with the fixed HMP command `info block-jobs`. Proxmox VE 9 runs
// `info` commands for a holder of Sys.Audit or Sys.Modify on the VM, Proxmox
// VE 8 for VM.Monitor. This method sends nothing the caller chose: the one
// method that does is RunMonitorCommand, which only the monitor route calls
// (TestOnlyOneMonitorCommand).
func (c *Client) GetBlockJobs(ctx context.Context, node string, vmid int) (BlockJobs, error) {
	out, err := c.postMonitor(ctx, node, vmid, "info block-jobs")
	if err != nil {
		return BlockJobs{}, fmt.Errorf("read VM %d block jobs on %s: %w", vmid, node, err)
	}
	return parseBlockJobs(out), nil
}

// RunMonitorCommand runs one QEMU monitor (HMP) command the caller chose and
// answers QEMU's text. It sends only a command Proxmox lists as help/info or
// Sys.Modify; a root-only or unlisted one is a *MonitorRefusedError, unsent
// (Proxmox VE 9.0.3 and later refuse those for a token as well; on older
// versions this refusal is the only barrier). The
// permission to ask this of Nexara follows the class (ClassifyHMPCommand) and
// is the caller's to check first. Its one caller is the monitor route.
func (c *Client) RunMonitorCommand(ctx context.Context, node string, vmid int, command string) (string, error) {
	name, class, err := ClassifyHMPCommand(command)
	if err == nil {
		err = RefuseHMPClass(name, class)
	}
	if err != nil {
		return "", err
	}
	out, err := c.postMonitor(ctx, node, vmid, command)
	if err != nil {
		return "", fmt.Errorf("run monitor command %q on VM %d on %s: %w", name, vmid, node, err)
	}
	return cutMonitorOutput(out), nil
}

// maxMonitorOutputBytes bounds what one monitor command's answer carries
// (info registers, a memory dump with x ... can print without end).
const maxMonitorOutputBytes = 1 << 20

// cutMonitorOutput keeps the first MiB of an answer, whole characters, and says so.
func cutMonitorOutput(out string) string {
	if len(out) <= maxMonitorOutputBytes {
		return out
	}
	return strings.ToValidUTF8(out[:maxMonitorOutputBytes], "") + "\n(cut at 1 MiB)\n"
}

// postMonitor posts one HMP command to the VM's monitor endpoint. That
// endpoint answers a failure — a stopped VM, a QEMU that did not answer —
// with 200 and text starting "ERROR: " (qemu-server: `$res = "ERROR: $@" if
// $@`); that comes back as the *APIError any other refusal would be.
func (c *Client) postMonitor(ctx context.Context, node string, vmid int, command string) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if err := validateVMID(vmid); err != nil {
		return "", err
	}
	form := url.Values{}
	form.Set("command", command)
	var out string
	path := "/nodes/" + url.PathEscape(node) + "/qemu/" + strconv.Itoa(vmid) + "/monitor"
	if err := c.doPost(ctx, path, form, &out); err != nil {
		return "", err
	}
	// The reply is QEMU's text relayed verbatim, so it is held to what an
	// error answer is held to in readBody: cut, cleaned and scrubbed.
	if msg, failed := strings.CutPrefix(strings.TrimSpace(out), "ERROR: "); failed {
		return "", &APIError{StatusCode: http.StatusInternalServerError, Message: cleanErrorText(msg, c.requestSecrets(form))}
	}
	return out, nil
}

// sendKeyPattern is the spelling of a key: QEMU's key names joined by "-".
var sendKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_]+(-[A-Za-z0-9_]+)*$`)

// SendKey presses a key combination on a running VM's keyboard (Proxmox's
// PUT qemu/{vmid}/sendkey, which asks VM.Console on the VM and relays
// `sendkey <key>` to the monitor). key is QEMU's own encoding, "ctrl-alt-delete";
// the caller has checked its shape (a space would add the monitor's hold-time
// argument). skiplock, root-only in Proxmox, is never sent.
func (c *Client) SendKey(ctx context.Context, node string, vmid int, key string) error {
	// Proxmox pastes the key into the monitor line, so a space would add an
	// argument. The refusal names no part of the key: it may be a typed password.
	if !sendKeyPattern.MatchString(key) || len(key) > 64 {
		return fmt.Errorf("%w: a key is QEMU's key names joined by \"-\", at most 64 characters", ErrInvalidInput)
	}
	if err := validateNodeName(node); err != nil {
		return err
	}
	if err := validateVMID(vmid); err != nil {
		return err
	}
	form := url.Values{}
	form.Set("key", key)
	path := "/nodes/" + url.PathEscape(node) + "/qemu/" + strconv.Itoa(vmid) + "/sendkey"
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("send a key to VM %d on %s: %w", vmid, node, err)
	}
	return nil
}
