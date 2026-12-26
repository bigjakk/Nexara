package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/drs"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/nodememory"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/rolling"
	sshpkg "github.com/bigjakk/nexara/internal/ssh"
)

// NodeHandler handles node endpoints.
type NodeHandler struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher

	// sensors caches hwmon temperature reads, which cost an SSH session each.
	// See node_sensors.go. Nil-safe: a handler built without the constructor
	// simply does not cache.
	sensors *nodeSensorsCache

	// memory reads nodes' memory DIMM layouts; shared with the daily pass. Nil
	// leaves Read now unavailable and the stored reads still readable.
	memory *nodememory.Reader
}

// NewNodeHandler creates a new node handler.
func NewNodeHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *NodeHandler {
	return &NodeHandler{
		queries:       queries,
		encryptionKey: encryptionKey,
		eventPub:      eventPub,
		sensors:       newNodeSensorsCache(),
	}
}

// nodeMaintenanceNameRe restricts node names to safe characters before they are
// interpolated into the SSH command (defense-in-depth on top of single-quoting).
var nodeMaintenanceNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// nodeMaintenanceCommand builds the ha-manager CRM command. The node name is
// single-quoted; callers MUST validate it against nodeMaintenanceNameRe first
// (which already excludes quotes, whitespace, and shell metacharacters).
func nodeMaintenanceCommand(enable bool, nodeName string) string {
	action := "disable"
	if enable {
		action = "enable"
	}
	return fmt.Sprintf("ha-manager crm-command node-maintenance %s '%s'", action, nodeName)
}

