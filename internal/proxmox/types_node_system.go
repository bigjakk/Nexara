package proxmox

// ZFSPoolDetail is GET /nodes/{node}/disks/zfs/{name}: `zpool status`'s own
// fields beside the pool's vdev tree (pve-storage API2/Disks/ZFS.pm). A field
// zpool does not print is null.
type ZFSPoolDetail struct {
	Name     string    `json:"name"`
	State    *string   `json:"state"`
	Status   *string   `json:"status"`
	Action   *string   `json:"action"`
	Scan     *string   `json:"scan"`
	Errors   *string   `json:"errors"`
	Children []ZFSVdev `json:"children"`
}

// ZFSVdev is one device of the tree: a section (spares, cache), a vdev
// (mirror, raidz) or a disk. The error counters are numbers in Proxmox's
// schema, and zpool prints a large one as 1.2K, which Proxmox reads as 1.2.
type ZFSVdev struct {
	Name     string    `json:"name"`
	State    *string   `json:"state"`
	Read     *float64  `json:"read"`
	Write    *float64  `json:"write"`
	Cksum    *float64  `json:"cksum"`
	Msg      *string   `json:"msg"`
	Children []ZFSVdev `json:"children"`
}

// NodeHosts is GET /nodes/{node}/hosts: the whole /etc/hosts and the digest
// Proxmox compares a write against (pve-manager API2/Nodes.pm).
type NodeHosts struct {
	Data   string `json:"data"`
	Digest string `json:"digest"`
}
