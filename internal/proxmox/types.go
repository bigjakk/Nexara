package proxmox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/bigjakk/nexara/internal/pvefield"
)

// response is the standard Proxmox API envelope.
type response struct {
	Data  json.RawMessage `json:"data"`
	Total *int            `json:"total,omitempty"`
	// Active is the attribute a PBS task log answers beside data when asked for
	// test-status: whether the worker still runs (read_task_log, tasks.rs).
	Active *bool `json:"active,omitempty"`
	// Changes is the attribute some answers carry beside data: on a node's
	// network index, the diff of its staged interfaces.new.
	Changes string `json:"changes,omitempty"`
	// Digest is the one a PBS config read sets beside data (rpcenv["digest"],
	// proxmox-backup src/api2/config/sync.rs read_sync_job): the config file's
	// SHA-256, which a write sends back to be refused if the file has changed.
	Digest string `json:"digest,omitempty"`
}

// Resource type constants for GET /cluster/resources filtering.
const (
	ResourceTypeNode    = "node"
	ResourceTypeQEMU    = "qemu"
	ResourceTypeLXC     = "lxc"
	ResourceTypeStorage = "storage"
)

// NodeListEntry represents a single node from GET /nodes.
type NodeListEntry struct {
	Node           string  `json:"node"`
	Status         string  `json:"status"`
	CPU            float64 `json:"cpu"`
	MaxCPU         int     `json:"maxcpu"`
	Mem            int64   `json:"mem"`
	MaxMem         int64   `json:"maxmem"`
	Disk           int64   `json:"disk"`
	MaxDisk        int64   `json:"maxdisk"`
	Uptime         int64   `json:"uptime"`
	SSLFingerprint string  `json:"ssl_fingerprint"`
}

// NodeStatus represents the full status of a node from GET /nodes/{node}/status.
type NodeStatus struct {
	Node       string   `json:"node"`
	Uptime     int64    `json:"uptime"`
	Idle       int64    `json:"idle"` // every core's idle seconds, summed
	Kversion   string   `json:"kversion"`
	PVEVersion string   `json:"pveversion"`
	CPUInfo    CPUInfo  `json:"cpuinfo"`
	Memory     Memory   `json:"memory"`
	Swap       Memory   `json:"swap"`
	RootFS     RootFS   `json:"rootfs"`
	CPU        float64  `json:"cpu"`
	Wait       float64  `json:"wait"`
	LoadAvg    []string `json:"loadavg"`
	// BootInfo and CurrentKernel (both pve-manager 8.1.0) are nil from an
	// older node (Nodes.pm status).
	BootInfo      *NodeBootInfo `json:"boot-info,omitempty"`
	CurrentKernel *NodeKernel   `json:"current-kernel,omitempty"`
	KSM           *NodeKSM      `json:"ksm,omitempty"`
}

// NodeBootInfo is how a node booted: Mode "efi" or "legacy-bios", and on EFI
// whether Secure Boot is on, which Proxmox sends as 1 or 0 and leaves out
// when it cannot read it.
type NodeBootInfo struct {
	Mode       string   `json:"mode"`
	SecureBoot FlexBool `json:"secureboot,omitempty"`
}

// NodeKernel is the running kernel as uname reports it.
type NodeKernel struct {
	Sysname string `json:"sysname"`
	Release string `json:"release"`
	Version string `json:"version"`
	Machine string `json:"machine"`
}

// NodeKSM is the memory kernel same-page merging shares, in bytes.
type NodeKSM struct {
	Shared int64 `json:"shared"`
}

// NodeDNS represents DNS configuration from GET /nodes/{node}/dns.
type NodeDNS struct {
	Search string `json:"search"`
	DNS1   string `json:"dns1"`
	DNS2   string `json:"dns2"`
	DNS3   string `json:"dns3"`
}

// Servers is the servers that are set, comma-separated: how a node's row holds them.
func (d NodeDNS) Servers() string {
	return strings.Join(slices.DeleteFunc([]string{d.DNS1, d.DNS2, d.DNS3}, func(s string) bool { return s == "" }), ", ")
}

// NodeTime represents time configuration from GET /nodes/{node}/time.
type NodeTime struct {
	Timezone  string `json:"timezone"`
	Time      int64  `json:"time"`
	Localtime int64  `json:"localtime"`
}

// NodeSubscription represents subscription status from GET /nodes/{node}/subscription.
// Key and ServerID are the login of the enterprise repository (pve-manager
// PVE/API2/Subscription.pm write_etc_subscription) and Signature signs an
// offline key: Nexara returns none of the three (handlers.nodeSubscriptionForRead).
type NodeSubscription struct {
	Status      string  `json:"status"`
	Level       string  `json:"level"`
	Message     string  `json:"message"`
	ProductName string  `json:"productname"`
	Sockets     FlexInt `json:"sockets"`
	CheckTime   FlexInt `json:"checktime"`
	RegDate     string  `json:"regdate"`
	NextDue     string  `json:"nextduedate"`
	URL         string  `json:"url"`
	ServerID    string  `json:"serverid"`
	Key         string  `json:"key"`
	Signature   string  `json:"signature"`
}

// FlexString handles JSON fields that may be a string or a number.
type FlexString string

// UnmarshalJSON implements json.Unmarshaler for FlexString.
func (f *FlexString) UnmarshalJSON(data []byte) error {
	// Try string first
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*f = FlexString(s)
		return nil
	}
	// Try number
	var n json.Number
	if err := json.Unmarshal(data, &n); err == nil {
		*f = FlexString(n.String())
		return nil
	}
	// Null or other — treat as empty
	*f = ""
	return nil
}

// String returns the underlying string value.
func (f FlexString) String() string {
	return string(f)
}

// optionalUPID reads the data of a request that starts a task: the task's UPID,
// a JSON string starting "UPID:". Anything else (null, an object, a number, any
// other text) is "no UPID" and not an error: by the time the reply is read the change has been made, so failing
// the call would report a failure for work that was done and leave it unaudited.
type optionalUPID string

// UnmarshalJSON implements json.Unmarshaler for optionalUPID.
func (u *optionalUPID) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil || !strings.HasPrefix(s, "UPID:") {
		s = ""
	}
	*u = optionalUPID(s)
	return nil
}

// NodeDisk represents a physical disk from GET /nodes/{node}/disks/list.
type NodeDisk struct {
	DevPath string     `json:"devpath"`
	Model   string     `json:"model"`
	Serial  string     `json:"serial"`
	Size    int64      `json:"size"`
	Type    string     `json:"type"`
	Health  string     `json:"health"`
	Wearout FlexString `json:"wearout"`
	RPM     FlexInt    `json:"rpm"`
	Vendor  string     `json:"vendor"`
	WWN     string     `json:"wwn"`
	GPT     int        `json:"gpt"`
	Used    string     `json:"used"`

	// The rest of Diskmanage.pm get_disks' entry. OSDID is -1 off an OSD; on
	// one it and OSDIDList are regex captures, so they arrive as strings
	// ("3", ["3"]; Diskmanage.pm:353-357, 849-852). Journals, DB and WAL count
	// the Ceph journals, DBs and WALs the disk holds.
	Mounted   FlexBool  `json:"mounted"`
	OSDID     FlexInt   `json:"osdid"`
	OSDIDList []FlexInt `json:"osdid-list"`
	Transport string    `json:"transport"` // sata, sas, usb, nvme…; not sent before Proxmox VE 9.3
	ByIDLink  string    `json:"by_id_link"`
	Parent    string    `json:"parent"` // a partition's disk, with include-partitions
	Journals  FlexInt   `json:"journals"`
	DB        FlexInt   `json:"db"`
	WAL       FlexInt   `json:"wal"`
}

// DiskSMARTData represents S.M.A.R.T. data from GET /nodes/{node}/disks/smart.
type DiskSMARTData struct {
	Health     string           `json:"health"`
	Type       string           `json:"type"`
	Text       string           `json:"text"`
	Attributes []SMARTAttribute `json:"attributes,omitempty"`
}

// SMARTAttribute represents a single S.M.A.R.T. attribute.
//
// ID is a FlexInt, the rest of the numbers are plain ints, and that split
// mirrors PVE exactly: Diskmanage.pm's get_smart_data builds value, worst
// and threshold with "+ 0" so they serialise as JSON numbers, but assigns
// the ID# capture straight across, so it serialises as a space-padded
// string ("  1"). Decoding it as an int is what made this endpoint 500.
type SMARTAttribute struct {
	ID        FlexInt `json:"id"`
	Name      string  `json:"name"`
	Value     int     `json:"value"`
	Worst     int     `json:"worst"`
	Threshold int     `json:"threshold"`
	Raw       string  `json:"raw"`
	Flags     string  `json:"flags"`
}

// ZFSPool represents a ZFS pool from GET /nodes/{node}/disks/zfs.
type ZFSPool struct {
	Name   string  `json:"name"`
	Size   int64   `json:"size"`
	Alloc  int64   `json:"alloc"`
	Free   int64   `json:"free"`
	Frag   int     `json:"frag"`
	Dedup  float64 `json:"dedup"`
	Health string  `json:"health"`
}

// CreateZFSPoolParams are the parameters for creating a ZFS pool.
type CreateZFSPoolParams struct {
	Name        string
	RaidLevel   string // single, mirror, raid10, raidz, raidz2, raidz3, draid, draid2, draid3
	Devices     string // comma-separated device paths
	Compression string // on, off, lz4, lzjb, zle, gzip, zstd
	Ashift      int    // 9 to 16; 0 sends none, and Proxmox uses 12
	DraidConfig string // data=N,spares=M; sent only when set
	AddStorage  bool   // also add the pool as a zfspool storage
}

// lvmVGRaw matches the Proxmox JSON for GET /nodes/{node}/disks/lvm children.
type lvmVGRaw struct {
	Name     string     `json:"name"`
	Size     int64      `json:"size"`
	Free     int64      `json:"free"`
	LVCount  int        `json:"lvcount"`
	Children []lvmPVRaw `json:"children,omitempty"`
	Leaf     int        `json:"leaf"`
}

type lvmPVRaw struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Free int64  `json:"free"`
	Leaf int    `json:"leaf"`
}

// LVMVolumeGroup is the normalized representation returned to the frontend.
type LVMVolumeGroup struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Free    int64  `json:"free"`
	PVCount int    `json:"pv_count"`
	LVCount int    `json:"lv_count"`
	// PVs are the group's physical volumes, Proxmox's children of the group
	// (pve-storage API2/Disks/LVM.pm index).
	PVs []LVMPhysicalVolume `json:"pvs"`
}

// LVMPhysicalVolume is one physical volume of an LVM volume group: its
// device, its size and what of it no logical volume holds, in bytes.
type LVMPhysicalVolume struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Free int64  `json:"free"`
}

// CreateLVMParams are the parameters for creating an LVM volume group.
type CreateLVMParams struct {
	Name       string
	Device     string
	AddStorage bool
}

// LVMThinPool represents an LVM thin pool from GET /nodes/{node}/disks/lvmthin.
type LVMThinPool struct {
	LV           string  `json:"lv"`
	VG           string  `json:"vg"`
	LVSize       int64   `json:"lv_size"`
	Used         int64   `json:"used"`
	MetadataSize int64   `json:"metadata_size"`
	MetadataUsed int64   `json:"metadata_used"`
	DataPercent  float64 `json:"data_percent"`
}

// CreateLVMThinParams are the parameters for creating an LVM thin pool.
type CreateLVMThinParams struct {
	Name       string
	Device     string
	AddStorage bool
}

// DirectoryEntry represents a directory from GET /nodes/{node}/disks/directory.
type DirectoryEntry struct {
	Path     string `json:"path"`
	Device   string `json:"device"`
	Type     string `json:"type"`
	Options  string `json:"options"`
	UnitFile string `json:"unitfile"`
}

// CreateDirectoryParams are the parameters for creating a directory storage.
type CreateDirectoryParams struct {
	Device     string
	Name       string
	Filesystem string // ext4, xfs
	AddStorage bool
}

// NodeService represents a service from GET /nodes/{node}/services.
type NodeService struct {
	Service string `json:"service"`
	Name    string `json:"name"`
	Desc    string `json:"desc"`
	State   string `json:"state"`
	// UnitState is systemd's UnitFileState ("enabled", "masked", …), or
	// "not-found" for a unit that is not installed; ActiveState is systemd's
	// ActiveState (pve-manager PVE/API2/Services.pm $service_state).
	UnitState   string `json:"unit-state,omitempty"`
	ActiveState string `json:"active-state,omitempty"`
}

// SyslogEntry represents a single syslog line from GET /nodes/{node}/syslog.
type SyslogEntry struct {
	N int    `json:"n"`
	T string `json:"t"`
}

// CPUInfo represents CPU information from a node status response. Cores is
// the physical cores of every socket together and CPUs the logical CPUs; there
// is no thread count (pve-common ProcFSTools.pm read_cpuinfo).
type CPUInfo struct {
	Cores   int        `json:"cores"`
	CPUs    int        `json:"cpus"`
	MHz     FlexString `json:"mhz"`
	Model   string     `json:"model"`
	Sockets int        `json:"sockets"`
	Flags   string     `json:"flags"`
}

// ThreadsPerCore is CPUs ÷ Cores, or 0 where that is not a thread count: CPUs
// that do not divide evenly (cores with different thread counts), and a node
// whose /proc/cpuinfo names no cores (arm64), for which Proxmox answers
// cores 1 (read_cpuinfo's `|| 1`), so that every CPU would read as a thread
// of one core. A single core with two threads is still read as 2.
func (ci CPUInfo) ThreadsPerCore() int {
	if ci.Cores <= 0 || ci.CPUs%ci.Cores != 0 || (ci.Cores == 1 && ci.CPUs > 2) {
		return 0
	}
	return ci.CPUs / ci.Cores
}

// Memory represents memory usage from a node status response.
type Memory struct {
	Total int64 `json:"total"`
	Used  int64 `json:"used"`
	Free  int64 `json:"free"`
	// Available is MemAvailable, sent for memory (not swap) from pve-manager 9.0.
	Available int64 `json:"available,omitempty"`
}

// RootFS represents root filesystem usage from a node status response.
type RootFS struct {
	Total int64 `json:"total"`
	Used  int64 `json:"used"`
	Free  int64 `json:"free"`
	Avail int64 `json:"avail"`
}

// VirtualMachine represents a QEMU VM from GET /nodes/{node}/qemu.
type VirtualMachine struct {
	VMID      int     `json:"vmid"`
	Name      string  `json:"name"`
	Status    string  `json:"status"`
	QMPStatus string  `json:"qmpstatus"`
	Lock      string  `json:"lock"`
	Node      string  `json:"node"`
	CPU       float64 `json:"cpu"`
	CPUs      int     `json:"cpus"`
	Mem       int64   `json:"mem"`
	MaxMem    int64   `json:"maxmem"`
	Disk      int64   `json:"disk"`
	MaxDisk   int64   `json:"maxdisk"`
	Uptime    int64   `json:"uptime"`
	NetIn     int64   `json:"netin"`
	NetOut    int64   `json:"netout"`
	DiskRead  int64   `json:"diskread"`
	DiskWrite int64   `json:"diskwrite"`
	PID       int     `json:"pid"`
	Template  int     `json:"template"`
	Tags      string  `json:"tags"`
	// MemHost is the memory the QEMU process holds on the node (PVE 9's
	// memhost; 0 before), which Mem understates when the guest reports its own.
	MemHost int64 `json:"memhost"`
	// BalloonInfo is present only in a running VM's full status
	// (qemu?full=1, status/current) when it has a balloon device.
	BalloonInfo *BalloonInfo `json:"ballooninfo,omitempty"`
	GuestPressure
}

// BalloonInfo is the balloon device's part of a VM's full status. TotalMem and
// FreeMem are the guest driver's own statistics: absent until the driver
// sends them, and never sent by a guest without one. They stay raw because
// only their presence is read, and a value of an unexpected type must not
// fail the whole VM list that sync, DRS and rolling updates decode.
type BalloonInfo struct {
	TotalMem json.RawMessage `json:"total_mem,omitempty"`
	FreeMem  json.RawMessage `json:"free_mem,omitempty"`
}

// GuestReportsMemory reports whether Mem is the guest's own figure. PVE sets
// it to total_mem minus free_mem exactly when both are defined (qemu-server
// vmstatus); otherwise Mem is the host's view, the memory the QEMU process
// holds on the node, which can exceed MaxMem.
func (vm VirtualMachine) GuestReportsMemory() bool {
	defined := func(raw json.RawMessage) bool { return len(raw) > 0 && string(raw) != "null" }
	return vm.BalloonInfo != nil && defined(vm.BalloonInfo.TotalMem) && defined(vm.BalloonInfo.FreeMem)
}

// EffectiveStatus returns the real VM status by checking qmpstatus.
// Proxmox reports status="running" + qmpstatus="paused" for suspended VMs.
func (vm VirtualMachine) EffectiveStatus() string {
	if vm.Status == "running" && vm.QMPStatus == "paused" {
		return "suspended"
	}
	return vm.Status
}

// Container represents an LXC container from GET /nodes/{node}/lxc.
type Container struct {
	VMID      int     `json:"vmid"`
	Name      string  `json:"name"`
	Status    string  `json:"status"`
	Lock      string  `json:"lock"`
	Node      string  `json:"node"`
	CPU       float64 `json:"cpu"`
	CPUs      CeilInt `json:"cpus"`
	Mem       int64   `json:"mem"`
	MaxMem    int64   `json:"maxmem"`
	Disk      int64   `json:"disk"`
	MaxDisk   int64   `json:"maxdisk"`
	Swap      int64   `json:"swap"`
	MaxSwap   int64   `json:"maxswap"`
	Uptime    int64   `json:"uptime"`
	NetIn     int64   `json:"netin"`
	NetOut    int64   `json:"netout"`
	DiskRead  int64   `json:"diskread"`
	DiskWrite int64   `json:"diskwrite"`
	PID       int     `json:"pid"`
	Template  int     `json:"template"`
	Tags      string  `json:"tags"`
	GuestPressure
}

// ClusterResource represents a resource from GET /cluster/resources.
// This is polymorphic — the Type field determines which fields are populated.
type ClusterResource struct {
	ID         string  `json:"id"`
	Type       string  `json:"type"`
	Node       string  `json:"node"`
	Status     string  `json:"status"`
	Name       string  `json:"name"`
	VMID       int     `json:"vmid,omitempty"`
	CPU        float64 `json:"cpu,omitempty"`
	MaxCPU     CeilInt `json:"maxcpu,omitempty"`
	Mem        int64   `json:"mem,omitempty"`
	MaxMem     int64   `json:"maxmem,omitempty"`
	Disk       int64   `json:"disk,omitempty"`
	MaxDisk    int64   `json:"maxdisk,omitempty"`
	Uptime     int64   `json:"uptime,omitempty"`
	Template   int     `json:"template,omitempty"`
	HAState    string  `json:"hastate,omitempty"`
	Lock       string  `json:"lock,omitempty"`
	Pool       string  `json:"pool,omitempty"`
	Tags       string  `json:"tags,omitempty"`
	Storage    string  `json:"storage,omitempty"`
	PluginType string  `json:"plugintype,omitempty"`
	// UID and RTime are a guest's identity from Proxmox VE 9.3, the members of
	// its config's meta (pve-manager PVE/API2/Cluster.pm, PVE/GuestIdentity.pm):
	// a uid Proxmox keeps across restores and migrations, and when the guest got
	// it in this cluster, in milliseconds since the epoch. Absent without one.
	UID   string `json:"uid,omitempty"`
	RTime int64  `json:"rtime,omitempty"`
}

// qemuRunStates is QEMU's RunState enum (qapi/run-state.json) without "running"
// and "paused", which GuestStatus handles itself.
var qemuRunStates = map[string]bool{
	"debug": true, "inmigrate": true, "internal-error": true, "io-error": true,
	"postmigrate": true, "prelaunch": true, "finish-migrate": true, "restore-vm": true,
	"save-vm": true, "shutdown": true, "suspended": true, "watchdog": true,
	"guest-panicked": true, "colo": true,
}

// GuestStatus is the status the inventory stores for a /cluster/resources
// guest: what EffectiveStatus stores for the same VM. pvestatd reports a running
// QEMU guest's qmpstatus there (`$d->{qmpstatus} || $d->{status}`), where the
// node's list reports "running" plus the qmpstatus. So "paused" is stored as
// "suspended", and any other run state (a backup of a stopped VM runs it in
// "prelaunch") as "running". The fast sync and the slow pass write the same
// row: if they disagreed, the row would flip on every pass and publish a status
// change each time.
func (r ClusterResource) GuestStatus() string {
	if r.Type != "qemu" {
		return r.Status
	}
	switch {
	case r.Status == "paused":
		return "suspended"
	case qemuRunStates[r.Status]:
		return "running"
	}
	return r.Status
}

// haltedRunStates are the QEMU run states (qapi/run-state.json) in which the
// VM's process is up and holds its memory while its vCPUs do not run, other
// than "paused", which is the "suspended" status itself. A VM in one keeps the
// status "running", for everything that drains, counts or places running
// guests, and carries the state beside it (RunState). The transient states
// (prelaunch, inmigrate, postmigrate, finish-migrate, save-vm, restore-vm,
// colo) are left out: they pass on their own.
var haltedRunStates = map[string]bool{
	"io-error": true, "suspended": true, "watchdog": true, "guest-panicked": true,
	"shutdown": true, "internal-error": true, "debug": true,
}

// RunState is the halted QEMU run state of a running VM, from its qmpstatus
// (query-status, qemu-server vmstatus with full=1), or "" when it is not
// halted. QEMU's "suspended" is S3 sleep, unlike the status "suspended".
func (vm VirtualMachine) RunState() string {
	if vm.Status == "running" && haltedRunStates[vm.QMPStatus] {
		return vm.QMPStatus
	}
	return ""
}

// RunState is the halted QEMU run state of a /cluster/resources VM, or "".
// The listing's status is the same qmpstatus (pvestatd stores
// `$d->{qmpstatus} || $d->{status}`), so it agrees with the slow pass's
// VirtualMachine.RunState, one pvestatd cycle later.
func (r ClusterResource) RunState() string {
	if r.Type == "qemu" && haltedRunStates[r.Status] {
		return r.Status
	}
	return ""
}

// GuestCPU is a guest's CPU: the list's reading, or resources (pvestatd's
// /cluster/resources figure) when a running guest lists exactly 0, as every
// running guest does from a fresh pveproxy worker with no earlier reading in
// vmstatus's cache. resources lags, so a stopped guest's can predate the stop.
func GuestCPU(running bool, listed, resources float64) float64 {
	if running && listed == 0 && resources > 0 {
		return resources
	}
	return listed
}

// StoragePool represents a storage pool from GET /nodes/{node}/storage.
type StoragePool struct {
	Storage  string  `json:"storage"`
	Type     string  `json:"type"`
	Content  string  `json:"content"`
	Active   int     `json:"active"`
	Enabled  int     `json:"enabled"`
	Shared   int     `json:"shared"`
	Total    int64   `json:"total"`
	Used     int64   `json:"used"`
	Avail    int64   `json:"avail"`
	UsedFrac float64 `json:"used_fraction"`
}

// NodeStorage is one storage as GET /nodes/{node}/storage lists it with
// format=1 (pve-storage API2/Storage/Status.pm index, Storage.pm storage_info).
type NodeStorage struct {
	StoragePool
	// Formats is what a new volume on the storage may take: Proxmox's formats
	// (libpve-storage-perl 9.0.14) or, before it, its format tuple
	// [{format: 1, …}, default]. Nil when neither came: format was not asked,
	// or the storage is disabled.
	Formats *StorageFormats
	// SelectExisting is set where a volume is picked from those that exist
	// rather than created (an iSCSI LUN).
	SelectExisting bool
}

// StorageFormats is the formats a storage takes for a new volume, sorted, and
// the one it uses when none is asked for.
type StorageFormats struct {
	Supported []string `json:"supported"`
	Default   string   `json:"default"`
}

// UnmarshalJSON reads formats or, from a node older than libpve-storage-perl
// 9.0.14, the format tuple, into one shape.
func (n *NodeStorage) UnmarshalJSON(b []byte) error {
	var base StoragePool
	if err := json.Unmarshal(b, &base); err != nil {
		return err
	}
	var extra struct {
		Formats        *StorageFormats `json:"formats"`
		Format         json.RawMessage `json:"format"`
		SelectExisting FlexBool        `json:"select_existing"`
	}
	if err := json.Unmarshal(b, &extra); err != nil {
		return err
	}
	*n = NodeStorage{StoragePool: base, Formats: extra.Formats, SelectExisting: bool(extra.SelectExisting)}
	var tuple []json.RawMessage
	if n.Formats == nil && json.Unmarshal(extra.Format, &tuple) == nil && len(tuple) == 2 {
		var valid map[string]FlexBool
		var def string
		if json.Unmarshal(tuple[0], &valid) == nil && json.Unmarshal(tuple[1], &def) == nil {
			f := &StorageFormats{Default: def, Supported: []string{}}
			for format, ok := range valid {
				if ok {
					f.Supported = append(f.Supported, format)
				}
			}
			sort.Strings(f.Supported)
			n.Formats = f
		}
	}
	return nil
}

// FlexInt handles Proxmox fields that may be returned as either a JSON number
// or a quoted string (e.g. port: 5900 vs port: "5900").
type FlexInt int

func (fi *FlexInt) UnmarshalJSON(b []byte) error {
	// Try number first.
	var n int
	if err := json.Unmarshal(b, &n); err == nil {
		*fi = FlexInt(n)
		return nil
	}
	// Try string.
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		// Trim before parsing: PVE pads some numeric strings to a fixed
		// column width. A SMART attribute id arrives as "  1" / " 12" /
		// "194" because Diskmanage.pm captures smartctl's three-character
		// ID# column verbatim and, unlike value/worst/threshold, never
		// coerces it with "+ 0". strconv.Atoi rejects surrounding spaces,
		// so without the trim every id below 100 would fall through to the
		// non-numeric branch and silently decode as 0.
		parsed, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			// Non-numeric string (e.g. CRUSH tree node names) — default to 0.
			*fi = 0
			return nil
		}
		*fi = FlexInt(parsed)
		return nil
	}
	return fmt.Errorf("FlexInt: cannot unmarshal %s", string(b))
}

// CeilInt is a Proxmox CPU count that is normally a JSON number but is a
// fraction (0.5) for a container with a fractional cpulimit and no cores, and
// may be a numeric string. It rounds up so a fractional allotment counts as a
// CPU; anything unreadable is 0, never an error.
type CeilInt int

func (c *CeilInt) UnmarshalJSON(b []byte) error {
	var f float64
	if err := json.Unmarshal(b, &f); err != nil {
		var s string
		if json.Unmarshal(b, &s) != nil {
			*c = 0
			return nil
		}
		f, err = strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			*c = 0
			return nil
		}
	}
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > math.MaxInt32 {
		*c = 0
		return nil
	}
	*c = CeilInt(math.Ceil(f))
	return nil
}

