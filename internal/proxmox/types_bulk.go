package proxmox

// NodeBulkParams is what a node's startall, stopall, suspendall or migrateall
// takes. A pointer or a zero value is "not sent": Proxmox's own default then
// applies, and a node that does not know the parameter never sees it.
type NodeBulkParams struct {
	// VMs limits the run to these guests (Proxmox's pve-vmid-list); none means
	// every guest the action picks by itself.
	VMs []int
	// MaxWorkers is the number of guests handled at once, 1 to 64; 0 leaves
	// Proxmox's own choice.
	MaxWorkers int
	// NodeVersion is the receiving node's stored pve-manager version, which
	// decides how MaxWorkers is spelled.
	NodeVersion string

	// Force (startall) starts a guest that is set not to start at boot.
	Force *bool
	// ForceStop (stopall) stops a guest that did not shut down in Timeout.
	ForceStop *bool
	// Timeout (stopall) is how long a guest gets to shut down, in seconds.
	Timeout *int
	// Target and WithLocalDisks (migrateall).
	Target         string
	WithLocalDisks *bool
}
