package collector

import (
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsDatastoreUnavailable is whether PBS lists a datastore it cannot read right
// now: a removable one that is not mounted, or one in maintenance offline (every
// read refused) or unmount (the device is being unmounted). Listing its
// snapshots would fail every pass, and its rows are kept, not aged out.
func pbsDatastoreUnavailable(ds proxmox.PBSDatastore) bool {
	if ds.MountStatus == "notmounted" {
		return true
	}
	mode := proxmox.MaintenanceType(ds.Maintenance)
	return mode == "offline" || mode == "unmount"
}
