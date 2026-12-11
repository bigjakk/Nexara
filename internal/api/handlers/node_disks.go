package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// --- Live Disk List (from Proxmox, not DB) ---

// liveDiskResponse is one entry of Proxmox's disk list: a disk, or with
// include-partitions a partition, which names its disk in Parent.
type liveDiskResponse struct {
	DevPath   string `json:"dev_path"`
	Model     string `json:"model"`
	Serial    string `json:"serial"`
	Size      int64  `json:"size"`
	DiskType  string `json:"disk_type"`
	Health    string `json:"health"`
	Wearout   string `json:"wearout"`
	GPT       int    `json:"gpt"`
	Used      string `json:"used"`
	RPM       int    `json:"rpm"`
	Vendor    string `json:"vendor"`
	WWN       string `json:"wwn"`
	Mounted   bool   `json:"mounted"`
	OSDID     int    `json:"osdid"` // -1 off an OSD
	OSDIDList []int  `json:"osdid_list"`
	Transport string `json:"transport"`
	ByIDLink  string `json:"by_id_link"`
	Parent    string `json:"parent"`
	Journals  int    `json:"journals"`
	DB        int    `json:"db"`
	WAL       int    `json:"wal"`
}

// ListLiveDisks handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/disks/list.
// Returns fresh disk data directly from Proxmox (includes "used" field).
func (h *NodeHandler) ListLiveDisks(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	disks, err := pxClient.ListNodeDisks(c.Context(), nodeName, proxmox.NodeDiskListOptions{
		IncludePartitions: p.Bool("include-partitions"),
		SkipSMART:         p.Bool("skipsmart"),
		Type:              p.String("type"),
	})
	if err != nil {
		return mapProxmoxError(err)
	}
	resp := make([]liveDiskResponse, len(disks))
	for i, d := range disks {
		osds := make([]int, len(d.OSDIDList))
		for j, id := range d.OSDIDList {
			osds[j] = int(id)
		}
		resp[i] = liveDiskResponse{
			DevPath:   d.DevPath,
			Model:     d.Model,
			Serial:    d.Serial,
			Size:      d.Size,
			DiskType:  d.Type,
			Health:    d.Health,
			Wearout:   d.Wearout.String(),
			GPT:       d.GPT,
			Used:      d.Used,
			RPM:       int(d.RPM),
			Vendor:    d.Vendor,
			WWN:       d.WWN,
			Mounted:   bool(d.Mounted),
			OSDID:     int(d.OSDID),
			OSDIDList: osds,
			Transport: d.Transport,
			ByIDLink:  d.ByIDLink,
			Parent:    d.Parent,
			Journals:  int(d.Journals),
			DB:        int(d.DB),
			WAL:       int(d.WAL),
		}
	}
	return RespondItems(c, resp)
}

// --- Disk SMART ---

