package handlers

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
)

// diskImportProbe is the slice of *proxmox.Client planDiskImport reads.
type diskImportProbe interface {
	GetVMConfig(ctx context.Context, node string, vmid int) (proxmox.VMConfig, error)
	GetStorageContentByType(ctx context.Context, node, storage, content string) ([]proxmox.StorageContent, error)
}

// diskImportRequest is one Import Hard Disk as the caller asked for it.
type diskImportRequest struct {
	Source   string
	Storage  string
	Bus      string
	Index    int
	HasIndex bool
	Format   string
	Options  string
	Digest   string
}

func diskImportRequestFrom(p *apischema.Params) diskImportRequest {
	index, hasIndex := p.OptInt("index")
	return diskImportRequest{
		Source:   p.String("source"),
		Storage:  p.String("target_storage"),
		Bus:      p.String("bus"),
		Index:    int(index),
		HasIndex: hasIndex,
		Format:   p.String("format"),
		Options:  p.String("options"),
		Digest:   p.String("digest"),
	}
}

// parseImportDiskOptions reads the drive options as Proxmox's property-string
// parser does and refuses the keys that would name another volume or restate
// what the import writes. What is sent is rebuilt from the parsed keys, so the
// string checked is the string Proxmox reads.
func parseImportDiskOptions(raw string) (map[string]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	opts, ok := pvefield.ParsePropertyString(raw, "")
	if !ok {
		return nil, fiber.NewError(fiber.StatusBadRequest,
			"options must be key=value pairs separated by commas, each key once")
	}
	for k := range opts {
		switch strings.ToLower(k) {
		case "import-from", "file", "volume", "format":
			return nil, fiber.NewError(fiber.StatusBadRequest, "options cannot set "+k+": the import names the volume and the format itself")
		}
	}
	return opts, nil
}

// planDiskImport turns a request into the import it will write, or the refusal
// that stops it. The source must be an image the VM's node lists in the import
// storage it names (content "import", format qcow2, vmdk or raw): a volume id of
// another shape, a path, another guest's disk or an ESXi source never gets here.
func planDiskImport(ctx context.Context, probe diskImportProbe, node string, vmid int, req diskImportRequest) (proxmox.ImportDiskParams, error) {
	var zero proxmox.ImportDiskParams

	if !proxmox.ImportDiskSourceRe.MatchString(req.Source) {
		return zero, fiber.NewError(fiber.StatusBadRequest,
			"source must be an image of an import storage, <storage>:import/<file>")
	}
	maxIndex, known := proxmox.MaxDiskIndex(req.Bus)
	if !known {
		return zero, fiber.NewError(fiber.StatusBadRequest, "bus must be one of: "+strings.Join(proxmox.DiskBuses, ", "))
	}
	opts, err := parseImportDiskOptions(req.Options)
	if err != nil {
		return zero, err
	}

	// The source is checked against the listing of the VM's own node, and
	// before the config is read: it is the refusal this endpoint exists for.
	sourceStore, _, _ := strings.Cut(req.Source, ":")
	items, err := probe.GetStorageContentByType(ctx, node, sourceStore, "import")
	if err != nil {
		return zero, describeUnverifiable(err, "Could not list the import storage "+sourceStore+" on "+node+", so no disk was imported")
	}
	var format string
	for _, it := range items {
		if it.Volid != req.Source || it.Content != "import" {
			continue
		}
		// A size of 0 is what a symlinked block device reports.
		if int64(it.Size) == 0 {
			return zero, fiber.NewError(fiber.StatusBadRequest,
				req.Source+" reports no size (a link to a device?) and is not imported")
		}
		format = it.Format
		break
	}
	if format == "" {
		return zero, fiber.NewError(fiber.StatusBadRequest,
			req.Source+" is not an image the import storage lists on node "+node)
	}
	if !slices.Contains(proxmox.ImportDiskFormats, format) {
		return zero, fiber.NewError(fiber.StatusBadRequest,
			"only a "+strings.Join(proxmox.ImportDiskFormats, ", ")+" image can be imported as a disk, not "+format)
	}

	config, err := probe.GetVMConfig(ctx, node, vmid)
	if err != nil {
		return zero, describeUnverifiable(err, "Could not read the VM's configuration to choose a disk slot, so no disk was imported")
	}
	digest, _ := config["digest"].(string)
	if digest == "" {
		return zero, fiber.NewError(fiber.StatusBadGateway,
			"the VM's configuration came back without a digest, so the slot choice could not be pinned to it; no disk was imported")
	}
	// The digest sent is always the one read here, which the slot was chosen
	// against; a caller's different one is a form built on an older config.
	if req.Digest != "" && req.Digest != digest {
		return zero, fiber.NewError(fiber.StatusConflict, vmConfigStaleMessage)
	}

	occupied := diskSlotOccupants(config, req.Bus)
	boot := bootReferencedKeys(config)
	index := req.Index
	if req.HasIndex {
		if index < 0 || index > maxIndex {
			return zero, fiber.NewError(fiber.StatusBadRequest, "index is out of range for the "+req.Bus+" bus")
		}
	} else {
		free, ok := nextFreeDiskIndex(occupied, boot, req.Bus, maxIndex)
		if !ok {
			return zero, fiber.NewError(fiber.StatusConflict,
				"every "+req.Bus+" slot on this VM is in use or reserved for its boot disk; choose another bus")
		}
		index = free
	}
	key := req.Bus + strconv.Itoa(index)
	if boot[key] {
		return zero, fiber.NewError(fiber.StatusConflict, key+" is in this VM's boot order; importing here would replace the disk it boots from")
	}
	if existing, taken := occupied[index]; taken {
		return zero, fiber.NewError(fiber.StatusConflict, key+" already holds "+existing+". Detach it first, or pick a free slot.")
	}

	return proxmox.ImportDiskParams{
		Bus: req.Bus, Index: index, Storage: req.Storage, Source: req.Source,
		Format: req.Format, Options: opts, Digest: digest,
	}, nil
}

// ImportDisk handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/disks/import.
func (h *VMHandler) ImportDisk(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	req := diskImportRequestFrom(p)

	vm, node, cluster, pxClient, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	if vm.Type != "qemu" {
		return fiber.NewError(fiber.StatusBadRequest, "Only a QEMU VM takes an imported disk")
	}
	plan, err := planDiskImport(c.Context(), pxClient, node.Name, int(vm.Vmid), req)
	if err != nil {
		return err
	}

	upid, err := pxClient.ImportVMDisk(c.Context(), node.Name, int(vm.Vmid), plan)
	if err != nil {
		return mapProxmoxDieError(fiber.StatusConflict, vmConfigStaleMessage, vmConfigStalePhrases, err)
	}

	// Drive options are not secret (PUT /config records drive strings too).
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    cluster.ID,
		Node:         node.Name,
		ResourceType: "vm",
		ResourceID:   vm.ID.String(),
		ResourceName: vm.Name,
		Action:       "disk_import",
		UPID:         upid,
		TaskType:     "qmconfig",
		Description:  "Import disk " + plan.Source + " as " + plan.DiskKey(),
		Extra: map[string]any{
			"vmid": vm.Vmid, "disk": plan.DiskKey(), "source": plan.Source, "storage": plan.Storage,
			"format": plan.Format, "options": req.Options,
		},
	})
	h.eventPub.ClusterEvent(c.Context(), cluster.ID.String(), events.KindVMStateChange, "vm", vm.ID.String(), "disk_import")

	return c.JSON(vmActionResponse{UPID: upid, Status: "dispatched"})
}
