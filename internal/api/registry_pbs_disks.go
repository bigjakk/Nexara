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

// pbsDiskItem is one element of the devices list.
var pbsDiskItem = pbsDiskParam("An unused disk.")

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

	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/node/disks/directory",
		Description: "List a PBS server's datastore directories: each systemd mount unit under /mnt/datastore, and " +
			"each removable datastore's device, with its path, device, filesystem and options. Requires view:pbs on " +
			"the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListPBSDirectories,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/node/disks/directory",
		Description: "Format an unused disk and mount it at /mnt/datastore/<name>, as PBS's Create: Directory does; " +
			"add_datastore also configures a datastore on it, and removable_datastore (PBS 3.2.12) makes that " +
			"datastore removable. Answers {upid}, the task PBS started, which Nexara records. Requires manage:pbs on " +
			"the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token " +
			"for Sys.Modify on /system/disks.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"name": pbsDiskStoreNameParam("The datastore's name; the disk is mounted at /mnt/datastore/<name>."),
			"disk": pbsDiskParam("The unused disk to format."),
			"filesystem": {
				Type: apischema.String, Optional: true, Enum: []string{"ext4", "xfs"},
				Description: "The filesystem. Omitted, PBS makes ext4.",
			},
			"add_datastore": {Type: apischema.Boolean, Optional: true, Description: "Configure a datastore using the directory."},
			"removable_datastore": {
				Type: apischema.Boolean, Optional: true, Description: "The added datastore is removable (PBS 3.2.12).",
			},
		}),
		Handler: h.CreatePBSDirectory,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/node/disks/directory/:name",
		Description: "Remove a directory's mount unit and unmount it, as PBS's Remove does (PBS 3.0.5). PBS refuses " +
			"while a datastore uses the path, and says so; the data on the disk stays. Answers at once with " +
			"{status: removed}: PBS starts no task. Requires delete:pbs on the server's cluster, or the " +
			"instance-wide delete:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /system/disks.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"name": pbsDiskStoreNameParam("The directory's name, as the directory list reports it."),
		}),
		Handler: h.DeletePBSDirectory,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/node/disks/zfs",
		Description: "List a PBS server's ZFS pools: name, health, size, allocated, free, fragmentation and " +
			"deduplication. Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListPBSZpools,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/node/disks/zfs/:name",
		Description: "Read one ZFS pool's status as PBS's Detail window does: health, scan, status, action and " +
			"errors, and the device tree with each device's state and read, write and checksum errors. Requires " +
			"view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"name": {
				Type: apischema.String, Pattern: `^[a-zA-Z][a-z0-9A-Z\-_.:]+$`, MaxLength: apischema.Ptr(64),
				Typetext: "<pool>", Description: "The pool's name, as the pool list reports it.",
			},
		}),
		Handler: h.GetPBSZpool,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/node/disks/zfs",
		Description: "Create a ZFS pool on unused disks, mounted at /mnt/datastore/<name>, as PBS's Create: ZFS does; " +
			"add_datastore also configures a datastore on it. ashift, compression and recordsize (PBS 4.2.11) are " +
			"sent only when named; a PBS that does not know one refuses the request. " +
			"Answers {upid}, the task PBS started, which Nexara records. Requires manage:pbs on the server's " +
			"cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for " +
			"Sys.Modify on /system/disks.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"name": pbsDiskStoreNameParam("The pool's name."),
			"devices": {
				Type: apischema.Array, Items: &pbsDiskItem,
				Description: "The unused disks to build the pool from.",
			},
			"raidlevel": {
				Type: apischema.String, Enum: []string{"single", "mirror", "raid10", "raidz", "raidz2", "raidz3"},
				Description: "The RAID level; PBS checks the number of disks against it.",
			},
			"ashift": {
				Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(9.0), Maximum: apischema.Ptr(16.0),
				Typetext: "<9-16>", Description: "Pool sector size exponent. Omitted, PBS takes 12.",
			},
			"compression": {
				Type: apischema.String, Optional: true, Enum: []string{"gzip", "lz4", "lzjb", "zle", "zstd", "on", "off"},
				Description: "The compression. Omitted, PBS takes on.",
			},
			"recordsize": {
				Type: apischema.String, Optional: true, Pattern: `^(?i)([1-9][0-9]*)([km])?$`, MaxLength: apischema.Ptr(16),
				Typetext:    "<size>",
				Description: "ZFS record size, a power of two from 512 to 16m with an optional k or m suffix (PBS 4.2.11).",
			},
			"add_datastore": {Type: apischema.Boolean, Optional: true, Description: "Configure a datastore using the pool."},
		}),
		Handler: h.CreatePBSZpool,
	})
}

// pbsDiskStoreNameParam is a directory's or a pool's name, which PBS validates as
// a datastore name (DATASTORE_SCHEMA): it becomes a mount path under /mnt/datastore.
func pbsDiskStoreNameParam(description string) apischema.Property {
	p := pbsDatastoreParam
	p.MinLength = apischema.Ptr(3)
	p.MaxLength = apischema.Ptr(32)
	p.Typetext = "<name>"
	p.Description = description
	return p
}