// SemicolonList is a Proxmox ";"-separated list that GET /cluster/options reads
// back as a JSON array (registered-tags) but is written as a string. It is held
// as the joined string; anything else decodes to empty, never an error.
type SemicolonList string

func (l *SemicolonList) UnmarshalJSON(b []byte) error {
	var arr []string
	if json.Unmarshal(b, &arr) == nil {
		*l = SemicolonList(strings.Join(arr, ";"))
		return nil
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		*l = SemicolonList(s)
		return nil
	}
	*l = ""
	return nil
}

// FlexBool decodes a Proxmox boolean that may arrive as 0/1, true/false, or
// "0"/"1", or "on"/"off" and "yes"/"no", depending on the endpoint and PVE release.
type FlexBool bool

func (fb *FlexBool) UnmarshalJSON(b []byte) error {
	var n int
	if err := json.Unmarshal(b, &n); err == nil {
		*fb = n != 0
		return nil
	}
	var v bool
	if err := json.Unmarshal(b, &v); err == nil {
		*fb = FlexBool(v)
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		// ParseBool covers "1"/"0"/"true"/"false"/"t"/"f"; anything else is
		// treated as false rather than failing the surrounding response.
		// on/off and yes/no too, as proxmox-serde's deserialize_bool reads them
		// (a bridge port's flags arrive so: pve-common Network/Interfaces.pm).
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "on", "yes":
			*fb = true
			return nil
		case "off", "no":
			*fb = false
			return nil
		}
		parsed, err := strconv.ParseBool(s)
		*fb = FlexBool(err == nil && parsed)
		return nil
	}
	return fmt.Errorf("FlexBool: cannot unmarshal %s", string(b))
}

// OptFloat is a Proxmox number that may be absent, arrive as a JSON number, or
// arrive as a numeric string: the pressure stall figures are regex captures on
// PVE's side and serialize either way. Set is false for a missing or null
// value and for anything that is not a finite number — one odd figure must not
// fail the VM list that sync, DRS and rolling updates all decode, and a NaN
// stored in a REAL column would make every later max() over it unencodable.
type OptFloat struct {
	Value float64
	Set   bool
}

func (f *OptFloat) UnmarshalJSON(b []byte) error {
	*f = OptFloat{}
	if string(b) == "null" {
		return nil
	}
	var n float64
	if err := json.Unmarshal(b, &n); err != nil {
		var s string
		if json.Unmarshal(b, &s) != nil {
			return nil
		}
		if n, err = strconv.ParseFloat(strings.TrimSpace(s), 64); err != nil {
			return nil
		}
	}
	if !math.IsNaN(n) && !math.IsInf(n, 0) {
		*f = OptFloat{Value: n, Set: true}
	}
	return nil
}

// MarshalJSON writes the number, or null when unset. A value receiver, so a
// struct holding one marshals it the same whether or not it is addressable —
// collector tests serve marshalled guest lists as their fake PVE.
func (f OptFloat) MarshalJSON() ([]byte, error) {
	if !f.Set {
		return []byte("null"), nil
	}
	return json.Marshal(f.Value)
}

// Ptr is the value, or nil when unset.
func (f OptFloat) Ptr() *float64 {
	if !f.Set {
		return nil
	}
	v := f.Value
	return &v
}

// GuestPressure is a guest's pressure stall information (PSI) as Proxmox VE 9
// reports it in the guest lists: the percent of the last ten seconds in which
// the guest's tasks waited on CPU, IO or memory — "some" when at least one task
// waited, "full" when every non-idle task did. Unset on Proxmox VE 8 and for a
// stopped guest. The LXC list's schema leaves CPU "full" out, but PVE sends it
// for containers too.
type GuestPressure struct {
	PressureCPUSome    OptFloat `json:"pressurecpusome"`
	PressureCPUFull    OptFloat `json:"pressurecpufull"`
	PressureIOSome     OptFloat `json:"pressureiosome"`
	PressureIOFull     OptFloat `json:"pressureiofull"`
	PressureMemorySome OptFloat `json:"pressurememorysome"`
	PressureMemoryFull OptFloat `json:"pressurememoryfull"`
}

// NodeRRDEntry is one step of GET /nodes/{node}/rrddata: the node's RRD
// averaged (or maxed, per cf) over the step ending at Time. Only the pressure
// stall series are read; PVE leaves a key out for a step with no value, and
// Proxmox VE 8's RRD has no pressure series at all.
type NodeRRDEntry struct {
	Time               float64  `json:"time"`
	PressureCPUSome    OptFloat `json:"pressurecpusome"`
	PressureIOSome     OptFloat `json:"pressureiosome"`
	PressureIOFull     OptFloat `json:"pressureiofull"`
	PressureMemorySome OptFloat `json:"pressurememorysome"`
	PressureMemoryFull OptFloat `json:"pressurememoryfull"`
}

// HasPressure reports whether the step carries any pressure value.
func (e NodeRRDEntry) HasPressure() bool {
	return e.PressureCPUSome.Set || e.PressureIOSome.Set || e.PressureIOFull.Set ||
		e.PressureMemorySome.Set || e.PressureMemoryFull.Set
}

// TermProxyResponse holds the response from a termproxy or vncproxy POST request.
type TermProxyResponse struct {
	Port     FlexInt `json:"port"`
	Ticket   string  `json:"ticket"`
	UPID     string  `json:"upid"`
	User     string  `json:"user"`
	Password string  `json:"password,omitempty"`
}

// CloneParams holds parameters for a VM clone operation.
type CloneParams struct {
	NewID   int    `json:"newid"`
	Name    string `json:"name,omitempty"`
	Target  string `json:"target,omitempty"`
	Full    bool   `json:"full,omitempty"`
	Storage string `json:"storage,omitempty"`
	// SnapName clones from that snapshot instead of the current state. Proxmox
	// refuses a full clone of a running container without one.
	SnapName string `json:"snapname,omitempty"`
	// Pool adds the new guest to that resource pool.
	Pool string `json:"pool,omitempty"`
	// Description is the new guest's notes.
	Description string `json:"description,omitempty"`
	// BWLimit caps the disk copy in KiB/s, in place of the clone limit of the
	// datacenter or storage; 0 is no limit.
	BWLimit *int `json:"bwlimit,omitempty"`
	// Format is a VM full clone's disk format (raw, qcow2, vmdk). Proxmox
	// refuses it for a linked clone.
	Format string `json:"format,omitempty"`
}

// setNewGuestOptions adds what both guest kinds' clones take for the new
// guest, each only when set.
func (p CloneParams) setNewGuestOptions(form url.Values) {
	if p.Pool != "" {
		form.Set("pool", p.Pool)
	}
	if p.Description != "" {
		form.Set("description", p.Description)
	}
	if p.BWLimit != nil {
		form.Set("bwlimit", strconv.Itoa(*p.BWLimit))
	}
}

// VMPowerParams are the optional parameters of a VM power action, each sent
// only when set: overrule-shutdown on a stop, forceStop and timeout on a
// shutdown, timeout on a reboot, and todisk and statestorage on a suspend
// (qemu-server's status routes).
type VMPowerParams struct {
	// OverruleShutdown aborts the guest's running qmshutdown tasks first
	// (qemu-server 8.1.2).
	OverruleShutdown bool
	// ForceStop stops the VM if the shutdown times out.
	ForceStop bool
	// Timeout is how long Proxmox waits, in seconds.
	Timeout *int
	// ToDisk suspends to disk: Proxmox's Hibernate. The VM's state is saved
	// to a vmstate volume and it stops; a start resumes it.
	ToDisk bool
	// StateStorage is the storage for that state; Proxmox picks one without it.
	StateStorage string
	// Debug is a container start's debug: true prints LXC's debug log into the
	// start task's log, nil follows the container's config (pve-container's
	// vm_start). A container's only: qemu-server's start has none.
	Debug *bool
}

// form is the request's form, or nil when nothing is set, so a plain action
// is the same request as before.
func (p VMPowerParams) form() url.Values {
	form := url.Values{}
	if p.OverruleShutdown {
		form.Set("overrule-shutdown", "1")
	}
	if p.Debug != nil {
		form.Set("debug", boolToPVE(*p.Debug))
	}
	if p.ForceStop {
		form.Set("forceStop", "1")
	}
	if p.Timeout != nil {
		form.Set("timeout", strconv.Itoa(*p.Timeout))
	}
	if p.ToDisk {
		form.Set("todisk", "1")
	}
	if p.StateStorage != "" {
		form.Set("statestorage", p.StateStorage)
	}
	if len(form) == 0 {
		return nil
	}
	return form
}

// DestroyParams holds the optional flags of a VM or CT destroy, the two the
// Proxmox GUI's remove window offers. Both default to off.
type DestroyParams struct {
	// Purge also removes the guest from replication, HA and backup jobs; without
	// it Proxmox refuses to destroy an HA-managed or replicated guest.
	Purge bool
	// DestroyUnreferencedDisks deletes disks the guest owns on any storage but
	// its config no longer references.
	DestroyUnreferencedDisks bool
}

// query is the destroy's query string, with a flag only when it is set.
func (d DestroyParams) query() string {
	q := url.Values{}
	if d.Purge {
		q.Set("purge", "1")
	}
	if d.DestroyUnreferencedDisks {
		q.Set("destroy-unreferenced-disks", "1")
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

// MigrateParams holds parameters for a CT/VM migration operation.
type MigrateParams struct {
	Target string `json:"target"`
	// Online is a VM's live migration and a container's restart migration
	// (restart): LXC has no live migration.
	Online bool `json:"online,omitempty"`
	// BWLimit, when set, overrides the transfer's limit in KiB/s. 0 lifts the
	// configured limits for a token that may change them, which apply
	// otherwise (pve-storage get_bandwidth_limit).
	BWLimit *int `json:"bwlimit,omitempty"`

	// The rest are each sent only when set. WithLocalDisks and
	// WithConntrackState exist only on a VM's migrate (qemu-server), Timeout
	// only on a container's (pve-container): the other kind never sends them.
	//
	// WithLocalDisks lets a running VM's local disks move with it; without it
	// Proxmox refuses to live-migrate one that has any.
	WithLocalDisks bool `json:"with-local-disks,omitempty"`
	// TargetStorage is where the guest's volumes on local storage go (a VM's
	// targetstorage, a container's target-storage); empty keeps each on a
	// storage of the same name on the target.
	TargetStorage string `json:"targetstorage,omitempty"`
	// WithConntrackState moves the VM's conntrack entries along
	// (CapNodeMigrateConntrack, on both nodes).
	WithConntrackState bool `json:"with-conntrack-state,omitempty"`
	// SkipConfigCheck skips the check that the target can parse the guest's
	// config (CapNodeMigrateSkipConfigCheck, on the source).
	SkipConfigCheck bool `json:"skip-config-check,omitempty"`
	// Timeout is how long a container's restart migration waits for it to shut
	// down, in seconds; Proxmox waits 180 without it.
	Timeout *int `json:"timeout,omitempty"`
}

// MigratePreconditions is the answer of GET /nodes/{node}/qemu|lxc/{vmid}/migrate
// (migrate_vm_precondition): what a migration of the guest would meet. Only what
// Nexara reads is decoded.
type MigratePreconditions struct {
	Running FlexBool `json:"running"`
	// HasDBusVMState is whether the source node can carry the VM's conntrack
	// state (qemu-server's dbus-vmstate helper); a container's answer has none.
	HasDBusVMState FlexBool `json:"has-dbus-vmstate"`
	// LocalDisks are the VM's volumes on storage that is not shared, CD/DVD
	// drives and unused or snapshot-only volumes included. A container has none.
	LocalDisks []MigrateLocalDisk `json:"local_disks"`
	// NotAllowedNodes says why each node Proxmox refuses is refused: a VM's
	// not_allowed_nodes, a container's not-allowed-nodes.
	NotAllowedNodes MigrateRefusals `json:"not_allowed_nodes"`
	// AllowedNodes is a VM's allowed_nodes: every node Proxmox's Migrate window
	// offers a stopped VM (Migrate.js l.330). A node refused for a key Nexara
	// does not decode is not in it.
	AllowedNodes MigrateAllowedNodes `json:"allowed_nodes"`
}

// MigrateAllowedNodes is allowed_nodes; Known is false when the answer has none
// (a container's) or it is not a list of names, so nothing is read from it.
type MigrateAllowedNodes struct {
	Nodes []string
	Known bool
}

// UnmarshalJSON never fails: a value that is not a list of strings is unknown.
func (a *MigrateAllowedNodes) UnmarshalJSON(b []byte) error {
	var nodes []string
	if json.Unmarshal(b, &nodes) != nil || nodes == nil {
		*a = MigrateAllowedNodes{}
		return nil
	}
	*a = MigrateAllowedNodes{Nodes: nodes, Known: true}
	return nil
}

// MigrateRefusals is a preconditions answer's refused nodes, keyed by node. The
// data was keyed by node on 9.2 as well, but 9.2's schema put the reasons at
// the top level, so each value is read on its own and one that is not an
// object, naming no node, is skipped. qemu-server lists every other node, an
// allowed one as {} (check_local_storage_availability), so an empty object is
// no refusal: Proxmox allows a node for which nothing came up.
type MigrateRefusals map[string]MigrateNodeRefusal

// UnmarshalJSON reads what it can: anything but an object is no refusals, and a
// node's object it cannot read is a refusal with no reason it knows.
func (r *MigrateRefusals) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		*r = nil
		return nil
	}
	out := make(MigrateRefusals, len(raw))
	for node, v := range raw {
		var fields map[string]json.RawMessage
		if json.Unmarshal(v, &fields) != nil || len(fields) == 0 {
			continue
		}
		var reason MigrateNodeRefusal
		if json.Unmarshal(v, &reason) != nil {
			reason = MigrateNodeRefusal{}
		}
		out[node] = reason
	}
	*r = out
	return nil
}

// MigrateNodeRefusal is why a migration to one node is refused.
type MigrateNodeRefusal struct {
	UnavailableStorages  []string            `json:"unavailable_storages"`
	UnavailableResources []string            `json:"unavailable-resources"`
	BlockingHAResources  []MigrateBlockingHA `json:"blocking-ha-resources"`
	// GuestIdentityUnsupported (PVE 9.3): the node's version would drop the
	// guest's uid.
	GuestIdentityUnsupported *MigrateIdentityRefusal `json:"guest-identity-unsupported"`
}

// MigrateBlockingHA is an HA resource that keeps the guest off a node; Cause is
// node-affinity or resource-affinity.
type MigrateBlockingHA struct {
	SID   string `json:"sid"`
	Cause string `json:"cause"`
}

// MigrateIdentityRefusal is the version a node reports and the one the guest's
// identity needs.
type MigrateIdentityRefusal struct {
	Version         string `json:"version"`
	RequiredVersion string `json:"required-version"`
}

// MigrateLocalDisk is one of MigratePreconditions.LocalDisks.
type MigrateLocalDisk struct {
	VolID  string   `json:"volid"`
	CDROM  FlexBool `json:"cdrom"`
	Unused FlexBool `json:"is_unused"`
	// VMState marks the volume of a suspended state (a vmstate key or a
	// snapshot's), which needs vm-state content on its target storage.
	VMState FlexBool `json:"is_vmstate"`
}

// LiveLocalDisks reports whether a migration now moves local disks of a running
// VM: one that runs and has a local volume other than a CD/DVD drive. That is
// when Proxmox's Migrate window sends with-local-disks and offers a target
// storage, and when a live migration without it is refused.
func (p *MigratePreconditions) LiveLocalDisks() bool {
	if p == nil || !bool(p.Running) {
		return false
	}
	for _, d := range p.LocalDisks {
		if !d.CDROM {
			return true
		}
	}
	return false
}

// TaskStatus represents the status of an async Proxmox task.
type TaskStatus struct {
	Status     string `json:"status"`
	ExitStatus string `json:"exitstatus"`
	Type       string `json:"type"`
	UPID       string `json:"upid"`
	Node       string `json:"node"`
	PID        int    `json:"pid"`
	StartTime  int64  `json:"starttime"`
}

// TaskLogEntry represents a single line from the Proxmox task log.
type TaskLogEntry struct {
	N int    `json:"n"`
	T string `json:"t"`
}

// StorageConfig represents the full configuration of a storage pool from GET /storage/{storage}.
// Fields are optional because they vary by storage type.
// Some fields are shared across types (e.g. "pool" is used by both zfspool and rbd).
type StorageConfig struct {
	Storage string `json:"storage"`
	Type    string `json:"type"`
	Content string `json:"content,omitempty"`
	Nodes   string `json:"nodes,omitempty"`
	Disable int    `json:"disable,omitempty"`
	Shared  int    `json:"shared,omitempty"`
	Digest  string `json:"digest,omitempty"`

	// dir / btrfs
	Path         string `json:"path,omitempty"`
	Mkdir        int    `json:"mkdir,omitempty"`
	IsMountpoint string `json:"is_mountpoint,omitempty"`

	// nfs / cifs / glusterfs / pbs
	Server  string `json:"server,omitempty"`
	Export  string `json:"export,omitempty"`
	Options string `json:"options,omitempty"`

	// cifs/smb
	Share      string `json:"share,omitempty"`
	Username   string `json:"username,omitempty"` // also used by rbd/cephfs/pbs
	Domain     string `json:"domain,omitempty"`
	SMBVersion string `json:"smbversion,omitempty"`
	Password   string `json:"password,omitempty"` // cifs / pbs

	// lvm / lvmthin
	VGName     string `json:"vgname,omitempty"`
	BaseVolume string `json:"base,omitempty"`
	SafeRemove int    `json:"saferemove,omitempty"`
	ThinPool   string `json:"thinpool,omitempty"`

	// zfspool / rbd / cephfs
	Pool      string `json:"pool,omitempty"`
	BlockSize string `json:"blocksize,omitempty"`
	Sparse    int    `json:"sparse,omitempty"`

	// iscsi
	Portal string `json:"portal,omitempty"`
	Target string `json:"target,omitempty"`

	// cephfs / rbd
	MonHost   string `json:"monhost,omitempty"`
	KRBD      int    `json:"krbd,omitempty"`
	Fuse      int    `json:"fuse,omitempty"`
	Subdir    string `json:"subdir,omitempty"`
	FSName    string `json:"fs-name,omitempty"`
	Keyring   string `json:"keyring,omitempty"`
	Namespace string `json:"namespace,omitempty"`

	// glusterfs
	Server2   string `json:"server2,omitempty"`
	Volume    string `json:"volume,omitempty"`
	Transport string `json:"transport,omitempty"`

	// pbs
	Datastore      string  `json:"datastore,omitempty"`
	Port           FlexInt `json:"port,omitempty"` // the PBS port; Proxmox connects to 8007 when it is absent
	FingerprintPBS string  `json:"fingerprint,omitempty"`
	EncryptionKey  string  `json:"encryption-key,omitempty"`
	MasterPubkey   string  `json:"master-pubkey,omitempty"`

	// common optional
	Preallocation string `json:"preallocation,omitempty"`
	Format        string `json:"format,omitempty"`
	MaxFiles      int    `json:"maxfiles,omitempty"`
	PruneBackups  string `json:"prune-backups,omitempty"`
	// MaxProtectedBackups is -1 for unlimited; nil when the storage has none set.
	MaxProtectedBackups *FlexInt `json:"max-protected-backups,omitempty"`
	// SnapshotAsVolumeChain (dir, nfs, cifs, lvm; 9.0), ManagedMultipath (iscsi; 9.2.34) and
	// OnVolumeRemove (lvm, a property string such as "discard=1"; 9.2.29).
	SnapshotAsVolumeChain int    `json:"snapshot-as-volume-chain,omitempty"`
	ManagedMultipath      int    `json:"managed-multipath,omitempty"`
	OnVolumeRemove        string `json:"on-volume-remove,omitempty"`

	// Other holds the section's keys no field above models, set by GetStorageConfig and ListStorageConfigs.
	Other map[string]string `json:"-"`
}

// ISCSITarget is one entry from GET /nodes/{node}/scan/iscsi?portal=<portal> —
// a target IQN advertised by an iSCSI portal, as discovered by iscsiadm
// discovery on the node. Portal carries the address:port the target answered
// on, which may differ from the portal that was probed.
type ISCSITarget struct {
	Target string `json:"target"`
	Portal string `json:"portal"`
}

// StorageContent represents an item from GET /nodes/{node}/storage/{storage}/content.
//
// The fields after VMID are set on backups only. Subtype is the guest kind the
// archive was made from (qemu or lxc), Notes the first line of its notes, and
// Protected whether pruning skips it. Encrypted (the key's fingerprint, or "1")
// and Verification come from a PBS storage alone.
type StorageContent struct {
	Volid   string  `json:"volid"`
	Format  string  `json:"format"`
	Size    FlexInt `json:"size"`
	CTime   FlexInt `json:"ctime"`
	Content string  `json:"content"`
	VMID    FlexInt `json:"vmid,omitempty"`

	Subtype      string                      `json:"subtype,omitempty"`
	Notes        string                      `json:"notes,omitempty"`
	Protected    FlexBool                    `json:"protected,omitempty"`
	Encrypted    FlexString                  `json:"encrypted,omitempty"`
	Verification *StorageContentVerification `json:"verification,omitempty"`

	// The rest of pve-storage's listing (API2/Storage/Content.pm index): a
	// linked clone's base volume; the space a volume takes, where its plugin
	// says; a guest volume's vm-vol, vm-state or ct-vol (libpve-storage-perl
	// 9.1.17); and, in place of Size, the estimate an inactive qcow2 LV on LVM
	// gives (9.1.5), nil when Proxmox sent none.
	Parent          string   `json:"parent,omitempty"`
	Used            FlexInt  `json:"used,omitempty"`
	VType           string   `json:"vtype,omitempty"`
	ApproximateSize *FlexInt `json:"approximate-size,omitempty"`
}

// StorageVolume is what Proxmox says of one volume
// (GET /nodes/{node}/storage/{storage}/content/{volume}). The answer also
// carries the volume's path on the node, which is deliberately not decoded.
type StorageVolume struct {
	Format    string   `json:"format"`
	Size      FlexInt  `json:"size"`
	Used      FlexInt  `json:"used"`
	Notes     string   `json:"notes,omitempty"`
	Protected FlexBool `json:"protected,omitempty"`
}

// StorageContentVerification is a PBS snapshot's last verification as Proxmox
// VE reports it on the storage listing: State is "ok" or "failed".
type StorageContentVerification struct {
	State string `json:"state"`
	UPID  string `json:"upid,omitempty"`
}

// ImportMetadata is the parsed guest definition returned by
// GET /nodes/{node}/storage/{storage}/import-metadata for an importable source
// (an OVA/OVF appliance or an ESXi VMX-based guest). Field shapes vary by Proxmox
// version and source type, so the variable parts are kept as raw JSON and parsed
// tolerantly via the helpers in client_import.go.
type ImportMetadata struct {
	Type       string                     `json:"type"`        // always "vm"
	Source     string                     `json:"source"`      // "esxi" | "ova" | ...
	CreateArgs map[string]json.RawMessage `json:"create-args"` // cores, memory, name, ostype, bios, scsihw, machine, smbios1, ...
	Disks      map[string]json.RawMessage `json:"disks"`       // bus slot ("scsi0") -> source volid / {volid,size,image-format}
	Net        map[string]json.RawMessage `json:"net"`         // net slot ("net0") -> {model, macaddr, ...}
	Warnings   []ImportWarning            `json:"warnings"`
}

// ImportWarning flags a guest setting that needs review after import (e.g. lost EFI
// state, a running source guest, an unsupported NVMe disk). The Type is an enum from
// pve-storage (cdrom-image-ignored, efi-state-lost, guest-is-running, nvme-unsupported,
// ova-needs-extracting, ovmf-with-lsi-unsupported, serial-port-socket-only).
type ImportWarning struct {
	Type  string `json:"type"`
	Key   string `json:"key,omitempty"`
	Value string `json:"value,omitempty"`
}

// ImportDisk is a single parsed source disk from ImportMetadata.Disks.
type ImportDisk struct {
	Volid       string `json:"volid"`
	Size        int64  `json:"size,omitempty"`
	ImageFormat string `json:"image-format,omitempty"`
}

// OCIPullParams holds parameters for POST /nodes/{node}/storage/{storage}/oci-registry-pull.
// Available in Proxmox VE 9.1+. Requires skopeo on the node and a file-based storage
// with vztmpl content enabled.
type OCIPullParams struct {
	// Reference is the OCI image reference (e.g. "docker.io/library/nginx:latest").
	Reference string
	// FileName is the optional output basename (no extension; server appends ".tar").
	FileName string
}

// URLDownloadParams holds parameters for POST /nodes/{node}/storage/{storage}/download-url.
type URLDownloadParams struct {
	URL                    string
	Content                string // "iso" | "vztmpl" | "import"
	Filename               string
	Checksum               string
	ChecksumAlgorithm      string // "md5"|"sha1"|"sha224"|"sha256"|"sha384"|"sha512"
	DecompressionAlgorithm string // "gz"|"lzo"|"zst"|"bz2"
	VerifyCertificates     *bool  // nil = default (true)
}

