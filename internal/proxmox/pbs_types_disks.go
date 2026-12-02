package proxmox

// PBSDisk is one entry of GET /nodes/localhost/disks/list: proxmox-backup's
// DiskUsageInfo, in PBS's own names. A value PBS could not read is null, so
// the optional ones are pointers that stay null on the way out.
type PBSDisk struct {
	// Name is the kernel's name, /sys/block/<name>.
	Name string `json:"name"`
	// Used is unused, mounted, lvm, zfs, devicemapper, partitions or filesystem.
	Used     string `json:"used"`
	DiskType string `json:"disk-type"`
	// Status is the S.M.A.R.T. verdict: passed, failed or unknown.
	Status  string   `json:"status"`
	Wearout *float64 `json:"wearout"`
	Vendor  *string  `json:"vendor"`
	Model   *string  `json:"model"`
	WWN     *string  `json:"wwn"`
	Size    uint64   `json:"size"`
	Serial  *string  `json:"serial"`
	// Partitions is null unless the list was asked for them.
	Partitions []PBSPartition `json:"partitions"`
	DevPath    *string        `json:"devpath"`
	GPT        bool           `json:"gpt"`
	RPM        *uint64        `json:"rpm"`
}

// PBSPartition is a partition of a PBSDisk (proxmox-backup's PartitionInfo).
type PBSPartition struct {
	Name string `json:"name"`
	// Used is unused, lvm, zfs, zfsreserved, efi, bios or filesystem.
	Used       string  `json:"used"`
	Mounted    bool    `json:"mounted"`
	Filesystem *string `json:"filesystem"`
	DevPath    *string `json:"devpath"`
	Size       *uint64 `json:"size"`
	GPT        bool    `json:"gpt"`
	UUID       *string `json:"uuid"`
}

// PBSSmartData is GET /nodes/localhost/disks/smart (proxmox-backup's SmartData).
type PBSSmartData struct {
	Status  string   `json:"status"`
	Wearout *float64 `json:"wearout"`
	// Attributes is empty when only the health was asked for.
	Attributes []PBSSmartAttribute `json:"attributes"`
}

// PBSSmartAttribute is one S.M.A.R.T. attribute. Value duplicates Raw (PBS
// keeps it for API stability); the rest is there for an ATA disk only.
type PBSSmartAttribute struct {
	Name       string   `json:"name"`
	Value      string   `json:"value"`
	Raw        string   `json:"raw"`
	ID         *uint64  `json:"id,omitempty"`
	Flags      *string  `json:"flags,omitempty"`
	Normalized *float64 `json:"normalized,omitempty"`
	Worst      *float64 `json:"worst,omitempty"`
	Threshold  *float64 `json:"threshold,omitempty"`
}

// PBSDirectoryMount is one entry of GET /nodes/localhost/disks/directory: a
// systemd mount unit under /mnt/datastore, or a removable datastore's device
// (proxmox-backup's DatastoreMountInfo).
type PBSDirectoryMount struct {
	// Unitfile is the mount unit's path, or "datastore config" for a removable datastore.
	Unitfile   string  `json:"unitfile"`
	Name       string  `json:"name"`
	Path       string  `json:"path"`
	Device     string  `json:"device"`
	Removable  bool    `json:"removable"`
	Filesystem *string `json:"filesystem"`
	Options    *string `json:"options"`
}

// PBSZpool is one entry of GET /nodes/localhost/disks/zfs (ZpoolListItem).
type PBSZpool struct {
	Name   string  `json:"name"`
	Health string  `json:"health"`
	Size   uint64  `json:"size"`
	Alloc  uint64  `json:"alloc"`
	Free   uint64  `json:"free"`
	Frag   uint64  `json:"frag"`
	Dedup  float64 `json:"dedup"`
}

// PBSZpoolDetail is GET /nodes/localhost/disks/zfs/{name}: `zpool status`'s
// own fields beside the pool's device tree (zpool_details). A field zpool
// does not print is null.
type PBSZpoolDetail struct {
	Name     string         `json:"name"`
	State    *string        `json:"state"`
	Scan     *string        `json:"scan"`
	Status   *string        `json:"status"`
	Action   *string        `json:"action"`
	Errors   *string        `json:"errors"`
	Children []PBSZpoolVDev `json:"children"`
}

// PBSZpoolVDev is one device of a pool's tree: the pool's top-level vdevs
// (mirror, raidz, a disk) and the disks below them, which are its leaves.
type PBSZpoolVDev struct {
	Name     string         `json:"name"`
	State    *string        `json:"state"`
	Read     *uint64        `json:"read"`
	Write    *uint64        `json:"write"`
	Cksum    *uint64        `json:"cksum"`
	Msg      *string        `json:"msg"`
	Leaf     bool           `json:"leaf"`
	Children []PBSZpoolVDev `json:"children"`
}

// PBSDirectoryCreate is what POST /nodes/localhost/disks/directory takes.
type PBSDirectoryCreate struct {
	// Name is the datastore's name; the disk is mounted at /mnt/datastore/<name>.
	Name string
	// Disk is an unused disk's name, which is partitioned and formatted.
	Disk string
	// Filesystem is "ext4" or "xfs"; "" lets PBS take ext4.
	Filesystem string
	// AddDatastore also configures a datastore on the directory.
	AddDatastore bool
	// RemovableDatastore makes that datastore removable (PBS 3.2.12): the disk
	// is then not mounted by a unit but by the datastore.
	RemovableDatastore bool
}

// PBSZpoolCreate is what POST /nodes/localhost/disks/zfs takes.
type PBSZpoolCreate struct {
	// Name is the pool's name; it is mounted at /mnt/datastore/<name>.
	Name string
	// Devices are unused disks' names.
	Devices []string
	// RaidLevel is single, mirror, raid10, raidz, raidz2 or raidz3.
	RaidLevel string
	// Ashift is the sector size exponent, 9 to 16; nil lets PBS take 12.
	Ashift *int64
	// Compression is gzip, lz4, lzjb, zle, zstd, on or off; "" lets PBS take on.
	Compression string
	// RecordSize is "128k"-style, a power of two from 512 to 16m (PBS 4.2.11).
	RecordSize string
	// AddDatastore also configures a datastore on the pool.
	AddDatastore bool
}
