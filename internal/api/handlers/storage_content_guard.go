package handlers

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// nonDiskContent is the content kinds whose volumes never belong to a guest's
// disks, whatever their file name says ("iso/vm-101-x.iso").
var nonDiskContent = []string{"iso/", "vztmpl/", "backup/", "snippets/", "import/"}

// Directory-layout stores (dir, NFS, CIFS, BTRFS) name an image "<vmid>/<file>",
// or "<base vmid>/<base file>/<vmid>/<file>" for a linked clone, and Proxmox
// takes the owner from the directory, whatever the file is called
// (pve-storage Plugin.pm parse_volname).
var (
	dirLinkedCloneVolume = regexp.MustCompile(`^\d+/\S+/(\d+)/\S+$`)
	dirVolume            = regexp.MustCompile(`^(\d+)/\S+$`)
)

// volumeOwnerVMID is the VMID Proxmox reads off a volume name, or false.
func volumeOwnerVMID(name string) (string, bool) {
	for _, re := range []*regexp.Regexp{dirLinkedCloneVolume, dirVolume} {
		if m := re.FindStringSubmatch(name); m != nil {
			return m[1], true
		}
	}
	if matches := volumeOwner.FindAllStringSubmatch(name, -1); len(matches) > 0 {
		return matches[len(matches)-1][1], true
	}
	return "", false
}

// contentDeleteRefusal is Proxmox's own rule for removing a disk image
// (pve-manager ImageView.js): refused while a guest with the image's VMID
// exists, except on a local store when that guest lives on another node. nil
// lets the delete go ahead. A lookup that could not answer is a 503, never "no
// guest".
func contentDeleteRefusal(
	ctx context.Context,
	volume string,
	shared bool,
	storeNode uuid.UUID,
	findGuest func(ctx context.Context, vmid int32) (db.Vm, error),
) error {
	name := volume
	if _, after, ok := strings.Cut(volume, ":"); ok {
		name = after
	}
	for _, kind := range nonDiskContent {
		if strings.HasPrefix(name, kind) {
			return nil
		}
	}
	owner, ok := volumeOwnerVMID(name)
	if !ok {
		return nil
	}
	vmid, err := strconv.ParseInt(owner, 10, 32)
	if err != nil {
		return nil
	}
	guest, err := findGuest(ctx, int32(vmid))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return withCause(err, fiber.NewError(fiber.StatusServiceUnavailable,
			"Could not check whether a guest owns this disk. Try again."))
	}
	if !shared && guest.NodeID != storeNode {
		return nil
	}
	// Only the VMID, as Proxmox says it: a caller with delete:storage may not see the guest.
	return fiber.NewError(fiber.StatusConflict, fmt.Sprintf(
		"VMID %d exists — remove the disk from the guest's Hardware/Resources tab", guest.Vmid))
}