// URLMetadata is the result of GET /nodes/{node}/query-url-metadata — the filename and
// size Proxmox detects for a remote URL (via a HEAD request), used to pre-fill the
// download form the same way the PVE GUI's "Query URL" button does. Fields are absent
// when the server doesn't advertise them.
type URLMetadata struct {
	Filename string `json:"filename,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Mimetype string `json:"mimetype,omitempty"`
}

// ApplianceTemplate represents an entry from GET /nodes/{node}/aplinfo —
// the catalog of official Proxmox appliance templates (Debian/Ubuntu/Turnkey/etc).
type ApplianceTemplate struct {
	Template     string `json:"template"`
	OS           string `json:"os"`
	Type         string `json:"type"`
	Version      string `json:"version"`
	Section      string `json:"section"`
	Package      string `json:"package"`
	Description  string `json:"description"`
	Headline     string `json:"headline"`
	InfoPage     string `json:"infopage"`
	Source       string `json:"source"`
	Location     string `json:"location"`
	ManageURL    string `json:"manageurl"`
	SHA512Sum    string `json:"sha512sum"`
	Architecture string `json:"architecture"`
}

// Version represents the response from GET /version — Proxmox VE release info.
// Release is the marketing version ("9.1.2"); RepoID is the build hash;
// Version is the major.minor ("9.1") used for feature gating.
type Version struct {
	Release string `json:"release"`
	RepoID  string `json:"repoid"`
	Version string `json:"version"`
}

// MachineType represents a QEMU machine type from GET /nodes/{node}/capabilities/qemu/machines.
type MachineType struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	// Version is the machine's, its +pve revision included ("11.0+pve2").
	Version string `json:"version"`
	// Changes are a +pve revision's notable changes (qemu-server 8.3.10); the
	// other rows have none (API2/Qemu/Machine.pm).
	Changes string `json:"changes,omitempty"`
}

// CPUModel represents a CPU model from GET /nodes/{node}/capabilities/qemu/cpu.
type CPUModel struct {
	Name   string `json:"name"`
	Vendor string `json:"vendor"`
	Custom int    `json:"custom"` // Proxmox uses 0/1 integer booleans
	// Abstract marks Proxmox's own profiles (x86-64-v2 to -v4), which are no
	// QEMU CPU type (qemu-server 9.1.13); absent on the others.
	Abstract FlexBool `json:"abstract"`
}

// CPUFlag represents a VM-specific CPU flag from
// GET /nodes/{node}/capabilities/qemu/cpu-flags.
type CPUFlag struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// SupportedOn lists the cluster nodes on which the flag is available with
	// the queried acceleration type. An empty list means Proxmox checked and no
	// node supports it; nil means Proxmox did not report the field at all.
	SupportedOn *[]string `json:"supported-on,omitempty"`
}

// ResourcePool represents a resource pool from GET /pools.
type ResourcePool struct {
	PoolID  string `json:"poolid"`
	Comment string `json:"comment,omitempty"`
}

// DiskResizeParams holds parameters for a VM or container disk resize.
type DiskResizeParams struct {
	Disk string `json:"disk"`
	Size string `json:"size"`
	// Digest, when set, is the guest config's digest the resize is pinned to.
	Digest string `json:"digest,omitempty"`
}

// DiskMoveParams holds parameters for a VM disk move operation.
//
// Format converts the image on the way over ("raw", "qcow2", "vmdk"); it is
// only honored when the *target* storage is file-based (dir/NFS/CIFS/Gluster).
// Block storages (LVM, LVM-thin, ZFS, RBD) only ever hold raw, so leave it
// empty there and let PVE pick. BWLimit throttles the copy in KiB/s (0 = the
// storage's configured default).
type DiskMoveParams struct {
	Disk    string `json:"disk"`
	Storage string `json:"storage"`
	Format  string `json:"format,omitempty"`
	Delete  bool   `json:"delete,omitempty"`
	BWLimit int    `json:"bwlimit,omitempty"`
}

// CTVolumeMoveParams holds parameters for an LXC container volume move.
//
// There is no format option: LXC volumes are subvol or raw, decided by the
// target storage. BWLimit throttles the copy in KiB/s (0 = storage default).
type CTVolumeMoveParams struct {
	Volume  string `json:"volume"`
	Storage string `json:"storage"`
	Delete  bool   `json:"delete,omitempty"`
	BWLimit int    `json:"bwlimit,omitempty"`
}

// CephStatus represents the cluster-wide Ceph status from GET /nodes/{node}/ceph/status.
type CephStatus struct {
	Health CephHealth `json:"health"`
	PGMap  CephPGMap  `json:"pgmap"`
	OSDMap CephOSDMap `json:"osdmap"`
	MonMap CephMonMap `json:"monmap"`
	Quorum []int      `json:"quorum,omitempty"`

	// The daemons' own maps, which Proxmox's Services panel reads (12.24): who is
	// in quorum, which manager is active, and which metadata server holds which
	// rank. Absent on a cluster with none of them.
	QuorumNames []string    `json:"quorum_names,omitempty"`
	MgrMap      *CephMgrMap `json:"mgrmap,omitempty"`
	FSMap       *CephFSMap  `json:"fsmap,omitempty"`
}

// CephMgrMap is the part of Ceph's manager map the status carries: the active
// manager and the standbys.
type CephMgrMap struct {
	ActiveName string `json:"active_name"`
	Standbys   []struct {
		Name string `json:"name"`
	} `json:"standbys"`
}

// CephFSMap is the part of Ceph's file system map the status carries: each
// metadata server that holds a rank, with its state (up:active, ...).
type CephFSMap struct {
	ByRank []CephFSRank `json:"by_rank"`
}

// CephFSRank is one metadata server holding a rank of a file system.
type CephFSRank struct {
	Name   string  `json:"name"`
	Rank   FlexInt `json:"rank"`
	Status string  `json:"status"`
}

// CephHealth represents the Ceph health summary.
type CephHealth struct {
	Status string `json:"status"`
	// Checks is Ceph's per-issue health detail keyed by check id
	// (e.g. "MON_DISK_LOW", "OSD_NEARFULL"). Proxmox returns this map on
	// HEALTH_WARN/HEALTH_ERR; it explains *why* the cluster is unhealthy.
	Checks map[string]CephHealthCheck `json:"checks,omitempty"`
	// Mutes are Ceph's health mutes (ceph health mute), as its status lists
	// them; a muted check is still in Checks, marked Muted.
	Mutes []CephHealthMute `json:"mutes,omitempty"`
}

// CephHealthMute is one of Ceph's health mutes (health_mute_t): the check, when
// the mute ends (absent for none), and whether it survives the check growing.
type CephHealthMute struct {
	Code    string   `json:"code"`
	Summary string   `json:"summary,omitempty"`
	TTL     string   `json:"ttl,omitempty"`
	Sticky  FlexBool `json:"sticky"`
}

// CephHealthCheck is a single entry from Ceph's health.checks map.
type CephHealthCheck struct {
	Severity string                 `json:"severity"`
	Summary  CephHealthCheckSummary `json:"summary"`
	// Detail holds the per-daemon/per-resource specifics (e.g. which mons/osds
	// are affected) that Proxmox shows under the summary when expanded.
	Detail []CephHealthCheckDetail `json:"detail,omitempty"`
	// Muted is Ceph's: a muted check is left out of the overall status.
	Muted FlexBool `json:"muted"`
	// BlocksRestart is, per daemon type (osd, mon, mgr, mds), whether the check
	// refuses that type's restart: pve-manager 9.2.12's annotation
	// (PVE/Ceph/Services.pm annotate_restart_blocking), absent before it.
	BlocksRestart map[string]FlexBool `json:"blocks-restart,omitempty"`
}

// CephHealthCheckSummary holds the human-readable summary for a health check.
type CephHealthCheckSummary struct {
	Message string `json:"message"`
	Count   int64  `json:"count,omitempty"`
}

// CephHealthCheckDetail is one specific detail line under a health check.
type CephHealthCheckDetail struct {
	Message string `json:"message"`
}

// CephHealthCheckItem is a normalized, ordered health check suitable for
// persistence and API/UI consumption (the raw checks map is unordered and
// keyed by id, which is awkward to render).
type CephHealthCheckItem struct {
	Type     string   `json:"type"`
	Severity string   `json:"severity"`
	Message  string   `json:"message"`
	Detail   []string `json:"detail"`
	// Muted and BlocksRestart are left out when unset, so a stored check
	// written before them reads the same.
	Muted         bool            `json:"muted,omitempty"`
	BlocksRestart map[string]bool `json:"blocks_restart,omitempty"`
}

// NormalizedChecks flattens the checks map into a stable, ordered slice: live
// checks before muted ones, errors first, then warnings, then alphabetically by
// type. Always returns a non-nil slice so callers can serialize it directly
// (empty -> []).
func (h CephHealth) NormalizedChecks() []CephHealthCheckItem {
	items := make([]CephHealthCheckItem, 0, len(h.Checks))
	for typ, c := range h.Checks {
		detail := make([]string, 0, len(c.Detail))
		for _, d := range c.Detail {
			if d.Message != "" {
				detail = append(detail, d.Message)
			}
		}
		item := CephHealthCheckItem{
			Type:     typ,
			Severity: c.Severity,
			Message:  c.Summary.Message,
			Detail:   detail,
			Muted:    bool(c.Muted),
		}
		if len(c.BlocksRestart) > 0 {
			item.BlocksRestart = make(map[string]bool, len(c.BlocksRestart))
			for daemon, blocks := range c.BlocksRestart {
				item.BlocksRestart[daemon] = bool(blocks)
			}
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Muted != items[j].Muted {
			return !items[i].Muted
		}
		if ri, rj := cephSeverityRank(items[i].Severity), cephSeverityRank(items[j].Severity); ri != rj {
			return ri < rj
		}
		return items[i].Type < items[j].Type
	})
	return items
}

// cephSeverityRank orders severities most-severe first.
func cephSeverityRank(severity string) int {
	switch strings.ToUpper(severity) {
	case "HEALTH_ERR":
		return 0
	case "HEALTH_WARN":
		return 1
	default:
		return 2
	}
}

// CephPGMap represents Ceph placement group statistics.
type CephPGMap struct {
	BytesUsed    int64          `json:"bytes_used"`
	BytesAvail   int64          `json:"bytes_avail"`
	BytesTotal   int64          `json:"bytes_total"`
	ReadBytesSec int64          `json:"read_bytes_sec"`
	WritBytesSec int64          `json:"write_bytes_sec"`
	ReadOpPerSec int64          `json:"read_op_per_sec"`
	WritOpPerSec int64          `json:"write_op_per_sec"`
	PGsPerState  []PGStateCount `json:"pgs_by_state,omitempty"`
	NumPGs       int            `json:"num_pgs"`
	NumPools     int            `json:"num_pools"` // with pools there are PGs
	DataBytes    int64          `json:"data_bytes"`
	UsedFraction float64        `json:"used_pct,omitempty"`

	// The objects to recover and how fast they are (Ceph's PGMapDigest
	// recovery_summary and recovery_rate_summary), each absent while there is
	// none: degraded and misplaced out of every copy, unfound out of every object.
	DegradedObjects         *FlexInt `json:"degraded_objects,omitempty"`
	DegradedTotal           *FlexInt `json:"degraded_total,omitempty"`
	MisplacedObjects        *FlexInt `json:"misplaced_objects,omitempty"`
	MisplacedTotal          *FlexInt `json:"misplaced_total,omitempty"`
	UnfoundObjects          *FlexInt `json:"unfound_objects,omitempty"`
	UnfoundTotal            *FlexInt `json:"unfound_total,omitempty"`
	RecoveringBytesPerSec   *FlexInt `json:"recovering_bytes_per_sec,omitempty"`
	RecoveringObjectsPerSec *FlexInt `json:"recovering_objects_per_sec,omitempty"`
}

// PGStateCount represents PG counts by state.
type PGStateCount struct {
	StateName string `json:"state_name"`
	Count     int    `json:"count"`
}

// CephOSDMap represents Ceph OSD map summary.
type CephOSDMap struct {
	Full      bool `json:"full"`
	NearFull  bool `json:"nearfull"`
	NumOSDs   int  `json:"num_osds"`
	NumUpOSDs int  `json:"num_up_osds"`
	NumInOSDs int  `json:"num_in_osds"`
}

// CephMonMap represents Ceph monitor map summary.
// Proxmox may return num_mons at the top level or nested under a "monmap" sub-object.
type CephMonMap struct {
	NumMons   int               `json:"num_mons"`
	Mons      []json.RawMessage `json:"mons,omitempty"`
	SubMonMap *cephSubMonMap    `json:"monmap,omitempty"`
}

type cephSubMonMap struct {
	NumMons int               `json:"num_mons"`
	Mons    []json.RawMessage `json:"mons,omitempty"`
}

// MonCount returns the number of monitors, checking multiple locations.
func (m *CephMonMap) MonCount() int {
	if m.NumMons > 0 {
		return m.NumMons
	}
	if m.SubMonMap != nil && m.SubMonMap.NumMons > 0 {
		return m.SubMonMap.NumMons
	}
	if len(m.Mons) > 0 {
		return len(m.Mons)
	}
	if m.SubMonMap != nil && len(m.SubMonMap.Mons) > 0 {
		return len(m.SubMonMap.Mons)
	}
	return 0
}

// CephOSD represents a single OSD from GET /nodes/{node}/ceph/osd.
type CephOSD struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Host string `json:"host,omitempty"`
	In   int    `json:"in"`
	Up   int    `json:"up"`
	// DevicePath contains the block device path.
	DevicePath  string  `json:"device_path,omitempty"`
	Status      string  `json:"status,omitempty"`
	CrushWeight float64 `json:"crush_weight,omitempty"`
}

// CephOSDTreeNode represents a node in the OSD tree from the Proxmox response.
// The "id" field is json.Number because Proxmox returns negative integers for
// non-OSD nodes (root, host, rack) and positive integers for OSDs, but some
// versions return them as strings.
type CephOSDTreeNode struct {
	ID          FlexInt           `json:"id"`
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Status      string            `json:"status,omitempty"`
	Host        string            `json:"host,omitempty"`
	Children    []CephOSDTreeNode `json:"children,omitempty"`
	CrushWeight float64           `json:"crush_weight,omitempty"`
	// In reports whether the OSD is "in" the CRUSH map (eligible to hold data),
	// as opposed to Status which reports whether its daemon is up. Proxmox omits
	// it on non-OSD tree nodes, so it is a pointer: nil means "not reported" and
	// callers fall back to assuming in — the behaviour before this field existed.
	In *FlexBool `json:"in,omitempty"`
	// The rest of an OSD's row (pve-manager PVE/API2/Ceph/OSD.pm index), each
	// absent when Proxmox has none: usage and latencies come with the OSD's
	// stats, the type, devices and versions with its metadata. WALDev is null
	// for a bluestore OSD without a WAL device of its own.
	Reweight         OptFloat `json:"reweight"`
	DeviceClass      string   `json:"device_class,omitempty"`
	PGs              *FlexInt `json:"pgs,omitempty"`
	TotalSpace       *FlexInt `json:"total_space,omitempty"`
	BytesUsed        *FlexInt `json:"bytes_used,omitempty"`
	PercentUsed      OptFloat `json:"percent_used"`
	ApplyLatencyMS   OptFloat `json:"apply_latency_ms"`
	CommitLatencyMS  OptFloat `json:"commit_latency_ms"`
	OSDType          string   `json:"osdtype,omitempty"`
	BlfsDev          string   `json:"blfsdev,omitempty"`
	DBDev            string   `json:"dbdev,omitempty"`
	WALDev           string   `json:"waldev,omitempty"`
	CephVersion      string   `json:"ceph_version,omitempty"`
	CephVersionShort string   `json:"ceph_version_short,omitempty"`
	// Version is a host bucket's: the Ceph version installed on that node.
	Version string `json:"version,omitempty"`
}

// IsIn reports whether the OSD is in the CRUSH map, defaulting to true when
// Proxmox did not report the field (older releases, or non-OSD tree nodes).
func (n *CephOSDTreeNode) IsIn() bool {
	if n.In == nil {
		return true
	}
	return bool(*n.In)
}

// CephOSDResponse wraps the response from GET /nodes/{node}/ceph/osd.
type CephOSDResponse struct {
	Root CephOSDTreeNode `json:"root"`
	// Flags are the cluster's OSD map flags, comma-joined ("noout,sortbitwise").
	// Proxmox puts them here for the GUI's noout warning and leaves the key out
	// when none is set. A flag set on one OSD (ceph osd add-noout) is not among
	// them: the API does not report it.
	Flags string `json:"flags,omitempty"`
}

// HasFlag reports whether the cluster has the named OSD map flag set.
func (r *CephOSDResponse) HasFlag(name string) bool {
	for _, f := range strings.Split(r.Flags, ",") {
		if strings.TrimSpace(f) == name {
			return true
		}
	}
	return false
}

// CephPool represents a Ceph pool from GET /nodes/{node}/ceph/pool.
// Many fields use FlexInt because some Proxmox versions return them as strings.
type CephPool struct {
	PoolName    string  `json:"pool_name"`
	Pool        FlexInt `json:"pool"`
	Size        FlexInt `json:"size"`
	MinSize     FlexInt `json:"min_size"`
	PGNum       FlexInt `json:"pg_num"`
	PGNumMin    FlexInt `json:"pg_num_min,omitempty"`
	PGAutoScale string  `json:"pg_autoscale_mode,omitempty"`
	CrushRule   FlexInt `json:"crush_rule"`
	Type        string  `json:"type,omitempty"`
	BytesUsed   int64   `json:"bytes_used"`
	PercentUsed float64 `json:"percent_used"`
	// The rest of lspools (pve-manager PVE/API2/Ceph/Pool.pm). The autoscaler's
	// figures are null when Ceph has none, and the rule's name is absent when
	// the rule is not in the CRUSH map. ApplicationMetadata is Ceph's map of
	// application name to its metadata ({"rbd":{}}), kept as sent.
	PGNumFinal          *FlexInt        `json:"pg_num_final,omitempty"`
	CrushRuleName       string          `json:"crush_rule_name,omitempty"`
	TargetSize          *FlexInt        `json:"target_size,omitempty"`
	TargetSizeRatio     OptFloat        `json:"target_size_ratio"`
	ApplicationMetadata json.RawMessage `json:"application_metadata,omitempty"`
}

// CephPoolCreateParams holds parameters for creating a new Ceph pool.
type CephPoolCreateParams struct {
	Name        string `json:"name"`
	Size        int    `json:"size"`
	MinSize     int    `json:"min_size,omitempty"`
	PGNum       int    `json:"pg_num"`
	Application string `json:"application,omitempty"`
	CrushRule   string `json:"crush_rule,omitempty"`
	PGAutoScale string `json:"pg_autoscale_mode,omitempty"`
	// Sent only when set, as Proxmox's Create window has them: Add as Storage
	// (an RBD storage of the pool's name), the PG minimum and the targets.
	AddStorages     *bool    `json:"add_storages,omitempty"`
	PGNumMin        *int     `json:"pg_num_min,omitempty"`
	TargetSize      string   `json:"target_size,omitempty"`
	TargetSizeRatio *float64 `json:"target_size_ratio,omitempty"`
	// ErasureCoding is Proxmox's erasure-coding property string
	// (k=<n>,m=<n>[,failure-domain=][,device-class=][,profile=]); set, it makes
	// <name>-data (erasure) and <name>-metadata, and size, min_size and
	// crush_rule apply to the metadata pool. API only, as in Proxmox's GUI.
	ErasureCoding string `json:"erasure-coding,omitempty"`
}

// CephFS represents a CephFS filesystem from GET /nodes/{node}/ceph/fs.
type CephFS struct {
	Name     string `json:"name"`
	MetaPool string `json:"metadata_pool"`
	// DataPool is the first data pool; DataPools has them all, with the pools'
	// ids, from pve-manager 9.1.18 (PVE/API2/Ceph/FS.pm index).
	DataPool    string    `json:"data_pool"`
	MetaPoolID  *FlexInt  `json:"metadata_pool_id,omitempty"`
	DataPools   []string  `json:"data_pools,omitempty"`
	DataPoolIDs []FlexInt `json:"data_pool_ids,omitempty"`
}

// CephCrushRule represents a CRUSH rule from GET /nodes/{node}/ceph/rules.
// PVE returns only the name, which is also what a pool create takes.
type CephCrushRule struct {
	Name string `json:"name"`
}

// CephMon represents a Ceph monitor from GET /nodes/{node}/ceph/mon (pve-manager
// PVE/API2/Ceph/MON.pm listmon): Quorum is set while it is in the quorum, and
// State is running (in the quorum), stopped (its unit enabled, not in the
// quorum) or unknown. Service is its systemd unit enabled on the host, DirExists
// its data directory there.
type CephMon struct {
	Name             string   `json:"name"`
	Addr             string   `json:"addr,omitempty"`
	Host             string   `json:"host,omitempty"`
	Rank             FlexInt  `json:"rank,omitempty"`
	Quorum           FlexBool `json:"quorum,omitempty"`
	State            string   `json:"state,omitempty"`
	CephVersion      string   `json:"ceph_version,omitempty"`
	CephVersionShort string   `json:"ceph_version_short,omitempty"`
	Service          FlexBool `json:"service,omitempty"`
	DirExists        FlexBool `json:"direxists,omitempty"`
}

// HAResource is one HA resource as GET /cluster/ha/resources and GET
// /cluster/ha/resources/{sid} return it: the RAW section config, not the HA
// manager's view of it.
//
// MaxRestart, MaxRelocate and Failback are pointers because the raw config
// leaves a property at its default ABSENT, and nil is the only way to keep that
// apart from an explicit 0. Both reads come from read_resources_config
// (pve-ha-manager src/PVE/API2/HA/Resources.pm, index and read), a bare
// cfs_read_file. The defaults — 1 for all three, declared in the propertyList
// of src/PVE/HA/Resources.pm — are filled in only by checked_resources_config
// (src/PVE/HA/Config.pm, `$d->{max_restart} = 1 if !defined(...)`), which the
// HA stack itself and the HA status and rules endpoints read through, and these
// two endpoints never do. As plain ints, a resource on the defaults read as
// 0 / 0, which the SPA displayed and its edit form sent back, switching restart
// and relocation off; and since failback's default is 1, an explicit 0 is
// exactly what IS stored, which omitempty dropped so that it read as the
// default.
//
// Nothing materialises a default on the way through: absent means Proxmox's
// default in the JSON Nexara serves and in the audit rows built from this type,
// as it does in Proxmox's own API. The SPA owns the display
// (HA_RESOURCE_DEFAULTS in frontend/src/features/ha/api/ha-queries.ts).
//
// All three arrive as JSON numbers: SectionConfig's check_value numifies a
// boolean or an integer (`return $value + 0`) when it parses the file.
//
// State is absent in the same way on a resource added without one, and reads
// as "" here for Proxmox's "started". AutoRebalance (pve-ha-manager 5.2.2, PVE
// 9.2) is a pointer for the same reason as the three above: its default is 1.
//
// Digest is the whole resources.cfg's, on every item (Resources.pm's
// $api_copy_config), which an update sends back. Errors is the listing's
// {group: "group 'x' does not exist"} for a group that is gone.
type HAResource struct {
	SID           string       `json:"sid"`   // "vm:101" or "ct:200"
	Type          string       `json:"type"`  // "vm" or "ct"
	State         string       `json:"state"` // "started", "stopped", "enabled", etc.; "" when unset
	Group         string       `json:"group"` // HA group name (may be empty)
	Status        string       `json:"status"`
	MaxRelocate   *int         `json:"max_relocate,omitempty"`
	MaxRestart    *int         `json:"max_restart,omitempty"`
	Comment       string       `json:"comment,omitempty"`
	Failback      *int         `json:"failback,omitempty"`
	AutoRebalance *int         `json:"auto-rebalance,omitempty"`
	Digest        string       `json:"digest,omitempty"`
	Errors        HARuleErrors `json:"errors,omitempty"`
}

// Managed reports whether HA acts for the resource. An ignored one behaves as
// not HA-managed: Proxmox migrates it directly (pve-ha-manager Config.pm).
func (r HAResource) Managed() bool { return r.State != "ignored" }

// HAResourcesIgnored reports whether HA's status records a cluster-wide disarm in
// ignore mode, disarming or disarmed: Proxmox then manages no resource through
// HA and migrates each directly (pve-ha-manager Config.pm reads only the
// disarm's mode), so a resource's Managed no longer holds.
func HAResourcesIgnored(status []HAStatusEntry) bool {
	return slices.ContainsFunc(status, func(e HAStatusEntry) bool {
		return e.Type == "fencing" && e.ResourceMode == "ignore"
	})
}

// HAGroup represents an HA group from GET /cluster/ha/groups.
//
// Restricted and NoFailback can stay plain ints although an unset one is
// absent, because pve-ha-manager's default for both is 0 (src/PVE/HA/Groups.pm,
// `default => 0`): absent and 0 mean the same thing, which Go's zero value also
// says. Comment has to be here even though nothing in Go reads it: the SPA's
// group editor sends its comment box back on every save, so a comment this
// struct dropped reached the editor blank and was cleared by the next save of
// any other field. Digest is the whole groups.cfg's, on every item.
type HAGroup struct {
	Group      string `json:"group"`      // group name
	Nodes      string `json:"nodes"`      // "node1:100,node2:50" or "node1,node2"
	Restricted int    `json:"restricted"` // 1 = VMs can ONLY run on group nodes
	NoFailback int    `json:"nofailback"`
	Comment    string `json:"comment,omitempty"`
	Digest     string `json:"digest,omitempty"`
}

// ClusterStatusEntry represents an entry from GET /cluster/status.
type ClusterStatusEntry struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	IP      string `json:"ip,omitempty"`
	Level   string `json:"level,omitempty"`
	Local   int    `json:"local,omitempty"`
	NodeID  int    `json:"nodeid,omitempty"`
	Online  int    `json:"online,omitempty"`
	Version int    `json:"version,omitempty"`
	Quorate int    `json:"quorate,omitempty"`
	Nodes   int    `json:"nodes,omitempty"`
	// ClusterID is Proxmox VE 9.3's random cluster ID (pve-cluster 9.1.13), on
	// the cluster entry, or on the node entry of a standalone node.
	ClusterID string `json:"cluster-id,omitempty"`
}

// Snapshot represents a snapshot from GET /nodes/{node}/qemu|lxc/{vmid}/snapshot.
type Snapshot struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	SnapTime    int64  `json:"snaptime,omitempty"`
	VMState     int    `json:"vmstate,omitempty"`
	Parent      string `json:"parent,omitempty"`
}

// SnapshotParams holds parameters for creating a snapshot.
type SnapshotParams struct {
	SnapName    string `json:"snapname"`
	Description string `json:"description,omitempty"`
	VMState     bool   `json:"vmstate,omitempty"`
}

// SnapshotDeleteParams is a snapshot delete's optional flag, sent only when set
// (qemu-server's and pve-container's delsnapshot).
type SnapshotDeleteParams struct {
	// Force removes the snapshot from the config even if deleting its disk
	// snapshots fails; Proxmox then skips its replication guard too.
	Force bool
}

// query is the delete's query string, with the flag only when it is set.
func (p SnapshotDeleteParams) query() string {
	if !p.Force {
		return ""
	}
	return "?force=1"
}

// SnapshotRollbackParams are a rollback's optional parameters, each sent only
// when set.
type SnapshotRollbackParams struct {
	// Start starts the guest once rolled back; a VM snapshot with RAM starts
	// it anyway.
	Start bool
	// SyncTimeOnResume overrides the VM's guest-agent sync-time-on-resume for
	// this rollback (CapNodeRollbackSyncTime). A VM's only.
	SyncTimeOnResume *bool
}

// form is the rollback's form, or nil when nothing is set, so a plain
// rollback is the same request as before.
func (p SnapshotRollbackParams) form() url.Values {
	form := url.Values{}
	if p.Start {
		form.Set("start", "1")
	}
	if p.SyncTimeOnResume != nil {
		form.Set("sync-time-on-resume", boolToPVE(*p.SyncTimeOnResume))
	}
	if len(form) == 0 {
		return nil
	}
	return form
}

// GuestFeatureCheck is GET /nodes/{node}/{qemu|lxc}/{vmid}/feature: whether the
// guest has the feature asked about and, for clone and copy, the nodes a clone
// may go to (qemu-server: those with the guest's storages; pve-container: those
// that keep its identity).
type GuestFeatureCheck struct {
	HasFeature FlexBool `json:"hasFeature"`
	// Nodes is nil when Proxmox sends none: a container's snapshot check, and a
	// container before pve-container 6.1.25.
	Nodes []string `json:"nodes"`
}

// CreateVMParams holds parameters for creating a QEMU VM.
type CreateVMParams struct {
	VMID    int    `json:"vmid"`
	Name    string `json:"name,omitempty"`
	Memory  int    `json:"memory,omitempty"`
	Cores   int    `json:"cores,omitempty"`
	Sockets int    `json:"sockets,omitempty"`
	SCSI0   string `json:"scsi0,omitempty"`
	IDE2    string `json:"ide2,omitempty"`
	Net0    string `json:"net0,omitempty"`
	OSType  string `json:"ostype,omitempty"`
	Boot    string `json:"boot,omitempty"`
	CDRom   string `json:"cdrom,omitempty"`
	Start   bool   `json:"start,omitempty"`

	// System
	BIOS      string `json:"bios,omitempty"`
	Machine   string `json:"machine,omitempty"`
	ScsiHW    string `json:"scsihw,omitempty"`
	EFIDisk0  string `json:"efidisk0,omitempty"`
	TPMState0 string `json:"tpmstate0,omitempty"`
	Agent     string `json:"agent,omitempty"`

	// CPU
	CPUType string `json:"cpu,omitempty"`
	Numa    *bool  `json:"numa,omitempty"`

	// Memory
	Balloon *int `json:"balloon,omitempty"`

	// Display
	VGA string `json:"vga,omitempty"`

	// Boot / Options
	OnBoot  *bool  `json:"onboot,omitempty"`
	Hotplug string `json:"hotplug,omitempty"`
	Tablet  *bool  `json:"tablet,omitempty"`

	// Cloud-init fields
	CIUser       string `json:"ciuser,omitempty"`
	CIPassword   string `json:"cipassword,omitempty"`
	IPConfig0    string `json:"ipconfig0,omitempty"`
	SSHKeys      string `json:"sshkeys,omitempty"`
	CIType       string `json:"citype,omitempty"`
	Nameserver   string `json:"nameserver,omitempty"`
	Searchdomain string `json:"searchdomain,omitempty"`

	// Description / Tags / Pool
	Description string `json:"description,omitempty"`
	Tags        string `json:"tags,omitempty"`
	Pool        string `json:"pool,omitempty"`

	// Extra allows arbitrary additional Proxmox config fields (e.g. scsi1, ide0, sata0).
	Extra map[string]string `json:"extra,omitempty"`
}

// CreateCTParams holds parameters for creating an LXC container.
type CreateCTParams struct {
	VMID         int    `json:"vmid"`
	Hostname     string `json:"hostname,omitempty"`
	OSTemplate   string `json:"ostemplate"`
	Storage      string `json:"storage,omitempty"`
	RootFS       string `json:"rootfs,omitempty"`
	Memory       int    `json:"memory,omitempty"`
	Swap         *int   `json:"swap,omitempty"`
	Cores        int    `json:"cores,omitempty"`
	Net0         string `json:"net0,omitempty"`
	Password     string `json:"password,omitempty"`
	SSHKeys      string `json:"ssh-public-keys,omitempty"`
	Unprivileged *bool  `json:"unprivileged,omitempty"`
	Start        bool   `json:"start,omitempty"`

	// Description / Tags / Pool / DNS
	Description  string `json:"description,omitempty"`
	Tags         string `json:"tags,omitempty"`
	Pool         string `json:"pool,omitempty"`
	Nameserver   string `json:"nameserver,omitempty"`
	Searchdomain string `json:"searchdomain,omitempty"`

	// Extra allows arbitrary additional Proxmox LXC parameters (features, cpulimit, arch, etc.).
	Extra map[string]string `json:"extra,omitempty"`
}

// NetworkInterface represents a network interface from GET /nodes/{node}/network.
type NetworkInterface struct {
	Iface string `json:"iface"`
	Type  string `json:"type"`
	// Active is a FlexInt for the SDN VNets a type filter lists: Proxmox
	// gives their active as the string "1" (pve-network SDN.pm
	// get_local_vnets).
	Active FlexInt `json:"active"`
	// Autostart is a FlexInt as well: an SDN fabric's entry is built outside
	// Perl's interfaces parser, and a strict int would fail the whole list.
	Autostart FlexInt `json:"autostart"`
	// Method and Method6, like BridgeSTP and BridgeFD, are read only:
	// Proxmox's create and update take none of the four.
	Method  string `json:"method,omitempty"`
	Method6 string `json:"method6,omitempty"`

	Address  string `json:"address,omitempty"`
	Netmask  string `json:"netmask,omitempty"`
	Gateway  string `json:"gateway,omitempty"`
	CIDR     string `json:"cidr,omitempty"`
	Address6 string `json:"address6,omitempty"`
	// Netmask6 is an IPv6 prefix length. Proxmox declares it an integer but
	// has returned it quoted on some releases, so decode it leniently.
	Netmask6  FlexString `json:"netmask6,omitempty"`
	Gateway6  string     `json:"gateway6,omitempty"`
	CIDR6     string     `json:"cidr6,omitempty"`
	Comments  string     `json:"comments,omitempty"`
	Comments6 string     `json:"comments6,omitempty"`
	MTU       FlexInt    `json:"mtu,omitempty"`

	BridgePorts string `json:"bridge_ports,omitempty"`
	BridgeSTP   string `json:"bridge_stp,omitempty"`
	// BridgeFD arrives as the number 0 when Proxmox fills in a missing
	// bridge-fd (STP off) and as a string when the file sets one (pve-common
	// Network/Interfaces.pm), so a strict string failed the node's whole list.
	BridgeFD        FlexString `json:"bridge_fd,omitempty"`
	BridgeVLANAware FlexInt    `json:"bridge_vlan_aware,omitempty"`
	BridgeVIDs      FlexString `json:"bridge_vids,omitempty"`

	Slaves             string `json:"slaves,omitempty"`
	BondMode           string `json:"bond_mode,omitempty"`
	BondXmitHashPolicy string `json:"bond_xmit_hash_policy,omitempty"`
	BondPrimary        string `json:"bond-primary,omitempty"`

	OVSBridge  string  `json:"ovs_bridge,omitempty"`
	OVSPorts   string  `json:"ovs_ports,omitempty"`
	OVSBonds   string  `json:"ovs_bonds,omitempty"`
	OVSOptions string  `json:"ovs_options,omitempty"`
	OVSTag     FlexInt `json:"ovs_tag,omitempty"`

	VLANID        FlexInt `json:"vlan-id,omitempty"`
	VLANRawDevice string  `json:"vlan-raw-device,omitempty"`

	// VRF and IPForward come with pve-manager 9.2.34 (CapNodeNetworkVRF): the
	// VRF master, and ip-forward read back as 1 or 0, absent while the
	// interface follows its defaults (pve-common Network/Interfaces.pm).
	VRF       string   `json:"vrf,omitempty"`
	IPForward *FlexInt `json:"ip-forward,omitempty"`

	// What the list reads of an interface and Nexara used to drop (pve-manager
	// API2/Network.pm index, 9.3.1). Read only, nothing here is sent. Altnames
	// is a sorted array, or absent. A boolean or number that is absent stays
	// out of the answer.
	Altnames     FlexStrings `json:"altnames,omitempty"`
	Exists       *FlexBool   `json:"exists,omitempty"`
	Families     FlexStrings `json:"families,omitempty"`
	Priority     *FlexInt    `json:"priority,omitempty"`
	LinkType     string      `json:"link-type,omitempty"`
	VLANProtocol string      `json:"vlan-protocol,omitempty"`
	UplinkID     string      `json:"uplink-id,omitempty"`

	BridgeAccess         *FlexInt  `json:"bridge-access,omitempty"`
	BridgeLearning       *FlexBool `json:"bridge-learning,omitempty"`
	BridgeARPNDSuppress  *FlexBool `json:"bridge-arp-nd-suppress,omitempty"`
	BridgeUnicastFlood   *FlexBool `json:"bridge-unicast-flood,omitempty"`
	BridgeMulticastFlood *FlexBool `json:"bridge-multicast-flood,omitempty"`

	VXLANID            *FlexInt `json:"vxlan-id,omitempty"`
	VXLANSvcNodeIP     string   `json:"vxlan-svcnodeip,omitempty"`
	VXLANPhysDev       string   `json:"vxlan-physdev,omitempty"`
	VXLANLocalTunnelIP string   `json:"vxlan-local-tunnelip,omitempty"`
}

// NetworkInterfaceConfig is one interface as GET /nodes/{node}/network/{iface}
// answers it: the list's fields and, on an SDN fabric's interface,
// vrf-readonly, a VRF it has removable and none settable (PVE/API2/Network.pm
// network_config, pve-manager 9.2.34).
type NetworkInterfaceConfig struct {
	NetworkInterface
	VRFReadonly FlexInt `json:"vrf-readonly,omitempty"`
}

// DiskAttachParams holds parameters for attaching a new disk to a VM.
type DiskAttachParams struct {
	Bus   string `json:"bus"`   // "scsi", "sata", "virtio", "ide"
	Index int    `json:"index"` // 0, 1, 2… — bounded per bus by MaxDiskIndex

	Storage string `json:"storage"` // storage pool

	// Size is a BARE GiB COUNT, e.g. "20" for 20 GiB. It goes into
	// Proxmox's "storage:N" allocation form, where N is an integer number
	// of gigabytes and nothing else: "20G" is a parse error on the PVE
	// side, and a value meant as megabytes ("512000") silently allocates
	// that many GIGAbytes. Normalize with apischema's "disk-size" format,
	// which accepts 500/"500"/"500G"/"1T"/"512M" and returns exactly this
	// form. This comment used to read `// "20G"`, and an external consumer
	// followed it into a failed attach and then into a 500 TiB one.
	Size string `json:"size"`

	Format string `json:"format"` // "raw", "qcow2", "vmdk" (optional)

	// Digest is the SHA-1 Proxmox returned with the configuration this
	// attach was planned against, and it is REQUIRED.
	//
	// Choosing a disk slot means reading the config, deciding which slot
	// is free, and then writing it back — three steps with two round trips
	// in between. Two attaches that both omit an index read the same
	// config, both see scsi1 free, and both write scsi1; the second write
	// does not fail, it REPLACES the first one's line, and that guest's
	// new volume is orphaned rather than attached. Passing the digest
	// makes Proxmox refuse the second write, so the caller retries onto
	// the next free slot instead of silently taking over.
	//
	// It is required rather than optional so that the read and the write
	// cannot come apart: an optional CAS token is one the next caller
	// forgets, which is the whole failure this field exists to prevent.
	Digest string `json:"digest"`
}