// GetDiskSMART handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/disks/smart?disk=...
func (h *NodeHandler) GetDiskSMART(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	smart, err := pxClient.GetDiskSMART(c.Context(), nodeName, p.String("disk"), p.Bool("healthonly"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(smart)
}

// --- ZFS Pools ---

// ListZFSPools handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/disks/zfs.
func (h *NodeHandler) ListZFSPools(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	pools, err := pxClient.GetNodeZFSPools(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, pools)
}

// zfsDraidConfigPhrases is PVE's die in Disks/ZFS.pm: "draid-config set without
// using dRAID level". It is the operator's own mistake, so a 400, not a 502.
var zfsDraidConfigPhrases = []string{"draid-config set without using draid level"}

func mapZFSCreateError(err error) error {
	if proxmox.IsAlreadyExistsError(err) {
		return mapDuplicateNameError("A ZFS pool with that name already exists", err)
	}
	return mapProxmoxDieError(fiber.StatusBadRequest,
		"Proxmox refused the dRAID config: it needs a dRAID RAID level.", zfsDraidConfigPhrases, err)
}

// CreateZFSPool handles POST /api/v1/clusters/:cluster_id/nodes/:node_name/disks/zfs.
func (h *NodeHandler) CreateZFSPool(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	name, raidLevel, addStorage := p.String("name"), p.String("raidlevel"), p.Bool("add_storage")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	upid, err := pxClient.CreateNodeZFSPool(c.Context(), nodeName, proxmox.CreateZFSPoolParams{
		Name:        name,
		RaidLevel:   raidLevel,
		Devices:     p.String("devices"),
		Compression: p.String("compression"),
		// 0 is the schema's default and the client's "not chosen" sentinel:
		// it only sends ashift when the value is positive.
		Ashift: int(p.Int("ashift")),
		// Sent as given: Proxmox refuses it without a dRAID level.
		DraidConfig: p.String("draid-config"),
		AddStorage:  addStorage,
	})
	if err != nil {
		return mapZFSCreateError(err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "node",
		ResourceID:   nodeName,
		Action:       "create_zfs_pool",
		UPID:         upid,
		Description:  "Create ZFS pool " + name,
		Extra:        createdStorage(map[string]any{"name": name, "raidlevel": raidLevel}, addStorage, name),
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}

// DeleteZFSPool handles DELETE /api/v1/clusters/:cluster_id/nodes/:node_name/disks/zfs/:pool_name.
func (h *NodeHandler) DeleteZFSPool(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	poolName := p.String("pool_name")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	upid, err := pxClient.DeleteNodeZFSPool(c.Context(), nodeName, poolName,
		p.Bool("cleanup-disks"), p.Bool("cleanup-config"))
	if err != nil {
		return mapProxmoxError(err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "node",
		ResourceID:   nodeName,
		Action:       "delete_zfs_pool",
		UPID:         upid,
		Description:  "Delete ZFS pool " + poolName,
		Extra:        map[string]any{"pool": poolName},
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}

// --- LVM ---

// ListLVM handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/disks/lvm.
func (h *NodeHandler) ListLVM(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	vgs, err := pxClient.GetNodeLVM(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, vgs)
}

// createdStorage adds to a disk create's audit details the storage it made
// beside the volume. Proxmox names that storage after the volume (add_storage),
// and a History of the storage looks for it by that name.
func createdStorage(extra map[string]any, addStorage bool, name string) map[string]any {
	if addStorage {
		extra["storage"] = name
	}
	return extra
}

// CreateLVM handles POST /api/v1/clusters/:cluster_id/nodes/:node_name/disks/lvm.
func (h *NodeHandler) CreateLVM(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	name, device, addStorage := p.String("name"), p.String("device"), p.Bool("add_storage")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	upid, err := pxClient.CreateNodeLVM(c.Context(), nodeName, proxmox.CreateLVMParams{
		Name:       name,
		Device:     device,
		AddStorage: addStorage,
	})
	if err != nil {
		return mapDuplicateNameError("A volume group or storage entry with that name already exists on this node", err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "node",
		ResourceID:   nodeName,
		Action:       "create_lvm",
		UPID:         upid,
		Description:  "Create LVM " + name,
		Extra:        createdStorage(map[string]any{"name": name, "device": device}, addStorage, name),
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}

// DeleteLVM handles DELETE /api/v1/clusters/:cluster_id/nodes/:node_name/disks/lvm/:vg_name.
func (h *NodeHandler) DeleteLVM(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	vgName := p.String("vg_name")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	upid, err := pxClient.DeleteNodeLVM(c.Context(), nodeName, vgName,
		p.Bool("cleanup-disks"), p.Bool("cleanup-config"))
	if err != nil {
		return mapProxmoxError(err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "node",
		ResourceID:   nodeName,
		Action:       "delete_lvm",
		UPID:         upid,
		Description:  "Delete LVM " + vgName,
		Extra:        map[string]any{"vg": vgName},
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}

// --- LVM-Thin ---

// ListLVMThin handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/disks/lvmthin.
func (h *NodeHandler) ListLVMThin(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	pools, err := pxClient.GetNodeLVMThin(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, pools)
}

// CreateLVMThin handles POST /api/v1/clusters/:cluster_id/nodes/:node_name/disks/lvmthin.
func (h *NodeHandler) CreateLVMThin(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	name, device, addStorage := p.String("name"), p.String("device"), p.Bool("add_storage")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	upid, err := pxClient.CreateNodeLVMThin(c.Context(), nodeName, proxmox.CreateLVMThinParams{
		Name:       name,
		Device:     device,
		AddStorage: addStorage,
	})
	if err != nil {
		return mapDuplicateNameError("A thin pool or storage entry with that name already exists on this node", err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "node",
		ResourceID:   nodeName,
		Action:       "create_lvmthin",
		UPID:         upid,
		Description:  "Create LVM-thin " + name,
		Extra:        createdStorage(map[string]any{"name": name, "device": device}, addStorage, name),
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}

// DeleteLVMThin handles DELETE /api/v1/clusters/:cluster_id/nodes/:node_name/disks/lvmthin/:pool_name.
func (h *NodeHandler) DeleteLVMThin(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	poolName, volumeGroup := p.String("pool_name"), p.String("volume-group")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	upid, err := pxClient.DeleteNodeLVMThin(c.Context(), nodeName, poolName, volumeGroup,
		p.Bool("cleanup-disks"), p.Bool("cleanup-config"))
	if err != nil {
		return mapProxmoxError(err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "node",
		ResourceID:   nodeName,
		Action:       "delete_lvmthin",
		UPID:         upid,
		Description:  "Delete LVM-thin " + poolName,
		Extra:        map[string]any{"pool": poolName, "vg": volumeGroup},
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}

// --- Directory ---

// ListDirectories handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/disks/directory.
func (h *NodeHandler) ListDirectories(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	dirs, err := pxClient.GetNodeDirectories(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, dirs)
}

// CreateDirectory handles POST /api/v1/clusters/:cluster_id/nodes/:node_name/disks/directory.
func (h *NodeHandler) CreateDirectory(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	name, device, filesystem, addStorage := p.String("name"), p.String("device"), p.String("filesystem"), p.Bool("add_storage")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	upid, err := pxClient.CreateNodeDirectory(c.Context(), nodeName, proxmox.CreateDirectoryParams{
		Name:       name,
		Device:     device,
		Filesystem: filesystem,
		AddStorage: addStorage,
	})
	if err != nil {
		return mapDuplicateNameError("A directory, mount unit, or storage entry with that name already exists on this node", err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "node",
		ResourceID:   nodeName,
		Action:       "create_directory",
		UPID:         upid,
		Description:  "Create directory " + name,
		Extra:        createdStorage(map[string]any{"name": name, "device": device, "filesystem": filesystem}, addStorage, name),
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}

// DeleteDirectory handles DELETE /api/v1/clusters/:cluster_id/nodes/:node_name/disks/directory/:name.
func (h *NodeHandler) DeleteDirectory(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	name := p.String("name")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	upid, err := pxClient.DeleteNodeDirectory(c.Context(), nodeName, name,
		p.Bool("cleanup-disks"), p.Bool("cleanup-config"))
	if err != nil {
		return mapProxmoxError(err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "node",
		ResourceID:   nodeName,
		Action:       "delete_directory",
		UPID:         upid,
		Description:  "Delete directory " + name,
		Extra:        map[string]any{"name": name},
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}

// --- Disk Init / Wipe ---

// InitializeGPT handles POST /api/v1/clusters/:cluster_id/nodes/:node_name/disks/initgpt.
func (h *NodeHandler) InitializeGPT(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	disk := p.String("disk")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	upid, err := pxClient.InitializeGPT(c.Context(), nodeName, disk, p.String("uuid"))
	if err != nil {
		return mapNamedOpError("initialize disk", err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "node",
		ResourceID:   nodeName,
		Action:       "initialize_gpt",
		UPID:         upid,
		Description:  "Initialize GPT on " + disk,
		Extra:        map[string]any{"disk": disk},
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}

// WipeDisk handles PUT /api/v1/clusters/:cluster_id/nodes/:node_name/disks/wipe.
func (h *NodeHandler) WipeDisk(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	disk := p.String("disk")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	upid, err := pxClient.WipeDisk(c.Context(), nodeName, disk)
	if err != nil {
		return mapNamedOpError("wipe disk", err)
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "node",
		ResourceID:   nodeName,
		Action:       "wipe_disk",
		UPID:         upid,
		Description:  "Wipe disk " + disk,
		Extra:        map[string]any{"disk": disk},
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}
