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