// NodeUSBDevice represents a USB device from GET /nodes/{node}/hardware/usb.
//
// Port is a FlexString because PVE declares it "type": "integer" while both
// this API's JSON and the SPA's NodeUSBDevice have always typed it as a
// string. Decoding it as a plain string failed the whole response; FlexString
// accepts the number PVE sends and re-emits it as the string callers expect.
type NodeUSBDevice struct {
	Busnum       int        `json:"busnum"`
	Devnum       int        `json:"devnum"`
	Port         FlexString `json:"port"`
	Prodid       string     `json:"prodid"`
	Vendid       string     `json:"vendid"`
	Product      string     `json:"product"`
	Manufacturer string     `json:"manufacturer"`
	Speed        string     `json:"speed"`
	Class        int        `json:"class"`
	Usbpath      string     `json:"usbpath"`
	Level        int        `json:"level"`
}

// USBMapping is one entry of GET /cluster/mapping/usb.
//
// Map holds the per-node entries verbatim, as Proxmox stores them:
// node=<n>, id=<vendor:product>, and optionally path=<bus-port> and
// description=<text>, comma-separated in any order.
//
// Digest is the digest of the WHOLE usb.cfg, not of this mapping: the listing
// sets every entry's to the file's ($entry->{digest} = $cfg->{digest}, index in
// pve-manager PVE/API2/Cluster/Mapping/USB.pm). It is what an update sends
// back as its compare-and-swap, so a change to ANY USB mapping since the read
// makes it conflict.
type USBMapping struct {
	ID          string         `json:"id"`
	Description string         `json:"description"`
	Map         []string       `json:"map"`
	Errors      []MappingCheck `json:"errors"`
	Digest      string         `json:"digest"`
}

// PCIMapping is one entry of GET /cluster/mapping/pci.
//
// Map holds the per-node entries verbatim: node=<n>, path=<domain:bus:slot[.fn]>,
// id=<vendor:device>, and when the device has them subsystem-id=<vendor:device>
// and iommugroup=<n>, comma-separated in any order. Unlike USB, a node may
// have several: each is an alternative, and qemu-server takes the first one
// not already in use when a VM starts (choose_hostpci_devices).
//
// Checks is USB's Errors under the name the PCI listing gives it: its index
// sets "checks" (pve-manager PVE/API2/Cluster/Mapping/PCI.pm), with the same
// two messages — "No mapping for node <n>." and "Invalid configuration: …".
//
// MDev is the mapping's "Use with Mediated Devices" flag. Proxmox compares it
// with the device's own capability when it checks an entry, and refuses a
// mismatch either way ('mdev' does not match, assert_valid in pve-guest-common
// src/PVE/Mapping/PCI.pm). LiveMigrationCapable is its "Live Migration
// Capable" flag. Digest is the whole pci.cfg's, as USBMapping's is usb.cfg's.
type PCIMapping struct {
	ID                   string         `json:"id"`
	Description          string         `json:"description"`
	Map                  []string       `json:"map"`
	Checks               []MappingCheck `json:"checks"`
	MDev                 FlexBool       `json:"mdev"`
	LiveMigrationCapable FlexBool       `json:"live-migration-capable"`
	Digest               string         `json:"digest"`
}

// MappingCheck is one problem Proxmox reports for a mapping when its listing
// is asked to check the mappings against a node (check-node).
//
// For USB the field is "errors", because that is what the listing's code sets
// (pve-manager PVE/API2/Cluster/Mapping/USB.pm, index); the endpoint's
// declared return schema calls it "error", which nothing ever sends. For PCI
// it is "checks" (PCIMapping).
type MappingCheck struct {
	// Severity is "warning" (no entry for the node) or "error" (the entry
	// names hardware the node does not have).
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// NodePCIDevice represents a PCI device from GET /nodes/{node}/hardware/pci.
//
// The listing is lspci in pve-common src/PVE/SysFSTools.pm: ID is
// domain:bus:slot.function, and Vendor, Device and the subsystem ids are the
// sysfs files as read, "0x"-prefixed. IOMMUGroup is -1 when the device is in
// no IOMMU group. MDev is set when the device can provide mediated devices.
// The subsystem names come from pci.ids, like the vendor and device names.
// PhysFn is an SR-IOV virtual function's physical function, and VirtFns a
// physical function's virtual functions by their sysfs link name
// ({"virtfn0": "0000:01:10.0"}); both from pve-common 9.1.12.
type NodePCIDevice struct {
	ID                  string            `json:"id"`
	Class               string            `json:"class"`
	DeviceName          string            `json:"device_name"`
	VendorName          string            `json:"vendor_name"`
	Device              string            `json:"device"`
	Vendor              string            `json:"vendor"`
	IOMMUGroup          int               `json:"iommugroup"`
	SubsystemDevice     string            `json:"subsystem_device,omitempty"`
	SubsystemVendor     string            `json:"subsystem_vendor,omitempty"`
	SubsystemDeviceName string            `json:"subsystem_device_name,omitempty"`
	SubsystemVendorName string            `json:"subsystem_vendor_name,omitempty"`
	MDev                FlexBool          `json:"mdev,omitempty"`
	PhysFn              string            `json:"physfn,omitempty"`
	VirtFns             map[string]string `json:"virtfns,omitempty"`
}

// VMConfig represents the full configuration of a QEMU VM from GET /nodes/{node}/qemu/{vmid}/config.
type VMConfig map[string]interface{}

// VolumeFilename extracts the basename from a Proxmox volid such as
// "local:iso/virtio-win-0.1.302.iso", or "local:virtio-win-0.1.302.iso" on a
// storage that spells its volids without the content directory.
func VolumeFilename(volid string) string {
	if idx := strings.LastIndex(volid, "/"); idx >= 0 {
		return volid[idx+1:]
	}
	if idx := strings.Index(volid, ":"); idx >= 0 {
		return volid[idx+1:]
	}
	return volid
}

// CDROMDrive is one CD-ROM drive read out of a guest's config.
type CDROMDrive struct {
	Key   string // config key the drive is spelled under, e.g. "ide2"
	Volid string // mounted volume, or "" for a drive holding no media
}

// CDROMDrives returns the guest's CD-ROM drives, ordered by config key.
//
// A drive entry reads "<volid>,media=cdrom[,...]", and an empty one spells its
// volid "none" — reported here as "" so callers test one thing rather than two.
// The order is fixed because ranging a map picks an arbitrary drive on a guest
// with more than one, which is exactly the shape that makes such a bug rare in
// testing and reproducible in production.
func (c VMConfig) CDROMDrives() []CDROMDrive {
	drives := make([]CDROMDrive, 0, len(c))
	for key, raw := range c {
		value, ok := raw.(string)
		if !ok || !strings.Contains(value, "media=cdrom") {
			continue
		}
		volid, _, _ := strings.Cut(value, ",")
		if volid == "none" {
			volid = ""
		}
		drives = append(drives, CDROMDrive{Key: key, Volid: volid})
	}
	sort.Slice(drives, func(i, j int) bool { return drives[i].Key < drives[j].Key })
	return drives
}

// TargetEndpoint describes a remote Proxmox API endpoint for cross-cluster migration.
//
// APIToken is a live, long-lived credential — the target cluster's stored token,
// as "<tokenid>=<secret>". Five methods keep it from escaping by accident, and
// the split between them is the whole point:
//
//   - PropertyString renders the real thing, and is the ONLY way to get it. It
//     is deliberately not named String so no call site can reach the credential
//     by the reflex that fmt would take.
//   - String, GoString, LogValue and MarshalJSON redact it, between them
//     covering every rendering that dispatches on the type: %v/%s/%q/%+v/
//     fmt.Sprint/Error-wrapping go through String, %#v through GoString, slog
//     through LogValue, and json.Marshal through MarshalJSON — including
//     json.Marshal of a whole RemoteMigrateVMParams/RemoteMigrateCTParams,
//     which holds this as a value field under `json:"target-endpoint"`.
//
// What is NOT covered, stated plainly, so the set above is not mistaken for
// "everything":
//
//   - A verb fmt cannot dispatch these methods for — %d, %t, %p, %c, %f, %e,
//     %U, %b, %o — falls back to printing the fields and shows the token.
//     (%v, %s, %q, %x, %X, %+v and %#v are all covered.)
//   - Reflection-based encoders that do not consult MarshalJSON: encoding/xml
//     and encoding/gob both emit the token verbatim.
//
// Neither is reachable today — no such verb is applied to this type, xml is
// imported only by handlers/upload_validation.go and gob nowhere — so no
// MarshalText or GobEncode is added. They are recorded because the next
// person to reach for one should know it is not covered.
//
// Host and Fingerprint stay visible. A TLS certificate fingerprint is public by
// definition (see the classification in
// internal/api/handlers/proxmox_read_credentials_test.go), and keeping the host
// is what makes a redacted rendering still worth logging.
//
// All five have VALUE receivers on purpose, PropertyString included. fmt and
// encoding/json skip a pointer-receiver method on a value they cannot
// address, and this type is stored as a value field on both params structs,
// so a pointer receiver on any of the four redactors silently reopens the
// route it was added to close. PropertyString's receiver is load-bearing for
// a plainer reason: callers invoke it on unaddressable values, so a pointer
// receiver there does not compile at all.
//
// The hazard this shape creates is the mirror of the one it closes: writing
// endpoint.String() at a call site still compiles, still type-checks, and would
// silently send "apitoken:REDACTED" to Proxmox. TestRemoteMigrate_SendsTheTokenInTheTargetEndpointForm
// asserts the exact bytes on the wire so that mistake fails a named test instead
// of breaking cross-cluster migration in production.
type TargetEndpoint struct {
	Host        string `json:"host"`
	APIToken    string `json:"apitoken"`
	Fingerprint string `json:"fingerprint"`
}

// PropertyString formats the endpoint as the Proxmox property string the API
// expects, credential included:
// apitoken=PVEAPIToken=user@realm!token=SECRET,host=ADDRESS[,fingerprint=HEX]
//
// This is the value that goes on the wire. Anything that is not building a
// request body wants String, LogValue or MarshalJSON instead.
func (e TargetEndpoint) PropertyString() string {
	s := "apitoken=PVEAPIToken=" + e.APIToken + ",host=" + e.Host
	if e.Fingerprint != "" {
		s += ",fingerprint=" + e.Fingerprint
	}
	return s
}

// String is the redacted rendering, and is what %v, %s and fmt.Sprint reach.
// It deliberately does NOT look like a property string: a call site that
// reaches for it by reflex produces something Proxmox rejects outright rather
// than a plausible-looking request that silently authenticates as nobody.
func (e TargetEndpoint) String() string {
	return "TargetEndpoint{host:" + e.Host + " apitoken:REDACTED fingerprint:" + e.Fingerprint + "}"
}

// GoString closes the one route String cannot. fmt dispatches Stringer for
// %v, %s, %q, %x and %X, but %#v dispatches GoStringer — and %#v is a normal
// debugging reflex that would otherwise print the struct literal with the live
// token in it, for the value, for a pointer to it, and for either params
// struct that holds one.
func (e TargetEndpoint) GoString() string {
	return `proxmox.TargetEndpoint{Host:"` + e.Host + `", APIToken:"REDACTED", Fingerprint:"` + e.Fingerprint + `"}`
}

// LogValue keeps the credential out of structured logs while leaving enough to
// identify which endpoint a line is about.
func (e TargetEndpoint) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("host", e.Host),
		slog.String("fingerprint", e.Fingerprint),
	)
}

// MarshalJSON closes the second emission route: this type is embedded as a
// value field with a live json tag on both remote-migrate params structs, so
// marshalling either one would otherwise publish the token under "apitoken".
// Only the marshal direction is overridden — decoding is unaffected, since
// UnmarshalJSON is a separate interface. That asymmetry means a
// marshal-then-unmarshal round-trip yields an endpoint with no APIToken
// rather than an error. Nothing round-trips these structs today; anything
// that starts to must carry the credential itself rather than expect it back
// out of the JSON.
func (e TargetEndpoint) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Host        string `json:"host"`
		Fingerprint string `json:"fingerprint"`
	}{e.Host, e.Fingerprint})
}

// RemoteMigrateVMParams holds parameters for cross-cluster VM migration via remote_migrate.
type RemoteMigrateVMParams struct {
	TargetBridge   string         `json:"target-bridge,omitempty"`
	TargetStorage  string         `json:"target-storage,omitempty"`
	TargetVMID     int            `json:"target-vmid,omitempty"`
	TargetEndpoint TargetEndpoint `json:"target-endpoint"`
	BWLimit        int            `json:"bwlimit,omitempty"`
	Online         bool           `json:"online,omitempty"`
	Delete         bool           `json:"delete,omitempty"`
	// AllowNewUID lets the guest take a new uid when another guest in the target
	// cluster has its uid (allow-new-uid, a source at CapNodeGuestIdentity or
	// later).
	AllowNewUID bool `json:"allow-new-uid,omitempty"`
}

// RemoteMigrateCTParams holds parameters for cross-cluster container migration via remote_migrate.
type RemoteMigrateCTParams struct {
	TargetBridge   string         `json:"target-bridge,omitempty"`
	TargetStorage  string         `json:"target-storage,omitempty"`
	TargetVMID     int            `json:"target-vmid,omitempty"`
	TargetEndpoint TargetEndpoint `json:"target-endpoint"`
	BWLimit        int            `json:"bwlimit,omitempty"`
	Restart        bool           `json:"restart,omitempty"`
	Delete         bool           `json:"delete,omitempty"`
	// AllowNewUID is as for a VM.
	AllowNewUID bool `json:"allow-new-uid,omitempty"`
	// Timeout is how long a restart migration waits for the container to shut
	// down, in seconds; nil leaves Proxmox's 180.
	Timeout *int `json:"timeout,omitempty"`
}

// QemuMigrationCaps is GET /nodes/{node}/capabilities/qemu/migration.
type QemuMigrationCaps struct {
	HasDBusVMState FlexBool `json:"has-dbus-vmstate"`
}

// GuestOSInfo represents the OS information returned by the QEMU guest agent.
type GuestOSInfo struct {
	Name          string `json:"name"`
	KernelVersion string `json:"kernel-version"`
	KernelRelease string `json:"kernel-release"`
	Machine       string `json:"machine"`
	ID            string `json:"id"`
	PrettyName    string `json:"pretty-name"`
	Version       string `json:"version"`
	VersionID     string `json:"version-id"`
}

// GuestIPAddress represents a single IP address on a guest network interface.
type GuestIPAddress struct {
	IPAddress     string `json:"ip-address"`
	IPAddressType string `json:"ip-address-type"`
	Prefix        int    `json:"prefix"`
}

// GuestExecStatus is the result of polling a guest-agent exec by PID.
//
// Exited is the field to branch on: a process that has not exited yet returns
// with ExitCode unset, and treating that as exit code 0 would read every
// in-flight command as an immediate success.
type GuestExecStatus struct {
	// FlexBool, not bool: Proxmox's schema declares these boolean but the guest
	// agent sends 0/1 on the wire, which fails a plain bool decode outright.
	Exited       FlexBool `json:"exited"`
	ExitCode     FlexInt  `json:"exitcode"`
	Signal       FlexInt  `json:"signal,omitempty"`
	OutData      string   `json:"out-data,omitempty"`
	ErrData      string   `json:"err-data,omitempty"`
	OutTruncated FlexBool `json:"out-truncated,omitempty"`
	ErrTruncated FlexBool `json:"err-truncated,omitempty"`
}

// GuestNetworkInterface represents a network interface reported by the QEMU guest agent.
type GuestNetworkInterface struct {
	Name            string           `json:"name"`
	HardwareAddress string           `json:"hardware-address"`
	IPAddresses     []GuestIPAddress `json:"ip-addresses"`
}