// SetNodeMaintenance handles POST /clusters/:cluster_id/nodes/:node_name/maintenance.
// Body: {"enable": true|false}. Proxmox VE 9.2.33 takes the request through its API
// (PUT /nodes/{node}/maintenance), which runs `ha-manager crm-command
// node-maintenance enable|disable <node>` on the node that receives it. An older
// cluster has no such call, so Nexara runs that command over SSH with the
// cluster's stored credentials; a cluster with neither can use "Evacuate".
func (h *NodeHandler) SetNodeMaintenance(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	// Kept, although the route's node_name now carries apischema's node-name
	// format, which is STRICTER than this on every axis: it bars the
	// underscore this allows, requires an alphanumeric at both ends, and caps
	// the length. The check stays because it is what the command builder's
	// own contract names (see nodeMaintenanceCommand), and a guard whose
	// caller-side twin is one refactor away from moving is a guard worth
	// keeping at the point of use.
	if !nodeMaintenanceNameRe.MatchString(nodeName) {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid node name")
	}
	enable := p.Bool("enable")

	ctx, cancel := context.WithTimeout(c.Context(), 45*time.Second)
	defer cancel()

	// Entering maintenance has HA migrate every HA-managed guest off the node, so
	// it is an Evacuate and holds the caller to the same execute on those guests.
	// Leaving it lets HA move guests back onto the node; which ones is HA's
	// choice after the call, so it asks execute on both kinds, as a draining
	// rolling update does.
	if enable {
		if err := h.requireMaintenancePower(ctx, c, clusterID, nodeName); err != nil {
			return err
		}
	} else {
		for _, kind := range []string{"vm", "container"} {
			if err := requireGuestPowerPerm(c, kind, clusterID, "Leaving maintenance lets HA move guests back onto the node, which"); err != nil {
				return err
			}
		}
	}

	done, refusal, err := h.setNodeMaintenanceViaAPI(ctx, c, clusterID, nodeName, enable)
	if err != nil {
		return err
	}
	if !done {
		result, err := rolling.RunNodeCommand(ctx, h.queries, h.encryptionKey, clusterID, nodeName, nodeMaintenanceCommand(enable, nodeName))
		if refusal != nil && errors.Is(err, rolling.ErrSSHNotConfigured) {
			if errors.Is(refusal, errMaintenanceNotImplemented) {
				return errMaintenanceNotImplemented
			}
			return mapProxmoxError(refusal)
		}
		if err != nil {
			return maintenanceCommandError(err, clusterID, nodeName)
		}
		if result.ExitCode != 0 {
			msg := strings.TrimSpace(result.Stderr)
			if msg == "" {
				msg = strings.TrimSpace(result.Stdout)
			}
			return fiber.NewError(fiber.StatusBadGateway, fmt.Sprintf("ha-manager exited %d: %s", result.ExitCode, msg))
		}
	}

	action := "node_maintenance_exit"
	if enable {
		action = "node_maintenance_enter"
	}
	details, _ := json.Marshal(map[string]any{"enable": enable})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "node", nodeName, action, details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// requireMaintenancePower refuses entering maintenance to a caller who may not
// execute a running guest on the node, as Evacuate does. A guest list that
// cannot be read refuses the request: an empty one would let it through.
func (h *NodeHandler) requireMaintenancePower(ctx context.Context, c fiber.Ctx, clusterID uuid.UUID, nodeName string) error {
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	vms, err := pxClient.GetVMs(ctx, nodeName)
	if err != nil {
		return mapNamedOpError("read the guests of "+nodeName, err)
	}
	cts, err := pxClient.GetContainers(ctx, nodeName)
	if err != nil {
		return mapNamedOpError("read the guests of "+nodeName, err)
	}
	var guests []drs.Workload
	for _, vm := range vms {
		if vm.Template != 1 && (vm.Status == "running" || vm.Status == "paused") {
			guests = append(guests, drs.Workload{VMID: vm.VMID, Name: vm.Name, Type: "qemu", Node: nodeName})
		}
	}
	for _, ct := range cts {
		if ct.Status == "running" {
			guests = append(guests, drs.Workload{VMID: ct.VMID, Name: ct.Name, Type: "lxc", Node: nodeName})
		}
	}
	return requireEvacuatePower(c, clusterID, guests)
}

// errMaintenanceNotImplemented answers a 501 from the node that took the call
// when the cluster has no SSH credential to fall back on. It is the status of a
// refusal, and not logged as an error.
var errMaintenanceNotImplemented = upstreamForbidden(
	"Proxmox VE node maintenance through the API needs pve-manager 9.2.33 on the node that takes the call; " +
		"update it, or add SSH credentials for this cluster")

// setNodeMaintenanceViaAPI sends the request through Proxmox's API when the
// cluster has it, and reports whether that did it. A cluster known to be older
// than CapNodeMaintenanceAPI is left to the SSH command; one whose version is
// not known yet tries the API first, as SetVMPool does. Two answers also hand
// over to SSH: 501, an API node without the call, and a refusal (a token without
// Sys.Modify on /, such as a PVEAdmin one), which is returned as refusal so a
// cluster with no SSH credential gets it back. Any other failure is the answer.
func (h *NodeHandler) setNodeMaintenanceViaAPI(ctx context.Context, c fiber.Ctx, clusterID uuid.UUID, nodeName string, enable bool) (done bool, refusal, err error) {
	if cluster, cerr := h.queries.GetCluster(ctx, clusterID); cerr == nil {
		if _, _, _, known := proxmox.ParseVersion(cluster.PveVersion); known &&
			!proxmox.ReleaseMayHave(cluster.PveVersion, proxmox.CapNodeMaintenanceAPI) {
			return false, nil, nil
		}
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return false, nil, err
	}
	err = pxClient.SetNodeMaintenance(ctx, nodeName, enable)
	var apiErr *proxmox.APIError
	switch {
	case err == nil:
		return true, nil, nil
	case errors.As(err, &apiErr) && apiErr.StatusCode == fiber.StatusNotImplemented:
		return false, errMaintenanceNotImplemented, nil
	case errors.Is(err, proxmox.ErrForbidden):
		return false, err, nil
	default:
		return false, nil, mapProxmoxError(err)
	}
}

// maintenanceCommandError answers a maintenance command that never ran. A
// refused login, and one held back after a recent refusal, say which, in
// rolling.UnavailableReason's words; anything else embeds node IPs, host-key or
// decrypt detail, so it is logged and answered generically.
func maintenanceCommandError(err error, clusterID uuid.UUID, nodeName string) error {
	if errors.Is(err, sshpkg.ErrAuthRejected) {
		reason, heldBack := rolling.UnavailableReason(err, "")
		if !heldBack { // a login the node refused just now is worth a log line
			slog.Warn("node maintenance: the node refused the SSH login", "cluster_id", clusterID, "node", nodeName, "error", err)
		}
		return fiber.NewError(fiber.StatusBadGateway, reason)
	}
	slog.Error("node maintenance command failed", "cluster_id", clusterID, "node", nodeName, "error", err)
	return fiber.NewError(fiber.StatusBadGateway, "Node command failed")
}

// createProxmoxClient creates a Proxmox client for the given cluster ID.
func (h *NodeHandler) createProxmoxClient(c fiber.Ctx, clusterID uuid.UUID) (*proxmox.Client, error) {
	return CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
}

type nodeResponse struct {
	ID                 uuid.UUID `json:"id"`
	ClusterID          uuid.UUID `json:"cluster_id"`
	Name               string    `json:"name"`
	Address            string    `json:"address"`
	Status             string    `json:"status"`
	HAState            string    `json:"ha_state"`
	CPUCount           int32     `json:"cpu_count"`
	CPUModel           string    `json:"cpu_model"`
	CPUCores           int32     `json:"cpu_cores"`
	CPUSockets         int32     `json:"cpu_sockets"`
	CPUThreads         int32     `json:"cpu_threads"`
	CPUMhz             string    `json:"cpu_mhz"`
	MemTotal           int64     `json:"mem_total"`
	DiskTotal          int64     `json:"disk_total"`
	SwapTotal          int64     `json:"swap_total"`
	SwapUsed           int64     `json:"swap_used"`
	SwapFree           int64     `json:"swap_free"`
	PveVersion         string    `json:"pve_version"`
	KernelVersion      string    `json:"kernel_version"`
	DNSServers         string    `json:"dns_servers"`
	DNSSearch          string    `json:"dns_search"`
	Timezone           string    `json:"timezone"`
	SubscriptionStatus string    `json:"subscription_status"`
	SubscriptionLevel  string    `json:"subscription_level"`
	LoadAvg            string    `json:"load_avg"`
	IOWait             *float64  `json:"io_wait"` // null: not reported
	Uptime             int64     `json:"uptime"`
	LastSeenAt         time.Time `json:"last_seen_at"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

func toNodeResponse(n db.Node) nodeResponse {
	var ioWait *float64
	if n.IoWait.Valid {
		ioWait = &n.IoWait.Float64
	}
	return nodeResponse{
		ID:                 n.ID,
		ClusterID:          n.ClusterID,
		Name:               n.Name,
		Address:            n.Address,
		Status:             n.Status,
		HAState:            n.HaState,
		CPUCount:           n.CpuCount,
		CPUModel:           n.CpuModel,
		CPUCores:           n.CpuCores,
		CPUSockets:         n.CpuSockets,
		CPUThreads:         n.CpuThreads,
		CPUMhz:             n.CpuMhz,
		MemTotal:           n.MemTotal,
		DiskTotal:          n.DiskTotal,
		SwapTotal:          n.SwapTotal,
		SwapUsed:           n.SwapUsed,
		SwapFree:           n.SwapFree,
		PveVersion:         n.PveVersion,
		KernelVersion:      n.KernelVersion,
		DNSServers:         n.DnsServers,
		DNSSearch:          n.DnsSearch,
		Timezone:           n.Timezone,
		SubscriptionStatus: n.SubscriptionStatus,
		SubscriptionLevel:  n.SubscriptionLevel,
		LoadAvg:            n.LoadAvg,
		IOWait:             ioWait,
		Uptime:             n.Uptime,
		LastSeenAt:         n.LastSeenAt,
		CreatedAt:          n.CreatedAt,
		UpdatedAt:          n.UpdatedAt,
	}
}

// ListByCluster handles GET /api/v1/clusters/:cluster_id/nodes.
func (h *NodeHandler) ListByCluster(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	nodes, err := h.queries.ListNodesByCluster(c.Context(), clusterID)
	if err != nil {
		return InternalError(err, "Failed to list nodes")
	}

	resp := make([]nodeResponse, len(nodes))
	for i, n := range nodes {
		resp[i] = toNodeResponse(n)
	}

	return RespondItems(c, resp)
}

// --- Node sub-resource response types ---

type nodeDiskResponse struct {
	ID       uuid.UUID `json:"id"`
	DevPath  string    `json:"dev_path"`
	Model    string    `json:"model"`
	Serial   string    `json:"serial"`
	Size     int64     `json:"size"`
	DiskType string    `json:"disk_type"`
	Health   string    `json:"health"`
	Wearout  string    `json:"wearout"`
	RPM      int32     `json:"rpm"`
	Vendor   string    `json:"vendor"`
	WWN      string    `json:"wwn"`
}

type nodeNetworkInterfaceResponse struct {
	ID          uuid.UUID `json:"id"`
	Iface       string    `json:"iface"`
	IfaceType   string    `json:"iface_type"`
	Active      bool      `json:"active"`
	Autostart   bool      `json:"autostart"`
	Method      string    `json:"method"`
	Method6     string    `json:"method6"`
	Address     string    `json:"address"`
	Netmask     string    `json:"netmask"`
	Gateway     string    `json:"gateway"`
	CIDR        string    `json:"cidr"`
	BridgePorts string    `json:"bridge_ports"`
	Comments    string    `json:"comments"`
	// MTU is 0 when the interface does not configure one explicitly (Proxmox
	// omits the field, and the interface inherits the default).
	MTU int32 `json:"mtu"`
}

type nodePCIDeviceResponse struct {
	ID              uuid.UUID `json:"id"`
	PCIID           string    `json:"pci_id"`
	Class           string    `json:"class"`
	DeviceName      string    `json:"device_name"`
	VendorName      string    `json:"vendor_name"`
	Device          string    `json:"device"`
	Vendor          string    `json:"vendor"`
	IOMMUGroup      int32     `json:"iommu_group"`
	SubsystemDevice string    `json:"subsystem_device"`
	SubsystemVendor string    `json:"subsystem_vendor"`
}

// nodeInCluster resolves a Nexara node row id against the cluster the
// permission gate authorized, and refuses one that belongs to a different
// cluster.
//
// The three listings below key their query on node_id ALONE, so without
// this a caller holding view:node on any cluster could read the disks,
// interfaces and PCI devices of a node in a cluster they hold nothing on —
// the gate authorizes the cluster in the path and the query never consults
// it. MetricsHandler.GetNodeHistorical, on a sibling route with the same
// two path parameters, has always made this check; these three did not.
//
// It answers 404 rather than 403 for the same reason the container and CVE
// routes do: whether a node exists in some other cluster is not the
// caller's to learn.
func (h *NodeHandler) nodeInCluster(c fiber.Ctx, clusterID, nodeID uuid.UUID) error {
	node, err := h.queries.GetNode(c.Context(), nodeID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "Node not found in this cluster")
		}
		return InternalError(err, "Failed to look up node")
	}
	if node.ClusterID != clusterID {
		return fiber.NewError(fiber.StatusNotFound, "Node not found in this cluster")
	}
	return nil
}

// resolveNodeRow reads the two path parameters the three by-row-id
// listings carry, checks the node against the cluster, and returns the
// node id their queries key on.
//
// It returns only the NODE id: the cluster id is what the check consumes,
// and every caller keys its query on the node alone — which is precisely
// the reason the check has to exist here rather than in each of them.
//
// It is a separate helper from clusterAndNodeName because the two spell
// their second parameter differently — :node_id is Nexara's row id,
// :node_name is what Proxmox calls the host — and
// registry_paramkey_guard_test.go walks a handler's callees for accessor
// keys and checks them against THAT endpoint's schema, so a shared helper
// reading whichever of the two it was told to would read a key half its
// routes do not declare.
func (h *NodeHandler) resolveNodeRow(c fiber.Ctx, p *apischema.Params) (uuid.UUID, error) {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return uuid.Nil, err
	}
	nodeID, err := parseParamUUID(p.String("node_id"))
	if err != nil {
		return uuid.Nil, err
	}
	if err := h.nodeInCluster(c, clusterID, nodeID); err != nil {
		return uuid.Nil, err
	}
	return nodeID, nil
}

// ListNodeDisks handles GET /api/v1/clusters/:cluster_id/nodes/:node_id/disks.
func (h *NodeHandler) ListNodeDisks(c fiber.Ctx, p *apischema.Params) error {
	nodeID, err := h.resolveNodeRow(c, p)
	if err != nil {
		return err
	}
	disks, err := h.queries.ListNodeDisksByNode(c.Context(), nodeID)
	if err != nil {
		return InternalError(err, "Failed to list disks")
	}
	resp := make([]nodeDiskResponse, len(disks))
	for i, d := range disks {
		resp[i] = nodeDiskResponse{
			ID: d.ID, DevPath: d.DevPath, Model: d.Model, Serial: d.Serial,
			Size: d.Size, DiskType: d.DiskType, Health: d.Health, Wearout: d.Wearout,
			RPM: d.Rpm, Vendor: d.Vendor, WWN: d.Wwn,
		}
	}
	return RespondItems(c, resp)
}

// ListNodeNetworkInterfaces handles GET /api/v1/clusters/:cluster_id/nodes/:node_id/network-interfaces.
func (h *NodeHandler) ListNodeNetworkInterfaces(c fiber.Ctx, p *apischema.Params) error {
	nodeID, err := h.resolveNodeRow(c, p)
	if err != nil {
		return err
	}
	ifaces, err := h.queries.ListNodeNetworkInterfacesByNode(c.Context(), nodeID)
	if err != nil {
		return InternalError(err, "Failed to list network interfaces")
	}
	resp := make([]nodeNetworkInterfaceResponse, len(ifaces))
	for i, f := range ifaces {
		resp[i] = nodeNetworkInterfaceResponse{
			ID: f.ID, Iface: f.Iface, IfaceType: f.IfaceType,
			Active: f.Active, Autostart: f.Autostart,
			Method: f.Method, Method6: f.Method6,
			Address: f.Address, Netmask: f.Netmask, Gateway: f.Gateway, CIDR: f.Cidr,
			BridgePorts: f.BridgePorts, Comments: f.Comments,
			MTU: f.Mtu,
		}
	}
	return RespondItems(c, resp)
}

// ListNodePCIDevices handles GET /api/v1/clusters/:cluster_id/nodes/:node_id/pci-devices.
func (h *NodeHandler) ListNodePCIDevices(c fiber.Ctx, p *apischema.Params) error {
	nodeID, err := h.resolveNodeRow(c, p)
	if err != nil {
		return err
	}
	devs, err := h.queries.ListNodePCIDevicesByNode(c.Context(), nodeID)
	if err != nil {
		return InternalError(err, "Failed to list PCI devices")
	}
	resp := make([]nodePCIDeviceResponse, len(devs))
	for i, d := range devs {
		resp[i] = nodePCIDeviceResponse{
			ID: d.ID, PCIID: d.PciID, Class: d.Class,
			DeviceName: d.DeviceName, VendorName: d.VendorName,
			Device: d.Device, Vendor: d.Vendor,
			IOMMUGroup:      d.IommuGroup,
			SubsystemDevice: d.SubsystemDevice, SubsystemVendor: d.SubsystemVendor,
		}
	}
	return RespondItems(c, resp)
}

// --- Node management endpoints (DNS, Time, Power) ---

// clusterAndNodeName reads the two path parameters every per-node registry
// route carries: the cluster's Nexara id and the PROXMOX node name.
//
// Both arrive validated — cluster_id through apischema's uuid format,
// node_name through its node-name format, which is the tightest of the four
// incompatible node-name checks in this tree (it bars the underscore and the
// leading dot that nodeMaintenanceNameRe, rolling_update.go's validateNodeName
// and proxmox.validateNodeName each allow, and caps the length at 63). Those
// three stay where they are: each guards a different sink, and none of them
// can see which route reached it.
func clusterAndNodeName(p *apischema.Params) (uuid.UUID, string, error) {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return uuid.Nil, "", err
	}
	return clusterID, p.String("node_name"), nil
}

// GetNodeDNS handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/dns.
func (h *NodeHandler) GetNodeDNS(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	dns, err := pxClient.GetNodeDNS(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(dns)
}

// SetNodeDNS handles PUT /api/v1/clusters/:cluster_id/nodes/:node_name/dns.
func (h *NodeHandler) SetNodeDNS(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	search := p.String("search")
	// The schema's MinLength keeps an empty search out; this keeps a
	// whitespace-only one out, which no length bound can express.
	if strings.TrimSpace(search) == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Search domain is required")
	}
	dns1, dns2, dns3 := p.String("dns1"), p.String("dns2"), p.String("dns3")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.SetNodeDNS(c.Context(), nodeName, search, dns1, dns2, dns3); err != nil {
		return mapProxmoxError(err)
	}
	h.storeNodeSettings(c.Context(), db.UpdateNodeSettingsParams{
		ClusterID:  clusterID,
		Name:       nodeName,
		DnsServers: pgtype.Text{String: proxmox.NodeDNS{DNS1: dns1, DNS2: dns2, DNS3: dns3}.Servers(), Valid: true},
		DnsSearch:  pgtype.Text{String: search, Valid: true},
	})
	details, _ := json.Marshal(map[string]string{
		"search": search, "dns1": dns1, "dns2": dns2, "dns3": dns3,
	})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "node", nodeName, "set_dns", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// storeNodeSettings writes a setting just saved on a node to its row, which the node pages show and
// the collector otherwise refreshes only every two minutes. A failure costs that wait, no more.
func (h *NodeHandler) storeNodeSettings(ctx context.Context, settings db.UpdateNodeSettingsParams) {
	if err := h.queries.UpdateNodeSettings(ctx, settings); err != nil {
		slog.Warn("could not store a saved node setting; the collector will", "cluster_id", settings.ClusterID,
			"node", settings.Name, "error", err)
	}
}

// GetNodeTime handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/time.
func (h *NodeHandler) GetNodeTime(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	t, err := pxClient.GetNodeTime(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(t)
}

// SetNodeTimezone handles PUT /api/v1/clusters/:cluster_id/nodes/:node_name/time.
func (h *NodeHandler) SetNodeTimezone(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	timezone := p.String("timezone")
	// As on the DNS write: the schema bounds the length, this rejects the
	// whitespace-only value a length bound accepts.
	if strings.TrimSpace(timezone) == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Timezone is required")
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.SetNodeTimezone(c.Context(), nodeName, timezone); err != nil {
		return mapProxmoxError(err)
	}
	h.storeNodeSettings(c.Context(), db.UpdateNodeSettingsParams{
		ClusterID: clusterID,
		Name:      nodeName,
		Timezone:  pgtype.Text{String: timezone, Valid: true},
	})
	details, _ := json.Marshal(map[string]string{"timezone": timezone})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "node", nodeName, "set_timezone", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// nodeOptionsResponse is what GET .../options sends: the four settings, the save
// token for the node config file they live in for a caller who may write, and
// never the notes. Those are GET .../notes, under manage:node — old notes
// sometimes hold credentials, and view:node, which this route is gated on, is
// held by every built-in Viewer.
//
// It is its own type, filled field by field by nodeOptionsView, rather than
// proxmox.NodeOptions serialised with one field left out: the other way round, a
// field added to NodeOptions reaches every Viewer until somebody remembers to
// leave it out, and this way it reaches nobody until somebody decides which
// view it belongs to (TestNodeViewsClassifyEveryNodeOptionsField).
//
// The integers are *int so that a setting at 0 is sent as 0 and an unset one is
// absent: omitempty drops a nil pointer and keeps a pointer to 0.
//
// Digest is the save token (node_config_token.go), not Proxmox's own digest of the
// file. The view is never handed that one: nodeOptionsView does not read
// NodeOptions.Digest at all.
type nodeOptionsResponse struct {
	StartallOnbootDelay *int   `json:"startall-onboot-delay,omitempty"`
	BallooningTarget    *int   `json:"ballooning-target,omitempty"`
	WakeOnLAN           string `json:"wakeonlan,omitempty"`
	Location            string `json:"location,omitempty"`
	Digest              string `json:"digest,omitempty"`
}

// nodeNotesResponse is what GET .../notes sends: the notes, exactly as Proxmox
// stores them, and the save token for the node config file they live in — which
// the Notes dialog pins for its compare-and-swap, the file being the one the
// settings share. Nothing else: not one of the settings, which GET .../options
// serves under view:node. Digest is the save token, as above.
type nodeNotesResponse struct {
	Description string `json:"description,omitempty"`
	Digest      string `json:"digest,omitempty"`
}

// nodeOptionsView is the options half of a node config read. token is what the
// caller is to be shown as `digest`: the save token for a caller who may write,
// "" for one who may not (GetNodeOptions decides, for the reason it gives). The
// view never reads opts.Digest, Proxmox's raw digest, so there is no way for it to
// reach a caller by this path. Pure, so the exact key set is testable without a
// Proxmox; pinned by TestNodeOptionsView, by
// TestNodeViewsClassifyEveryNodeOptionsField across the read type and, through the
// real route, by TestNodeOptionsReadShowsOnlyItsOwnKeys and
// TestNodeConfigReadsReturnTheSaveToken in internal/api.
func nodeOptionsView(opts proxmox.NodeOptions, token string) nodeOptionsResponse {
	view := nodeOptionsResponse{
		WakeOnLAN: opts.WakeOnLAN,
		Location:  opts.Location,
		Digest:    token,
	}
	if opts.StartallOnbootDelay != nil {
		n := int(*opts.StartallOnbootDelay)
		view.StartallOnbootDelay = &n
	}
	if opts.BallooningTarget != nil {
		n := int(*opts.BallooningTarget)
		view.BallooningTarget = &n
	}
	return view
}

// nodeNotesView is the notes half of a node config read, with the save token as
// its `digest`. Pure, and pinned like nodeOptionsView, by TestNodeNotesView and
// TestNodeNotesReadIsManageNodeOnly. It does not read opts.Digest either.
func nodeNotesView(opts proxmox.NodeOptions, token string) nodeNotesResponse {
	return nodeNotesResponse{Description: opts.Description, Digest: token}
}

// GetNodeOptions handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/options.
//
// One read of the node config, shaped by nodeOptionsView: the notes Proxmox
// returns in the same reply are dropped here, and served by GetNodeNotes.
//
// The `digest` it returns is the save token, and only to a caller who holds
// manage:node, the permission the route's one user of it, the compare-and-swap
// PUT, is gated on. Proxmox's own digest is never returned: it is the unsalted
// SHA1 of the WHOLE node config file, and Proxmox writes that file
// deterministically — the notes as '#' lines first, then every other key sorted
// (write_node_config) — so a caller who can read the rest of the file can hash a
// guess at the notes and compare, offline, with no rate limit and no audit row.
// The token is an HMAC of it under a key only Nexara has, bound to this cluster and
// this node (node_config_token.go), and nothing can be tested against it.
//
// It is withheld from a caller who cannot write as well, which would not strictly
// be needed. A token that changed whenever the file did would tell a Viewer for
// free whether a node has notes and when they change, and a Viewer has no use for
// one: only the PUT takes it. The permission is the path's cluster's, read with
// hasClusterPerm (TestNodeConfigTokenPermissionIsScopedToThePathsCluster).
//
// The permission is read before anything is sent to Proxmox, and a lookup that
// fails fails the request. Leaving the token out instead would turn a manager's
// next save into an unconditional write — the compare-and-swap failing open.
func (h *NodeHandler) GetNodeOptions(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	canWrite, err := hasClusterPerm(c, "manage", "node", clusterID)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	opts, err := pxClient.GetNodeOptions(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	token := ""
	if canWrite {
		if token, err = readNodeConfigToken(h.encryptionKey, clusterID, nodeName, opts.Digest); err != nil {
			return err
		}
	}
	return c.JSON(nodeOptionsView(*opts, token))
}

// GetNodeNotes handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/notes.
//
// It is the same read of the node config as GetNodeOptions, shaped by
// nodeNotesView, and it is gated on manage:node where that one is gated on
// view:node: the notes are free text, old ones sometimes hold credentials, and
// every built-in Viewer — an SSO user provisioned on first login included —
// holds view:node.
//
// Its `digest` is the save token, for the same file and the same reason as the
// settings read's. It needs no permission lookup of its own: the route's gate is
// already the writer's.
func (h *NodeHandler) GetNodeNotes(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	opts, err := pxClient.GetNodeOptions(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}
	token, err := readNodeConfigToken(h.encryptionKey, clusterID, nodeName, opts.Digest)
	if err != nil {
		return err
	}
	// no-store, for the reason respondStorageWrite gives for a generated key: the
	// notes may hold a secret, and no cache between Nexara and the operator
	// should keep a copy of the one response it is handed over in.
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(nodeNotesView(*opts, token))
}

// SetNodeOptions handles PUT /api/v1/clusters/:cluster_id/nodes/:node_name/options.
func (h *NodeHandler) SetNodeOptions(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	// Left unset when omitted: an omitted integer is not 0, which is a value
	// (optFlexIntPtr), and an omitted or empty string leaves the key alone.
	//
	// Digest is what a read returned in its `digest` field, the save token; it is
	// turned into the digest Proxmox compares below.
	req := proxmox.NodeOptions{
		StartallOnbootDelay: optFlexIntPtr(p.OptInt("startall-onboot-delay")),
		BallooningTarget:    optFlexIntPtr(p.OptInt("ballooning-target")),
		WakeOnLAN:           p.String("wakeonlan"),
		Location:            p.String("location"),
		Description:         p.String("description"),
		Delete:              p.Strings("delete"),
		Digest:              p.String("digest"),
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	// Every refusal this write can get from Nexara — a key that is set and
	// cleared, a key to clear that is no node option, a line break or other
	// control character in a setting, a value that is not UTF-8, a request that
	// changes nothing, a body too large for Proxmox — lives in the proxmox
	// package, not here. They are choke-point checks that protect every caller of
	// the client, and the schema bounds the request without restating them.
	// (SetNodeACMEConfig keeps its allow-list, set-and-cleared, empty-write and size
	// refusals in the client the same way; the character and UTF-8 refusals are this
	// method's own.) They also have to stay AFTER createProxmoxClient. The
	// route sweep (registry_route_sweep_test.go) sends every declared parameter at
	// once, and its `delete` entry is a made-up string the client refuses as no
	// node option, so a refusal made ahead of the client would answer the sweep's
	// request with a 400 it reports as a finding.
	//
	// They run again here, ahead of the save check, and not only inside
	// SetNodeOptions where they have to stay: the check re-reads the node's digest
	// from Proxmox, and a request that is going to be refused anyway should cost
	// that read nothing. The digest is swapped for a 40-character placeholder, since
	// the one the request carries is about to be replaced by Proxmox's own, which is
	// that long, and the size refusal has to count the request as Proxmox will be
	// sent it (nodeConfigValidationDigest).
	checked := req
	checked.Digest = nodeConfigValidationDigest(req.Digest)
	if err := proxmox.ValidateNodeOptions(checked); err != nil {
		return mapNodeConfigError(err)
	}
	// The save check: a token is only good for the file as it was when it was
	// read, and what goes to Proxmox is the file's digest as it is now.
	req.Digest, err = nodeConfigSaveDigest(c.Context(), pxClient, h.encryptionKey, clusterID, nodeName, req.Digest)
	if err != nil {
		return err
	}
	// The audit row is built from a copy without the digest, taken here, before the
	// write: req.Digest is Proxmox's raw digest from this point on, and nothing
	// after the write may read req (nodeOptionsForAudit;
	// TestGuard_NodeConfigAuditIsBuiltFromACopyWithoutTheDigest).
	audited := nodeOptionsForAudit(req)
	// mapNodeConfigError and not mapProxmoxError: the options share the node
	// config file, and so its digest, with the ACME settings, so a stale one
	// dies with the same plain 500 that means 409 here
	// (TestGuard_DieStringEndpointsMapPastThe502), and a body pveproxy refuses
	// as too large — the notes can be, inside their declared bound — is 413.
	if err := pxClient.SetNodeOptions(c.Context(), nodeName, req); err != nil {
		return mapNodeConfigError(err)
	}
	details, _ := json.Marshal(nodeOptionsAuditDetails(audited))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "node", nodeName, "set_options", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// nodeOptionsAuditDetails builds the audit details of a node options write.
//
// It records which settings the request set and which it cleared, by key name,
// and the VALUE of the two integers — a delay in seconds and a ballooning
// percentage, which say nothing about the estate. It never records the notes,
// the location or the Wake-on-LAN setting: view:audit is granted to every
// built-in Viewer, the notes are free text that gets credentials pasted into
// it, and a position or a MAC identifies a machine. The row's resource id is
// the node, so the node is not repeated here (as for set_dns).
//
// "cleared" is [] rather than null when nothing was cleared, and "settings" is
// [] when nothing was set, so a reader filtering on either never has to handle
// two spellings of empty. A setting at 0 is recorded as set, with its 0.
//
// Both lists come from the proxmox package's own tables — NodeOptionsSetKeys
// and NodeOptionsClearKeys — so a string the caller sent can never reach the
// row: "cleared" is req.Delete filtered through the allow-list, not req.Delete.
// SetNodeOptions has already refused every entry that is not on it, which makes
// the filter a no-op on this path; it is there for the day this builder is
// reused or moved ahead of that check, when the row would otherwise carry free
// text to every Viewer.
//
// Pure, so the exact key set is testable without a database; pinned by
// TestNodeOptionsAuditDetails, by TestNodeOptionsAuditDetailsRecordsOnlyTheAllowedFields
// across the request type and, through the real route, by
// TestNodeOptionsWriteAuditRow in internal/api.
func nodeOptionsAuditDetails(req proxmox.NodeOptions) map[string]any {
	details := map[string]any{
		"settings": proxmox.NodeOptionsSetKeys(req),
		"cleared":  proxmox.NodeOptionsClearKeys(req),
	}
	if req.StartallOnbootDelay != nil {
		details["startall-onboot-delay"] = int(*req.StartallOnbootDelay)
	}
	if req.BallooningTarget != nil {
		details["ballooning-target"] = int(*req.BallooningTarget)
	}
	return details
}

// ShutdownNode handles POST /api/v1/clusters/:cluster_id/nodes/:node_name/shutdown.
func (h *NodeHandler) ShutdownNode(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.ShutdownNode(c.Context(), nodeName); err != nil {
		return mapNamedOpError("shut down node", err)
	}
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "node", nodeName, "shutdown", nil)
	return c.JSON(fiber.Map{"status": "ok"})
}

// RebootNode handles POST /api/v1/clusters/:cluster_id/nodes/:node_name/reboot.
func (h *NodeHandler) RebootNode(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.RebootNode(c.Context(), nodeName); err != nil {
		return mapNamedOpError("reboot node", err)
	}
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "node", nodeName, "reboot", nil)
	return c.JSON(fiber.Map{"status": "ok"})
}

type evacuateMigration struct {
	VMID       int    `json:"vmid"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	TargetNode string `json:"target_node"`
	UPID       string `json:"upid"`
	Error      string `json:"error,omitempty"`
}

// requireEvacuatePower refuses an Evacuate whose caller may not execute a guest
// it would move, naming the first such guest, before anything is sent. Each kind
// is asked once, as the guest's own migrate route asks it (execute:vm or
// execute:container on the cluster).
func requireEvacuatePower(c fiber.Ctx, clusterID uuid.UUID, guests []drs.Workload) error {
	allowed := map[string]bool{}
	for _, guest := range guests {
		resource := guestResource(guest.Type == "lxc")
		ok, seen := allowed[resource]
		if !seen {
			var err error
			if ok, err = hasClusterPerm(c, "execute", resource, clusterID); err != nil {
				return err
			}
			allowed[resource] = ok
		}
		if !ok {
			return fiber.NewError(fiber.StatusForbidden, fmt.Sprintf(
				"Evacuating a node migrates its guests, which needs execute:%s on this cluster, for %q (%d)",
				resource, guest.Name, guest.VMID))
		}
	}
	return nil
}

// EvacuateNode handles POST /api/v1/clusters/:cluster_id/nodes/:node_name/evacuate.
// Distributes guests across available nodes using DRS-aware target selection.
func (h *NodeHandler) EvacuateNode(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	// The empty string is the meaningful value here — "let Nexara score a
	// target per guest" — which is why the schema declares a pattern rather
	// than the node-name format. Every branch below tests it directly.
	requestedTarget := p.String("target_node")
	withLocalDisks := p.Bool("with_local_disks")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}

	ctx := c.Context()

	// Get cluster nodes.
	clusterNodes, err := pxClient.GetNodes(ctx)
	if err != nil {
		return mapProxmoxError(err)
	}

	// Build workload map for DRS-aware selection.
	nodeWorkloads := rolling.BuildNodeWorkloads(ctx, pxClient, clusterNodes)
	// Every migration is sent before any lands, so the ledger books each one
	// as it goes: without it, every guest fits the same node's free memory.
	mem := rolling.NewMemoryLedger(clusterNodes)

	guests := nodeWorkloads[nodeName]
	if len(guests) == 0 {
		return c.JSON(fiber.Map{"status": "ok", "migrations": []evacuateMigration{}, "message": "No running guests on this node"})
	}

	// Evacuating is a migration of each of these guests, which needs execute on
	// its kind; manage:node alone must not move a guest its caller may not.
	if err := requireEvacuatePower(c, clusterID, guests); err != nil {
		return err
	}

	// Available target nodes.
	var candidates []string
	for _, cn := range clusterNodes {
		if cn.Node != nodeName && cn.Status == "online" {
			candidates = append(candidates, cn.Node)
		}
	}
	// A source on Proxmox VE 9.2.33 or later refuses an older target for a guest
	// with a uid. Which guests have one is not known here, so, as Proxmox's bulk
	// migrate does, such a target is refused for all of them, once.
	candidates, refused := rolling.IdentityTargets(ctx, pxClient, nodeName, candidates)
	if len(candidates) == 0 {
		msg := "No available target nodes in the cluster"
		if len(refused) > 0 {
			msg += ": " + rolling.IdentityRefusals(refused)
		}
		return fiber.NewError(fiber.StatusBadRequest, msg)
	}

	// If a single target is specified, skip DRS selection.
	if requestedTarget != "" {
		if why, ok := refused[requestedTarget]; ok {
			return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("Target node %q is not available: %s", requestedTarget, why))
		}
		found := false
		for _, c := range candidates {
			if c == requestedTarget {
				found = true
				break
			}
		}
		if !found {
			return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("Target node %q is not available", requestedTarget))
		}
	}

	// Fetch HA/DRS data for constraint-aware selection.
	//
	// These three listings used to be read with their errors discarded and the
	// empty results handed to rolling.SelectTarget — the same function the
	// rolling orchestrator drains through. SelectTarget scores an unread
	// constraint set exactly as it scores an empty one, so an unreachable HA
	// stack recommended a target as though no affinity rule applied, and this
	// endpoint then migrated every guest on the node to it. LoadHAConstraints
	// separates "this cluster has none" from "could not look" and returns the
	// latter as an error.
	//
	// Loaded only when Nexara is the one choosing: an explicit target_node is
	// the operator's own decision and is never scored, so a failed HA listing
	// must not fail a request that would not have consulted it.
	var ha rolling.HAConstraints
	if requestedTarget == "" {
		ha, err = rolling.LoadHAConstraints(ctx, pxClient)
		if err != nil {
			// mapNamedOpError, not mapProxmoxError: the latter answers a 404
			// with a bare "Resource not found on Proxmox", which on this
			// endpoint reads as "that node does not exist". A 404 here is the
			// reverse-proxy rewrite this whole design exists to surface — PVE
			// itself answers 501 for a missing HA endpoint — so the operator
			// has to be told which listing failed, or they debug the node.
			return mapNamedOpError("read HA constraints", err)
		}
	}

	dbRules, _ := h.queries.ListDRSRules(ctx, clusterID)
	drsRules := drs.ParseDBRules(dbRules)

	// Assign targets and kick off migrations.
	migrations := make([]evacuateMigration, 0, len(guests))
	for _, guest := range guests {
		// With local disk migration off, Proxmox refuses such a VM only once its
		// task runs, so it stays and its result says why. A preconditions read
		// that fails sends the migration as before.
		if guest.Type != "lxc" && !withLocalDisks {
			if pre, preErr := pxClient.GetVMMigratePreconditions(ctx, nodeName, guest.VMID); preErr == nil && pre.LiveLocalDisks() {
				migrations = append(migrations, evacuateMigration{
					VMID: guest.VMID, Name: guest.Name, Type: guest.Type,
					Error: "Not moved: it has local disks, and local disk migration is off",
				})
				continue
			}
		}
		target := requestedTarget
		// Same condition the constraints were loaded under, one derived from
		// the other. If they ever drift the failure is fail-closed and loud —
		// SelectTarget refuses an unloaded set, so every guest comes back with
		// an error rather than a silently unconstrained placement.
		snapshot := rolling.GuestSnapshot{VMID: guest.VMID, Name: guest.Name, Type: guest.Type}
		if target == "" {
			t, err := rolling.SelectTarget(snapshot, nodeName, candidates, ha, drsRules, nodeWorkloads, mem)
			if err != nil {
				migrations = append(migrations, evacuateMigration{
					VMID: guest.VMID, Name: guest.Name, Type: guest.Type,
					Error: fmt.Sprintf("No suitable target: %v", err),
				})
				continue
			}
			target = t
		}

		var upid string
		var migrateErr error
		if guest.Type == "lxc" {
			upid, migrateErr = pxClient.MigrateCT(ctx, nodeName, guest.VMID, proxmox.MigrateParams{Target: target, Online: true})
		} else {
			upid, migrateErr = pxClient.MigrateVM(ctx, nodeName, guest.VMID,
				proxmox.MigrateParams{Target: target, Online: true, WithLocalDisks: withLocalDisks})
		}

		m := evacuateMigration{
			VMID: guest.VMID, Name: guest.Name, Type: guest.Type,
			TargetNode: target, UPID: upid,
		}
		if migrateErr != nil {
			m.Error = migrateErr.Error()
		} else {
			mem.MoveGuest(nodeWorkloads, snapshot, nodeName, target)
			rtype := "vm"
			if guest.Type == "lxc" {
				rtype = "container"
			}
			TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
				ClusterID:    clusterID,
				Node:         nodeName,
				ResourceType: rtype,
				ResourceID:   strconv.Itoa(guest.VMID),
				ResourceName: guest.Name,
				Action:       "migrate",
				UPID:         upid,
				Description:  "Evacuate " + guest.Name + " → " + target,
				Extra:        map[string]any{"vmid": guest.VMID, "target": target, "evacuate": true},
			})
		}
		migrations = append(migrations, m)

		// Update workload map so subsequent SelectTarget calls see this migration.
		nodeWorkloads[target] = append(nodeWorkloads[target], guest)
	}

	details, _ := json.Marshal(migrations)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "node", nodeName, "evacuate", details)
	resp := fiber.Map{"status": "ok", "migrations": migrations}
	if len(refused) > 0 {
		resp["message"] = "Left out as targets: " + rolling.IdentityRefusals(refused)
	}
	return c.JSON(resp)
}
