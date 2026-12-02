package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// pbsDiskParam is a whole disk's kernel name, BLOCKDEVICE_NAME_SCHEMA (pbs-api-types).
func pbsDiskParam(description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Pattern:     `^(?:(?:(?:h|s|x?v)d[a-z]+)|(?:nvme\d+n\d+))$`,
		MinLength:   apischema.Ptr(3),
		MaxLength:   apischema.Ptr(64),
		Typetext:    "<disk>",
		Description: description,
	}
}

// pbsDiskUsageTypes are DiskUsageType's values, as the disk list filters them.
var pbsDiskUsageTypes = []string{"unused", "mounted", "lvm", "zfs", "devicemapper", "partitions", "filesystem"}

// registerPBSDiskEndpoints declares the routes of a PBS server's Storage / Disks
// tab. Every one gates through requirePBSHostPerm (resource pbs) and needs, of
// Nexara's PBS token, Sys.Audit (reads) or Sys.Modify (writes) on /system/disks.
func registerPBSDiskEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/node/disks",
		Description: "List a PBS server's local disks, as PBS's Disks tab does: name, usage, type, S.M.A.R.T. " +
			"verdict, wearout, model, serial, size, GPT and, with include_partitions, each disk's partitions. " +
			"skip_smart leaves the S.M.A.R.T. read out, which is quicker, and usage_type keeps the disks used " +
			"that way. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"include_partitions": {Type: apischema.Boolean, Optional: true, Description: "Include each disk's partitions."},
			"skip_smart":         {Type: apischema.Boolean, Optional: true, Description: "Skip the S.M.A.R.T. checks."},
			"usage_type": {
				Type: apischema.String, Optional: true, Enum: pbsDiskUsageTypes,
				Description: "Only the disks used this way.",
			},
		}),
		Handler: h.ListPBSDisks,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/node/disks/smart",
		Description: "Read one disk's S.M.A.R.T. health and attributes from PBS; with healthonly only the verdict. " +
			"Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"disk":       pbsDiskParam("The disk to read, as the disk list names it."),
			"healthonly": {Type: apischema.Boolean, Optional: true, Description: "Return only the health status."},
		}),
		Handler: h.GetPBSDiskSMART,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/node/disks/initgpt",
		Description: "Write a GPT onto an unused disk, as PBS's Initialize Disk with GPT does; PBS refuses a disk that " +
			"is in use. Answers {upid}, the task PBS started, which Nexara records. Requires manage:pbs on the " +
			"server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for " +
			"Sys.Modify on /system/disks.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"disk": pbsDiskParam("The disk to initialize."),
			"uuid": {
				Type: apischema.String, Optional: true, MaxLength: apischema.Ptr(36), Typetext: "<uuid>",
				Description: "UUID for the GPT table. Omitted, PBS makes one.",
			},
		}),
		Handler: h.InitPBSDiskGPT,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/node/disks/wipedisk",
		Description: "Wipe a disk or one of its partitions, as PBS's Wipe Disk does (PBS 3.1.0): everything on it is " +
			"lost. Answers {upid}, the task PBS started, which Nexara recorded. Requires delete:pbs on the " +
			"server's cluster, or the instance-wide delete:pbs when it is standalone, and delete:backup too " +
			"unless a fresh read of PBS's disk list says the disk is unused with no partitions; a list that " +
			"cannot be read counts as in use. PBS asks Nexara's token for Sys.Modify on /system/disks.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason + "; delete:backup is checked in the handler when the disk is in use"},
		Parameters: pbsParams(apischema.Properties{
			"disk": {
				Type:        apischema.String,
				Pattern:     `^(?:(?:(?:h|s|x?v)d[a-z]+\d*)|(?:nvme\d+n\d+(p\d+)?))$`,
				MinLength:   apischema.Ptr(3),
				MaxLength:   apischema.Ptr(64),
				Typetext:    "<disk>",
				Description: "The disk or partition to wipe, as the disk list names it.",
			},
		}),
		Handler: h.WipePBSDisk,
	})
}