// FirewallRule represents a firewall rule from the Proxmox API.
type FirewallRule struct {
	Pos     int    `json:"pos"`
	Type    string `json:"type"`
	Action  string `json:"action"`
	Source  string `json:"source,omitempty"`
	Dest    string `json:"dest,omitempty"`
	Sport   string `json:"sport,omitempty"`
	Dport   string `json:"dport,omitempty"`
	Proto   string `json:"proto,omitempty"`
	Enable  int    `json:"enable"`
	Comment string `json:"comment,omitempty"`
	Macro   string `json:"macro,omitempty"`
	Log     string `json:"log,omitempty"`
	Iface   string `json:"iface,omitempty"`
	// IcmpType narrows an icmp, icmpv6 or ipv6-icmp rule to one message type.
	IcmpType FlexString `json:"icmp-type,omitempty"`
	// IPVersion is 4 or 6, which pve-firewall derives from the addresses.
	IPVersion FlexInt `json:"ipversion,omitempty"`
	// Errors names each field pve-firewall could not parse, with its message
	// (verify_rule). pve-firewall skips such a rule, whatever its enable says.
	Errors map[string]FlexString `json:"errors,omitempty"`
	// Digest is the SHA-1 of the WHOLE rule list this rule was read from, not
	// of this rule: pve-firewall's get_rules (src/PVE/API2/Firewall/Rules.pm)
	// runs the list through copy_list_with_digest (src/PVE/Firewall.pm), which
	// hashes every entry and then stamps that one digest onto every item. So
	// every rule of one listing carries the same value.
	//
	// Rules are addressed by position, so this is what makes an update or a
	// delete safe against a list that changed since it was read: sent back as
	// `digest`, Proxmox refuses the write when the list's digest no longer
	// matches (see the note above GetClusterFirewallRules in client_firewall.go).
	// Not omitempty: the SPA types it as always present, and refuses to send a
	// rule write without one rather than send an unconditional one.
	Digest string `json:"digest"`
}

// FirewallRuleParams holds parameters for creating/updating a firewall rule.
type FirewallRuleParams struct {
	Type     string `json:"type"`
	Action   string `json:"action"`
	Source   string `json:"source,omitempty"`
	Dest     string `json:"dest,omitempty"`
	Sport    string `json:"sport,omitempty"`
	Dport    string `json:"dport,omitempty"`
	Proto    string `json:"proto,omitempty"`
	Enable   int    `json:"enable"`
	Comment  string `json:"comment,omitempty"`
	Macro    string `json:"macro,omitempty"`
	Log      string `json:"log,omitempty"`
	Iface    string `json:"iface,omitempty"`
	IcmpType string `json:"icmp-type,omitempty"`
}

// FirewallRuleUpdate is the body of a rule update. A nil field was not sent and
// is left as it is; a non-nil one is set, and an empty Source, Dest, Sport,
// Dport, Proto, Macro, Log, Iface, IcmpType or Comment clears it (the client
// sends it in PVE's `delete` list). Type and Action cannot be cleared, so an
// empty one is treated as not sent.
type FirewallRuleUpdate struct {
	Type     *string
	Action   *string
	Source   *string
	Dest     *string
	Sport    *string
	Dport    *string
	Proto    *string
	Enable   *int
	Comment  *string
	Macro    *string
	Log      *string
	Iface    *string
	IcmpType *string
	// MoveTo moves the rule in front of the one at this position, or to the
	// end past the last. Proxmox then ignores every other field (Rules.pm
	// update_rule), so the client sends none of them.
	MoveTo *int
}

// ClusterFirewallOptions are the cluster firewall's options, from GET
// /cluster/firewall/options (pve-firewall API2/Firewall/Cluster.pm
// get_options), with the digest of those options. An option Proxmox leaves out
// is at its default. Enable is a count, not a flag: above 1 it is the
// anti-lockout timestamp a PUT of enable>1 writes, which Proxmox reads as 0 once
// it is 60 s old (Firewall.pm parse_clusterfw_option).
type ClusterFirewallOptions struct {
	Enable        *FlexInt  `json:"enable,omitempty"`
	Ebtables      *FlexBool `json:"ebtables,omitempty"`
	PolicyIn      string    `json:"policy_in,omitempty"`
	PolicyOut     string    `json:"policy_out,omitempty"`
	PolicyForward string    `json:"policy_forward,omitempty"`
	LogRatelimit  string    `json:"log_ratelimit,omitempty"`
	Digest        string    `json:"digest,omitempty"`
}

// ClusterFirewallOptionKeys are the options the cluster options PUT sets and
// may reset with delete (Firewall.pm $cluster_option_properties). The log
// levels are not among them: they are host and guest options only.
var ClusterFirewallOptionKeys = []string{
	"enable", "ebtables", "policy_in", "policy_out", "policy_forward", "log_ratelimit",
}

// ClusterFirewallOptionsUpdate is a cluster options PUT: a nil field is not
// sent (Proxmox's set_options merges), Delete resets the options it names.
type ClusterFirewallOptionsUpdate struct {
	Enable        *int     `json:"enable,omitempty"`
	Ebtables      *int     `json:"ebtables,omitempty"`
	PolicyIn      *string  `json:"policy_in,omitempty"`
	PolicyOut     *string  `json:"policy_out,omitempty"`
	PolicyForward *string  `json:"policy_forward,omitempty"`
	LogRatelimit  *string  `json:"log_ratelimit,omitempty"`
	Delete        []string `json:"delete,omitempty"`
	Digest        string   `json:"digest,omitempty"`
}

// FirewallRef is one alias or IP set a rule may name, from GET
// /cluster/firewall/refs: Type is "alias" or "ipset", Scope "dc", "guest" or
// "sdn", and Ref the name as the scope-free reference spells it.
type FirewallRef struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Ref     string `json:"ref"`
	Scope   string `json:"scope"`
	Comment string `json:"comment,omitempty"`
}

// FirewallMacro is one rule macro, from GET /cluster/firewall/macros.
type FirewallMacro struct {
	Macro string `json:"macro"`
	Descr string `json:"descr"`
}

// GuestFirewallOptions are one guest's firewall options, from GET
// /nodes/{node}/{qemu|lxc}/{vmid}/firewall/options. A flag Proxmox leaves out
// is at its default; the flags may come as 0/1 or as JSON booleans.
type GuestFirewallOptions struct {
	Enable      *FlexBool `json:"enable,omitempty"`
	DHCP        *FlexBool `json:"dhcp,omitempty"`
	NDP         *FlexBool `json:"ndp,omitempty"`
	RAdv        *FlexBool `json:"radv,omitempty"`
	MACFilter   *FlexBool `json:"macfilter,omitempty"`
	IPFilter    *FlexBool `json:"ipfilter,omitempty"`
	PolicyIn    string    `json:"policy_in,omitempty"`
	PolicyOut   string    `json:"policy_out,omitempty"`
	LogLevelIn  string    `json:"log_level_in,omitempty"`
	LogLevelOut string    `json:"log_level_out,omitempty"`
	Digest      string    `json:"digest,omitempty"`
}

// GuestFirewallOptionKeys are the options a guest's options PUT sets and may
// reset with delete (pve-firewall API2/Firewall/VM.pm).
var GuestFirewallOptionKeys = []string{
	"enable", "dhcp", "ndp", "radv", "macfilter", "ipfilter",
	"policy_in", "policy_out", "log_level_in", "log_level_out",
}

// GuestFirewallOptionsUpdate is a guest options PUT: a nil field is not sent
// (Proxmox's update_options merges), Delete resets the options it names.
type GuestFirewallOptionsUpdate struct {
	Enable      *int     `json:"enable,omitempty"`
	DHCP        *int     `json:"dhcp,omitempty"`
	NDP         *int     `json:"ndp,omitempty"`
	RAdv        *int     `json:"radv,omitempty"`
	MACFilter   *int     `json:"macfilter,omitempty"`
	IPFilter    *int     `json:"ipfilter,omitempty"`
	PolicyIn    *string  `json:"policy_in,omitempty"`
	PolicyOut   *string  `json:"policy_out,omitempty"`
	LogLevelIn  *string  `json:"log_level_in,omitempty"`
	LogLevelOut *string  `json:"log_level_out,omitempty"`
	Delete      []string `json:"delete,omitempty"`
	Digest      string   `json:"digest,omitempty"`
}

// SDNZone represents an SDN zone from GET /cluster/sdn/zones.
type SDNZone struct {
	Zone                     string `json:"zone"`
	Type                     string `json:"type"`
	Nodes                    string `json:"nodes,omitempty"`
	IPAM                     string `json:"ipam,omitempty"`
	DNS                      string `json:"dns,omitempty"`
	ReverseDNS               string `json:"reversedns,omitempty"`
	DNSZone                  string `json:"dnszone,omitempty"`
	Bridge                   string `json:"bridge,omitempty"`
	Tag                      int    `json:"tag,omitempty"`
	VLANProtocol             string `json:"vlan-protocol,omitempty"`
	Peers                    string `json:"peers,omitempty"`
	MTU                      int    `json:"mtu,omitempty"`
	Controller               string `json:"controller,omitempty"`
	VRFVxlan                 int    `json:"vrf-vxlan,omitempty"`
	ExitNodes                string `json:"exitnodes,omitempty"`
	Mac                      string `json:"mac,omitempty"`
	AdvSubnets               int    `json:"advertise-subnets,omitempty"`
	DisableArp               int    `json:"disable-arp-nd-suppression,omitempty"`
	BridgeDisableMacLearning int    `json:"bridge-disable-mac-learning,omitempty"`

	// The type-specific options of pve-network's zone plugins (Zones/*Plugin.pm):
	// a simple zone's dhcp; an EVPN zone's exit-node and route-target options and
	// additional controllers; a VXLAN zone's fabric and port.
	DHCP                  string   `json:"dhcp,omitempty"`
	ExitNodesPrimary      string   `json:"exitnodes-primary,omitempty"`
	ExitNodesLocalRouting FlexInt  `json:"exitnodes-local-routing,omitempty"`
	RTImport              string   `json:"rt-import,omitempty"`
	SecondaryControllers  []string `json:"secondary-controllers,omitempty"`
	Fabric                string   `json:"fabric,omitempty"`
	VXLANPort             FlexInt  `json:"vxlan-port,omitempty"`
	// DedicatedVRF, Route and CTZone are a simple zone's dedicated VRF, its static
	// routes (each prefix=<cidr>[,via=<ip>][,iface=<iface>][,distance=<n>]) and the
	// conntrack zone Proxmox assigns that VRF, which is never written.
	DedicatedVRF FlexInt         `json:"dedicated-vrf,omitempty"`
	Route        json.RawMessage `json:"route,omitempty"`
	CTZone       FlexInt         `json:"ct-zone,omitempty"`

	// Digest is zones.cfg's, which a PUT's digest is checked against
	// (pve-network Zones.pm api_get_zone).
	Digest string `json:"digest,omitempty"`
	// Pending and State come with the pending view (pending=1, SDNView): the
	// staged value of each key that differs from the running one, "deleted"
	// for a removed key, and new, changed or deleted (SDN.pm pending_config).
	Pending map[string]json.RawMessage `json:"pending,omitempty"`
	State   string                     `json:"state,omitempty"`
}

// SDNVNet represents an SDN VNet from GET /cluster/sdn/vnets.
type SDNVNet struct {
	VNet      string `json:"vnet"`
	Zone      string `json:"zone"`
	Tag       int    `json:"tag,omitempty"`
	Alias     string `json:"alias,omitempty"`
	VLANAware int    `json:"vlanaware,omitempty"`
	// Isolate is pve-network's "isolate-ports" (VnetPlugin.pm), read by UnmarshalJSON and
	// sent by the VNet forms; Nexara's own API has always called it "isolate".
	Isolate int `json:"isolate,omitempty"`
	// Digest is vnets.cfg's (Vnets.pm api_get_vnet).
	Digest  string                     `json:"digest,omitempty"`
	Pending map[string]json.RawMessage `json:"pending,omitempty"`
	State   string                     `json:"state,omitempty"`
}

