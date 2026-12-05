package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
)

// ReassignVMDiskKeyPattern is a VM config key a disk can be reassigned from or
// to: qemu-server's drive names with the unused slots (valid_drive_names_with_unused,
// the enum of move_disk's disk and target-disk).
const ReassignVMDiskKeyPattern = `^(?:ide[0-3]|sata[0-5]|scsi(?:[12]?[0-9]|30)|virtio(?:1[0-5]|[0-9])|` +
	`efidisk0|tpmstate0|unused(?:25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9]))$`

// ReassignCTVolumeKeyPattern is a container config key a volume can be moved
// from or to: pve-container's volume keys with the unused slots
// (valid_volume_keys_with_unused). rootfs matches so that the refusal can say
// Proxmox's own sentence for it.
const ReassignCTVolumeKeyPattern = `^(?:rootfs|mp(?:25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])|` +
	`unused(?:25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9]))$`

var (
	reassignVMDiskKeyRe   = regexp.MustCompile(ReassignVMDiskKeyPattern)
	reassignCTVolumeKeyRe = regexp.MustCompile(ReassignCTVolumeKeyPattern)
)

// ReassignParams moves one disk or volume of a guest onto another guest of the
// same kind on the same node. Digest and TargetDigest are the SHA1 digests of
// the two configurations the caller decided on; Proxmox refuses the move when
// either has changed since.
type ReassignParams struct {
	Source       string // disk (VM) or volume (container) key on the source guest
	TargetVMID   int
	Target       string // key on the target guest; empty keeps Source's
	Digest       string
	TargetDigest string
}

func (p ReassignParams) form(sourceField, targetField string) url.Values {
	form := url.Values{}
	form.Set(sourceField, p.Source)
	form.Set("target-vmid", strconv.Itoa(p.TargetVMID))
	if p.Target != "" {
		form.Set(targetField, p.Target)
	}
	if p.Digest != "" {
		form.Set("digest", p.Digest)
	}
	if p.TargetDigest != "" {
		form.Set("target-digest", p.TargetDigest)
	}
	return form
}

func (p ReassignParams) validate(keyRe *regexp.Regexp, what string) error {
	if err := validateVMID(p.TargetVMID); err != nil {
		return err
	}
	if !keyRe.MatchString(p.Source) {
		return fmt.Errorf("%w: %q is not a %s key", ErrInvalidInput, p.Source, what)
	}
	if p.Target != "" && !keyRe.MatchString(p.Target) {
		return fmt.Errorf("%w: %q is not a %s key", ErrInvalidInput, p.Target, what)
	}
	return nil
}

// ReassignVMDisk moves a disk of a VM onto another VM on the same node
// (move_disk with target-vmid) and returns the task's UPID.
func (c *Client) ReassignVMDisk(ctx context.Context, node string, vmid int, params ReassignParams) (string, error) {
	return c.reassign(ctx, node, vmid, "qemu", "VM", "move_disk", "disk", "target-disk", "disk", reassignVMDiskKeyRe, params)
}

// ReassignCTVolume moves a volume of a container onto another container on the
// same node (move_volume with target-vmid) and returns the task's UPID.
func (c *Client) ReassignCTVolume(ctx context.Context, node string, vmid int, params ReassignParams) (string, error) {
	return c.reassign(ctx, node, vmid, "lxc", "CT", "move_volume", "volume", "target-volume", "volume", reassignCTVolumeKeyRe, params)
}

func (c *Client) reassign(ctx context.Context, node string, vmid int, kind, label, endpoint, sourceField, targetField, what string,
	keyRe *regexp.Regexp, params ReassignParams) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if err := validateVMID(vmid); err != nil {
		return "", err
	}
	if err := params.validate(keyRe, what); err != nil {
		return "", err
	}
	path := "/nodes/" + url.PathEscape(node) + "/" + kind + "/" + strconv.Itoa(vmid) + "/" + endpoint
	var upid string
	if err := c.doPost(ctx, path, params.form(sourceField, targetField), &upid); err != nil {
		return "", fmt.Errorf("reassign %s of %s %d: %w", what, label, vmid, err)
	}
	return upid, nil
}
