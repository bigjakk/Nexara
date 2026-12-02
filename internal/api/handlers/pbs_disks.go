package handlers

import (
	"context"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsDiskSMARTTimeout bounds a disk read that runs smartctl. PBS puts no timeout
// on it, and a spun-down disk can take far longer than backupReadTimeout, which
// would answer 502 where PBS's own Disks tab still lists the disks.
const pbsDiskSMARTTimeout = 60 * time.Second

// diskReadContext is the context of a disk read: backupReadTimeout, or
// pbsDiskSMARTTimeout when the read runs S.M.A.R.T.
func (h *BackupHandler) diskReadContext(c fiber.Ctx, withSMART bool) (context.Context, context.CancelFunc) {
	if !withSMART {
		return h.readContext(c)
	}
	return context.WithTimeout(c.Context(), pbsDiskSMARTTimeout)
}

// pbsDiskUnused is whether a fresh read of the disk list says the disk, or the
// partition when name is one, is unused: a disk with no partitions, a partition
// PBS finds nothing on (and that is not mounted). A name the list does not hold
// is not unused, which is what makes a failed or empty read count as "in use".
func pbsDiskUnused(disks []proxmox.PBSDisk, name string) bool {
	for _, d := range disks {
		if d.Name == name {
			return d.Used == "unused" && len(d.Partitions) == 0
		}
		for _, part := range d.Partitions {
			if part.Name == name {
				return part.Used == "unused" && !part.Mounted
			}
		}
	}
	return false
}

// ListPBSDisks handles GET /api/v1/pbs-servers/:pbs_id/node/disks.
func (h *BackupHandler) ListPBSDisks(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.diskReadContext(c, !p.Bool("skip_smart"))
	defer cancel()
	disks, err := client.ListDisks(ctx, proxmox.PBSDiskListOptions{
		IncludePartitions: p.Bool("include_partitions"),
		SkipSMART:         p.Bool("skip_smart"),
		UsageType:         p.String("usage_type"),
	})
	if err != nil {
		return mapPBSHostError(err, "disks")
	}
	return RespondItems(c, disks)
}

// GetPBSDiskSMART handles GET /api/v1/pbs-servers/:pbs_id/node/disks/smart.
func (h *BackupHandler) GetPBSDiskSMART(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.diskReadContext(c, !p.Bool("healthonly"))
	defer cancel()
	smart, err := client.GetSMART(ctx, p.String("disk"), p.Bool("healthonly"))
	if err != nil {
		return mapPBSHostError(err, "disks")
	}
	return c.JSON(smart)
}

// InitPBSDiskGPT handles POST /api/v1/pbs-servers/:pbs_id/node/disks/initgpt.
func (h *BackupHandler) InitPBSDiskGPT(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	disk := p.String("disk")
	upid, err := client.InitPBSDiskGPT(c.Context(), disk, p.String("uuid"))
	if err != nil {
		return mapPBSHostError(err, "disks-act")
	}
	h.trackPBSTask(c, pbsTaskParams{Cluster: cluster, PBSID: pbsID, Action: "pbs_disk_gpt_initialized",
		UPID: upid, Description: "Initialize disk " + disk + " with GPT",
		Extra: map[string]any{"resource_name": disk, "disk": disk}})
	return c.JSON(fiber.Map{"upid": upid})
}

// WipePBSDisk handles PUT /api/v1/pbs-servers/:pbs_id/node/disks/wipedisk.
//
// Wiping destroys what is on the disk, backups included when it holds a
// datastore, so beyond delete:pbs the caller needs delete:backup unless a fresh
// read of the list says the disk is unused. A read that fails is not an
// answer: the wipe then asks for delete:backup too (PLAN-C Decision 9).
func (h *BackupHandler) WipePBSDisk(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSHostPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	disk := p.String("disk")

	ctx, cancel := h.readContext(c)
	disks, listErr := client.ListDisks(ctx, proxmox.PBSDiskListOptions{IncludePartitions: true, SkipSMART: true})
	cancel()
	if listErr != nil {
		slog.Warn("PBS disk list failed before a wipe; the wipe needs delete:backup",
			"pbs_id", pbsID, "disk", disk, "error", listErr)
	}
	inUse := listErr != nil || !pbsDiskUnused(disks, disk)
	if inUse {
		if err := requirePBSScopePerm(c, cluster, "delete", "backup"); err != nil {
			return err
		}
	}

	upid, err := client.WipePBSDisk(c.Context(), disk)
	if err != nil {
		return mapPBSHostError(err, "disks-act")
	}
	h.trackPBSTask(c, pbsTaskParams{Cluster: cluster, PBSID: pbsID, Action: "pbs_disk_wiped",
		UPID: upid, Description: "Wipe disk " + disk,
		Extra: map[string]any{"resource_name": disk, "disk": disk, "in_use": inUse}})
	return c.JSON(fiber.Map{"upid": upid})
}