// UnmarshalJSON reads Proxmox's "isolate-ports" into Isolate.
func (v *SDNVNet) UnmarshalJSON(data []byte) error {
	type alias SDNVNet
	aux := struct {
		*alias
		IsolatePorts FlexInt `json:"isolate-ports"`
	}{alias: (*alias)(v)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	v.Isolate = int(aux.IsolatePorts)
	return nil
}

// SDNSubnet represents an SDN subnet from GET /cluster/sdn/vnets/{vnet}/subnets.
type SDNSubnet struct {
	Subnet        string          `json:"subnet"`
	Type          string          `json:"type,omitempty"`
	Gateway       string          `json:"gateway,omitempty"`
	SNAT          int             `json:"snat,omitempty"`
	VNet          string          `json:"vnet,omitempty"`
	DHCPRange     json.RawMessage `json:"dhcp-range,omitempty"`
	DHCPDNSServer string          `json:"dhcp-dns-server,omitempty"`
	DNSZonePrefix string          `json:"dnszoneprefix,omitempty"`
	// CIDR, Zone, Network and Mask are what pve-network derives from the id
	// (Subnets.pm sdn_subnets_config: split on "-"), the subnet as created.
	CIDR    string     `json:"cidr,omitempty"`
	Zone    string     `json:"zone,omitempty"`
	Network string     `json:"network,omitempty"`
	Mask    FlexString `json:"mask,omitempty"`
	// Digest is subnets.cfg's (Subnets.pm api_get_subnet).
	Digest  string                     `json:"digest,omitempty"`
	Pending map[string]json.RawMessage `json:"pending,omitempty"`
	State   string                     `json:"state,omitempty"`
}

// SDNController represents an SDN controller from GET /cluster/sdn/controllers.
type SDNController struct {
	Controller   string `json:"controller"`
	Type         string `json:"type"`
	Nodes        string `json:"nodes,omitempty"`
	ASN          int    `json:"asn,omitempty"`
	Peers        string `json:"peers,omitempty"`
	ISISDomain   string `json:"isis-domain,omitempty"`
	ISISIfaces   string `json:"isis-ifaces,omitempty"`
	ISISNET      string `json:"isis-net,omitempty"`
	BGPMultipath int    `json:"bgp-multipath-as-path-relax,omitempty"`
	EBGPMultihop int    `json:"ebgp-multihop,omitempty"`
	Loopback     string `json:"loopback,omitempty"`
	Node         string `json:"node,omitempty"`

	EBGP          FlexInt `json:"ebgp,omitempty"`
	BGPMode       string  `json:"bgp-mode,omitempty"`
	PeerGroupName string  `json:"peer-group-name,omitempty"`
	Fabric        string  `json:"fabric,omitempty"`
	RouteMapIn    string  `json:"route-map-in,omitempty"`
	RouteMapOut   string  `json:"route-map-out,omitempty"`

	// Digest is controllers.cfg's (API2 Controllers.pm api_sdn_controllers_config).
	Digest  string                     `json:"digest,omitempty"`
	Pending map[string]json.RawMessage `json:"pending,omitempty"`
	State   string                     `json:"state,omitempty"`
}

// CreateSDNControllerParams holds parameters for creating an SDN controller.
type CreateSDNControllerParams struct {
	// LockToken is the SDN lock's token when one is held (never in a log or an
	// audit row, hence no JSON name); Proxmox refuses every write without it.
	LockToken    string `json:"-"`
	Controller   string `json:"controller"`
	Type         string `json:"type"`
	ASN          int    `json:"asn,omitempty"`
	Peers        string `json:"peers,omitempty"`
	Nodes        string `json:"nodes,omitempty"`
	ISISDomain   string `json:"isis-domain,omitempty"`
	ISISIfaces   string `json:"isis-ifaces,omitempty"`
	ISISNET      string `json:"isis-net,omitempty"`
	EBGPMultihop int    `json:"ebgp-multihop,omitempty"`
	Loopback     string `json:"loopback,omitempty"`
	Node         string `json:"node,omitempty"`

	// The BGP and EVPN plugins' options (Controllers/{Bgp,Evpn}Plugin.pm).
	EBGP          int    `json:"ebgp,omitempty"`
	BGPMultipath  int    `json:"bgp-multipath-as-path-relax,omitempty"`
	BGPMode       string `json:"bgp-mode,omitempty"`
	PeerGroupName string `json:"peer-group-name,omitempty"`
	Fabric        string `json:"fabric,omitempty"`
	RouteMapIn    string `json:"route-map-in,omitempty"`
	RouteMapOut   string `json:"route-map-out,omitempty"`
}

// UpdateSDNControllerParams holds parameters for updating an SDN controller.
type UpdateSDNControllerParams struct {
	// LockToken is the SDN lock's token when one is held (never in a log or an
	// audit row, hence no JSON name); Proxmox refuses every write without it.
	LockToken    string `json:"-"`
	ASN          int    `json:"asn,omitempty"`
	Peers        string `json:"peers,omitempty"`
	Nodes        string `json:"nodes,omitempty"`
	ISISDomain   string `json:"isis-domain,omitempty"`
	ISISIfaces   string `json:"isis-ifaces,omitempty"`
	ISISNET      string `json:"isis-net,omitempty"`
	EBGPMultihop int    `json:"ebgp-multihop,omitempty"`
	Loopback     string `json:"loopback,omitempty"`
	Node         string `json:"node,omitempty"`

	// The BGP and EVPN plugins' options (Controllers/{Bgp,Evpn}Plugin.pm).
	EBGP          int    `json:"ebgp,omitempty"`
	BGPMultipath  int    `json:"bgp-multipath-as-path-relax,omitempty"`
	BGPMode       string `json:"bgp-mode,omitempty"`
	PeerGroupName string `json:"peer-group-name,omitempty"`
	Fabric        string `json:"fabric,omitempty"`
	RouteMapIn    string `json:"route-map-in,omitempty"`
	RouteMapOut   string `json:"route-map-out,omitempty"`

	// Digest is the digest of the read the change was made from; a stale one
	// is refused (pve-common assert_if_modified).
	Digest string `json:"digest,omitempty"`
	// Delete names the options to clear (SectionConfig's delete list), which a zero
	// or empty value above cannot say.
	Delete []string `json:"delete,omitempty"`
}

// SDNIPAM represents an SDN IPAM plugin from GET /cluster/sdn/ipams.
type SDNIPAM struct {
	IPAM      string `json:"ipam"`
	Type      string `json:"type"`
	URL       string `json:"url,omitempty"`
	Token     string `json:"token,omitempty"`
	SectionID int    `json:"section,omitempty"`
	// Fingerprint pins the plugin's TLS certificate (SHA-256); it is public.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// CreateSDNIPAMParams holds parameters for creating an IPAM plugin.
type CreateSDNIPAMParams struct {
	// LockToken is the SDN lock's token when one is held (never in a log or an
	// audit row, hence no JSON name); Proxmox refuses every write without it.
	LockToken string `json:"-"`
	IPAM      string `json:"ipam"`
	Type      string `json:"type"`
	URL       string `json:"url,omitempty"`
	Token     string `json:"token,omitempty"`
	SectionID int    `json:"section,omitempty"`

	Fingerprint string `json:"fingerprint,omitempty"`
}

// UpdateSDNIPAMParams holds parameters for updating an IPAM plugin.
type UpdateSDNIPAMParams struct {
	// LockToken is the SDN lock's token when one is held (never in a log or an
	// audit row, hence no JSON name); Proxmox refuses every write without it.
	LockToken string `json:"-"`
	URL       string `json:"url,omitempty"`
	Token     string `json:"token,omitempty"`
	SectionID int    `json:"section,omitempty"`

	Fingerprint string `json:"fingerprint,omitempty"`
	// Digest is the digest of the read the change was made from; a stale one
	// is refused (pve-common assert_if_modified).
	Digest string `json:"digest,omitempty"`
	// Delete names the options to clear (SectionConfig's delete list), which a zero
	// or empty value above cannot say.
	Delete []string `json:"delete,omitempty"`
}

// SDNDNS represents an SDN DNS plugin from GET /cluster/sdn/dns.
type SDNDNS struct {
	DNS           string `json:"dns"`
	Type          string `json:"type"`
	URL           string `json:"url,omitempty"`
	Key           string `json:"key,omitempty"`
	ReverseMaskV6 int    `json:"reversemaskv6,omitempty"`
	TTL           int    `json:"ttl,omitempty"`
	// Fingerprint pins the server's TLS certificate (SHA-256); it is public.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// CreateSDNDNSParams holds parameters for creating a DNS plugin.
type CreateSDNDNSParams struct {
	// LockToken is the SDN lock's token when one is held (never in a log or an
	// audit row, hence no JSON name); Proxmox refuses every write without it.
	LockToken string `json:"-"`
	DNS       string `json:"dns"`
	Type      string `json:"type"`
	URL       string `json:"url,omitempty"`
	Key       string `json:"key,omitempty"`

	Fingerprint   string `json:"fingerprint,omitempty"`
	TTL           int    `json:"ttl,omitempty"`
	ReverseMaskV6 int    `json:"reversemaskv6,omitempty"`
}

// UpdateSDNDNSParams holds parameters for updating a DNS plugin.
type UpdateSDNDNSParams struct {
	// LockToken is the SDN lock's token when one is held (never in a log or an
	// audit row, hence no JSON name); Proxmox refuses every write without it.
	LockToken string `json:"-"`
	URL       string `json:"url,omitempty"`
	Key       string `json:"key,omitempty"`

	Fingerprint   string `json:"fingerprint,omitempty"`
	TTL           int    `json:"ttl,omitempty"`
	ReverseMaskV6 int    `json:"reversemaskv6,omitempty"`
	// Digest is the digest of the read the change was made from; a stale one
	// is refused (pve-common assert_if_modified).
	Digest string `json:"digest,omitempty"`
	// Delete names the options to clear (SectionConfig's delete list), which a zero
	// or empty value above cannot say.
	Delete []string `json:"delete,omitempty"`
}

// CreateSDNZoneParams holds parameters for creating an SDN zone.
type CreateSDNZoneParams struct {
	// LockToken is the SDN lock's token when one is held (never in a log or an
	// audit row, hence no JSON name); Proxmox refuses every write without it.
	LockToken    string `json:"-"`
	Zone         string `json:"zone"`
	Type         string `json:"type"`
	Bridge       string `json:"bridge,omitempty"`
	Tag          int    `json:"tag,omitempty"`
	VLANProtocol string `json:"vlan-protocol,omitempty"`
	Peers        string `json:"peers,omitempty"`
	MTU          int    `json:"mtu,omitempty"`
	Nodes        string `json:"nodes,omitempty"`
	IPAM         string `json:"ipam,omitempty"`
	DNS          string `json:"dns,omitempty"`
	ReverseDNS   string `json:"reversedns,omitempty"`
	DNSZone      string `json:"dnszone,omitempty"`
	Controller   string `json:"controller,omitempty"`
	VRFVxlan     int    `json:"vrf-vxlan,omitempty"`
	ExitNodes    string `json:"exitnodes,omitempty"`
	Mac          string `json:"mac,omitempty"`
	AdvSubnets   int    `json:"advertise-subnets,omitempty"`
	DisableArp   int    `json:"disable-arp-nd-suppression,omitempty"`

	// The options sdnZoneOptionsToForm writes.
	DHCP                     string   `json:"dhcp,omitempty"`
	ExitNodesPrimary         string   `json:"exitnodes-primary,omitempty"`
	ExitNodesLocalRouting    int      `json:"exitnodes-local-routing,omitempty"`
	RTImport                 string   `json:"rt-import,omitempty"`
	SecondaryControllers     []string `json:"secondary-controllers,omitempty"`
	Fabric                   string   `json:"fabric,omitempty"`
	VXLANPort                int      `json:"vxlan-port,omitempty"`
	BridgeDisableMacLearning int      `json:"bridge-disable-mac-learning,omitempty"`
	// DedicatedVRF (1) and Route are a simple zone's dedicated VRF and its static
	// routes, one prefix=<cidr>[,via=<ip>][,iface=<iface>][,distance=<n>] each
	// (pve-network Zones/Plugin.pm), sent only on a node with SDN_ZONE_VRF.
	DedicatedVRF int      `json:"dedicated-vrf,omitempty"`
	Route        []string `json:"route,omitempty"`
}

// UpdateSDNZoneParams holds parameters for updating an SDN zone.
type UpdateSDNZoneParams struct {
	// LockToken is the SDN lock's token when one is held (never in a log or an
	// audit row, hence no JSON name); Proxmox refuses every write without it.
	LockToken    string `json:"-"`
	Bridge       string `json:"bridge,omitempty"`
	Tag          int    `json:"tag,omitempty"`
	VLANProtocol string `json:"vlan-protocol,omitempty"`
	Peers        string `json:"peers,omitempty"`
	MTU          int    `json:"mtu,omitempty"`
	Nodes        string `json:"nodes,omitempty"`
	IPAM         string `json:"ipam,omitempty"`
	DNS          string `json:"dns,omitempty"`
	ReverseDNS   string `json:"reversedns,omitempty"`
	DNSZone      string `json:"dnszone,omitempty"`
	Controller   string `json:"controller,omitempty"`
	VRFVxlan     int    `json:"vrf-vxlan,omitempty"`
	ExitNodes    string `json:"exitnodes,omitempty"`
	Mac          string `json:"mac,omitempty"`
	AdvSubnets   int    `json:"advertise-subnets,omitempty"`
	DisableArp   int    `json:"disable-arp-nd-suppression,omitempty"`

	// The options sdnZoneOptionsToForm writes.
	DHCP                     string   `json:"dhcp,omitempty"`
	ExitNodesPrimary         string   `json:"exitnodes-primary,omitempty"`
	ExitNodesLocalRouting    int      `json:"exitnodes-local-routing,omitempty"`
	RTImport                 string   `json:"rt-import,omitempty"`
	SecondaryControllers     []string `json:"secondary-controllers,omitempty"`
	Fabric                   string   `json:"fabric,omitempty"`
	VXLANPort                int      `json:"vxlan-port,omitempty"`
	BridgeDisableMacLearning int      `json:"bridge-disable-mac-learning,omitempty"`
	// DedicatedVRF and Route: see CreateSDNZoneParams.
	DedicatedVRF int      `json:"dedicated-vrf,omitempty"`
	Route        []string `json:"route,omitempty"`

	// Digest is the digest of the read the change was made from; a stale one
	// is refused (pve-common assert_if_modified).
	Digest string `json:"digest,omitempty"`
	// Delete names the options to clear (SectionConfig's delete list), which a zero
	// or empty value above cannot say.
	Delete []string `json:"delete,omitempty"`
}

// CreateSDNVNetParams holds parameters for creating an SDN VNet.
type CreateSDNVNetParams struct {
	// LockToken is the SDN lock's token when one is held (never in a log or an
	// audit row, hence no JSON name); Proxmox refuses every write without it.
	LockToken string `json:"-"`
	VNet      string `json:"vnet"`
	Zone      string `json:"zone"`
	Tag       int    `json:"tag,omitempty"`
	Alias     string `json:"alias,omitempty"`
	VLANAware int    `json:"vlanaware,omitempty"`
	Isolate   int    `json:"isolate,omitempty"`
}

// UpdateSDNVNetParams holds parameters for updating an SDN VNet.
type UpdateSDNVNetParams struct {
	// LockToken is the SDN lock's token when one is held (never in a log or an
	// audit row, hence no JSON name); Proxmox refuses every write without it.
	LockToken string `json:"-"`
	Zone      string `json:"zone,omitempty"`
	Tag       int    `json:"tag,omitempty"`
	Alias     string `json:"alias,omitempty"`
	VLANAware int    `json:"vlanaware,omitempty"`
	Isolate   int    `json:"isolate,omitempty"`
	// Digest is the digest of the read the change was made from; a stale one
	// is refused (pve-common assert_if_modified).
	Digest string `json:"digest,omitempty"`
	// Delete names the options to clear (Vnets.pm's update takes SectionConfig's
	// delete list): "vlanaware" or "isolate-ports", which a 0 above cannot say.
	Delete []string `json:"delete,omitempty"`
}

// CreateSDNSubnetParams holds parameters for creating an SDN subnet.
type CreateSDNSubnetParams struct {
	// LockToken is the SDN lock's token when one is held (never in a log or an
	// audit row, hence no JSON name); Proxmox refuses every write without it.
	LockToken     string   `json:"-"`
	Subnet        string   `json:"subnet"`
	Gateway       string   `json:"gateway,omitempty"`
	SNAT          int      `json:"snat,omitempty"`
	Type          string   `json:"type,omitempty"`
	DHCPRange     []string `json:"dhcp-range,omitempty"`
	DHCPDNSServer string   `json:"dhcp-dns-server,omitempty"`
	DNSZonePrefix string   `json:"dnszoneprefix,omitempty"`
}

// UpdateSDNSubnetParams holds parameters for updating an SDN subnet.
type UpdateSDNSubnetParams struct {
	// LockToken is the SDN lock's token when one is held (never in a log or an
	// audit row, hence no JSON name); Proxmox refuses every write without it.
	LockToken     string   `json:"-"`
	Gateway       string   `json:"gateway,omitempty"`
	SNAT          int      `json:"snat,omitempty"`
	DHCPRange     []string `json:"dhcp-range,omitempty"`
	DHCPDNSServer string   `json:"dhcp-dns-server,omitempty"`
	DNSZonePrefix string   `json:"dnszoneprefix,omitempty"`
	// Digest is the digest of the read the change was made from; a stale one
	// is refused (pve-common assert_if_modified).
	Digest string `json:"digest,omitempty"`
	// Delete names the options to clear (SectionConfig's delete list), which a zero
	// or empty value above cannot say.
	Delete []string `json:"delete,omitempty"`
}

// HARuleEntry represents an HA rule from GET /cluster/ha/rules (PVE 9+).
type HARuleEntry struct {
	Rule      string `json:"rule"`
	Type      string `json:"type"`      // "node-affinity" or "resource-affinity"
	Resources string `json:"resources"` // "vm:100,ct:101"
	Nodes     string `json:"nodes"`     // node-affinity only
	// Strict and Disable are plain ints rather than FlexBool on purpose,
	// checked against upstream rather than assumed:
	// PVE::SectionConfig::check_value numifies a boolean (`return $value + 0`)
	// before it is ever serialised, pve-manager passes no return-schema
	// verification, and the formatter is a plain to_json with no
	// convert_blessed — so these arrive as JSON 0/1, never true/false or
	// "0"/"1". An absent key stays absent: PVE::HA::Rules::set_rule_defaults
	// tests `!$properties->{$prop}->{default}`, so a default of 0 is never
	// injected, and Go's zero value says the same thing.
	//
	// FlexBool would not be free insurance either: it has no MarshalJSON, so
	// it would re-serialise as true/false and break the SPA, which tests
	// `r.disable !== 1`. If PVE ever did change shape, an int fails loudly at
	// Unmarshal — and the callers that used to discard that error now stop
	// rather than treating an unreadable listing as an empty one.
	Strict   int    `json:"strict"`
	Affinity string `json:"affinity"` // resource-affinity: "positive" or "negative"
	Comment  string `json:"comment"`
	Disable  int    `json:"disable"`
	// Digest is the whole rules.cfg's, Order the rule's place in it, and
	// Errors check_feasibility's verdict on it (Rules.pm $get_api_ha_rule).
	Digest string       `json:"digest,omitempty"`
	Order  int          `json:"order,omitempty"`
	Errors HARuleErrors `json:"errors,omitempty"`
}

// InEffect reports whether the HA stack applies the rule: it is enabled and
// check_feasibility found nothing wrong with it, since a rule with errors is
// dropped before anything is scheduled (PVE::HA::Rules::transform). DRS and
// the rolling pre-flight enforce only these.
func (r HARuleEntry) InEffect() bool { return r.Disable == 0 && len(r.Errors) == 0 }

// HARuleErrors is what Proxmox blames, per option, on an HA rule or resource:
// a rule's {option: [message, …]} (pve-ha-manager Rules.pm, from
// check_feasibility) or a resource's {group: "message"} (Resources.pm index).
// A lone string decodes as a one-message list.
type HARuleErrors map[string][]string

func (e *HARuleErrors) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("HA errors: %w", err)
	}
	if raw == nil {
		*e = nil
		return nil
	}
	out := make(HARuleErrors, len(raw))
	for opt, v := range raw {
		var one string
		if json.Unmarshal(v, &one) == nil {
			out[opt] = []string{one}
			continue
		}
		var many []string
		if err := json.Unmarshal(v, &many); err != nil {
			return fmt.Errorf("HA errors for %q: %w", opt, err)
		}
		out[opt] = many
	}
	*e = out
	return nil
}

// CreateHARuleParams holds parameters for creating an HA rule via POST /cluster/ha/rules/{type}.
type CreateHARuleParams struct {
	Rule      string `json:"rule"`
	Resources string `json:"resources"`
	Nodes     string `json:"nodes,omitempty"`
	Strict    int    `json:"strict,omitempty"`
	Affinity  string `json:"affinity,omitempty"`
	Comment   string `json:"comment,omitempty"`
	// Disable creates the rule disabled when non-zero. pve-ha-manager's
	// create_rule drops a false disable, so only a true one is sent.
	Disable int `json:"disable,omitempty"`
}

// UpdateHARuleParams holds parameters for updating an HA rule via
// PUT /cluster/ha/rules/{rule}. All fields are optional; the rule's `type`
// is required by Proxmox and supplied separately.
type UpdateHARuleParams struct {
	Resources *string `json:"resources,omitempty"`
	Nodes     *string `json:"nodes,omitempty"`
	Strict    *int    `json:"strict,omitempty"`
	Affinity  *string `json:"affinity,omitempty"`
	Comment   *string `json:"comment,omitempty"`
	Disable   *int    `json:"disable,omitempty"`
	Digest    string  `json:"digest,omitempty"`
}

// NetworkInterfaceOptions holds the settings shared by the create and update
// forms of POST/PUT /nodes/{node}/network. Every field maps 1:1 to a Proxmox
// parameter; which ones apply depends on the interface type. method, method6,
// bridge_stp and bridge_fd are not among them: Proxmox's $confdesc has none of
// the four (PVE/API2/Network.pm, additionalProperties 0).
type NetworkInterfaceOptions struct {
	Address  string `json:"address,omitempty"`
	Netmask  string `json:"netmask,omitempty"`
	Gateway  string `json:"gateway,omitempty"`
	CIDR     string `json:"cidr,omitempty"`
	Address6 string `json:"address6,omitempty"`
	Netmask6 string `json:"netmask6,omitempty"`
	Gateway6 string `json:"gateway6,omitempty"`
	CIDR6    string `json:"cidr6,omitempty"`

	// Autostart is sent only when set: an update that leaves it out keeps the
	// interface as it was, and 0 is the explicit off.
	Autostart *int   `json:"autostart,omitempty"`
	Comments  string `json:"comments,omitempty"`
	Comments6 string `json:"comments6,omitempty"`
	MTU       int    `json:"mtu,omitempty"`

	BridgePorts     string `json:"bridge_ports,omitempty"`
	BridgeVLANAware int    `json:"bridge_vlan_aware,omitempty"`
	BridgeVIDs      string `json:"bridge_vids,omitempty"`

	Slaves             string `json:"slaves,omitempty"`
	BondMode           string `json:"bond_mode,omitempty"`
	BondXmitHashPolicy string `json:"bond_xmit_hash_policy,omitempty"`
	BondPrimary        string `json:"bond-primary,omitempty"`

	OVSBridge  string `json:"ovs_bridge,omitempty"`
	OVSPorts   string `json:"ovs_ports,omitempty"`
	OVSBonds   string `json:"ovs_bonds,omitempty"`
	OVSOptions string `json:"ovs_options,omitempty"`
	OVSTag     int    `json:"ovs_tag,omitempty"`

	VLANID        int    `json:"vlan-id,omitempty"`
	VLANRawDevice string `json:"vlan-raw-device,omitempty"`

	// VRF and IPForward need pve-manager 9.2.34 on the node
	// (CapNodeNetworkVRF). IPForward is sent only when set, 0 the explicit off.
	VRF       string `json:"vrf,omitempty"`
	IPForward *int   `json:"ip-forward,omitempty"`
}

// CreateNetworkInterfaceParams holds parameters for creating a network interface.
type CreateNetworkInterfaceParams struct {
	Iface string `json:"iface"`
	Type  string `json:"type"`
	NetworkInterfaceOptions
}

// UpdateNetworkInterfaceParams holds parameters for updating a network interface.
type UpdateNetworkInterfaceParams struct {
	Type string `json:"type"`
	NetworkInterfaceOptions
	// Delete names the Proxmox settings to unset on this interface. An empty
	// string in a form field is not enough to clear an existing value — the
	// key has to be listed here, exactly as Proxmox's own UI does it.
	Delete []string `json:"delete,omitempty"`
}

// NodeTask represents a completed or running task from GET /nodes/{node}/tasks.
type NodeTask struct {
	UPID      string `json:"upid"`
	Node      string `json:"node"`
	PID       int    `json:"pid"`
	PStart    int    `json:"pstart"`
	StartTime int64  `json:"starttime"`
	EndTime   int64  `json:"endtime"`
	Type      string `json:"type"`
	ID        string `json:"id"`
	User      string `json:"user"`
	// TokenID is the API token a task ran under, when Proxmox splits it off the
	// user: the node task list (Tasks.pm, convert_token_task) reports user and
	// tokenid apart, so User is the bare user@realm there.
	TokenID string `json:"tokenid,omitempty"`
	Status  string `json:"status"`
}

// AptUpdate represents a pending package update from GET /nodes/{node}/apt/update.
type AptUpdate struct {
	Package     string `json:"Package"`
	Title       string `json:"Title"`
	Description string `json:"Description"`
	Origin      string `json:"Origin"`
	Priority    string `json:"Priority"`
	OldVersion  string `json:"OldVersion"`
	NewVersion  string `json:"Version"`
	Section     string `json:"Section"`
	Arch        string `json:"Arch"`
	// NotifyStatus is the version Proxmox has already sent a notification
	// for; absent until it has.
	NotifyStatus string `json:"NotifyStatus,omitempty"`
	// ExtraInfo is Proxmox Backup Server's note on a package of its version
	// list: the running kernel on proxmox-backup, the running server version
	// on proxmox-backup-server (proxmox-apt get_package_versions).
	ExtraInfo string `json:"ExtraInfo,omitempty"`
}

// AptPackageVersion is one package of GET /nodes/{node}/apt/versions: an
// apt/update entry's fields, where OldVersion is the installed version, with
// its state and, on proxmox-ve and pve-manager, what is running.
type AptPackageVersion struct {
	AptUpdate
	CurrentState   string `json:"CurrentState"`
	RunningKernel  string `json:"RunningKernel,omitempty"`
	ManagerVersion string `json:"ManagerVersion,omitempty"`
}

// AptChangelogGroup is one source package of GET
// /nodes/{node}/apt/update-changelogs (pve-manager 9.2.31): the binary packages
// the pending updates change and the changelog entries between their
// versions, or why the changelog could not be read.
type AptChangelogGroup struct {
	// Source is absent when no changelog is installed for the packages or
	// the source package is not known.
	Source   string              `json:"source,omitempty"`
	Packages []AptChangePackage  `json:"packages"`
	Entries  []AptChangelogEntry `json:"entries"`
	Error    string              `json:"error,omitempty"`
	// UnlistedVersion: the changelog does not list the version the entries
	// go up to (a signed kernel), so they are only its newest one.
	UnlistedVersion FlexBool `json:"unlisted-version,omitempty"`
}

// AptChangePackage is a binary package of an AptChangelogGroup.
type AptChangePackage struct {
	Package    string   `json:"package"`
	Action     string   `json:"action"` // install, reinstall, upgrade, downgrade, remove, purge, disappear
	OldVersion string   `json:"old-version,omitempty"`
	NewVersion string   `json:"new-version,omitempty"`
	Arch       string   `json:"arch,omitempty"`
	Automatic  FlexBool `json:"automatic,omitempty"`
}

// AptChangelogEntry is one entry of a source package's changelog.
type AptChangelogEntry struct {
	Package       string `json:"package"`
	Version       string `json:"version"`
	Distributions string `json:"distributions"`
	Urgency       string `json:"urgency,omitempty"`
	Changes       string `json:"changes"`
	Maintainer    string `json:"maintainer,omitempty"`
	Date          string `json:"date,omitempty"`
}

// AptRepositoryResponse is the full response from GET /nodes/{node}/apt/repositories.
type AptRepositoryResponse struct {
	Digest        string               `json:"digest"`
	Files         []AptRepositoryFile  `json:"files"`
	Infos         []AptRepositoryInfo  `json:"infos"`
	StandardRepos []AptStandardRepo    `json:"standard-repos"`
	Errors        []AptRepositoryError `json:"errors"`
}

// AptRepositoryFile represents a single source file and its repositories.
type AptRepositoryFile struct {
	Path         string          `json:"path"`
	FileType     string          `json:"file-type"`
	Repositories []AptRepository `json:"repositories"`
}

// AptRepository represents a single repository entry within a source file.
type AptRepository struct {
	Types      []string        `json:"Types"`
	URIs       []string        `json:"URIs"`
	Suites     []string        `json:"Suites"`
	Components []string        `json:"Components"`
	Options    []AptRepoOption `json:"Options"`
	Comment    string          `json:"Comment"`
	Enabled    AptFlag         `json:"Enabled"`
	FileType   string          `json:"FileType"`
}

// AptFlag is a repository flag the browser reads as 1 or 0. Proxmox VE sends
// it as a number and Proxmox Backup Server as a boolean (proxmox-apt's
// APTRepository.Enabled, APTStandardRepository.status), so it takes either.
type AptFlag int

// UnmarshalJSON reads a number or a boolean.
func (f *AptFlag) UnmarshalJSON(b []byte) error {
	var on FlexBool
	if err := on.UnmarshalJSON(b); err != nil {
		return err
	}
	*f = 0
	if on {
		*f = 1
	}
	return nil
}

// AptRepoOption is a key-value pair for repository options.
type AptRepoOption struct {
	Key    string   `json:"Key"`
	Values []string `json:"Values"`
}

// AptRepositoryInfo holds info or warning messages about repositories.
type AptRepositoryInfo struct {
	Path     string `json:"path"`
	Index    int    `json:"index"`
	Property string `json:"property"`
	Kind     string `json:"kind"`
	Message  string `json:"message"`
}

// AptStandardRepo represents a well-known Proxmox repository that can be added.
type AptStandardRepo struct {
	Handle      string  `json:"handle"`
	Name        string  `json:"name"`
	Status      AptFlag `json:"status"`
	Description string  `json:"description"`
}

// AptRepositoryError represents an error from parsing repository files.
type AptRepositoryError struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

// BackupParams holds parameters for triggering a vzdump backup.
type BackupParams struct {
	// VMID, All and Pool select the guests; at least one is set (Exclude and
	// Stop qualify the selection, and are sent only when given).
	VMID     string `json:"vmid,omitempty"`
	All      *bool  `json:"all,omitempty"`
	Exclude  string `json:"exclude,omitempty"`
	Pool     string `json:"pool,omitempty"`
	Stop     *bool  `json:"stop,omitempty"`
	Storage  string `json:"storage,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Compress string `json:"compress,omitempty"`
	// Remove, when set, is sent as remove=0|1; nil sends nothing, which leaves
	// vzdump's default (1: prune by the storage's retention policy).
	Remove *bool `json:"remove,omitempty"`
	// Protected, when set, is sent as protected=0|1: the backup is kept from
	// pruning and deletion until released. Proxmox requires a storage with it.
	Protected *bool `json:"protected,omitempty"`
	// NotesTemplate is the backup's notes on one line (\n and \\ escaped), with
	// {{guestname}} and the other variables filled in by vzdump; it requires a
	// storage. The rest are vzdump's own options. Each "" sends nothing.
	NotesTemplate          string `json:"notes-template,omitempty"`
	NotificationMode       string `json:"notification-mode,omitempty"`
	MailTo                 string `json:"mailto,omitempty"`
	PBSChangeDetectionMode string `json:"pbs-change-detection-mode,omitempty"`
	BackupOptions
}

// BackupOptions are vzdump's options that Proxmox's Back up now window does not
// offer (pve-guest-common VZDump/Common.pm), each sent only when set: a string
// when not empty, a number or flag when not nil, and each excluded path as
// exclude-path repeated. The three property strings go as strings.
type BackupOptions struct {
	ExcludePath      []string `json:"exclude-path,omitempty"`
	BWLimit          *int     `json:"bwlimit,omitempty"`
	IONice           *int     `json:"ionice,omitempty"`
	Zstd             *int     `json:"zstd,omitempty"`
	Pigz             *int     `json:"pigz,omitempty"`
	LockWait         *int     `json:"lockwait,omitempty"`
	StopWait         *int     `json:"stopwait,omitempty"`
	StdExcludes      *bool    `json:"stdexcludes,omitempty"`
	Fleecing         string   `json:"fleecing,omitempty"`
	Performance      string   `json:"performance,omitempty"`
	PruneBackups     string   `json:"prune-backups,omitempty"`
	MailNotification string   `json:"mailnotification,omitempty"`
}

// BackupDefaults is what vzdump on a node would use for a backup to a storage
// (GET /nodes/{node}/vzdump/defaults): the keys Proxmox's Back up now window
// reads, each nil when Proxmox sent none. mailto comes only to a token holding
// Sys.Audit on the node.
type BackupDefaults struct {
	Storage          *string `json:"storage,omitempty"`
	Mode             *string `json:"mode,omitempty"`
	NotificationMode *string `json:"notification-mode,omitempty"`
	MailTo           *string `json:"mailto,omitempty"`
	NotesTemplate    *string `json:"notes-template,omitempty"`
	PruneBackups     *string `json:"prune-backups,omitempty"`
}

// BackupJob represents a cluster-level vzdump backup job schedule.
type BackupJob struct {
	ID string `json:"id"`
	// Enabled is a pointer so the three states PVE can report stay distinct:
	// absent (the job never set it, which vzdump treats as enabled), 0 and 1.
	// As a plain int with omitempty, a disabled job re-encoded to the frontend
	// as "no enabled field" and read back as enabled — so opening it in the
	// edit dialog and saving would have switched it back on.
	Enabled          *int   `json:"enabled,omitempty"`
	Type             string `json:"type,omitempty"`
	Schedule         string `json:"schedule,omitempty"`
	Storage          string `json:"storage,omitempty"`
	Node             string `json:"node,omitempty"`
	VMID             string `json:"vmid,omitempty"`
	All              int    `json:"all,omitempty"`
	Exclude          string `json:"exclude,omitempty"`
	Pool             string `json:"pool,omitempty"`
	Mode             string `json:"mode,omitempty"`
	Compress         string `json:"compress,omitempty"`
	MailNotification string `json:"mailnotification,omitempty"`
	MailTo           string `json:"mailto,omitempty"`
	NextRun          int64  `json:"next-run,omitempty"`
	Comment          string `json:"comment,omitempty"`

	NotificationMode       string    `json:"notification-mode,omitempty"`
	NotesTemplate          string    `json:"notes-template,omitempty"`
	BWLimit                *FlexInt  `json:"bwlimit,omitempty"`
	Zstd                   *FlexInt  `json:"zstd,omitempty"`
	RepeatMissed           *FlexBool `json:"repeat-missed,omitempty"`
	PBSChangeDetectionMode string    `json:"pbs-change-detection-mode,omitempty"`
	// PruneBackups, Fleecing and Performance are written as property strings
	// and read back parsed into objects (pve-guest-common VZDump/JobBase.pm
	// decode_value). They are kept key by key, the keys Nexara does not edit
	// included, so the dialog can send them back unchanged.
	PruneBackups PropertyObject `json:"prune-backups,omitempty"`
	Fleecing     PropertyObject `json:"fleecing,omitempty"`
	Performance  PropertyObject `json:"performance,omitempty"`
	// The options Proxmox's job editor does not show, as a job stores them:
	// integers and booleans numified (pve-common SectionConfig check_value),
	// exclude-path an array, a line each. tmpdir, dumpdir and script only
	// root@pam may set; they are paths, not secrets.
	ExcludePath []string  `json:"exclude-path,omitempty"`
	IONice      *FlexInt  `json:"ionice,omitempty"`
	LockWait    *FlexInt  `json:"lockwait,omitempty"`
	StopWait    *FlexInt  `json:"stopwait,omitempty"`
	Pigz        *FlexInt  `json:"pigz,omitempty"`
	StdExcludes *FlexBool `json:"stdexcludes,omitempty"`
	Protected   *FlexBool `json:"protected,omitempty"`
	Remove      *FlexBool `json:"remove,omitempty"`
	Quiet       *FlexBool `json:"quiet,omitempty"`
	Stop        *FlexBool `json:"stop,omitempty"`
	TmpDir      string    `json:"tmpdir,omitempty"`
	DumpDir     string    `json:"dumpdir,omitempty"`
	Script      string    `json:"script,omitempty"`
}

// PruneMark is one backup a prune considers (PruneStorageBackupsPreview). Mark is
// keep, remove, protected, or renamed for a backup Proxmox will not touch
// because its name does not follow vzdump's.
type PruneMark struct {
	Volid string  `json:"volid"`
	Ctime FlexInt `json:"ctime"`
	Mark  string  `json:"mark"`
	Type  string  `json:"type"`
	VMID  FlexInt `json:"vmid"`
}

// BackupJobGuest is one guest a backup job covers (BackupJobGuests).
type BackupJobGuest struct {
	VMID FlexInt `json:"id"`
	// Type is qemu or lxc, or unknown for a guest removed but not purged from
	// the job, which then has no name.
	Type string `json:"type"`
	Name string `json:"name,omitempty"`
}

// ScheduleEvent is one time a schedule fires (AnalyzeSchedule): a UNIX
// timestamp, and Proxmox's own text of it in UTC.
type ScheduleEvent struct {
	Timestamp FlexInt `json:"timestamp"`
	UTC       string  `json:"utc"`
}

// PropertyObject is a property string Proxmox reads back as a JSON object, each
// value as its text: a number's digits, a boolean as 1 or 0. It also takes the
// string itself, and takes anything else as nothing rather than failing: one
// job's odd value must not fail the whole job list.
type PropertyObject map[string]string

func (p *PropertyObject) UnmarshalJSON(b []byte) error {
	*p = nil
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil
	}
	obj := PropertyObject{}
	switch t := v.(type) {
	case string:
		parsed, ok := pvefield.ParsePropertyString(t, "")
		if !ok {
			return nil
		}
		obj = parsed
	case map[string]any:
		for key, value := range t {
			switch x := value.(type) {
			case string:
				if x != "" {
					obj[key] = x
				}
			case json.Number:
				obj[key] = x.String()
			case bool:
				obj[key] = "0"
				if x {
					obj[key] = "1"
				}
			}
		}
	}
	if len(obj) > 0 {
		*p = obj
	}
	return nil
}

// BackupJobParams holds parameters for creating or updating a backup job. It
// has no type: create_job and update_job take none (PVE/API2/Backup.pm,
// additionalProperties 0), and one sent is refused.
type BackupJobParams struct {
	Enabled          *int   `json:"enabled,omitempty"`
	Schedule         string `json:"schedule,omitempty"`
	Storage          string `json:"storage,omitempty"`
	Node             string `json:"node,omitempty"`
	VMID             string `json:"vmid,omitempty"`
	All              *int   `json:"all,omitempty"`
	Exclude          string `json:"exclude,omitempty"`
	Pool             string `json:"pool,omitempty"`
	Mode             string `json:"mode,omitempty"`
	Compress         string `json:"compress,omitempty"`
	MailNotification string `json:"mailnotification,omitempty"`
	MailTo           string `json:"mailto,omitempty"`
	Comment          string `json:"comment,omitempty"`

	NotificationMode       string `json:"notification-mode,omitempty"`
	NotesTemplate          string `json:"notes-template,omitempty"`
	PruneBackups           string `json:"prune-backups,omitempty"`
	Fleecing               string `json:"fleecing,omitempty"`
	Performance            string `json:"performance,omitempty"`
	BWLimit                *int   `json:"bwlimit,omitempty"`
	Zstd                   *int   `json:"zstd,omitempty"`
	RepeatMissed           *int   `json:"repeat-missed,omitempty"`
	PBSChangeDetectionMode string `json:"pbs-change-detection-mode,omitempty"`

	// The options Proxmox's job editor does not offer (pve-guest-common
	// VZDump/Common.pm), each sent when set. ExcludePath goes as the key
	// repeated, one path each, which Proxmox reads as its array.
	ExcludePath []string `json:"exclude-path,omitempty"`
	IONice      *int     `json:"ionice,omitempty"`
	LockWait    *int     `json:"lockwait,omitempty"`
	StopWait    *int     `json:"stopwait,omitempty"`
	Pigz        *int     `json:"pigz,omitempty"`
	StdExcludes *bool    `json:"stdexcludes,omitempty"`
	Protected   *bool    `json:"protected,omitempty"`
	Remove      *bool    `json:"remove,omitempty"`
	Stop        *bool    `json:"stop,omitempty"`

	// ID names a new job (PVE's "id"). Only sent on create.
	ID string `json:"id,omitempty"`
	// Delete names job properties to unset (PVE's "delete" parameter). Only
	// honoured on update; used to clear the properties a job no longer uses.
	Delete []string `json:"delete,omitempty"`
}

// DeletableBackupJobKeys are the job options a caller may name in an update's
// delete: the ones Nexara's dialog can empty, and the API-only ones after them.
// The guest selection is cleared by the handler as it switches selections,
// node and comment by an explicit empty value, and the rest (schedule,
// storage, mode, …) is nothing a job goes without.
var DeletableBackupJobKeys = []string{
	"notification-mode", "mailto", "mailnotification", "notes-template", "prune-backups",
	"fleecing", "performance", "bwlimit", "zstd", "repeat-missed", "pbs-change-detection-mode",
	"exclude-path", "ionice", "lockwait", "stopwait", "pigz", "stdexcludes", "protected", "remove", "stop",
}

// BackupJobRun is what RunBackupJob did, node by node. Every node it
// considered is in exactly one of the four lists, each in node-name order.
type BackupJobRun struct {
	// Tasks are the vzdump workers Proxmox started, one per node that
	// answered with a UPID. Each is a running task the caller must record
	// (handlers.TrackTask).
	Tasks []BackupJobRunTask
	// Skipped names the nodes vzdump answered "OK" on: none of the job's
	// guests is there, so it started no backup. With StopsRunningBackups set
	// it did do something first — see there.
	Skipped []string
	// Failed are the nodes where no backup started, for certain. Three were
	// sent nothing: not online (a *NodeNotOnlineError), a node name this
	// client would not put in a path (ErrInvalidInput), and a request that
	// was never written to a connection (ErrRequestNotSent). The rest were
	// sent a request Proxmox refused (see vzdumpRefused).
	Failed []BackupJobRunFailure
	// Unconfirmed are the nodes a request was written to whose answer did not
	// say whether vzdump started a worker: a connection that failed after the
	// request went, a proxy status, a 500, an unreadable reply, a reply that
	// is neither a task nor "OK", or a task id that cannot be tracked. A
	// backup may be running on any of them, so the task list is the place to
	// look before running the job again.
	Unconfirmed []BackupJobRunFailure
	// Sent counts the nodes a vzdump request was written to: every node in
	// Tasks, Skipped and Unconfirmed, and those Proxmox refused. A connection
	// that failed after the request was written counts, because Proxmox may
	// have acted on it; a request that was never written does not.
	Sent int
	// StopsRunningBackups is the job's stop flag. With it set, vzdump stops
	// the backup already running on a node before it answers there with a
	// task or with "OK" (PVE/API2/VZDump.pm, vzdump: stop_running_backups,
	// then `return 'OK' if !scalar(@{$local_vmids})`), so a Skipped node is
	// one where a running backup may have been stopped, not one where nothing
	// happened. A node Proxmox refused may have had its backup stopped too —
	// the storage permission check comes after the stop — though one refused
	// by the parameter schema or an earlier permission check, the stop's own
	// Sys.Modify check among them, did not.
	StopsRunningBackups bool
}

// BackupJobRunTask is one vzdump worker a backup job run started.
type BackupJobRunTask struct {
	Node string
	UPID string
}

// BackupJobRunFailure is one node a backup job run did not start a backup on,
// or did not confirm one on, and why.
type BackupJobRunFailure struct {
	Node string
	Err  error
}

// --- Phase 9: Datacenter Feature Parity Types ---

// ClusterOptions represents the datacenter.cfg options from GET /cluster/options.
// Fields that Proxmox may return as either a string or a JSON object (property strings)
// are typed as interface{} to handle both PVE versions gracefully.
//
// Replication, U2F, WebAuthn and TokenPolicy are property strings Proxmox parses
// into objects (pve-cluster DataCenterConfig.pm parse_datacenter_config);
// ConsentText (base64) and Location it leaves as stored. AllowedTags is not in
// datacenter.cfg: get_options adds the tags this caller may set (Cluster.pm).
type ClusterOptions struct {
	Console        string         `json:"console,omitempty"`
	Keyboard       string         `json:"keyboard,omitempty"`
	Language       string         `json:"language,omitempty"`
	EmailFrom      string         `json:"email_from,omitempty"`
	HTTPProxy      string         `json:"http_proxy,omitempty"`
	MacPrefix      string         `json:"mac_prefix,omitempty"`
	Migration      interface{}    `json:"migration,omitempty"`
	Replication    PropertyObject `json:"replication,omitempty"`
	BWLimit        interface{}    `json:"bwlimit,omitempty"`
	NextID         interface{}    `json:"next-id,omitempty"`
	HA             interface{}    `json:"ha,omitempty"`
	Fencing        string         `json:"fencing,omitempty"`
	CRS            interface{}    `json:"crs,omitempty"`
	MaxWorkers     FlexInt        `json:"max_workers,omitempty"`
	Description    string         `json:"description,omitempty"`
	U2F            PropertyObject `json:"u2f,omitempty"`
	WebAuthn       PropertyObject `json:"webauthn,omitempty"`
	TokenPolicy    PropertyObject `json:"token-policy,omitempty"`
	ConsentText    string         `json:"consent-text,omitempty"`
	Location       string         `json:"location,omitempty"`
	RegisteredTags SemicolonList  `json:"registered-tags,omitempty"`
	UserTagAccess  interface{}    `json:"user-tag-access,omitempty"`
	TagStyle       interface{}    `json:"tag-style,omitempty"`
	AllowedTags    []string       `json:"allowed-tags,omitempty"`
	Digest         string         `json:"digest,omitempty"`
}

// UpdateClusterOptionsParams holds parameters for PUT /cluster/options.
type UpdateClusterOptionsParams struct {
	Console        *string `json:"console,omitempty"`
	Keyboard       *string `json:"keyboard,omitempty"`
	Language       *string `json:"language,omitempty"`
	EmailFrom      *string `json:"email_from,omitempty"`
	HTTPProxy      *string `json:"http_proxy,omitempty"`
	MacPrefix      *string `json:"mac_prefix,omitempty"`
	Migration      *string `json:"migration,omitempty"`
	Replication    *string `json:"replication,omitempty"`
	BWLimit        *string `json:"bwlimit,omitempty"`
	NextID         *string `json:"next-id,omitempty"`
	HA             *string `json:"ha,omitempty"`
	Fencing        *string `json:"fencing,omitempty"`
	CRS            *string `json:"crs,omitempty"`
	MaxWorkers     *int    `json:"max_workers,omitempty"`
	Description    *string `json:"description,omitempty"`
	U2F            *string `json:"u2f,omitempty"`
	WebAuthn       *string `json:"webauthn,omitempty"`
	TokenPolicy    *string `json:"token-policy,omitempty"`
	ConsentText    *string `json:"consent-text,omitempty"`
	Location       *string `json:"location,omitempty"`
	RegisteredTags *string `json:"registered-tags,omitempty"`
	UserTagAccess  *string `json:"user-tag-access,omitempty"`
	TagStyle       *string `json:"tag-style,omitempty"`
	Delete         string  `json:"delete,omitempty"`
}

// CreateHAResourceParams holds parameters for POST /cluster/ha/resources.
//
// MaxRestart, MaxRelocate and Failback are pointers because nil ("send no
// key, so Proxmox applies its default") and 0 are different requests, and
// Proxmox's default for all three is 1. See CreateHAResource.
type CreateHAResourceParams struct {
	SID           string `json:"sid"`
	State         string `json:"state,omitempty"`
	Group         string `json:"group,omitempty"`
	MaxRestart    *int   `json:"max_restart,omitempty"`
	MaxRelocate   *int   `json:"max_relocate,omitempty"`
	Comment       string `json:"comment,omitempty"`
	Failback      *int   `json:"failback,omitempty"`
	AutoRebalance *int   `json:"auto-rebalance,omitempty"`
}

// UpdateHAResourceParams holds parameters for PUT /cluster/ha/resources/{sid}.
type UpdateHAResourceParams struct {
	State         *string `json:"state,omitempty"`
	Group         *string `json:"group,omitempty"`
	MaxRestart    *int    `json:"max_restart,omitempty"`
	MaxRelocate   *int    `json:"max_relocate,omitempty"`
	Comment       *string `json:"comment,omitempty"`
	Failback      *int    `json:"failback,omitempty"`
	AutoRebalance *int    `json:"auto-rebalance,omitempty"`
	Digest        string  `json:"digest,omitempty"`
}

// CreateHAGroupParams holds parameters for POST /cluster/ha/groups.
type CreateHAGroupParams struct {
	Group      string `json:"group"`
	Nodes      string `json:"nodes"`
	Restricted int    `json:"restricted,omitempty"`
	NoFailback int    `json:"nofailback,omitempty"`
	Comment    string `json:"comment,omitempty"`
}

// UpdateHAGroupParams holds parameters for PUT /cluster/ha/groups/{group}.
type UpdateHAGroupParams struct {
	Nodes      *string `json:"nodes,omitempty"`
	Restricted *int    `json:"restricted,omitempty"`
	NoFailback *int    `json:"nofailback,omitempty"`
	Comment    *string `json:"comment,omitempty"`
	Digest     string  `json:"digest,omitempty"`
}

// HAStatusEntry represents an entry from GET /cluster/ha/status/current.
type HAStatusEntry struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Node     string `json:"node,omitempty"`
	Status   string `json:"status"`
	State    string `json:"state,omitempty"`
	CRMState string `json:"crm_state,omitempty"`
	// Quorate is the quorum entry's verdict (pve-ha-manager Status.pm sends
	// quorate, never quorum); nil on every other entry.
	Quorate      *FlexBool `json:"quorate,omitempty"`
	Timestamp    int64     `json:"timestamp,omitempty"`
	RequestState string    `json:"request_state,omitempty"`
	SID          string    `json:"sid,omitempty"`
	// An lrm entry's maintenance flags (pve-ha-manager 5.2.7): requested for
	// the node, and a request queued that the CRM has not processed yet.
	MaintenanceRequested     FlexBool `json:"maintenance-requested,omitempty"`
	MaintenanceRequestQueued FlexBool `json:"maintenance-request-queued,omitempty"`
	// The fencing entry's armed, standby, disarming or disarmed, and while
	// disarmed its freeze or ignore (pve-ha-manager 5.1.3, Status.pm).
	ArmedState   string `json:"armed-state,omitempty"`
	ResourceMode string `json:"resource_mode,omitempty"`
	// A service entry's resource settings, from the config with Proxmox's
	// defaults filled in (read_and_check_resources_config), so unlike
	// HAResource's an unset count or flag reads as its default here.
	Group         string `json:"group,omitempty"`
	MaxRestart    *int   `json:"max_restart,omitempty"`
	MaxRelocate   *int   `json:"max_relocate,omitempty"`
	Failback      *int   `json:"failback,omitempty"`
	Comment       string `json:"comment,omitempty"`
	AutoRebalance *int   `json:"auto-rebalance,omitempty"`
}

// FirewallAlias represents a firewall alias from GET /cluster/firewall/aliases.
type FirewallAlias struct {
	Name    string `json:"name"`
	CIDR    string `json:"cidr"`
	Comment string `json:"comment,omitempty"`
	Digest  string `json:"digest,omitempty"`
}

// FirewallAliasParams holds parameters for creating/updating a firewall alias.
type FirewallAliasParams struct {
	Name    string `json:"name"`
	CIDR    string `json:"cidr"`
	Comment string `json:"comment,omitempty"`
	Rename  string `json:"rename,omitempty"`
}

// FirewallAliasUpdate is the body of an alias update. A nil CIDR or Comment was
// not sent and keeps its value; an empty non-nil Comment clears it.
type FirewallAliasUpdate struct {
	CIDR    *string `json:"cidr,omitempty"`
	Comment *string `json:"comment,omitempty"`
	Rename  string  `json:"rename,omitempty"`
	Digest  string  `json:"digest,omitempty"`
}

// FirewallIPSet represents an IP set from GET /cluster/firewall/ipset.
type FirewallIPSet struct {
	Name    string `json:"name"`
	Comment string `json:"comment,omitempty"`
	Digest  string `json:"digest,omitempty"`
}

// FirewallIPSetUpdate is an IP set's rename or comment edit. An empty Rename
// keeps the name, and a nil Comment is not sent.
type FirewallIPSetUpdate struct {
	Rename  string  `json:"rename,omitempty"`
	Comment *string `json:"comment,omitempty"`
	Digest  string  `json:"digest,omitempty"`
}

// FirewallIPSetEntry represents an entry in an IP set.
type FirewallIPSetEntry struct {
	CIDR    string `json:"cidr"`
	NoMatch int    `json:"nomatch,omitempty"`
	Comment string `json:"comment,omitempty"`
	// Errors names what pve-firewall could not resolve, an alias the entry
	// names that is gone, with its message.
	Errors map[string]FlexString `json:"errors,omitempty"`
	Digest string                `json:"digest,omitempty"`
}

// FirewallIPSetEntryParams holds parameters for creating/updating an IP set entry.
type FirewallIPSetEntryParams struct {
	CIDR    string `json:"cidr"`
	NoMatch *int   `json:"nomatch,omitempty"`
	Comment string `json:"comment,omitempty"`
}

// FirewallIPSetEntryUpdate is an entry's edit. Proxmox's update_ip replaces
// both nomatch and comment, so both are always sent.
type FirewallIPSetEntryUpdate struct {
	NoMatch bool   `json:"nomatch"`
	Comment string `json:"comment"`
	Digest  string `json:"digest,omitempty"`
}

// FirewallSecurityGroup represents a security group from GET /cluster/firewall/groups.
type FirewallSecurityGroup struct {
	Group   string `json:"group"`
	Comment string `json:"comment,omitempty"`
	Digest  string `json:"digest,omitempty"`
}

// FirewallSecurityGroupParams holds parameters for creating a security group.
type FirewallSecurityGroupParams struct {
	Group   string `json:"group"`
	Comment string `json:"comment,omitempty"`
}

// FirewallSecurityGroupUpdate is a security group's rename or comment edit. An
// empty Rename keeps the name, and a nil Comment is not sent (Proxmox keeps it).
type FirewallSecurityGroupUpdate struct {
	Rename  string  `json:"rename,omitempty"`
	Comment *string `json:"comment,omitempty"`
	Digest  string  `json:"digest,omitempty"`
}

// FirewallLogEntry represents a log entry from GET /nodes/{node}/firewall/log.
type FirewallLogEntry struct {
	N int    `json:"n"`
	T string `json:"t"`
}

// ResourcePoolDetail represents a resource pool with members from GET /pools/{poolid}.
type ResourcePoolDetail struct {
	PoolID  string       `json:"poolid"`
	Comment string       `json:"comment,omitempty"`
	Members []PoolMember `json:"members,omitempty"`
}

// PoolMember represents a member of a resource pool.
type PoolMember struct {
	ID      string  `json:"id"`
	Node    string  `json:"node"`
	Type    string  `json:"type"`
	VMID    int     `json:"vmid,omitempty"`
	Name    string  `json:"name,omitempty"`
	Storage string  `json:"storage,omitempty"`
	Status  string  `json:"status,omitempty"`
	Uptime  int64   `json:"uptime,omitempty"`
	CPU     float64 `json:"cpu,omitempty"`
	MaxCPU  CeilInt `json:"maxcpu,omitempty"`
	Mem     int64   `json:"mem,omitempty"`
	MaxMem  int64   `json:"maxmem,omitempty"`
	Disk    int64   `json:"disk,omitempty"`
	MaxDisk int64   `json:"maxdisk,omitempty"`

	// A VNet member (type "network", PVE 9.3): its list entry, as the update's
	// network parameter takes it, and Proxmox's description of it.
	Network string `json:"network,omitempty"`
	Text    string `json:"text,omitempty"`
}

// CreatePoolParams holds parameters for POST /pools.
type CreatePoolParams struct {
	PoolID  string `json:"poolid"`
	Comment string `json:"comment,omitempty"`
}

// UpdatePoolParams holds parameters for PUT /pools/{poolid}.
type UpdatePoolParams struct {
	Comment *string `json:"comment,omitempty"`
	VMs     string  `json:"vms,omitempty"`
	Storage string  `json:"storage,omitempty"`
	// Network is VNets as "vnet/<zone>/<vnet>[/<tag>|/*]", comma-separated
	// (Proxmox VE 9.3 pools; adding one needs every node on 9.2.34).
	Network string `json:"network,omitempty"`
	Delete  string `json:"delete,omitempty"`
	// AllowMove, when set, is sent as allow-move (pve-manager 8.0.6): a guest
	// in another pool leaves it as it joins this one.
	AllowMove *bool `json:"allow-move,omitempty"`
}

// ReplicationJob represents a replication job from GET /cluster/replication.
type ReplicationJob struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Source   string `json:"source,omitempty"`
	Target   string `json:"target"`
	Guest    int    `json:"guest"`
	JobNum   int    `json:"jobnum,omitempty"`
	Schedule string `json:"schedule,omitempty"`
	// Rate is a number in Proxmox's reply (its section config returns a
	// number-typed property as a number); a string field refused the whole job
	// list as soon as one job had a rate limit.
	Rate      FlexString `json:"rate,omitempty"`
	Comment   string     `json:"comment,omitempty"`
	Disable   int        `json:"disable,omitempty"`
	RemoveJob string     `json:"remove_job,omitempty"`
	Error     string     `json:"error,omitempty"`
	Duration  float64    `json:"duration,omitempty"`
	FailCount int        `json:"fail_count,omitempty"`
	LastSync  int64      `json:"last_sync,omitempty"`
	LastTry   int64      `json:"last_try,omitempty"`
	NextSync  int64      `json:"next_sync,omitempty"`
	PID       int        `json:"pid,omitempty"`
	VMType    string     `json:"vmtype,omitempty"`
	// SkipFreezeFS replicates a running guest without freezing its filesystems
	// (libpve-guest-common-perl 6.0.6); nil when the job does not set it.
	SkipFreezeFS *FlexBool `json:"skip-freeze-fs,omitempty"`
	// StatusKnown is set by Nexara, never by Proxmox: true when a node's
	// GET /nodes/{node}/replication reported this job, so the run-state fields
	// above are real. False means "not read", which is not "no failures".
	StatusKnown bool `json:"status_known"`
	// Digest is replication.cfg's, which only GET /cluster/replication/{id}
	// answers. An edit that sends it back is refused if any job changed since.
	Digest string `json:"digest,omitempty"`
}

// DeletableReplicationJobKeys are the settings a replication edit may clear
// (delete=): the optional ones of guest-common's ReplicationConfig::Cluster
// options, but remove_job and source, which are Proxmox's own bookkeeping.
var DeletableReplicationJobKeys = []string{"rate", "comment", "schedule", "disable", "skip-freeze-fs"}

// CreateReplicationJobParams holds parameters for POST /cluster/replication.
type CreateReplicationJobParams struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Target   string `json:"target"`
	Schedule string `json:"schedule,omitempty"`
	Rate     string `json:"rate,omitempty"`
	Comment  string `json:"comment,omitempty"`
	Disable  *int   `json:"disable,omitempty"`
	// SkipFreezeFS is sent, as 1 or 0, only when the caller chose.
	SkipFreezeFS *bool `json:"skip-freeze-fs,omitempty"`
}

// UpdateReplicationJobParams holds parameters for PUT /cluster/replication/{id}.
type UpdateReplicationJobParams struct {
	Schedule     string `json:"schedule,omitempty"`
	Rate         string `json:"rate,omitempty"`
	Comment      string `json:"comment,omitempty"`
	Disable      *int   `json:"disable,omitempty"`
	SkipFreezeFS *bool  `json:"skip-freeze-fs,omitempty"`
	RemoveJob    string `json:"remove_job,omitempty"`
	// Delete clears these settings (DeletableReplicationJobKeys). Proxmox sets
	// the values sent first, so a setting both sent and named here is cleared.
	Delete []string `json:"delete,omitempty"`
	// Digest is the job read's; empty sends none, and the edit is unconditional.
	Digest string `json:"digest,omitempty"`
}

// DeleteReplicationJobParams are the two flags of DELETE /cluster/replication/{id}
// (PVE/API2/ReplicationConfig.pm delete), each sent only when set. Without
// either, Proxmox marks a local job remove_job=full: its runner then deletes the
// replicated data on the target too. Proxmox refuses the two together.
type DeleteReplicationJobParams struct {
	// Keep marks the job remove_job=local, so the target's copy stays.
	Keep bool
	// Force drops the job's entry at once and cleans up nothing, for a job whose
	// target node is gone.
	Force bool
}

// query is the delete's query string, with a flag only when it is set.
func (d DeleteReplicationJobParams) query() string {
	q := url.Values{}
	if d.Keep {
		q.Set("keep", "1")
	}
	if d.Force {
		q.Set("force", "1")
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

// ReplicationLogEntry represents a log entry from GET /nodes/{node}/replication/{id}/log.
type ReplicationLogEntry struct {
	N int    `json:"n"`
	T string `json:"t"`
}

// ACMEAccount represents an ACME account from GET /cluster/acme/account.
type ACMEAccount struct {
	Name      string      `json:"name,omitempty"`
	Account   interface{} `json:"account,omitempty"`
	Directory string      `json:"directory,omitempty"`
	Location  string      `json:"location,omitempty"`
	TOS       string      `json:"tos,omitempty"`
}

// CreateACMEAccountParams holds parameters for POST /cluster/acme/account.
type CreateACMEAccountParams struct {
	Name      string `json:"name,omitempty"`
	Contact   string `json:"contact"`
	Directory string `json:"directory,omitempty"`
	TOSUrl    string `json:"tos_url,omitempty"`
}

// UpdateACMEAccountParams holds parameters for PUT /cluster/acme/account/{name}.
type UpdateACMEAccountParams struct {
	Contact string `json:"contact,omitempty"`
}

// ACMEPlugin represents an ACME plugin from GET /cluster/acme/plugins (pve-manager
// API2/ACMEPlugin.pm index: each section of plugins.cfg, with its id as plugin).
//
// It has no digest. Proxmox sends one with each plugin, the checksum of
// plugins.cfg, the file that holds every plugin's DNS API credentials (data,
// which the list blanks), and a read that masks a secret does not hand out the
// checksum of the file holding it. ValidationDelay is a pointer because 0 is a
// delay and absent is Proxmox's 30 seconds.
type ACMEPlugin struct {
	Plugin          string   `json:"plugin"`
	Type            string   `json:"type"`
	API             string   `json:"api,omitempty"`
	Data            string   `json:"data,omitempty"`
	ValidationDelay *FlexInt `json:"validation-delay,omitempty"`
	Disable         FlexBool `json:"disable,omitempty"`
	Nodes           string   `json:"nodes,omitempty"`
}

// CreateACMEPluginParams holds parameters for POST /cluster/acme/plugins.
// Disable is sent as 1 or 0 when set; Nodes is a pve-node-list.
type CreateACMEPluginParams struct {
	ID              string `json:"id"`
	Type            string `json:"type"`
	API             string `json:"api,omitempty"`
	Data            string `json:"data,omitempty"`
	ValidationDelay *int   `json:"validation-delay,omitempty"`
	Disable         *bool  `json:"disable,omitempty"`
	Nodes           string `json:"nodes,omitempty"`
}

// UpdateACMEPluginParams holds parameters for PUT /cluster/acme/plugins/{id}.
// Delete names the options to clear, among DeletableACMEPluginKeys.
type UpdateACMEPluginParams struct {
	API             string   `json:"api,omitempty"`
	Data            string   `json:"data,omitempty"`
	ValidationDelay *int     `json:"validation-delay,omitempty"`
	Disable         *bool    `json:"disable,omitempty"`
	Nodes           string   `json:"nodes,omitempty"`
	Delete          []string `json:"delete,omitempty"`
	Digest          string   `json:"digest,omitempty"`
}

// ACMEDirectory represents a directory from GET /cluster/acme/directories.
type ACMEDirectory struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// ACMEChallengeSchema represents a challenge plugin schema from GET /cluster/acme/challenge-schema.
type ACMEChallengeSchema struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Type   string          `json:"type"`
	Schema json.RawMessage `json:"schema,omitempty"`
}

// NodeACMEConfig holds ACME-related fields from GET /nodes/{node}/config.
type NodeACMEConfig struct {
	ACME        string `json:"acme,omitempty"`
	ACMEDomain0 string `json:"acmedomain0,omitempty"`
	ACMEDomain1 string `json:"acmedomain1,omitempty"`
	ACMEDomain2 string `json:"acmedomain2,omitempty"`
	ACMEDomain3 string `json:"acmedomain3,omitempty"`
	ACMEDomain4 string `json:"acmedomain4,omitempty"`
	ACMEDomain5 string `json:"acmedomain5,omitempty"`

	// Delete names the settings to clear. An empty string in the fields above
	// means "leave alone", not "remove" — every one of them is optional in
	// PVE's node config schema, so the only way to take a value out is to name
	// its key here. Write-only: PUT /nodes/{node}/config accepts it, GET never
	// returns it.
	Delete []string `json:"delete,omitempty"`

	// Digest is the node config's SHA1, returned by GET and accepted by PUT,
	// where PVE runs assert_if_modified against it. Passing back the digest a
	// read returned turns a blind overwrite into a compare-and-swap; leaving it
	// empty disables the check (PVE skips it unless both sides are set).
	Digest string `json:"digest,omitempty"`
}

// NodeOptions holds the five settings of GET/PUT /nodes/{node}/config that are
// not ACME — the node's own file, /etc/pve/nodes/<node>/config — and that
// file's digest. The ACME keys live in the same file and belong to
// NodeACMEConfig; neither struct carries the other's.
//
// Read an absent field as UNSET, not as Proxmox's default: parse_config
// returns only the keys the file holds, so a node that never had a delay set
// has no startall-onboot-delay here although it waits 0 seconds. ($confdesc in
// pve-manager's PVE/NodeConfig.pm gives the delay a default of 0 and the
// ballooning target 80; a node with no location falls back to the
// datacenter's.)
//
// The two integers are *FlexInt because the value is a config string that PVE
// hands back as either "75" or 75, and because 0 is a real value for both:
// nil means "absent" and a pointer to 0 means "0", which no plain int under
// omitempty can say. FlexInt has only an UnmarshalJSON, so a set one is written
// as a plain JSON number.
//
// On a write an EMPTY string leaves the key alone — every key is optional in
// PVE's schema, so there is no string that means "remove" — and clearing one
// goes through Delete, as for NodeACMEConfig.
type NodeOptions struct {
	// StartallOnbootDelay is the seconds the node waits, once booted, before it
	// starts the guests marked to start on boot (0-300).
	StartallOnbootDelay *FlexInt `json:"startall-onboot-delay,omitempty"`

	// BallooningTarget is the RAM usage, in percent of the node's memory, that
	// automatic ballooning aims for (0-100). Needs pve-manager 8.3.6.
	BallooningTarget *FlexInt `json:"ballooning-target,omitempty"`

	// WakeOnLAN is a property string, [mac=]<MAC>[,bind-interface=<iface>]
	// [,broadcast-address=<IPv4>]. Proxmox validates it; it is passed through.
	WakeOnLAN string `json:"wakeonlan,omitempty"`

	// Location is a property string, latitude=<n>,longitude=<n>[,name=<name>]
	// (pve-common's pve-node-location format). Needs pve-manager 9.1.13.
	Location string `json:"location,omitempty"`

	// Description is the node's notes, up to 65536 characters — PVE counts
	// decoded characters, $confdesc's maxLength being 64*1024, not bytes. PVE
	// stores it as '#' comment lines and hands it back with a "\n" after every
	// line, the last one included.
	Description string `json:"description,omitempty"`

	// Delete names the settings to clear. Write-only, and the only spelling of
	// "remove": see NodeACMEConfig.Delete. SetNodeOptions accepts only the five
	// keys above.
	Delete []string `json:"delete,omitempty"`

	// Digest is the SHA1 of the WHOLE node config file, ACME keys included, so
	// an ACME edit moves it too. GET returns it — and omits it while the node
	// has no config file at all — and PUT checks it with assert_if_modified,
	// which is skipped unless both sides are set.
	Digest string `json:"digest,omitempty"`
}

// NodeCertificate represents a certificate from GET /nodes/{node}/certificates/info.
type NodeCertificate struct {
	Filename      string          `json:"filename,omitempty"`
	Fingerprint   string          `json:"fingerprint,omitempty"`
	Issuer        string          `json:"issuer,omitempty"`
	NotAfter      int64           `json:"notafter,omitempty"`
	NotBefore     int64           `json:"notbefore,omitempty"`
	Subject       string          `json:"subject,omitempty"`
	RawSANs       json.RawMessage `json:"san,omitempty"`
	SANs          []string        `json:"-"`
	PublicKeyBits int             `json:"public-key-bits,omitempty"`
	PublicKeyType string          `json:"public-key-type,omitempty"`
	PEM           string          `json:"pem,omitempty"`
}

// UnmarshalJSON handles the san field being either a string or an array in Proxmox responses.
func (n *NodeCertificate) UnmarshalJSON(data []byte) error {
	type Alias NodeCertificate
	aux := &struct{ *Alias }{Alias: (*Alias)(n)}
	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}
	if len(n.RawSANs) > 0 {
		// Try array first
		if err := json.Unmarshal(n.RawSANs, &n.SANs); err != nil {
			// Fall back to single string
			var s string
			if err2 := json.Unmarshal(n.RawSANs, &s); err2 == nil {
				if s != "" {
					n.SANs = []string{s}
				}
			}
		}
	}
	return nil
}

// MarshalJSON outputs SANs as a comma-separated string for frontend compatibility.
func (n NodeCertificate) MarshalJSON() ([]byte, error) {
	type Alias NodeCertificate
	return json.Marshal(&struct {
		SANs string `json:"san,omitempty"`
		*Alias
	}{
		SANs:  strings.Join(n.SANs, ", "),
		Alias: (*Alias)(&n),
	})
}

// MetricServerConfig represents a metric server from GET /cluster/metrics/server.
type MetricServerConfig struct {
	ID            string `json:"id"`
	Type          string `json:"type"`
	Server        string `json:"server"`
	Port          int    `json:"port"`
	Disable       int    `json:"disable,omitempty"`
	MTU           int    `json:"mtu,omitempty"`
	Timeout       int    `json:"timeout,omitempty"`
	Proto         string `json:"proto,omitempty"`
	Path          string `json:"path,omitempty"`
	InfluxDBProto string `json:"influxdbproto,omitempty"`
	Organization  string `json:"organization,omitempty"`
	Bucket        string `json:"bucket,omitempty"`
	Token         string `json:"token,omitempty"`
	MaxBodySize   int    `json:"max-body-size,omitempty"`
	VerifyCert    *int   `json:"verify-certificate,omitempty"`
	APIPathPrefix string `json:"api-path-prefix,omitempty"`
	MetricServerOTel
}

// CreateMetricServerParams holds parameters for POST /cluster/metrics/server/{id}.
type CreateMetricServerParams struct {
	ID            string `json:"id"`
	Type          string `json:"type"`
	Server        string `json:"server"`
	Port          int    `json:"port"`
	Disable       *int   `json:"disable,omitempty"`
	MTU           int    `json:"mtu,omitempty"`
	Timeout       int    `json:"timeout,omitempty"`
	Proto         string `json:"proto,omitempty"`
	Path          string `json:"path,omitempty"`
	InfluxDBProto string `json:"influxdbproto,omitempty"`
	Organization  string `json:"organization,omitempty"`
	Bucket        string `json:"bucket,omitempty"`
	Token         string `json:"token,omitempty"`
	MaxBodySize   int    `json:"max-body-size,omitempty"`
	VerifyCert    *int   `json:"verify-certificate,omitempty"`
	APIPathPrefix string `json:"api-path-prefix,omitempty"`
	MetricServerOTel
}

// UpdateMetricServerParams holds parameters for PUT /cluster/metrics/server/{id}.
type UpdateMetricServerParams struct {
	Server        string `json:"server,omitempty"`
	Port          *int   `json:"port,omitempty"`
	Disable       *int   `json:"disable,omitempty"`
	MTU           int    `json:"mtu,omitempty"`
	Timeout       int    `json:"timeout,omitempty"`
	Proto         string `json:"proto,omitempty"`
	Path          string `json:"path,omitempty"`
	InfluxDBProto string `json:"influxdbproto,omitempty"`
	Organization  string `json:"organization,omitempty"`
	Bucket        string `json:"bucket,omitempty"`
	Token         string `json:"token,omitempty"`
	MaxBodySize   int    `json:"max-body-size,omitempty"`
	VerifyCert    *int   `json:"verify-certificate,omitempty"`
	APIPathPrefix string `json:"api-path-prefix,omitempty"`
	MetricServerOTel
	Delete string `json:"delete,omitempty"`
}

// MetricServerOTel is an OpenTelemetry server's own options (pve-manager
// PVE/Status/OpenTelemetry.pm, PVE 9.0), read, created and updated alike; an
// unset one is not sent. Headers and resource attributes are base64 of JSON,
// and the headers can hold a credential, which no read of Nexara's returns.
// No methods: embedded, a String here would replace the renderings of the
// types that embed it (types_redaction.go).
type MetricServerOTel struct {
	OTelProtocol           string `json:"otel-protocol,omitempty"`
	OTelPath               string `json:"otel-path,omitempty"`
	OTelTimeout            *int   `json:"otel-timeout,omitempty"`
	OTelHeaders            string `json:"otel-headers,omitempty"`
	OTelVerifySSL          *int   `json:"otel-verify-ssl,omitempty"`
	OTelMaxBodySize        *int   `json:"otel-max-body-size,omitempty"`
	OTelResourceAttributes string `json:"otel-resource-attributes,omitempty"`
	OTelCompression        string `json:"otel-compression,omitempty"`
}

// ClusterConfig represents cluster configuration from GET /cluster/config.
type ClusterConfig struct {
	Nodes   []CorosyncNode `json:"nodes,omitempty"`
	Totem   interface{}    `json:"totem,omitempty"`
	Version int            `json:"version,omitempty"`
}

// ClusterJoinInfo represents join information from GET /cluster/config/join
// (pve-cluster API2/ClusterConfig.pm join_info): the nodelist, each node with
// its pve_addr and pve_fp; preferred_node, the node the answer is for; the
// totem section; the corosync config's digest; and, from pve-cluster 9.1.17,
// pve-version, the newest pve-manager of the nodes. There is no cluster-wide
// fingerprint: a joining node takes the preferred node's.
type ClusterJoinInfo struct {
	ConfigDigest  string         `json:"config_digest,omitempty"`
	PreferredNode string         `json:"preferred_node,omitempty"`
	PVEVersion    string         `json:"pve-version,omitempty"`
	NodeList      []CorosyncNode `json:"nodelist,omitempty"`
	Totem         interface{}    `json:"totem,omitempty"`
}

// ClusterLogEntry is one line of the cluster log, pmxcfs's clog: what the nodes
// report to the whole cluster (task starts and ends, sign-in failures, HA and
// replication messages). Pri is a syslog priority, 3 and below an error.
type ClusterLogEntry struct {
	ID   string  `json:"id,omitempty"`
	UID  FlexInt `json:"uid"`
	Time FlexInt `json:"time"`
	Pri  FlexInt `json:"pri"`
	Tag  string  `json:"tag"`
	PID  FlexInt `json:"pid"`
	Node string  `json:"node"`
	User string  `json:"user"`
	Msg  string  `json:"msg"`
}

// QDeviceStatus is what GET /cluster/config/qdevice reads from corosync-qdevice.
// Proxmox answers an empty object while no QDevice is running, so every field is
// empty then.
type QDeviceStatus struct {
	State        string `json:"State,omitempty"`
	QNetdHost    string `json:"QNetd host,omitempty"`
	Algorithm    string `json:"Algorithm,omitempty"`
	TieBreaker   string `json:"Tie-breaker,omitempty"`
	Model        string `json:"Model,omitempty"`
	EchoReply    string `json:"Echo reply,omitempty"`
	LastPollCall string `json:"Last poll call,omitempty"`
}

// CorosyncNode represents a corosync node.
// Proxmox returns nodeid and quorum_votes as strings, not integers.
//
// Node is the id property that GET /cluster/config/nodes stamps onto each
// entry (hash_to_array($nodelist, 'node')). It duplicates Name there and is
// absent from /cluster/config/join, so it is only a fallback key — see
// corosyncNodeName in client_cluster.go.
//
// Ring0Addr…Ring7Addr are the node's addresses on corosync links 0 to 7, the
// links Proxmox has (dc/Cluster.js).
type CorosyncNode struct {
	Name      string      `json:"name"`
	Node      string      `json:"node,omitempty"`
	NodeID    interface{} `json:"nodeid,omitempty"`
	PVEAddr   string      `json:"pve_addr,omitempty"`
	PVEFP     string      `json:"pve_fp,omitempty"`
	Quorate   interface{} `json:"quorum_votes,omitempty"`
	Ring0Addr string      `json:"ring0_addr,omitempty"`
	Ring1Addr string      `json:"ring1_addr,omitempty"`
	Ring2Addr string      `json:"ring2_addr,omitempty"`
	Ring3Addr string      `json:"ring3_addr,omitempty"`
	Ring4Addr string      `json:"ring4_addr,omitempty"`
	Ring5Addr string      `json:"ring5_addr,omitempty"`
	Ring6Addr string      `json:"ring6_addr,omitempty"`
	Ring7Addr string      `json:"ring7_addr,omitempty"`
}

// SearchResult represents a unified search result.
type SearchResult struct {
	Type        string `json:"type"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Node        string `json:"node,omitempty"`
	Status      string `json:"status,omitempty"`
	ClusterID   string `json:"cluster_id"`
	ClusterName string `json:"cluster_name"`
	VMID        int    `json:"vmid,omitempty"`
}

// ---------------------------------------------------------------------------
// Access control (/access/*)
// ---------------------------------------------------------------------------

// AccessUser is a PVE user as returned by the /access/users INDEX.
//
// Proxmox is inconsistent about boolean and numeric encoding across releases —
// enable arrives as 0/1, true/false or "1", and expire as a number or a quoted
// number — hence FlexBool/FlexInt.
//
// Note Groups is a comma-separated string here. The per-user detail endpoint
// returns the same field as a JSON array, which is why AccessUserDetail exists
// as a separate type rather than reusing this one; decoding the detail response
// into this struct fails outright for any user that belongs to a group.
type AccessUser struct {
	UserID         string   `json:"userid"`
	Enable         FlexBool `json:"enable"`
	Expire         FlexInt  `json:"expire"`
	FirstName      string   `json:"firstname"`
	LastName       string   `json:"lastname"`
	Email          string   `json:"email"`
	Comment        string   `json:"comment"`
	Groups         string   `json:"groups"`
	Keys           string   `json:"keys"`
	RealmType      string   `json:"realm-type"`
	TOTPLocked     FlexBool `json:"totp-locked"`
	TFALockedUntil FlexInt  `json:"tfa-locked-until"`
	// Tokens is the user's API tokens with full=1: their metadata as user.cfg
	// holds it (User.pm index), never a secret, which Proxmox keeps in
	// priv/token.cfg. GetAccessUsers fills in each one's UserID.
	Tokens []AccessToken `json:"tokens"`
}

// AccessUserDetail is a PVE user as returned by GET /access/users/{userid}.
//
// It differs from the index shape in more than one way, so the two are kept
// apart deliberately: groups is an array rather than a comma-separated string,
// and realm-type / totp-locked / tfa-locked-until are absent. userid is not
// echoed back either — the client fills it in from the request.
type AccessUserDetail struct {
	UserID    string   `json:"userid"`
	Enable    FlexBool `json:"enable"`
	Expire    FlexInt  `json:"expire"`
	FirstName string   `json:"firstname"`
	LastName  string   `json:"lastname"`
	Email     string   `json:"email"`
	Comment   string   `json:"comment"`
	Groups    []string `json:"groups"`
	Keys      string   `json:"keys"`
}

// The renderings below keep a user's keys out of logs and error text. keys is the
// user's two-factor field (YubiKey ids, or on a realm with legacy OATH the TOTP
// shared secrets themselves; pve-access-control API2/TFA.pm). String, GoString and
// LogValue cover fmt's %v/%s/%+v/%#v and slog; there is deliberately no MarshalJSON,
// because the access handlers embed these types in their response bodies (which
// withhold keys themselves) and a promoted MarshalJSON would replace those bodies.
// Value receivers, so a value held in a struct or slice is covered too.

func (u AccessUser) String() string {
	return "AccessUser{userid:" + u.UserID + " keys:" + redactedIfSet(u.Keys) + "}"
}

func (u AccessUser) GoString() string {
	return `proxmox.AccessUser{UserID:"` + u.UserID + `", Keys:"` + redactedIfSet(u.Keys) + `"}`
}

func (u AccessUser) LogValue() slog.Value {
	return slog.GroupValue(slog.String("userid", u.UserID), slog.String("realm_type", u.RealmType))
}

func (u AccessUserDetail) String() string {
	return "AccessUserDetail{userid:" + u.UserID + " keys:" + redactedIfSet(u.Keys) + "}"
}

func (u AccessUserDetail) GoString() string {
	return `proxmox.AccessUserDetail{UserID:"` + u.UserID + `", Keys:"` + redactedIfSet(u.Keys) + `"}`
}

func (u AccessUserDetail) LogValue() slog.Value {
	return slog.GroupValue(slog.String("userid", u.UserID))
}

// redactedIfSet is what a rendering shows for a secret field: that it is set, never
// its value.
func redactedIfSet(v string) string {
	if v == "" {
		return ""
	}
	return "REDACTED"
}

// AccessUserFields are the mutable user attributes shared by create and update.
// Pointers are tri-state: nil leaves the field untouched, a set pointer writes
// it, and a set pointer to the zero value clears it.
type AccessUserFields struct {
	Comment   *string `json:"comment,omitempty"`
	Email     *string `json:"email,omitempty"`
	FirstName *string `json:"firstname,omitempty"`
	LastName  *string `json:"lastname,omitempty"`
	Groups    *string `json:"groups,omitempty"`
	Keys      *string `json:"keys,omitempty"`
	Enable    *bool   `json:"enable,omitempty"`
	Expire    *int64  `json:"expire,omitempty"`
}

// CreateAccessUserParams creates a PVE user.
type CreateAccessUserParams struct {
	AccessUserFields
	UserID string `json:"userid"`
	// Password is optional. Leaving it empty creates an account that cannot
	// log in interactively at all, which is what you want for a user that
	// exists only to own an API token.
	Password string `json:"password,omitempty"`
}

// UpdateAccessUserParams updates a PVE user.
type UpdateAccessUserParams struct {
	AccessUserFields
	// Append adds to the group list rather than replacing it.
	Append bool `json:"append,omitempty"`
}

// The two params below carry what AccessUser's renderings hide — keys, through
// AccessUserFields, and a create's Password — and render the same way: the user id
// and whether each secret is set. No MarshalJSON, as for AccessUser: they go to
// Proxmox as a form (setAccessUserFields), never as JSON.

func (p CreateAccessUserParams) String() string {
	return "CreateAccessUserParams{userid:" + p.UserID + " password:" + redactedIfSet(p.Password) +
		" keys:" + redactedIfSet(derefString(p.Keys)) + "}"
}

func (p CreateAccessUserParams) GoString() string {
	return `proxmox.CreateAccessUserParams{UserID:"` + p.UserID + `", Password:"` + redactedIfSet(p.Password) +
		`", Keys:"` + redactedIfSet(derefString(p.Keys)) + `"}`
}

func (p CreateAccessUserParams) LogValue() slog.Value {
	return slog.GroupValue(slog.String("userid", p.UserID))
}

func (p UpdateAccessUserParams) String() string {
	return "UpdateAccessUserParams{keys:" + redactedIfSet(derefString(p.Keys)) + "}"
}

func (p UpdateAccessUserParams) GoString() string {
	return `proxmox.UpdateAccessUserParams{Keys:"` + redactedIfSet(derefString(p.Keys)) + `"}`
}

func (p UpdateAccessUserParams) LogValue() slog.Value {
	return slog.GroupValue(slog.String("keys", redactedIfSet(derefString(p.Keys))), slog.Bool("append", p.Append))
}

// derefString is *s, or "" for nil.
func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// AccessToken is an API token's metadata. It never carries the secret:
// Proxmox returns that exactly once, at creation or regeneration.
type AccessToken struct {
	UserID  string   `json:"userid"`
	TokenID string   `json:"tokenid"`
	Comment string   `json:"comment"`
	Expire  FlexInt  `json:"expire"`
	PrivSep FlexBool `json:"privsep"`
}

// AccessTokenInfo is the metadata block echoed back on token creation.
type AccessTokenInfo struct {
	Comment string   `json:"comment"`
	Expire  FlexInt  `json:"expire"`
	PrivSep FlexBool `json:"privsep"`
}

// AccessTokenCreated is the one-shot result of minting or regenerating a token.
//
// Value is the secret. Proxmox has no read-back endpoint, so this is the only
// time it exists outside the cluster's own config. It must never be logged,
// audited, or returned to a client that is not the operator who asked for it.
type AccessTokenCreated struct {
	FullTokenID string          `json:"full-tokenid"`
	Value       string          `json:"value"`
	Info        AccessTokenInfo `json:"info"`
}

// String, GoString and LogValue keep the secret out of logs and error text, as
// AccessUser's do; there is no MarshalJSON, because CreateToken and UpdateToken
// return this value to the operator who asked for it, as JSON.
func (t AccessTokenCreated) String() string {
	return "AccessTokenCreated{full-tokenid:" + t.FullTokenID + " value:" + redactedIfSet(t.Value) + "}"
}

func (t AccessTokenCreated) GoString() string {
	return `proxmox.AccessTokenCreated{FullTokenID:"` + t.FullTokenID + `", Value:"` + redactedIfSet(t.Value) + `"}`
}

func (t AccessTokenCreated) LogValue() slog.Value {
	return slog.GroupValue(slog.String("full_tokenid", t.FullTokenID))
}

// AccessGroup is a PVE group as returned by /access/groups.
type AccessGroup struct {
	GroupID string `json:"groupid"`
	Comment string `json:"comment"`
	Users   string `json:"users"`
}

// UpdateAccessGroupParams updates a group. Comment is a pointer so that
// omitting it leaves the existing comment alone: sending it unconditionally
// would mean a client that PUTs {} silently clears the comment.
type UpdateAccessGroupParams struct {
	Comment *string `json:"comment,omitempty"`
}

// UpdateAccessRoleParams updates a role's privileges.
//
// Privs is a pointer for a sharper reason than the group comment: privs is
// required by this client, and sending an empty value strips every privilege
// from the role. A nil pointer is rejected rather than treated as "clear",
// so a client that forgets the field cannot silently disarm a role. Setting it
// to an explicit "" is still allowed — that is a deliberate clear.
type UpdateAccessRoleParams struct {
	Privs  *string `json:"privs"`
	Append bool    `json:"append,omitempty"`
}

// AccessGroupDetail is a single group, whose members arrive as a list rather
// than the comma-separated string the index endpoint returns.
type AccessGroupDetail struct {
	GroupID string   `json:"groupid"`
	Comment string   `json:"comment"`
	Members []string `json:"members"`
}

// AccessRole is a PVE role and its comma-separated privilege list.
// Special marks Proxmox's built-in roles, which cannot be edited or deleted.
type AccessRole struct {
	RoleID  string   `json:"roleid"`
	Privs   string   `json:"privs"`
	Special FlexBool `json:"special"`
}

// AccessACLEntry is one access control entry.
// Type is "user", "group" or "token".
type AccessACLEntry struct {
	Path      string   `json:"path"`
	Type      string   `json:"type"`
	UGID      string   `json:"ugid"`
	RoleID    string   `json:"roleid"`
	Propagate FlexBool `json:"propagate"`
}

// UpdateAccessACLParams grants or revokes roles on a path. Proxmox uses a
// single endpoint for both directions; Delete flips grant into revoke.
// Users, Groups and Tokens are comma-separated lists; at least one is required.
type UpdateAccessACLParams struct {
	Path      string `json:"path"`
	Roles     string `json:"roles"`
	Users     string `json:"users,omitempty"`
	Groups    string `json:"groups,omitempty"`
	Tokens    string `json:"tokens,omitempty"`
	Propagate *bool  `json:"propagate,omitempty"`
	Delete    bool   `json:"delete,omitempty"`
}

// CreateAccessTokenParams are the options for minting an API token.
// PrivSep nil means Proxmox's default, which is privilege separation ON.
type CreateAccessTokenParams struct {
	Comment string `json:"comment,omitempty"`
	Expire  *int64 `json:"expire,omitempty"`
	PrivSep *bool  `json:"privsep,omitempty"`
}

// UpdateAccessTokenParams updates a token. Regenerate rotates the secret,
// which invalidates the previous one immediately.
type UpdateAccessTokenParams struct {
	Comment    *string `json:"comment,omitempty"`
	Expire     *int64  `json:"expire,omitempty"`
	PrivSep    *bool   `json:"privsep,omitempty"`
	Regenerate bool    `json:"regenerate,omitempty"`
}

// AccessDomain is an authentication realm as Proxmox's realm list gives it: what
// a listing needs, not the ~45 LDAP/AD/OIDC configuration keys PVE accepts, which
// the single read carries (AccessDomainDetail).
//
// A field is added only after it has been classified, because domains.cfg holds
// secrets: an OIDC realm's client-key, and the Yubico API key inside a tfa.
// TestAccessDomainFieldSet pins the set.
//
// TFA is the two-factor type, yubico or oath, in Proxmox's realm list, but on
// its single read it is the whole property string. GetAccessDomains reduces it
// with RealmTFAType, so here it is the type, or empty when there is none.
type AccessDomain struct {
	Realm   string   `json:"realm"`
	Type    string   `json:"type"`
	Comment string   `json:"comment"`
	TFA     string   `json:"tfa"`
	Default FlexBool `json:"default"`
}

// AccessDomainDetail is one realm's configuration from GET
// /access/domains/{realm} (pve-access-control API2/Domains.pm read): the list's
// five fields, the rest of the two-factor setting, and the keys of the realm's
// type that Auth/LDAP.pm, AD.pm and OpenId.pm define.
//
// Proxmox answers with the realm's section as stored, and to a holder of
// Realm.Allocate (Nexara's token usually is one) with its secrets, so every key
// here was classified before it was added and TestAccessDomainFieldSet pins the
// set. Never decoded: client-key; the Yubico API key, which RealmTFAOptions
// leaves out; and digest, the checksum of domains.cfg, a file holding those
// secrets, which a read that masks them does not return. An LDAP or AD bind
// password is never in the section: Proxmox keeps it in /etc/pve/priv/realm.
//
// TFA is the type alone, as in AccessDomain. The booleans and the port are
// pointers because absent is not false: case-sensitive and query-userinfo
// default to true.
type AccessDomainDetail struct {
	Realm   string   `json:"realm"`
	Type    string   `json:"type"`
	Comment string   `json:"comment"`
	TFA     string   `json:"tfa"`
	Default FlexBool `json:"default"`
	// TFAOptions are the two-factor setting's other parts, nil when it has
	// none or does not parse.
	TFAOptions *RealmTFAOptions `json:"tfa_options,omitempty"`

	// LDAP and Active Directory. capath, cert and certkey are paths on the
	// node, not their contents.
	Server1             string    `json:"server1,omitempty"`
	Server2             string    `json:"server2,omitempty"`
	Port                *FlexInt  `json:"port,omitempty"`
	Mode                string    `json:"mode,omitempty"`
	Secure              *FlexBool `json:"secure,omitempty"`
	Verify              *FlexBool `json:"verify,omitempty"`
	SSLVersion          string    `json:"sslversion,omitempty"`
	CAPath              string    `json:"capath,omitempty"`
	Cert                string    `json:"cert,omitempty"`
	CertKey             string    `json:"certkey,omitempty"`
	BaseDN              string    `json:"base_dn,omitempty"`
	BindDN              string    `json:"bind_dn,omitempty"`
	UserAttr            string    `json:"user_attr,omitempty"`
	Filter              string    `json:"filter,omitempty"`
	UserClasses         string    `json:"user_classes,omitempty"`
	GroupDN             string    `json:"group_dn,omitempty"`
	GroupFilter         string    `json:"group_filter,omitempty"`
	GroupClasses        string    `json:"group_classes,omitempty"`
	GroupNameAttr       string    `json:"group_name_attr,omitempty"`
	SyncAttributes      string    `json:"sync_attributes,omitempty"`
	SyncDefaultsOptions string    `json:"sync-defaults-options,omitempty"`
	CaseSensitive       *FlexBool `json:"case-sensitive,omitempty"`
	Domain              string    `json:"domain,omitempty"`

	// OpenID Connect.
	IssuerURL        string    `json:"issuer-url,omitempty"`
	ClientID         string    `json:"client-id,omitempty"`
	Autocreate       *FlexBool `json:"autocreate,omitempty"`
	UsernameClaim    string    `json:"username-claim,omitempty"`
	Scopes           string    `json:"scopes,omitempty"`
	Prompt           string    `json:"prompt,omitempty"`
	ACRValues        string    `json:"acr-values,omitempty"`
	GroupsClaim      string    `json:"groups-claim,omitempty"`
	GroupsAutocreate *FlexBool `json:"groups-autocreate,omitempty"`
	GroupsOverwrite  *FlexBool `json:"groups-overwrite,omitempty"`
	QueryUserinfo    *FlexBool `json:"query-userinfo,omitempty"`
	Audiences        string    `json:"audiences,omitempty"`
}

// RealmTFAOptions are a realm's two-factor options beside its type, as
// Proxmox's realm editor shows them (pve-manager form/TFASelector.js): a TOTP
// realm's digits and time step, a Yubico realm's API id and URL. There is no
// key: the Yubico API key is a secret, which Proxmox itself returns only to a
// holder of Realm.Allocate.
type RealmTFAOptions struct {
	Digits *int   `json:"digits,omitempty"`
	Step   *int   `json:"step,omitempty"`
	ID     string `json:"id,omitempty"`
	URL    string `json:"url,omitempty"`
}

// AccessPermissions maps an ACL path to the privileges held on it, and whether
// each propagates to child paths.
type AccessPermissions map[string]map[string]FlexBool

// BackupJobVolumeTree is a backup job's included_volumes answer (BackupJobVolumes).
type BackupJobVolumeTree struct {
	Children []BackupJobVolumeGuest `json:"children"`
}

// BackupJobVolumeGuest is one guest of the tree with its disks. Type is qemu
// or lxc, or unknown for a guest removed but not purged, which has no name and
// no volumes.
type BackupJobVolumeGuest struct {
	VMID     FlexInt                `json:"id"`
	Type     string                 `json:"type"`
	Name     string                 `json:"name,omitempty"`
	Children []BackupJobVolumeEntry `json:"children,omitempty"`
}

// BackupJobVolumeEntry is one disk: its configuration key, its name, whether
// the backup includes it and Proxmox's reason either way.
type BackupJobVolumeEntry struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Included FlexBool `json:"included"`
	Reason   string   `json:"reason,omitempty"`
}
