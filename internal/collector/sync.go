package collector

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/sync/errgroup"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	"github.com/bigjakk/nexara/internal/backuparchive"
	"github.com/bigjakk/nexara/internal/castore"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/safeconv"
	"github.com/bigjakk/nexara/internal/timings"
)

// staleVMGrace is how long a guest must go unseen on an otherwise-healthy node
// before the collector prunes its vms row. It absorbs momentary non-observation
// (most importantly the cutover instant of a live migration, when Proxmox lists
// the guest on neither source nor destination) so a single missed sync doesn't
// delete and re-insert the row — that churn mints a fresh vms.id, which folder
// membership and other natural-key state are deliberately decoupled from, but
// avoiding the churn altogether also keeps metrics/inventory continuous.
const staleVMGrace = 5 * time.Minute

// staleInventoryGrace is the equivalent unseen-grace for the non-guest
// inventory pruned each sync — storage pools, node hardware (disks, NICs,
// PCI devices), and PBS snapshots/sync/verify jobs. Same rationale as
// staleVMGrace: prune on the DB clock only after the grace window, so a
// momentary non-observation (or app/DB clock skew) doesn't churn rows — and,
// for storage pools, doesn't emit spurious inventory-change events.
const staleInventoryGrace = 5 * time.Minute

// inventoryHeartbeat is how stale a node-hardware row's last_seen_at may get
// before an otherwise-unchanged re-sync rewrites it. Between heartbeats an
// unchanged row is not written at all — the upserts below gate their DO UPDATE
// on a content change OR this window — which is what keeps a sweep over static
// hardware (PCI devices especially: hundreds of rows that change only when
// someone physically opens the host) free of dirty tuples, WAL and fsync. The
// passes read a node's hardware less often than this (nodeDetailsEvery), so each
// reading refreshes its rows, and the gate spares only one that comes early, as
// after a restart.
//
// It MUST stay comfortably below staleInventoryGrace. The prune deletes any row
// whose last_seen_at is older than the grace window, so a heartbeat at or near
// that boundary would race the prune and churn rows through delete/re-insert —
// strictly worse than the update churn it replaces, since an insert is not HOT
// and rewrites every index entry. inventoryHeartbeatWithinGrace in
// sync_inventory_test.go pins the relationship so the two can't drift apart.
const inventoryHeartbeat = staleInventoryGrace / 3

// nodesAtOnce is how many of a cluster's nodes a pass makes its slow reads of side by side
// (syncSlowReads). Each is asked one thing at a time, but the one the API URL names also passes on
// what the others are asked.
const nodesAtOnce = 4

// nodeDetailsEvery is how often a pass reads a node's details, which hardly change: its settings,
// disks, network interfaces and PCI devices (syncNodeDetails). Just under two minutes, so that a
// pass two minutes after the last is not a moment too early. Twice it stays below
// staleInventoryGrace, so that a row one reading lacks is not pruned by it.
const nodeDetailsEvery = 110 * time.Second

// storageReadShare spaces a node's storage lists by what they cost it: a list that took t is read
// again once this many t have passed (nodeDetailsEvery at most), and until then the passes leave
// it out. Proxmox tries every enabled storage before it answers, so one whose server is gone holds
// up each node's list by seconds, every time.
const storageReadShare = 8

// storageRetryWithin bounds that wait after a list that failed, so that a node's is tried several
// times before DeleteStaleStoragePools drops the rows no list has refreshed.
const storageRetryWithin = time.Minute

// The nodeXxxRow types are the wire format for the batched inventory upserts:
// each is marshalled to a JSON array and expanded back into rows by
// jsonb_to_recordset. The json tags MUST match the column names in the query's
// AS-list exactly, and MUST NOT use omitempty — a missing key becomes NULL and
// every one of these columns is NOT NULL.
type nodePCIDeviceRow struct {
	PciID           string `json:"pci_id"`
	Class           string `json:"class"`
	DeviceName      string `json:"device_name"`
	VendorName      string `json:"vendor_name"`
	Device          string `json:"device"`
	Vendor          string `json:"vendor"`
	IommuGroup      int32  `json:"iommu_group"`
	SubsystemDevice string `json:"subsystem_device"`
	SubsystemVendor string `json:"subsystem_vendor"`
}

type nodeNetworkInterfaceRow struct {
	Iface       string `json:"iface"`
	IfaceType   string `json:"iface_type"`
	Active      bool   `json:"active"`
	Autostart   bool   `json:"autostart"`
	Method      string `json:"method"`
	Method6     string `json:"method6"`
	Address     string `json:"address"`
	Netmask     string `json:"netmask"`
	Gateway     string `json:"gateway"`
	Cidr        string `json:"cidr"`
	BridgePorts string `json:"bridge_ports"`
	Comments    string `json:"comments"`
	Mtu         int32  `json:"mtu"`
}

type nodeDiskRow struct {
	DevPath  string `json:"dev_path"`
	Model    string `json:"model"`
	Serial   string `json:"serial"`
	Size     int64  `json:"size"`
	DiskType string `json:"disk_type"`
	Health   string `json:"health"`
	Wearout  string `json:"wearout"`
	Rpm      int32  `json:"rpm"`
	Vendor   string `json:"vendor"`
	Wwn      string `json:"wwn"`
}

// upsertInventoryBatch marshals one node's inventory rows and hands them to a
// batched upsert as a single statement — one transaction, and at most one WAL
// flush, for the whole table instead of one implicit transaction per row.
//
// A generic function rather than a Syncer method because Go does not allow type
// parameters on methods.
//
// An empty batch is skipped: there is nothing to write, and json.Marshal of a
// nil slice is "null", which jsonb_to_recordset rejects. Rows the node has
// stopped reporting are removed by the grace-windowed prune each caller runs
// afterwards, not by this function.
//
// Returns whether the node's rows are known to have been refreshed, and the
// caller MUST skip its stale prune when that is false. The batch is
// all-or-nothing where the old per-row loop was not: one unrepresentable value
// (a NUL byte out of smartctl reaches the ::jsonb cast as \u0000, which
// Postgres rejects) now aborts the whole statement instead of dropping one row.
// Pruning anyway would then delete EVERY row for that node — the rows are all
// unrefreshed, so they age past the grace window together — and keep deleting
// them every sweep while the node sits there healthy. An empty batch returns
// true: nothing failed, and rows the node no longer reports still need to age
// out, which is what the old loop did with zero iterations.
func upsertInventoryBatch[T any](logger *slog.Logger, nodeName, kind string, rows []T, exec func(json.RawMessage) error) bool {
	if len(rows) == 0 {
		return true
	}
	payload, err := json.Marshal(rows)
	if err != nil {
		logger.Warn("failed to encode inventory batch; skipping stale prune",
			"node", nodeName, "kind", kind, "error", err)
		return false
	}
	if err := exec(payload); err != nil {
		logger.Warn("failed to upsert inventory batch; skipping stale prune",
			"node", nodeName, "kind", kind, "error", err)
		return false
	}
	return true
}

// SyncQueries defines the database operations needed by the Syncer.
// This interface enables testing with mock implementations.
type SyncQueries interface {
	ListActiveClusters(ctx context.Context) ([]db.Cluster, error)
	UpsertNode(ctx context.Context, arg db.UpsertNodeParams) (db.Node, error)
	UpdateNodeSettings(ctx context.Context, arg db.UpdateNodeSettingsParams) error
	UpdateClusterPVEVersion(ctx context.Context, arg db.UpdateClusterPVEVersionParams) error
	SetClusterCertificateError(ctx context.Context, arg db.SetClusterCertificateErrorParams) error
	UpsertVM(ctx context.Context, arg db.UpsertVMParams) (db.Vm, error)
	SetVMOSType(ctx context.Context, arg db.SetVMOSTypeParams) error
	SetVMConfigOSType(ctx context.Context, arg db.SetVMConfigOSTypeParams) error
	UpsertStoragePool(ctx context.Context, arg db.UpsertStoragePoolParams) (db.UpsertStoragePoolRow, error)
	DeleteStoragePool(ctx context.Context, id uuid.UUID) error
	DeleteStaleStoragePools(ctx context.Context, arg db.DeleteStaleStoragePoolsParams) (int64, error)
	GetNodeByClusterAndName(ctx context.Context, arg db.GetNodeByClusterAndNameParams) (db.Node, error)
	DeleteClusterNodes(ctx context.Context, arg db.DeleteClusterNodesParams) ([]db.DeleteClusterNodesRow, error)
	ListActiveAlertsForNodes(ctx context.Context, nodeIDs []uuid.UUID) ([]db.AlertHistory, error)
	DetachNodeAlertRules(ctx context.Context, arg db.DetachNodeAlertRulesParams) (int64, error)
	DetachNodeMaintenanceWindows(ctx context.Context, arg db.DetachNodeMaintenanceWindowsParams) (int64, error)
	ReattachNodeAlertRules(ctx context.Context, clusterID uuid.UUID) (int64, error)
	ReattachNodeMaintenanceWindows(ctx context.Context, clusterID uuid.UUID) (int64, error)
	GetClusterCorosyncName(ctx context.Context, id uuid.UUID) (db.GetClusterCorosyncNameRow, error)
	RecordClusterCorosyncName(ctx context.Context, arg db.RecordClusterCorosyncNameParams) (int64, error)
	ReportClusterCorosyncNameMismatch(ctx context.Context, arg db.ReportClusterCorosyncNameMismatchParams) (int64, error)
	ClearClusterCorosyncNameAccepted(ctx context.Context, id uuid.UUID) error
	AutoResolveAlert(ctx context.Context, id uuid.UUID) (int64, error)
	ListVMStatusesByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.ListVMStatusesByClusterRow, error)
	DeleteStaleVMsForNodes(ctx context.Context, arg db.DeleteStaleVMsForNodesParams) (int64, error)
	UpdateNodeAddress(ctx context.Context, arg db.UpdateNodeAddressParams) error
	UpdateClusterQuorate(ctx context.Context, arg db.UpdateClusterQuorateParams) error
	SetClusterPVEClusterID(ctx context.Context, arg db.SetClusterPVEClusterIDParams) error
	SetClusterTokenExpiry(ctx context.Context, arg db.SetClusterTokenExpiryParams) error
	UpsertReplicationJob(ctx context.Context, arg db.UpsertReplicationJobParams) error
	DeleteStaleReplicationJobs(ctx context.Context, clusterID uuid.UUID) error
	// Audit
	InsertAuditLog(ctx context.Context, arg db.InsertAuditLogParams) error
	InsertAuditLogWithSource(ctx context.Context, arg db.InsertAuditLogWithSourceParams) error
	// Task sync
	GetTaskSyncState(ctx context.Context, clusterID uuid.UUID) (int64, error)
	UpsertTaskSyncState(ctx context.Context, arg db.UpsertTaskSyncStateParams) error
	ListExistingTaskHistoryUPIDs(ctx context.Context, upids []string) ([]string, error)
	ListExistingAuditLogUPIDs(ctx context.Context, arg db.ListExistingAuditLogUPIDsParams) ([]string, error)
	ListCrossClusterMigrationUPIDs(ctx context.Context, upids []string) ([]string, error)
	LinkSDNApplyNodeTasks(ctx context.Context, arg db.LinkSDNApplyNodeTasksParams) (int64, error)
	LinkMigrationTargetStarts(ctx context.Context, arg db.LinkMigrationTargetStartsParams) (int64, error)
	LinkHAWorkerTasks(ctx context.Context, arg db.LinkHAWorkerTasksParams) (int64, error)
	InsertExternalTaskHistory(ctx context.Context, arg db.InsertExternalTaskHistoryParams) error
	// Task reconcile
	ListRunningTaskHistoryByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.TaskHistory, error)
	ReconcileTaskHistory(ctx context.Context, arg db.ReconcileTaskHistoryParams) (int64, error)
	ShowFailedRoutineTask(ctx context.Context, arg db.ShowFailedRoutineTaskParams) error
	// The portal's record of a guest a finished destroy or restore task changed (portal_guest_tasks.go)
	DetachPortalMachineOfDestroyedGuest(ctx context.Context, arg db.DetachPortalMachineOfDestroyedGuestParams) (uuid.UUID, error)
	MarkPortalMachineRestored(ctx context.Context, arg db.MarkPortalMachineRestoredParams) ([]uuid.UUID, error)
	RecordPortalRestoreTaskEnd(ctx context.Context, arg db.RecordPortalRestoreTaskEndParams) (db.RecordPortalRestoreTaskEndRow, error)
	// A handed-over machine's blank stored name, from its guest's (portal_names.go)
	FillBlankPortalMachineNames(ctx context.Context, arg db.FillBlankPortalMachineNamesParams) (int64, error)
	ListRunningPBSTaskHistory(ctx context.Context, arg db.ListRunningPBSTaskHistoryParams) ([]db.TaskHistory, error)
	InsertExternalPBSTaskHistory(ctx context.Context, arg db.InsertExternalPBSTaskHistoryParams) (int64, error)
	PreviousPBSJobRunFailed(ctx context.Context, arg db.PreviousPBSJobRunFailedParams) (bool, error)
	ShowFailedRoutinePBSTask(ctx context.Context, arg db.ShowFailedRoutinePBSTaskParams) error
	// Changes to the cluster page's objects (replication jobs, Ceph OSDs and pools)
	MarkClusterObjectBaseline(ctx context.Context, arg db.MarkClusterObjectBaselineParams) error
	InsertClusterObjectChange(ctx context.Context, arg db.InsertClusterObjectChangeParams) error
	GetClusterObjectReading(ctx context.Context, arg db.GetClusterObjectReadingParams) (db.GetClusterObjectReadingRow, error)
	SaveClusterObjectReading(ctx context.Context, arg db.SaveClusterObjectReadingParams) error
	ClassifyClusterObjectChanges(ctx context.Context, arg db.ClassifyClusterObjectChangesParams) (int64, error)
	// Edits made directly in Proxmox, which the observer files (observer.go)
	ClassifyObservedChanges(ctx context.Context, arg db.ClassifyObservedChangesParams) (int64, error)
	ListRealmSyncTasks(ctx context.Context, arg db.ListRealmSyncTasksParams) ([]db.ListRealmSyncTasksRow, error)
	ClassifyGlobalObjectChanges(ctx context.Context, arg db.ClassifyGlobalObjectChangesParams) (int64, error)
	ShowUnclassifiedObservedChanges(ctx context.Context, before time.Time) (int64, error)
	// Guest status changes and backup job logs (the History tab)
	ClassifyGuestStatusChanges(ctx context.Context, arg db.ClassifyGuestStatusChangesParams) (int64, error)
	AbandonUnreadBackupJobs(ctx context.Context, arg db.AbandonUnreadBackupJobsParams) (int64, error)
	ListUnreadBackupJobs(ctx context.Context, arg db.ListUnreadBackupJobsParams) ([]db.ListUnreadBackupJobsRow, error)
	RecordBackupJobLog(ctx context.Context, arg db.RecordBackupJobLogParams) error
	GetVMByClusterAndVmid(ctx context.Context, arg db.GetVMByClusterAndVmidParams) (db.Vm, error)
	// Node queries
	ListNodesByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.Node, error)
	// Storage queries (inventory diff)
	ListStoragePoolsByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.StoragePool, error)
	// Fast resource sync
	UpdateNodeStatusFast(ctx context.Context, arg db.UpdateNodeStatusFastParams) (int64, error)
	UpdateUnreportedVM(ctx context.Context, arg db.UpdateUnreportedVMParams) error
	SetVMIdentity(ctx context.Context, arg db.SetVMIdentityParams) (int64, error)
	DeleteVMsAbsentFromCluster(ctx context.Context, arg db.DeleteVMsAbsentFromClusterParams) (int64, error)
	// PBS queries
	ListActivePBSServers(ctx context.Context) ([]db.PbsServer, error)
	UpsertPBSSnapshot(ctx context.Context, arg db.UpsertPBSSnapshotParams) (db.PbsSnapshot, error)
	UpsertPBSSyncJob(ctx context.Context, arg db.UpsertPBSSyncJobParams) (db.PbsSyncJob, error)
	UpsertPBSVerifyJob(ctx context.Context, arg db.UpsertPBSVerifyJobParams) (db.PbsVerifyJob, error)
	DeleteStalePBSSnapshots(ctx context.Context, arg db.DeleteStalePBSSnapshotsParams) error
	DeleteStalePBSSyncJobs(ctx context.Context, arg db.DeleteStalePBSSyncJobsParams) error
	DeleteStalePBSVerifyJobs(ctx context.Context, arg db.DeleteStalePBSVerifyJobsParams) error
	MarkPBSJobBaseline(ctx context.Context, arg db.MarkPBSJobBaselineParams) error
	SetPBSServerInstanceID(ctx context.Context, arg db.SetPBSServerInstanceIDParams) error
	SetPBSServerServedFingerprint(ctx context.Context, arg db.SetPBSServerServedFingerprintParams) error
	// Guest snapshot inventory
	ListVMsByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.Vm, error)
	UpsertGuestSnapshot(ctx context.Context, arg db.UpsertGuestSnapshotParams) (db.GuestSnapshot, error)
	ListGuestSnapshotsByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.GuestSnapshot, error)
	DeleteGuestSnapshotsNotInSet(ctx context.Context, arg db.DeleteGuestSnapshotsNotInSetParams) (int64, error)
	DeleteGuestSnapshotsForVanishedGuests(ctx context.Context, arg db.DeleteGuestSnapshotsForVanishedGuestsParams) (int64, error)
	// Guest SMBIOS cache (the Veeam correlation key)
	ListClustersWithVeeamCluster(ctx context.Context) ([]db.Cluster, error)
	ListGuestSmbiosByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.GuestSmbios, error)
	UpsertGuestSmbios(ctx context.Context, arg db.UpsertGuestSmbiosParams) error
	DeleteGuestSmbiosForVanishedGuests(ctx context.Context, arg db.DeleteGuestSmbiosForVanishedGuestsParams) (int64, error)
	// Node hardware detail queries
	UpsertNodeDisks(ctx context.Context, arg db.UpsertNodeDisksParams) error
	DeleteStaleNodeDisks(ctx context.Context, arg db.DeleteStaleNodeDisksParams) error
	UpsertNodeNetworkInterfaces(ctx context.Context, arg db.UpsertNodeNetworkInterfacesParams) error
	DeleteStaleNodeNetworkInterfaces(ctx context.Context, arg db.DeleteStaleNodeNetworkInterfacesParams) error
	UpsertNodePCIDevices(ctx context.Context, arg db.UpsertNodePCIDevicesParams) error
	DeleteStaleNodePCIDevices(ctx context.Context, arg db.DeleteStaleNodePCIDevicesParams) error
	// Node pressure (copied from each node's RRD)
	GetNewestNodePressureTime(ctx context.Context, nodeID uuid.UUID) (time.Time, error)
	InsertNodePressure(ctx context.Context, arg db.InsertNodePressureParams) error
}

// ProxmoxClient defines the Proxmox API methods needed by the Syncer.
type ProxmoxClient interface {
	GetNodes(ctx context.Context) ([]proxmox.NodeListEntry, error)
	GetNodeStatus(ctx context.Context, node string) (*proxmox.NodeStatus, error)
	GetNodeRRDData(ctx context.Context, node, timeframe, cf string) ([]proxmox.NodeRRDEntry, error)
	GetNodeDNS(ctx context.Context, node string) (*proxmox.NodeDNS, error)
	GetNodeTime(ctx context.Context, node string) (*proxmox.NodeTime, error)
	GetNodeSubscription(ctx context.Context, node string) (*proxmox.NodeSubscription, error)
	GetNodeDisks(ctx context.Context, node string) ([]proxmox.NodeDisk, error)
	GetNodePCIDevices(ctx context.Context, node string) ([]proxmox.NodePCIDevice, error)
	GetNetworkInterfaces(ctx context.Context, node string) ([]proxmox.NetworkInterface, error)
	GetVMs(ctx context.Context, node string) ([]proxmox.VirtualMachine, error)
	GetContainers(ctx context.Context, node string) ([]proxmox.Container, error)
	GetVMConfig(ctx context.Context, node string, vmid int) (proxmox.VMConfig, error)
	GetCTConfig(ctx context.Context, node string, vmid int) (proxmox.VMConfig, error)
	GetGuestAgentOSInfo(ctx context.Context, node string, vmid int) (*proxmox.GuestOSInfo, error)
	GetStoragePools(ctx context.Context, node string) ([]proxmox.StoragePool, error)
	GetCephStatus(ctx context.Context, node string) (*proxmox.CephStatus, error)
	GetCephOSDs(ctx context.Context, node string) (*proxmox.CephOSDResponse, error)
	GetCephPools(ctx context.Context, node string) ([]proxmox.CephPool, error)
	GetClusterStatus(ctx context.Context) ([]proxmox.ClusterStatusEntry, error)
	GetClusterResources(ctx context.Context, resourceType string) ([]proxmox.ClusterResource, error)
	GetNodeTasks(ctx context.Context, node string, since int64, limit int) ([]proxmox.NodeTask, error)
	GetTaskStatus(ctx context.Context, node string, upid string) (*proxmox.TaskStatus, error)
	GetTaskLog(ctx context.Context, node string, upid string, start int) ([]proxmox.TaskLogEntry, error)
	GetRealmSyncAttributes(ctx context.Context, realm string) (string, error)
	GetVersion(ctx context.Context) (*proxmox.Version, error)
	GetHAManagerStatus(ctx context.Context) (map[string]json.RawMessage, error)
	ListVMSnapshots(ctx context.Context, node string, vmid int) ([]proxmox.Snapshot, error)
	ListCTSnapshots(ctx context.Context, node string, vmid int) ([]proxmox.Snapshot, error)
	// The backup archive inventory (internal/backuparchive.Client)
	ListStorageConfigs(ctx context.Context) ([]proxmox.StorageConfig, error)
	GetStorageContentByType(ctx context.Context, node, storage, content string) ([]proxmox.StorageContent, error)
	GetEffectivePermissions(ctx context.Context) (proxmox.AccessPermissions, error)
	ExtractBackupConfig(ctx context.Context, node, volume string) (string, error)
	// The token's own expiry (token_expiry_sync.go)
	GetOwnToken(ctx context.Context) (*proxmox.AccessToken, error)
}

// ClientFactory creates a ProxmoxClient from cluster credentials.
// Extracted for testability.
type ClientFactory func(apiURL, tokenID, tokenSecret, tlsFingerprint string) (ProxmoxClient, error)

// vmExtraFields holds per-VM data only available from the cluster resources endpoint.
type vmExtraFields struct {
	HAState string
	Pool    string
	CPU     float64 // pvestatd's figure, see proxmox.GuestCPU
}

// PBSProxmoxClient defines the PBS API methods needed by the Syncer.
type PBSProxmoxClient interface {
	GetDatastores(ctx context.Context) ([]proxmox.PBSDatastore, error)
	GetDatastoreStatus(ctx context.Context) ([]proxmox.PBSDatastoreStatus, error)
	ListNamespaces(ctx context.Context, store, parent string, maxDepth *int) ([]proxmox.PBSNamespace, error)
	GetSnapshots(ctx context.Context, store, ns string) ([]proxmox.PBSSnapshot, error)
	GetSyncJobs(ctx context.Context) ([]proxmox.PBSSyncJob, error)
	GetVerifyJobs(ctx context.Context) ([]proxmox.PBSVerifyJob, error)
	GetTaskStatus(ctx context.Context, upid string) (*proxmox.PBSTaskStatus, error)
	GetTasks(ctx context.Context, q proxmox.PBSTaskQuery) ([]proxmox.PBSTask, int, error)
	GetVersion(ctx context.Context) (*proxmox.PBSVersion, error)
	GetIdentity(ctx context.Context) (string, error)
}

// pbsSnapshotKey names a snapshot a listing showed but failed to write, for the
// prune to keep (DeleteStalePBSSnapshots).
type pbsSnapshotKey struct {
	Datastore  string `json:"datastore"`
	NS         string `json:"ns"`
	BackupType string `json:"backup_type"`
	BackupID   string `json:"backup_id"`
	BackupTime int64  `json:"backup_time"`
}

// pbsNamespaceKey names a namespace whose snapshots could not be listed, for
// the prune to spare (DeleteStalePBSSnapshots).
type pbsNamespaceKey struct {
	Datastore string `json:"datastore"`
	NS        string `json:"ns"`
}

// PBSClientFactory creates a PBSProxmoxClient from server credentials.
type PBSClientFactory func(apiURL, tokenID, tokenSecret, tlsFingerprint string) (PBSProxmoxClient, error)

// DefaultClientFactory creates a real proxmox.Client.
func DefaultClientFactory(apiURL, tokenID, tokenSecret, tlsFingerprint string) (ProxmoxClient, error) {
	return proxmox.NewClient(proxmox.ClientConfig{
		BaseURL:        apiURL,
		TokenID:        tokenID,
		TokenSecret:    tokenSecret,
		TLSFingerprint: tlsFingerprint,
		Timeout:        30 * time.Second,
	})
}

// DefaultPBSClientFactory creates a real proxmox.PBSClient.
func DefaultPBSClientFactory(apiURL, tokenID, tokenSecret, tlsFingerprint string) (PBSProxmoxClient, error) {
	return proxmox.NewPBSClient(proxmox.ClientConfig{
		BaseURL:        apiURL,
		TokenID:        tokenID,
		TokenSecret:    tokenSecret,
		TLSFingerprint: tlsFingerprint,
		Timeout:        30 * time.Second,
	})
}

// Syncer discovers and persists Proxmox inventory data.
type Syncer struct {
	queries              SyncQueries
	txRunner             func(ctx context.Context, fn func(SyncQueries) error) error // nil: no transaction (tests); see inTx
	encryptionKey        string
	clientFactory        ClientFactory
	pbsClientFactory     PBSClientFactory
	pbsServerTimeout     time.Duration        // one PBS server's turn in SyncAllPBS; 0 derives it (pbsServerSyncTimeout)
	pbsInterval          time.Duration        // how often the PBS pass runs (SetPBSInterval)
	cache                *proxmox.ClientCache // nil-safe; tests may leave unset
	healthMonitor        *HealthMonitor
	eventPub             eventPublisher
	alertNotifier        alertResolveNotifier // sends a resolved alert's "resolved"; nil sends none
	timings              *timings.Recorder    // how long each pass takes (SetTimings); nil records none
	logger               *slog.Logger
	outages              outages     // each cluster's current outage, told once (outage.go)
	pbsOutages           outages     // each PBS server's, for the server log only
	pbsJobTaskSince      sync.Map    // PBS server ID → int64: the newest task start its last read returned (ingestPBSJobTasks)
	fastSyncInFlight     sync.Map    // cluster ID → struct{}: whose SyncAllResources pass is running
	fullSyncInFlight     sync.Map    // cluster ID → struct{}: whose SyncAll pass is running
	pbsSyncInFlight      sync.Map    // PBS server ID → struct{}: whose SyncAllPBS pass is running
	snapshotSyncInFlight atomic.Bool // re-entrancy guard for SyncAllGuestSnapshots
	smbiosSyncInFlight   atomic.Bool // re-entrancy guard for SyncAllGuestSmbios
	osTypeSyncInFlight   atomic.Bool // re-entrancy guard for SyncAllGuestOSTypes
	nodePressureInFlight atomic.Bool // re-entrancy guard for SyncAllNodePressure
	tokenExpiryInFlight  atomic.Bool // re-entrancy guard for SyncAllTokenExpiries
	// re-entrancy guard for SyncAllBackupArchives, the trigger a finished
	// backup, prune or volume delete fires (noteFinishedTask; nil fires none),
	// and the process's archive inventory (nil runs no pass)
	backupArchiveSyncInFlight atomic.Bool
	backupArchiveTrigger      *InventoryTrigger
	storageTrigger            *InventoryTrigger  // an early storage-row resync when a Ceph pool destroy ends (nil fires none)
	storageResync             storageResyncQueue // the clusters that resync is for
	backupArchives            *backuparchive.Inventory
	disk                      diskCarry               // VMs' last reported disk counters
	resourceStatus            sync.Map                // cluster ID → map[int32]string: each guest's status at the last fast tick
	resourceUnknownSince      sync.Map                // cluster ID → map[int32]time.Time: since when each guest is listed "unknown"
	backupLogJobBudget        time.Duration           // one backup job's log read; zero is backupLogJobBudget, which tests shorten
	backupLogTimeouts         sync.Map                // backup job UPID → reads of its log that ran out their own time
	cephMu                    sync.Mutex              // guards cephSeen
	cephSeen                  map[uuid.UUID]*cephSeen // each cluster's last Ceph reading, for the change diff
	cephAbsent                sync.Map                // cluster ID → cephAbsence: a walk that found no member running Ceph
	cephClock                 func() time.Time        // nil is time.Now; tests set it
	nodeAbsent                sync.Map                // cluster ID → map[string]bool: the nodes the last membership reading lacked (pruneRemovedNodes)
	nodeTurns                 sync.Map                // node row ID → nodeTurns

	// objectObserveInterval is OBJECT_OBSERVE_INTERVAL, which bounds how far
	// back an observed change's explanation is looked for (observedLookback).
	objectObserveInterval time.Duration
	// observeBatches is, per cluster (uuid.Nil: the global kinds), how many
	// changes a classification statement decides when not observeClassifyBatch
	// (classifyBatch).
	observeBatches sync.Map
	// realmSyncLogs is, per "<cluster>/<UPID>", what a finished realm sync's
	// log says it did, and realmSyncRealms, per "<cluster>/<realm>", what a
	// synced realm maps, as last read (readRealmSyncs).
	realmSyncLogs   sync.Map
	realmSyncRealms sync.Map

	// linkBackfill is each cluster's backfillLinks (*linkBackfillState), and
	// linkBackfills the ones running, for a test to wait on.
	linkBackfill  sync.Map
	linkBackfills sync.WaitGroup
}

// NewSyncer creates a Syncer with the default Proxmox client factory.
func NewSyncer(queries SyncQueries, encryptionKey string, logger *slog.Logger) *Syncer {
	return &Syncer{
		queries:          queries,
		encryptionKey:    encryptionKey,
		clientFactory:    DefaultClientFactory,
		pbsClientFactory: DefaultPBSClientFactory,
		logger:           logger,
	}
}

// eventPublisher is the slice of events.Publisher the Syncer needs. An
// interface so tests can record published events; *events.Publisher
// satisfies it (and its methods are nil-receiver-safe).
type eventPublisher interface {
	ClusterEvent(ctx context.Context, clusterID, kind, resourceType, resourceID, action string)
	SystemEvent(ctx context.Context, kind, action string)
}

// alertResolveNotifier is the alert engine's NotifyResolved
// (*notifications.Engine satisfies it).
type alertResolveNotifier interface {
	NotifyResolved(ctx context.Context, alert db.AlertHistory)
}

// SetAlertResolveNotifier attaches the alert engine, which sends the
// "resolved" for the alerts a node removal resolves (pruneRemovedNodes).
func (s *Syncer) SetAlertResolveNotifier(n alertResolveNotifier) {
	s.alertNotifier = n
}

// SetTimings attaches what records how long each cluster's and PBS server's passes take, and
// the ones left out because the last had not ended.
func (s *Syncer) SetTimings(r *timings.Recorder) { s.timings = r }

// The passes, as the server log's timings name them.
const (
	fullSyncWork = "cluster sync"
	fastSyncWork = "fast cluster sync"
	pbsSyncWork  = "PBS sync"
)

// SetEventPublisher attaches an event publisher for status change notifications.
func (s *Syncer) SetEventPublisher(pub eventPublisher) {
	s.eventPub = pub
}

// SetProxmoxCache attaches the per-server cache so SyncCluster can reuse
// cached *Client instances across ticks. Nil-safe: when unset, the
// Syncer falls back to clientFactory + per-call construction.
func (s *Syncer) SetProxmoxCache(cache *proxmox.ClientCache) {
	s.cache = cache
}

// proxmoxClient returns a ProxmoxClient for the given cluster, preferring
// the shared cache when available so collector ticks reuse the same
// *http.Transport idle-conn pool. Falls through to the legacy
// clientFactory path when the cache is nil (test scaffolding).
func (s *Syncer) proxmoxClient(ctx context.Context, cluster db.Cluster) (ProxmoxClient, error) {
	if s.cache != nil {
		client, err := s.cache.Get(ctx, cluster.ID)
		if err == nil {
			return client, nil
		}
		s.logger.Warn("collector: proxmox cache get failed, building per-call",
			"cluster_id", cluster.ID, "error", err)
	}
	tokenSecret, err := crypto.Decrypt(cluster.TokenSecretEncrypted, s.encryptionKey)
	if err != nil {
		return nil, fmt.Errorf("token not decrypted: %w", err)
	}
	client, err := s.clientFactory(cluster.ApiUrl, cluster.TokenID, tokenSecret, cluster.TlsFingerprint)
	if err != nil {
		return nil, fmt.Errorf("create client: %w", err)
	}
	return client, nil
}

// failoverCluster attempts to reach the cluster through an alternate member
// after the primary api_url endpoint fails. It is a last resort, invoked only
// when the initial GetNodes call returns a connectivity error: the configured
// endpoint pins to one node, so when that node is down (commonly because it is
// being rebooted during a rolling upgrade) the collector would otherwise lose
// the entire cluster and mark every node offline.
//
// It walks the nodes recorded by the last successful sync, builds a throwaway
// client for each alternate endpoint — pinned to that node's own TLS
// fingerprint, since each cluster member presents a distinct certificate — and
// returns the first that responds together with its node list. Members without
// a recorded fingerprint are skipped rather than connecting unpinned (which
// would silently downgrade to system-CA verification). ok is false when the
// failure is not a connectivity error or no alternate endpoint answers, in
// which case the caller surfaces the original error.
func (s *Syncer) failoverCluster(ctx context.Context, cluster db.Cluster, primaryErr error) (ProxmoxClient, []proxmox.NodeListEntry, bool) {
	if s.clientFactory == nil || !errors.Is(primaryErr, proxmox.ErrConnectionFailed) {
		return nil, nil, false
	}

	nodes, err := s.queries.ListNodesByCluster(ctx, cluster.ID)
	if err != nil || len(nodes) == 0 {
		return nil, nil, false
	}

	tokenSecret, err := crypto.Decrypt(cluster.TokenSecretEncrypted, s.encryptionKey)
	if err != nil {
		return nil, nil, false
	}

	primaryHost := proxmox.APIURLHost(cluster.ApiUrl)
	for _, n := range nodes {
		// Skip nodes without a known address, the primary endpoint itself
		// (already tried — it is the source of primaryErr), and any node whose
		// certificate fingerprint we haven't recorded: connecting unpinned
		// would downgrade TLS to system-CA verification, so fail closed.
		if n.Address == "" || n.Address == primaryHost || n.SslFingerprint == "" {
			continue
		}
		failoverURL := proxmox.FailoverBaseURL(cluster.ApiUrl, n.Address)
		failClient, ferr := s.clientFactory(failoverURL, cluster.TokenID, tokenSecret, n.SslFingerprint)
		if ferr != nil {
			continue
		}
		entries, ferr := failClient.GetNodes(ctx)
		if ferr != nil {
			continue
		}
		s.logger.Warn("collector: primary endpoint unreachable, synced via failover member",
			"cluster_id", cluster.ID,
			"primary_url", cluster.ApiUrl,
			"failover_node", n.Name,
			"failover_url", failoverURL,
		)
		// Report even though the sync is about to succeed. Nothing else will:
		// reportSyncError only runs when the sync fails, which this branch
		// prevents, so before this the condition was recorded nowhere.
		//
		// It still matters now that the client cache also routes around a bad
		// primary. The cluster keeps working, which is the point — but it is
		// working on a crutch, leaning on members the operator did not
		// configure, and the audit trail is what says since when.
		s.reportEndpointFailover(ctx, cluster, n.Name,
			endpointFailureAction(primaryErr, "cluster_endpoint_failover"),
			primaryErr.Error())
		return failClient, entries, true
	}

	return nil, nil, false
}

// pbsProxmoxClient returns a PBSProxmoxClient for the given PBS server,
// preferring the cache. Mirrors proxmoxClient's logic.
func (s *Syncer) pbsProxmoxClient(ctx context.Context, server db.PbsServer) (PBSProxmoxClient, error) {
	if s.cache != nil {
		client, err := s.cache.GetPBS(ctx, server.ID)
		if err == nil {
			return client, nil
		}
		s.logger.Warn("collector: pbs cache get failed, building per-call",
			"pbs_id", server.ID, "error", err)
	}
	tokenSecret, err := crypto.Decrypt(server.TokenSecretEncrypted, s.encryptionKey)
	if err != nil {
		return nil, fmt.Errorf("token not decrypted: %w", err)
	}
	client, err := s.pbsClientFactory(server.ApiUrl, server.TokenID, tokenSecret, server.TlsFingerprint)
	if err != nil {
		return nil, fmt.Errorf("create pbs client: %w", err)
	}
	return client, nil
}

// SetObjectObserveInterval tells the syncer the observer's cadence, which the
// classification of its changes looks back by (observedLookback).
func (s *Syncer) SetObjectObserveInterval(d time.Duration) {
	s.objectObserveInterval = d
}

// SetHealthMonitor attaches a health monitor to the syncer.
func (s *Syncer) SetHealthMonitor(h *HealthMonitor) {
	s.healthMonitor = h
}

// SyncCluster discovers nodes, VMs, containers, and storage from a Proxmox cluster,
// upserts them into the database, and returns collected metric snapshots.
func (s *Syncer) SyncCluster(ctx context.Context, cluster db.Cluster) (*ClusterMetricResult, error) {
	client, err := s.proxmoxClient(ctx, cluster)
	if err != nil {
		// No reading: the next one that lacks a node is the first in a row.
		s.nodeAbsent.Delete(cluster.ID)
		return nil, fmt.Errorf("sync cluster %s: %w", cluster.ID, err)
	}
	substituted := s.reportEndpointSubstitution(ctx, cluster)

	nodes, err := client.GetNodes(ctx)
	if !substituted || err != nil { // another member's good answer says nothing of the endpoint
		s.noteCertificate(ctx, cluster, err)
	}
	if err != nil {
		// The configured api_url targets a single cluster member. If that node
		// is unreachable — e.g. it is mid-reboot during a rolling upgrade — fail
		// over to another member so we keep visibility into the whole cluster
		// instead of marking every node offline. Only connectivity failures are
		// retried; auth/permission errors surface unchanged.
		failClient, failNodes, ok := s.failoverCluster(ctx, cluster, err)
		if !ok {
			s.nodeAbsent.Delete(cluster.ID)
			return nil, fmt.Errorf("sync cluster %s: get nodes: %w", cluster.ID, err)
		}
		client, nodes = failClient, failNodes
	}

	// Capture the PVE version once per sync cycle. Used by frontend feature gates
	// (e.g. OCI image pull requires PVE 9.1+). Failure is non-fatal.
	if ver, verErr := client.GetVersion(ctx); verErr == nil && ver != nil && ver.Release != "" {
		if ver.Release != cluster.PveVersion {
			if updErr := s.queries.UpdateClusterPVEVersion(ctx, db.UpdateClusterPVEVersionParams{
				ID:         cluster.ID,
				PveVersion: ver.Release,
			}); updErr != nil {
				s.logger.Warn("failed to update cluster PVE version",
					"cluster_id", cluster.ID, "error", updErr)
			}
		}
	} else if verErr != nil {
		s.logger.Debug("failed to fetch PVE version",
			"cluster_id", cluster.ID, "error", verErr)
	}

	// Fetch cluster-level resource data for HA state, pool membership,
	// pvestatd's guest CPU and the guests' identities. These are only
	// available from /cluster/resources, not per-node endpoints.
	vmExtra := make(map[int32]vmExtraFields)
	identitiesChanged := false
	if resources, resErr := client.GetClusterResources(ctx, ""); resErr == nil {
		guests := make(map[int32]proxmox.ClusterResource)
		for _, r := range resources {
			if (r.Type == "qemu" || r.Type == "lxc") && r.VMID > 0 {
				vmExtra[safeconv.Int32(r.VMID)] = vmExtraFields{HAState: r.HAState, Pool: r.Pool, CPU: r.CPU}
				guests[safeconv.Int32(r.VMID)] = r
			}
		}
		// Now, not after the nodes: a lock their own lists give is newer than this one's.
		if rows, listErr := s.queries.ListVMStatusesByCluster(ctx, cluster.ID); listErr == nil {
			identitiesChanged = s.syncGuestIdentities(ctx, cluster.ID, guests, slices.Values(rows))
		} else {
			s.logger.Warn("failed to read the guests to write their identities", "cluster_id", cluster.ID, "error", listErr)
		}
	} else {
		s.logger.Warn("failed to get cluster resources for HA/pool/CPU data",
			"cluster_id", cluster.ID,
			"error", resErr,
		)
	}

	// Node-level HA state (online/maintenance/fence/...) read live from the
	// Proxmox HA manager each sync — never assumed from Nexara-initiated actions.
	// Only present when HA is configured; best-effort.
	nodeHAState := map[string]string{}
	if mgr, haErr := client.GetHAManagerStatus(ctx); haErr == nil {
		nodeHAState = parseNodeHAState(mgr)
	} else {
		s.logger.Debug("failed to get HA manager status for node maintenance state",
			"cluster_id", cluster.ID, "error", haErr)
	}

	// Snapshot current VM, node, and storage state so we can detect changes
	// after sync (status transitions, migrations, renames, node state flips,
	// storage (de)activation) and tell the frontend. A nil map means that
	// snapshot query failed — treated as "changed" after the sync, because a
	// spurious refetch is cheap while a swallowed transition leaves the UI
	// stale until the next unrelated event.
	type vmSnapshot struct {
		Status   string
		NodeID   uuid.UUID
		Name     string
		Template bool
		Pool     string
		HAState  string
		Tags     string
		RunState string
	}
	type nodeSnapshot struct {
		Status  string
		HAState string
	}
	var oldVMs map[int32]vmSnapshot
	var oldNodes map[uuid.UUID]nodeSnapshot
	var oldStorage map[uuid.UUID]bool
	if s.eventPub != nil {
		if rows, err := s.queries.ListVMStatusesByCluster(ctx, cluster.ID); err == nil {
			oldVMs = make(map[int32]vmSnapshot, len(rows))
			for _, r := range rows {
				oldVMs[r.Vmid] = vmSnapshot{
					Status:   r.Status,
					NodeID:   r.NodeID,
					Name:     r.Name,
					Template: r.Template,
					Pool:     r.Pool,
					HAState:  r.HaState,
					Tags:     r.Tags,
					RunState: r.RunState,
				}
			}
		}
		if rows, err := s.queries.ListNodesByCluster(ctx, cluster.ID); err == nil {
			oldNodes = make(map[uuid.UUID]nodeSnapshot, len(rows))
			for _, r := range rows {
				oldNodes[r.ID] = nodeSnapshot{Status: r.Status, HAState: r.HaState}
			}
		}
		if rows, err := s.queries.ListStoragePoolsByCluster(ctx, cluster.ID); err == nil {
			oldStorage = make(map[uuid.UUID]bool, len(rows))
			for _, r := range rows {
				oldStorage[r.ID] = r.Active
			}
		}
	}

	now := time.Now()
	result := &ClusterMetricResult{
		ClusterID:   cluster.ID,
		CollectedAt: now,
	}

	storageAdded := false
	askable := proxmox.AskableNodes(nodes)
	// Node IDs whose VM+container sync completed without error this cycle.
	// Only these nodes are eligible for stale-VM pruning — see the
	// DeleteStaleVMsForNodes call below.
	syncedNodeIDs := make([]uuid.UUID, 0, len(nodes))
	// The node rows as they stood before this pass writes any: what a node
	// removal is planned against (pruneRemovedNodes).
	knownNodes, knownErr := s.queries.ListNodesByCluster(ctx, cluster.ID)
	// One node after another, and its guests stored before the next is asked: of a guest that moves
	// meanwhile the newer list is then the one that stays, and a node's counters are read at the same
	// point of every pass. What takes long comes after, side by side.
	var asked []*nodeCollectionResult
	for _, node := range nodes {
		nr, err := s.syncNode(ctx, client, cluster.ID, node, vmExtra, nodeHAState)
		if err != nil {
			s.logger.Warn("failed to sync node",
				"cluster_id", cluster.ID,
				"node", node.Node,
				"error", err,
			)
			if s.healthMonitor != nil {
				dbNode, lookupErr := s.queries.GetNodeByClusterAndName(ctx, db.GetNodeByClusterAndNameParams{
					ClusterID: cluster.ID,
					Name:      node.Node,
				})
				if lookupErr == nil {
					s.healthMonitor.RecordFailure(ctx, cluster.ID, dbNode.ID, node.Node)
				}
			}
			continue
		}

		if s.healthMonitor != nil {
			s.healthMonitor.RecordSuccess(ctx, nr.Node)
		}
		if nr.reads != nil {
			asked = append(asked, nr)
		}

		result.NodeMetrics = append(result.NodeMetrics, nr.NodeMetric)
		result.VMMetrics = append(result.VMMetrics, nr.VMMetrics...)
		if nr.SyncOK {
			syncedNodeIDs = append(syncedNodeIDs, nr.Node)
		}
	}
	s.syncSlowReads(ctx, cluster.ID, asked)
	notAnswering := map[string]bool{}
	for _, nr := range asked {
		if nr.reads.stopped() {
			s.logger.Warn("a node is not answering; this pass asks it nothing more",
				"cluster_id", cluster.ID, "node", nr.Name)
			delete(askable, nr.Name)
			notAnswering[nr.Name] = true
		}
		if nr.StorageAdded {
			storageAdded = true
		}
	}

	// Update node addresses + quorum status from corosync cluster status, and
	// remove the rows of nodes the cluster no longer lists as members.
	clusterStatus, statusErr := client.GetClusterStatus(ctx)
	s.syncNodeAddresses(ctx, cluster.ID, clusterStatus, statusErr)
	nodesRemoved := s.pruneRemovedNodes(ctx, cluster, knownNodes, knownErr, nodes, clusterStatus, statusErr)

	// Collect storage-replication job status.
	s.syncReplication(ctx, client, cluster.ID, slices.DeleteFunc(proxmox.AskableNodeNames(nodes),
		func(n string) bool { return notAnswering[n] }))

	// Sync Ceph data once per cluster, asking the nodes not offline in order
	// until one runs Ceph.
	var askableInOrder []string
	for _, n := range nodes {
		if askable[n.Node] {
			askableInOrder = append(askableInOrder, n.Node)
		}
	}
	if cephResult := s.syncCeph(ctx, client, cluster.ID, askableInOrder); cephResult != nil {
		result.CephCluster = cephResult.CephCluster
		result.CephOSDs = cephResult.CephOSDs
		result.CephPools = cephResult.CephPools
	}

	// Check for inventory changes: VM status/placement/identity, node state,
	// and storage activation. Anything detected ORs into inventoryChanged,
	// which publishes a single inventory_change at the end of the pass.
	inventoryChanged := storageAdded || nodesRemoved || identitiesChanged
	if s.eventPub != nil {
		if oldVMs == nil {
			inventoryChanged = true
		} else if newRows, err := s.queries.ListVMStatusesByCluster(ctx, cluster.ID); err == nil {
			for _, r := range newRows {
				old, existed := oldVMs[r.Vmid]
				if !existed {
					// New VM appeared.
					inventoryChanged = true
					continue
				}
				if old.Status != r.Status || old.RunState != r.RunState {
					s.logger.Info("VM status changed during sync",
						"vmid", r.Vmid,
						"old_status", old.Status,
						"new_status", r.Status,
						"run_state", r.RunState,
						"cluster_id", cluster.ID,
					)
					s.eventPub.ClusterEvent(ctx, cluster.ID.String(),
						events.KindVMStateChange, "vm", r.ID.String(), "status_sync")
					inventoryChanged = true
				}
				if old.NodeID != r.NodeID {
					s.logger.Info("VM moved to different node during sync",
						"vmid", r.Vmid,
						"cluster_id", cluster.ID,
					)
					inventoryChanged = true
				}
				if old.Name != r.Name || old.Template != r.Template ||
					old.Pool != r.Pool || old.HAState != r.HaState || old.Tags != r.Tags {
					inventoryChanged = true
				}
			}
		} else {
			inventoryChanged = true
		}

		// Node status / HA-state transitions (offline, maintenance, …) and
		// node additions/removals — previously invisible to the frontend.
		if oldNodes == nil {
			inventoryChanged = true
		} else if newNodes, err := s.queries.ListNodesByCluster(ctx, cluster.ID); err == nil {
			if len(newNodes) != len(oldNodes) {
				inventoryChanged = true
			}
			for _, n := range newNodes {
				old, existed := oldNodes[n.ID]
				if !existed {
					inventoryChanged = true
					continue
				}
				if old.Status != n.Status || old.HAState != n.HaState {
					s.logger.Info("node state changed during sync",
						"node", n.Name,
						"old_status", old.Status,
						"new_status", n.Status,
						"old_ha_state", old.HAState,
						"new_ha_state", n.HaState,
						"cluster_id", cluster.ID,
					)
					inventoryChanged = true
				}
			}
		} else {
			inventoryChanged = true
		}

		// Storage pools flipping active/inactive (additions are covered by
		// storageAdded, removals by the prune row count below).
		if oldStorage == nil {
			inventoryChanged = true
		} else if newPools, err := s.queries.ListStoragePoolsByCluster(ctx, cluster.ID); err == nil {
			for _, p := range newPools {
				if active, existed := oldStorage[p.ID]; existed && active != p.Active {
					inventoryChanged = true
				}
			}
		} else {
			inventoryChanged = true
		}
	}

	// Prune VMs/CTs that no longer exist on Proxmox. Two guards keep this from
	// churning rows for guests that still exist: we restrict the delete to nodes
	// whose VM+container fetch succeeded this cycle (so a transient per-node API
	// failure won't wipe that node's inventory), and the query only deletes
	// guests unseen for longer than staleVMGrace (so a momentary non-observation
	// — e.g. a live migration's cutover instant — won't delete+reinsert the row
	// and mint a fresh vms.id). VMs on nodes that failed to sync are left intact
	// and reconciled on the next clean cycle.
	if len(syncedNodeIDs) > 0 {
		if removed, err := s.queries.DeleteStaleVMsForNodes(ctx, db.DeleteStaleVMsForNodesParams{
			ClusterID:    cluster.ID,
			GraceSeconds: int32(staleVMGrace.Seconds()),
			NodeIds:      syncedNodeIDs,
		}); err != nil {
			s.logger.Warn("failed to prune stale VMs",
				"cluster_id", cluster.ID,
				"error", err,
			)
		} else if removed > 0 {
			inventoryChanged = true
		}
	}

	// Prune storage pools that no longer exist on Proxmox (e.g. an NFS
	// share removed at the datacenter level). Flag inventory change when
	// rows are actually deleted so the frontend refreshes the UI.
	if removed, err := s.queries.DeleteStaleStoragePools(ctx, db.DeleteStaleStoragePoolsParams{
		ClusterID:    cluster.ID,
		GraceSeconds: int32(staleInventoryGrace.Seconds()),
	}); err != nil {
		s.logger.Warn("failed to prune stale storage pools",
			"cluster_id", cluster.ID,
			"error", err,
		)
	} else if removed > 0 {
		inventoryChanged = true
	}

	// Ingest completed Proxmox tasks into the audit log (deduplicating
	// against tasks that Nexara itself initiated).
	listedNodes, offlineNodes := s.syncTasksSkipping(ctx, client, cluster, notAnswering)

	// Reconcile Nexara-dispatched tasks still marked "running": poll each UPID
	// and flip to completed/failed. Kept separate from syncTasks because
	// GetNodeTasks(since=…) filters by start-time and would never re-list a long
	// task after it finishes (watermark blind spot).
	s.reconcileRunningTasks(ctx, client, cluster, askable)

	// After both task passes: a restore they found finished has put its machine in review.
	s.fillBlankPortalMachineNames(ctx, cluster.ID)

	// Read the logs of the backup jobs that have finished, for which guests
	// each backed up. Before classifying on purpose: a change a job may have
	// made waits for the job's log (see ClassifyGuestStatusChanges).
	s.readBackupJobLogs(ctx, client, cluster, listedNodes)

	// Decide which settled guest status changes a task explains. After the
	// passes above on purpose: the task that explains a change made in the
	// Proxmox GUI reaches task_history in this pass's ingest — so the changes
	// on nodes that ingest listed (see syncTasks), and those that have waited
	// too long for theirs. Every pass, even one that listed no node.
	s.classifyStatusChanges(ctx, cluster, listedNodes, offlineNodes)
	s.classifyObjectChanges(ctx, cluster, listedNodes)
	taskLogs, realmFields := s.readRealmSyncs(ctx, client, cluster, askable)
	s.classifyObservedChanges(ctx, cluster, everyOnlineNodeListed(nodes, listedNodes), taskLogs, realmFields)

	// Only notify the frontend when inventory data actually changed
	// (VM status transitions, VMs added/removed). This avoids triggering
	// constant refetches on every 10-second sync cycle.
	if s.eventPub != nil && inventoryChanged {
		s.eventPub.ClusterEvent(ctx, cluster.ID.String(),
			events.KindInventoryChange, "cluster", cluster.ID.String(), "sync_complete")
	}

	return result, nil
}

// parseNodeHAState extracts per-node HA state (e.g. "online", "maintenance",
// "fence") from the HA manager-status response. Returns an empty map when HA
// isn't configured or the response shape is unexpected.
func parseNodeHAState(raw map[string]json.RawMessage) map[string]string {
	out := make(map[string]string)
	ms, ok := raw["manager_status"]
	if !ok {
		return out
	}
	var parsed struct {
		NodeStatus map[string]string `json:"node_status"`
	}
	if err := json.Unmarshal(ms, &parsed); err != nil {
		return out
	}
	for n, st := range parsed.NodeStatus {
		out[n] = st
	}
	return out
}

// errNodeNotAnswering is a read of a node the pass did not send: the node
// stopped answering earlier in it (nodeClient).
var errNodeNotAnswering = errors.New("the node is not answering this pass")

// readUnanswered reports whether the endpoint could not get a read of a node
// answered: pveproxy's 595 while connecting or 596 during the request
// (AnyEvent::HTTP's own codes), or a read sent and never answered in time. Not
// once the pass itself is ending.
func readUnanswered(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	var apiErr *proxmox.APIError
	return (errors.As(err, &apiErr) && (apiErr.StatusCode == 595 || apiErr.StatusCode == 596)) ||
		errors.Is(err, proxmox.ErrNoAnswerInTime)
}

// nodeClient is the client syncNode reads one node through. A hung node (its
// pvedaemon or pveproxy stopped) is still listed online, and each read of it
// waits about 30 s, until the pass runs out of time for every node. So once
// its first read goes unanswered, or a second does after it answered another,
// its further reads fail at once with errNodeNotAnswering. One slow read of a
// node that answers otherwise (a disk list waiting on smartctl) is still
// waited for, as before.
type nodeClient struct {
	ProxmoxClient
	answered   bool
	unanswered int
}

// stopped reports whether the pass reads the node no further.
func (c *nodeClient) stopped() bool {
	return c.unanswered >= 2 || (c.unanswered == 1 && !c.answered)
}

// nodeRead is read, unless c has stopped reading its node; any answer, an
// error's too, shows the node answers.
func nodeRead[T any](ctx context.Context, c *nodeClient, read func() (T, error)) (T, error) {
	if c.stopped() {
		var zero T
		return zero, errNodeNotAnswering
	}
	v, err := read()
	if readUnanswered(ctx, err) {
		c.unanswered++
	} else {
		c.answered = true
	}
	return v, err
}

func (c *nodeClient) GetNodeStatus(ctx context.Context, node string) (*proxmox.NodeStatus, error) {
	return nodeRead(ctx, c, func() (*proxmox.NodeStatus, error) { return c.ProxmoxClient.GetNodeStatus(ctx, node) })
}

func (c *nodeClient) GetNodeDNS(ctx context.Context, node string) (*proxmox.NodeDNS, error) {
	return nodeRead(ctx, c, func() (*proxmox.NodeDNS, error) { return c.ProxmoxClient.GetNodeDNS(ctx, node) })
}

func (c *nodeClient) GetNodeTime(ctx context.Context, node string) (*proxmox.NodeTime, error) {
	return nodeRead(ctx, c, func() (*proxmox.NodeTime, error) { return c.ProxmoxClient.GetNodeTime(ctx, node) })
}

func (c *nodeClient) GetNodeSubscription(ctx context.Context, node string) (*proxmox.NodeSubscription, error) {
	return nodeRead(ctx, c, func() (*proxmox.NodeSubscription, error) { return c.ProxmoxClient.GetNodeSubscription(ctx, node) })
}

func (c *nodeClient) GetVMs(ctx context.Context, node string) ([]proxmox.VirtualMachine, error) {
	return nodeRead(ctx, c, func() ([]proxmox.VirtualMachine, error) { return c.ProxmoxClient.GetVMs(ctx, node) })
}

func (c *nodeClient) GetContainers(ctx context.Context, node string) ([]proxmox.Container, error) {
	return nodeRead(ctx, c, func() ([]proxmox.Container, error) { return c.ProxmoxClient.GetContainers(ctx, node) })
}

func (c *nodeClient) GetStoragePools(ctx context.Context, node string) ([]proxmox.StoragePool, error) {
	return nodeRead(ctx, c, func() ([]proxmox.StoragePool, error) { return c.ProxmoxClient.GetStoragePools(ctx, node) })
}

func (c *nodeClient) GetNodeDisks(ctx context.Context, node string) ([]proxmox.NodeDisk, error) {
	return nodeRead(ctx, c, func() ([]proxmox.NodeDisk, error) { return c.ProxmoxClient.GetNodeDisks(ctx, node) })
}

func (c *nodeClient) GetNetworkInterfaces(ctx context.Context, node string) ([]proxmox.NetworkInterface, error) {
	return nodeRead(ctx, c, func() ([]proxmox.NetworkInterface, error) { return c.ProxmoxClient.GetNetworkInterfaces(ctx, node) })
}

func (c *nodeClient) GetNodePCIDevices(ctx context.Context, node string) ([]proxmox.NodePCIDevice, error) {
	return nodeRead(ctx, c, func() ([]proxmox.NodePCIDevice, error) { return c.ProxmoxClient.GetNodePCIDevices(ctx, node) })
}

// syncNode syncs a single node and its guests and returns collected metric
// snapshots. Its storage and details are syncSlowReads'.
func (s *Syncer) syncNode(ctx context.Context, client ProxmoxClient, clusterID uuid.UUID, node proxmox.NodeListEntry, vmExtra map[int32]vmExtraFields, nodeHAState map[string]string) (*nodeCollectionResult, error) {
	if node.Status == "offline" {
		return s.syncListedNode(ctx, clusterID, node, nodeHAState)
	}
	reads := &nodeClient{ProxmoxClient: client}
	client = reads

	// Fetch detailed node status for PVE version, CPU info, and metrics.
	var pveVersion string
	var cpuCount int32
	var memTotal int64
	var diskTotal int64
	var rootfsUsed int64
	var cpuUsage float64
	var memUsed int64
	var cpuModel string
	var cpuCores int32
	var cpuSockets int32
	var cpuThreads int32
	var cpuMhz string
	var kernelVersion string
	var swapTotal, swapUsed, swapFree int64
	var loadAvg string
	var ioWait pgtype.Float8 // NULL: not reported.

	status, err := client.GetNodeStatus(ctx, node.Node)
	if err != nil {
		s.logger.Warn("failed to get node status, using list data",
			"node", node.Node,
			"error", err,
		)
		cpuCount = safeconv.Int32(node.MaxCPU)
		memTotal = node.MaxMem
		diskTotal = node.MaxDisk
		cpuUsage = node.CPU
		memUsed = node.Mem
	} else {
		pveVersion = status.PVEVersion
		cpuCount = safeconv.Int32(status.CPUInfo.CPUs)
		memTotal = status.Memory.Total
		diskTotal = status.RootFS.Total
		rootfsUsed = status.RootFS.Used
		cpuUsage = status.CPU
		memUsed = status.Memory.Used
		cpuModel = status.CPUInfo.Model
		cpuCores = safeconv.Int32(status.CPUInfo.Cores)
		cpuSockets = safeconv.Int32(status.CPUInfo.Sockets)
		cpuThreads = safeconv.Int32(status.CPUInfo.ThreadsPerCore())
		cpuMhz = status.CPUInfo.MHz.String()
		// arm64 reports the number 0 for "not read"; keep it empty so the UI shows "—".
		if v, err := strconv.ParseFloat(strings.TrimSpace(cpuMhz), 64); err == nil && v == 0 {
			cpuMhz = ""
		}
		kernelVersion = status.Kversion
		swapTotal = status.Swap.Total
		swapUsed = status.Swap.Used
		swapFree = status.Swap.Free
		// A fresh worker's first answer (see the CPU fallback below) has wait 0
		// too, which is not a reading: stored as not reported, not as 0%.
		ioWait = pgtype.Float8{Float64: status.Wait, Valid: status.CPU != 0 || node.CPU <= 0}
		if len(status.LoadAvg) > 0 {
			loadAvg = strings.Join(status.LoadAvg, ", ")
		}
	}
	// A fresh pveproxy worker answers its first status call with CPU 0, having
	// no earlier /proc/stat reading to measure from (PVE::ProcFSTools::
	// read_proc_stat), and workers are recycled often. The node list carries
	// pvestatd's figure, which can lag but has no such zero.
	if cpuUsage == 0 && node.CPU > 0 {
		cpuUsage = node.CPU
	}

	dbNode, err := s.queries.UpsertNode(ctx, db.UpsertNodeParams{
		ClusterID:      clusterID,
		Name:           node.Node,
		Status:         node.Status,
		CpuCount:       cpuCount,
		MemTotal:       memTotal,
		DiskTotal:      diskTotal,
		PveVersion:     pveVersion,
		SslFingerprint: node.SSLFingerprint,
		Uptime:         node.Uptime,
		CpuModel:       cpuModel,
		CpuCores:       cpuCores,
		CpuSockets:     cpuSockets,
		CpuThreads:     cpuThreads,
		CpuMhz:         cpuMhz,
		KernelVersion:  kernelVersion,
		SwapTotal:      swapTotal,
		SwapUsed:       swapUsed,
		SwapFree:       swapFree,
		LoadAvg:        loadAvg,
		IoWait:         ioWait,
		HaState:        nodeHAState[node.Node],
		RootfsUsed:     rootfsUsed,
	})
	if err != nil {
		return nil, fmt.Errorf("upsert node %s: %w", node.Node, err)
	}

	// Sync VMs and collect metric snapshots.
	vmSnapshots, vmErr := s.syncVMs(ctx, client, clusterID, dbNode.ID, node.Node, vmExtra)
	if vmErr != nil {
		s.logger.Warn("failed to sync VMs",
			"node", node.Node,
			"error", vmErr,
		)
	}

	// Sync containers and collect metric snapshots.
	ctSnapshots, ctErr := s.syncContainers(ctx, client, clusterID, dbNode.ID, node.Node, vmExtra)
	if ctErr != nil {
		s.logger.Warn("failed to sync containers",
			"node", node.Node,
			"error", ctErr,
		)
	}

	// Sum VM/CT disk and network I/O into the node metric snapshot. The disk
	// sums are unreported when a guest's disk counters are, or when a guest
	// list failed and the sums miss its guests.
	var nodeDiskRead, nodeDiskWrite, nodeNetIn, nodeNetOut int64
	diskUnreported := vmErr != nil || ctErr != nil
	allVMSnapshots := make([]vmMetricSnapshot, 0, len(vmSnapshots)+len(ctSnapshots))
	allVMSnapshots = append(allVMSnapshots, vmSnapshots...)
	allVMSnapshots = append(allVMSnapshots, ctSnapshots...)
	for _, vm := range allVMSnapshots {
		nodeDiskRead += vm.DiskRead
		nodeDiskWrite += vm.DiskWrite
		nodeNetIn += vm.NetIn
		nodeNetOut += vm.NetOut
		diskUnreported = diskUnreported || vm.DiskUnreported
	}

	return &nodeCollectionResult{
		Node: dbNode.ID,
		Name: node.Node,
		NodeMetric: nodeMetricSnapshot{
			NodeID:         dbNode.ID,
			CPUUsage:       cpuUsage,
			MemUsed:        memUsed,
			MemTotal:       memTotal,
			DiskRead:       nodeDiskRead,
			DiskWrite:      nodeDiskWrite,
			NetIn:          nodeNetIn,
			NetOut:         nodeNetOut,
			DiskUnreported: diskUnreported,
		},
		VMMetrics: allVMSnapshots,
		SyncOK:    vmErr == nil && ctErr == nil,
		reads:     reads,
	}, nil
}

// syncSlowReads syncs each node's storage list and details, those that are due, nodesAtOnce nodes
// side by side: a list that waits on a dead storage takes seconds, and must not hold up every node's.
func (s *Syncer) syncSlowReads(ctx context.Context, clusterID uuid.UUID, nodes []*nodeCollectionResult) {
	var g errgroup.Group
	g.SetLimit(nodesAtOnce)
	for _, n := range nodes {
		g.Go(func() error {
			// SyncAll's recover does not reach a goroutine of its own.
			defer func() {
				if r := recover(); r != nil {
					s.logger.Error("sync of a node's storage and details panicked",
						"cluster_id", clusterID, "node", n.Name, "panic", r)
				}
			}()
			s.syncNodeSlowReads(ctx, clusterID, n)
			return nil
		})
	}
	_ = g.Wait()
}

// nodeTurns is when a pass next makes each of a node's slow reads. Zero, as for a node not read yet,
// is due.
type nodeTurns struct{ storage, details time.Time }

// syncNodeSlowReads makes a node's slow reads that are due.
func (s *Syncer) syncNodeSlowReads(ctx context.Context, clusterID uuid.UUID, n *nodeCollectionResult) {
	last, _ := s.nodeTurns.Load(n.Node)
	turns, _ := last.(nodeTurns)
	defer func() { s.nodeTurns.Store(n.Node, turns) }() // deferred, so that a panic loses no turn
	// Nothing is asked of a node that stopped answering, or by a pass out of time, and it stays due.
	due := func(at time.Time) bool { return !time.Now().Before(at) && !n.reads.stopped() && ctx.Err() == nil }

	if due(turns.storage) {
		start := time.Now()
		added, err := s.syncStorage(ctx, n.reads, clusterID, n.Node, n.Name)
		wait := min(storageReadShare*time.Since(start), nodeDetailsEvery)
		if err != nil {
			s.logger.Warn("failed to sync storage", "node", n.Name, "error", err)
			wait = min(wait, storageRetryWithin)
		}
		n.StorageAdded, turns.storage = added, start.Add(wait)
	}
	if due(turns.details) {
		// Taken before the reads: a node that hangs in them must not stretch every pass.
		turns.details = time.Now().Add(nodeDetailsEvery)
		s.syncNodeDetails(ctx, n.reads, clusterID, n.Node, n.Name)
	}
}

// syncNodeDetails syncs a node's settings (DNS, time zone and subscription), disks, network
// interfaces and PCI devices. What a failed read would have refreshed stays as it is stored.
func (s *Syncer) syncNodeDetails(ctx context.Context, client ProxmoxClient, clusterID, nodeID uuid.UUID, node string) {
	settings := db.UpdateNodeSettingsParams{ClusterID: clusterID, Name: node}
	if dns, err := client.GetNodeDNS(ctx, node); err != nil {
		s.logger.Warn("failed to get node DNS", "node", node, "error", err)
	} else {
		settings.DnsServers = pgtype.Text{String: dns.Servers(), Valid: true}
		settings.DnsSearch = pgtype.Text{String: dns.Search, Valid: true}
	}
	if t, err := client.GetNodeTime(ctx, node); err != nil {
		s.logger.Warn("failed to get node time", "node", node, "error", err)
	} else {
		settings.Timezone = pgtype.Text{String: t.Timezone, Valid: true}
	}
	if sub, err := client.GetNodeSubscription(ctx, node); err != nil {
		s.logger.Warn("failed to get node subscription", "node", node, "error", err)
	} else {
		settings.SubscriptionStatus = pgtype.Text{String: sub.Status, Valid: true}
		settings.SubscriptionLevel = pgtype.Text{String: sub.Level, Valid: true}
	}
	if err := s.queries.UpdateNodeSettings(ctx, settings); err != nil {
		s.logger.Warn("failed to store node settings", "node", node, "error", err)
	}

	// Sync physical disks.
	if disks, err := client.GetNodeDisks(ctx, node); err != nil {
		s.logger.Warn("failed to sync node disks", "node", node, "error", err)
	} else {
		rows := make([]nodeDiskRow, 0, len(disks))
		for _, d := range disks {
			rows = append(rows, nodeDiskRow{
				DevPath:  d.DevPath,
				Model:    d.Model,
				Serial:   d.Serial,
				Size:     d.Size,
				DiskType: d.Type,
				Health:   d.Health,
				Wearout:  d.Wearout.String(),
				Rpm:      safeconv.Int32(int(d.RPM)),
				Vendor:   d.Vendor,
				Wwn:      d.WWN,
			})
		}
		refreshed := upsertInventoryBatch(s.logger, node, "node disks", rows, func(payload json.RawMessage) error {
			return s.queries.UpsertNodeDisks(ctx, db.UpsertNodeDisksParams{
				NodeID:           nodeID,
				ClusterID:        clusterID,
				Disks:            payload,
				HeartbeatSeconds: safeconv.Int32(int(inventoryHeartbeat.Seconds())),
			})
		})
		if refreshed {
			_ = s.queries.DeleteStaleNodeDisks(ctx, db.DeleteStaleNodeDisksParams{NodeID: nodeID, GraceSeconds: int32(staleInventoryGrace.Seconds())})
		}
	}

	// Sync network interfaces.
	if ifaces, err := client.GetNetworkInterfaces(ctx, node); err != nil {
		s.logger.Warn("failed to sync network interfaces", "node", node, "error", err)
	} else {
		rows := make([]nodeNetworkInterfaceRow, 0, len(ifaces))
		for _, iface := range ifaces {
			rows = append(rows, nodeNetworkInterfaceRow{
				Iface:       iface.Iface,
				IfaceType:   iface.Type,
				Active:      iface.Active == 1,
				Autostart:   iface.Autostart == 1,
				Method:      iface.Method,
				Method6:     iface.Method6,
				Address:     iface.Address,
				Netmask:     iface.Netmask,
				Gateway:     iface.Gateway,
				Cidr:        iface.CIDR,
				BridgePorts: iface.BridgePorts,
				Comments:    iface.Comments,
				// Proxmox omits mtu for interfaces that inherit the default, so 0 means "not configured".
				Mtu: safeconv.Int32(int(iface.MTU)),
			})
		}
		refreshed := upsertInventoryBatch(s.logger, node, "network interfaces", rows, func(payload json.RawMessage) error {
			return s.queries.UpsertNodeNetworkInterfaces(ctx, db.UpsertNodeNetworkInterfacesParams{
				NodeID:           nodeID,
				ClusterID:        clusterID,
				Interfaces:       payload,
				HeartbeatSeconds: safeconv.Int32(int(inventoryHeartbeat.Seconds())),
			})
		})
		if refreshed {
			_ = s.queries.DeleteStaleNodeNetworkInterfaces(ctx, db.DeleteStaleNodeNetworkInterfacesParams{NodeID: nodeID, GraceSeconds: int32(staleInventoryGrace.Seconds())})
		}
	}

	// Sync PCI devices.
	if devs, err := client.GetNodePCIDevices(ctx, node); err != nil {
		s.logger.Warn("failed to sync PCI devices", "node", node, "error", err)
	} else {
		rows := make([]nodePCIDeviceRow, 0, len(devs))
		for _, d := range devs {
			rows = append(rows, nodePCIDeviceRow{
				PciID:           d.ID,
				Class:           d.Class,
				DeviceName:      d.DeviceName,
				VendorName:      d.VendorName,
				Device:          d.Device,
				Vendor:          d.Vendor,
				IommuGroup:      safeconv.Int32(d.IOMMUGroup),
				SubsystemDevice: d.SubsystemDevice,
				SubsystemVendor: d.SubsystemVendor,
			})
		}
		refreshed := upsertInventoryBatch(s.logger, node, "PCI devices", rows, func(payload json.RawMessage) error {
			return s.queries.UpsertNodePCIDevices(ctx, db.UpsertNodePCIDevicesParams{
				NodeID:           nodeID,
				ClusterID:        clusterID,
				Devices:          payload,
				HeartbeatSeconds: safeconv.Int32(int(inventoryHeartbeat.Seconds())),
			})
		})
		if refreshed {
			_ = s.queries.DeleteStaleNodePCIDevices(ctx, db.DeleteStaleNodePCIDevicesParams{NodeID: nodeID, GraceSeconds: int32(staleInventoryGrace.Seconds())})
		}
	}
}

// syncListedNode writes a node the listing reports offline from the listing
// alone, as syncNode did when every call to the node failed, and asks it
// nothing (proxmox.AskableNodes). Its guests and details are left as they
// are: only a read of the node changes them.
func (s *Syncer) syncListedNode(ctx context.Context, clusterID uuid.UUID, node proxmox.NodeListEntry, nodeHAState map[string]string) (*nodeCollectionResult, error) {
	dbNode, err := s.queries.UpsertNode(ctx, db.UpsertNodeParams{
		ClusterID:      clusterID,
		Name:           node.Node,
		Status:         node.Status,
		CpuCount:       safeconv.Int32(node.MaxCPU),
		MemTotal:       node.MaxMem,
		DiskTotal:      node.MaxDisk,
		SslFingerprint: node.SSLFingerprint,
		Uptime:         node.Uptime,
		HaState:        nodeHAState[node.Node],
	})
	if err != nil {
		return nil, fmt.Errorf("upsert node %s: %w", node.Node, err)
	}
	return &nodeCollectionResult{
		Node: dbNode.ID,
		Name: node.Node,
		NodeMetric: nodeMetricSnapshot{
			NodeID:         dbNode.ID,
			CPUUsage:       node.CPU,
			MemUsed:        node.Mem,
			MemTotal:       node.MaxMem,
			DiskUnreported: true, // no guest was read
		},
	}, nil
}

func (s *Syncer) syncVMs(ctx context.Context, client ProxmoxClient, clusterID, nodeID uuid.UUID, nodeName string, vmExtra map[int32]vmExtraFields) ([]vmMetricSnapshot, error) {
	vms, err := client.GetVMs(ctx, nodeName)
	if err != nil {
		return nil, fmt.Errorf("get VMs on %s: %w", nodeName, err)
	}

	snapshots := make([]vmMetricSnapshot, 0, len(vms))
	for _, vm := range vms {
		extra := vmExtra[safeconv.Int32(vm.VMID)]
		dbVM, err := s.queries.UpsertVM(ctx, db.UpsertVMParams{
			ClusterID: clusterID,
			NodeID:    nodeID,
			Vmid:      safeconv.Int32(vm.VMID),
			Name:      vm.Name,
			Type:      "qemu",
			Status:    vm.EffectiveStatus(),
			CpuCount:  safeconv.Int32(vm.CPUs),
			MemTotal:  vm.MaxMem,
			DiskTotal: vm.MaxDisk,
			Uptime:    vm.Uptime,
			Template:  vm.Template == 1,
			Tags:      vm.Tags,
			HaState:   extra.HAState,
			Pool:      extra.Pool,
			LockState: vm.Lock,
			RunState:  vm.RunState(),
		})
		if err != nil {
			return nil, fmt.Errorf("upsert VM %d on %s: %w", vm.VMID, nodeName, err)
		}

		diskRead, diskWrite, carried := s.disk.counters(clusterID, vm)
		snapshots = append(snapshots, vmMetricSnapshot{
			VMID:           dbVM.ID,
			CPUUsage:       proxmox.GuestCPU(vm.Status == "running", vm.CPU, extra.CPU),
			MemUsed:        vm.Mem,
			MemTotal:       vm.MaxMem,
			DiskRead:       diskRead,
			DiskWrite:      diskWrite,
			NetIn:          vm.NetIn,
			NetOut:         vm.NetOut,
			MemGuest:       memGuest(vm.Status == "running", vm.GuestReportsMemory()),
			DiskUnreported: carried,
			Pressure:       pressureOf(vm.GuestPressure),
		})
	}

	return snapshots, nil
}

func (s *Syncer) syncContainers(ctx context.Context, client ProxmoxClient, clusterID, nodeID uuid.UUID, nodeName string, vmExtra map[int32]vmExtraFields) ([]vmMetricSnapshot, error) {
	cts, err := client.GetContainers(ctx, nodeName)
	if err != nil {
		return nil, fmt.Errorf("get containers on %s: %w", nodeName, err)
	}

	snapshots := make([]vmMetricSnapshot, 0, len(cts))
	for _, ct := range cts {
		extra := vmExtra[safeconv.Int32(ct.VMID)]
		dbVM, err := s.queries.UpsertVM(ctx, db.UpsertVMParams{
			ClusterID: clusterID,
			NodeID:    nodeID,
			Vmid:      safeconv.Int32(ct.VMID),
			Name:      ct.Name,
			Type:      "lxc",
			Status:    ct.Status,
			CpuCount:  safeconv.Int32(int(ct.CPUs)),
			MemTotal:  ct.MaxMem,
			DiskTotal: ct.MaxDisk,
			Uptime:    ct.Uptime,
			Template:  ct.Template == 1,
			Tags:      ct.Tags,
			HaState:   extra.HAState,
			Pool:      extra.Pool,
			LockState: ct.Lock,
		})
		if err != nil {
			return nil, fmt.Errorf("upsert container %d on %s: %w", ct.VMID, nodeName, err)
		}

		snapshots = append(snapshots, vmMetricSnapshot{
			VMID:      dbVM.ID,
			CPUUsage:  proxmox.GuestCPU(ct.Status == "running", ct.CPU, extra.CPU),
			MemUsed:   ct.Mem,
			MemTotal:  ct.MaxMem,
			DiskRead:  ct.DiskRead,
			DiskWrite: ct.DiskWrite,
			NetIn:     ct.NetIn,
			NetOut:    ct.NetOut,
			// A container's mem is its own cgroup's usage, page cache excluded.
			MemGuest: memGuest(ct.Status == "running", true),
			Pressure: pressureOf(ct.GuestPressure),
		})
	}

	return snapshots, nil
}

// syncStorage upserts the node's storage pools. Returns true if any pool
// was newly inserted (i.e. created on Proxmox since the last sync).
func (s *Syncer) syncStorage(ctx context.Context, client ProxmoxClient, clusterID, nodeID uuid.UUID, nodeName string) (bool, error) {
	pools, err := client.GetStoragePools(ctx, nodeName)
	if err != nil {
		return false, fmt.Errorf("get storage pools on %s: %w", nodeName, err)
	}

	var inserted []db.UpsertStoragePoolRow
	for _, pool := range pools {
		row, err := s.queries.UpsertStoragePool(ctx, db.UpsertStoragePoolParams{
			ClusterID: clusterID,
			NodeID:    nodeID,
			Storage:   pool.Storage,
			Type:      pool.Type,
			Content:   pool.Content,
			Active:    pool.Active == 1,
			Enabled:   pool.Enabled == 1,
			Shared:    pool.Shared == 1,
			Total:     pool.Total,
			Used:      pool.Used,
			Avail:     pool.Avail,
		})
		if err != nil {
			return len(inserted) > 0, fmt.Errorf("upsert storage pool %s on %s: %w", pool.Storage, nodeName, err)
		}
		if row.Inserted {
			inserted = append(inserted, row)
		}
	}

	s.dropDeletedStorageRows(ctx, client, nodeName, inserted)
	// Still "added" when a row was dropped again: a browser may have fetched it in
	// between, and the inventory change makes it refetch.
	return len(inserted) > 0, nil
}

// dropDeletedStorageRows re-reads the node's storage list when this pass inserted
// rows, and deletes any whose storage is gone. A storage deleted after the list
// above was read has had its rows removed by the delete handler, and this pass's
// upsert would bring the row back for the stale-prune grace window. If the re-read
// fails, the rows are kept: the prune removes a real leftover later.
func (s *Syncer) dropDeletedStorageRows(ctx context.Context, client ProxmoxClient, nodeName string, inserted []db.UpsertStoragePoolRow) {
	if len(inserted) == 0 {
		return
	}
	current, err := client.GetStoragePools(ctx, nodeName)
	if err != nil {
		s.logger.Debug("storage re-read after an insert failed; keeping the rows", "node", nodeName, "error", err)
		return
	}
	present := make(map[string]bool, len(current))
	for _, p := range current {
		present[p.Storage] = true
	}
	for _, row := range inserted {
		if present[row.Storage] {
			continue
		}
		if err := s.queries.DeleteStoragePool(ctx, row.ID); err != nil {
			s.logger.Warn("failed to drop a storage row whose storage is gone", "node", nodeName, "storage", row.Storage, "error", err)
		}
	}
}

// cephCollectionResult holds Ceph metric data from a sync cycle.
type cephCollectionResult struct {
	CephCluster *cephClusterMetricSnapshot
	CephOSDs    []cephOSDMetricSnapshot
	CephPools   []cephPoolMetricSnapshot
}

// cephAbsentWindow is how long a walk that found no member running Ceph is
// trusted (the API handlers' noCephMemoWindow): a cluster without Ceph costs one
// call per member every ten minutes, not every pass.
const cephAbsentWindow = 10 * time.Minute

// cephAbsence is one cluster's remembered "no member runs Ceph": the nodes that
// were asked and when the answer stops being trusted.
type cephAbsence struct {
	nodes string
	until time.Time
}

// syncCeph syncs Ceph data once per cluster. It asks nodeNames in order: a node
// without ceph-mon ("binary not installed" is that node's answer alone) is
// skipped for the next, while a cluster without Ceph (404, or pveceph not
// initialized, which is cluster-wide) ends the walk. Returns nil if Ceph is not
// available. OSDs and pools are read from the node whose status answered.
func (s *Syncer) syncCeph(ctx context.Context, client ProxmoxClient, clusterID uuid.UUID, nodeNames []string) *cephCollectionResult {
	var (
		status   *proxmox.CephStatus
		nodeName string
	)
	now := time.Now
	if s.cephClock != nil {
		now = s.cephClock
	}
	walked := strings.Join(nodeNames, ",")
	if v, ok := s.cephAbsent.Load(clusterID); ok {
		if a := v.(cephAbsence); a.nodes == walked && now().Before(a.until) {
			return nil
		}
	}
	for _, name := range nodeNames {
		st, err := client.GetCephStatus(ctx, name)
		if err == nil {
			status, nodeName = st, name
			break
		}
		if proxmox.IsCephNotInstalled(err) {
			continue
		}
		if errors.Is(err, proxmox.ErrNotFound) || proxmox.IsCephNotInitialized(err) {
			return nil
		}
		s.logger.Warn("failed to get ceph status",
			"cluster_id", clusterID,
			"node", name,
			"error", err,
		)
		return nil
	}
	if status == nil {
		// Every node asked said "binary not installed": do not ask them all again
		// each pass. A different set of askable nodes, or the window's end, asks again.
		if len(nodeNames) > 0 {
			s.cephAbsent.Store(clusterID, cephAbsence{nodes: walked, until: now().Add(cephAbsentWindow)})
		}
		return nil
	}
	s.cephAbsent.Delete(clusterID)

	// Encode the per-issue health checks (the reasons behind the status) so the
	// API/UI can explain *why* the cluster is in HEALTH_WARN/HEALTH_ERR.
	healthChecks, err := json.Marshal(status.Health.NormalizedChecks())
	if err != nil {
		s.logger.Warn("failed to encode ceph health checks", "cluster_id", clusterID, "error", err)
		healthChecks = nil
	}

	result := &cephCollectionResult{
		CephCluster: &cephClusterMetricSnapshot{
			ClusterID:    clusterID,
			HealthStatus: status.Health.Status,
			HealthChecks: healthChecks,
			OSDsTotal:    status.OSDMap.NumOSDs,
			OSDsUp:       status.OSDMap.NumUpOSDs,
			OSDsIn:       status.OSDMap.NumInOSDs,
			PGsTotal:     status.PGMap.NumPGs,
			BytesUsed:    status.PGMap.BytesUsed,
			BytesAvail:   status.PGMap.BytesAvail,
			BytesTotal:   status.PGMap.BytesTotal,
			ReadOpsSec:   status.PGMap.ReadOpPerSec,
			WriteOpsSec:  status.PGMap.WritOpPerSec,
			ReadBytesSec: status.PGMap.ReadBytesSec,
			WritBytesSec: status.PGMap.WritBytesSec,
		},
	}

	// Collect OSD metrics.
	osdResp, err := client.GetCephOSDs(ctx, nodeName)
	if err != nil {
		s.logger.Warn("failed to get ceph osds", "cluster_id", clusterID, "error", err)
	} else {
		result.CephOSDs = flattenOSDs(clusterID, &osdResp.Root)
		s.observeCephOSDs(ctx, clusterID, result.CephOSDs, osdResp.HasFlag("noout"))
	}

	// Collect pool metrics.
	pools, err := client.GetCephPools(ctx, nodeName)
	if err != nil {
		s.logger.Warn("failed to get ceph pools", "cluster_id", clusterID, "error", err)
	} else {
		for _, p := range pools {
			result.CephPools = append(result.CephPools, cephPoolMetricSnapshot{
				ClusterID:   clusterID,
				PoolID:      int(p.Pool),
				PoolName:    p.PoolName,
				Size:        int(p.Size),
				MinSize:     int(p.MinSize),
				PGNum:       int(p.PGNum),
				PGNumMin:    int(p.PGNumMin),
				PGAutoscale: p.PGAutoScale,
				BytesUsed:   p.BytesUsed,
				PercentUsed: p.PercentUsed,
			})
			snap := &result.CephPools[len(result.CephPools)-1]
			rule := p.CrushRuleName
			if rule == "" {
				rule = strconv.Itoa(int(p.CrushRule))
			}
			snap.CrushRule = &rule
			// lspools fills the targets from the autoscaler's status, a mgr call it
			// may lose (a failover): only a reading that has it compares them.
			if p.PGNumFinal != nil {
				var targetSize int64
				if p.TargetSize != nil {
					targetSize = int64(*p.TargetSize)
				}
				snap.TargetSize, snap.TargetSizeRatio = &targetSize, &p.TargetSizeRatio.Value
			}
		}
		s.observeCephPools(ctx, clusterID, result.CephPools)
	}

	return result
}

// flattenOSDs walks the OSD tree and extracts OSD nodes.
func flattenOSDs(clusterID uuid.UUID, node *proxmox.CephOSDTreeNode) []cephOSDMetricSnapshot {
	return appendOSDSnapshots(nil, clusterID, node, "")
}

// appendOSDSnapshots walks the CRUSH tree carrying the enclosing host bucket's
// name down, so OSDs that don't repeat it inline still resolve to a node.
func appendOSDSnapshots(dst []cephOSDMetricSnapshot, clusterID uuid.UUID, node *proxmox.CephOSDTreeNode, host string) []cephOSDMetricSnapshot {
	if node.Type == "host" && node.Name != "" {
		host = node.Name
	}
	if node.Type == "osd" {
		osdHost := node.Host
		if osdHost == "" {
			osdHost = host
		}
		dst = append(dst, cephOSDMetricSnapshot{
			ClusterID:   clusterID,
			OSDID:       int(node.ID),
			OSDName:     node.Name,
			Host:        osdHost,
			StatusUp:    node.Status == "up",
			StatusIn:    node.IsIn(),
			CrushWeight: node.CrushWeight,
		})
	}
	for i := range node.Children {
		dst = appendOSDSnapshots(dst, clusterID, &node.Children[i], host)
	}
	return dst
}

// pbsServerSyncTimeout bounds one PBS server's turn in SyncAllPBS, as
// clusterSyncTimeout bounds a cluster's: generous for a large datastore's
// snapshot listing, but finite, as a server still in its turn is skipped by
// the passes after it.
//
// It is at least twice proxmox.CachedClientTimeout, the bound on one call to
// the PBS: a snapshot listing allowed to take that long must leave room for the
// rest of the pass, or a large server would be cut at the same point on every
// pass and its later datastores never refresh. Four PBS intervals when that is
// longer (SetPBSInterval), so a slow cadence is never cut shorter than the
// passes it spaces.
const pbsServerSyncTimeout = 2 * proxmox.CachedClientTimeout

// pbsServerDeadline is one PBS server's turn in a pass run every interval: the
// larger of pbsServerSyncTimeout and four intervals.
func pbsServerDeadline(interval time.Duration) time.Duration {
	return max(pbsServerSyncTimeout, 4*interval)
}

// SetPBSInterval tells the syncer how often the PBS pass runs, which scales each
// server's deadline (pbsServerSyncTimeout).
func (s *Syncer) SetPBSInterval(d time.Duration) { s.pbsInterval = d }

// SyncAllPBS syncs every active PBS server and hands each one's metric result
// to emit as soon as that server is done, so emit may run concurrently, once
// per server that synced. It returns when the servers it started are done.
//
// Servers sync in parallel, each under its own deadline, and a server whose
// last pass is still running is skipped: the caller starts a pass every tick
// without waiting for this one, so a server that does not answer holds back
// only itself (they once synced in turn, and one that hung held every server
// after it, and their datastore metrics, for its whole deadline).
func (s *Syncer) SyncAllPBS(ctx context.Context, emit func(*PBSMetricResult)) {
	// Callers run it in a goroutine of its own, so nothing above would catch it.
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("PBS sync pass panicked", "panic", r)
		}
	}()
	servers, err := s.queries.ListActivePBSServers(ctx)
	if err != nil {
		s.logger.Error("failed to list active PBS servers", "error", err)
		return
	}

	timeout := cmp.Or(s.pbsServerTimeout, pbsServerDeadline(s.pbsInterval))
	var wg sync.WaitGroup
	for _, server := range servers {
		if _, running := s.pbsSyncInFlight.LoadOrStore(server.ID, struct{}{}); running {
			s.timings.Skipped(pbsSyncWork, server.Name)
			continue
		}
		wg.Add(1)
		go func(server db.PbsServer) {
			defer wg.Done()
			defer s.pbsSyncInFlight.Delete(server.ID)
			started, failed := time.Now(), true
			defer func() { s.timings.Pass(pbsSyncWork, server.Name, time.Since(started), failed) }()
			defer func() {
				if r := recover(); r != nil {
					s.logger.Error("PBS server sync panicked",
						"pbs_id", server.ID, "name", server.Name, "panic", r)
				}
			}()

			s.logger.Debug("syncing PBS server", "pbs_id", server.ID, "name", server.Name)
			serverCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			result, err := s.syncPBSServer(serverCtx, server)
			if errors.Is(serverCtx.Err(), context.DeadlineExceeded) {
				s.logger.Warn("PBS server sync ran out of its deadline; what it had not read yet waits for the next pass",
					"pbs_id", server.ID, "name", server.Name, "deadline", timeout)
			}
			if err != nil {
				s.pbsSyncFailed(server, err)
				s.settleTasksOfFailedPass(ctx, server, err)
				return
			}
			if o, over := s.pbsOutages.cleared(server.ID); over {
				s.pbsOutages.close(server.ID)
				s.logger.Info("PBS server sync restored", "pbs_id", server.ID, "name", server.Name,
					"lasted", o.clear.Sub(o.since).Round(time.Second).String())
			}
			if result != nil {
				emit(result)
			}
			failed = false
		}(server)
	}
	wg.Wait()
	// The PBS jobs edited on the PBS itself, which the triggers on the job
	// tables recorded as this pass wrote them (migrations/000126).
	s.classifyGlobalObjectChanges(ctx)
}

// pbsSyncFailed logs a failed pass of server once per outage, then every
// outageReminder; PBS failures file no audit entry.
func (s *Syncer) pbsSyncFailed(server db.PbsServer, err error) {
	s.pbsOutages.fail(server.ID)
	if s.pbsOutages.due(server.ID, "failed", true) {
		s.pbsOutages.told(server.ID, "failed", true)
		s.logger.Warn("PBS server sync failing", "pbs_id", server.ID, "name", server.Name, "error", err)
		return
	}
	if lasting, due := s.pbsOutages.remind(server.ID); due {
		s.logger.Warn("PBS server still failing to sync", "pbs_id", server.ID, "name", server.Name,
			"for", lasting.Round(time.Second).String(), "error", err)
		return
	}
	s.logger.Debug("PBS server sync failed", "pbs_id", server.ID, "name", server.Name, "error", err)
}

// syncPBSServer syncs a single PBS server: datastores, snapshots, sync jobs, verify jobs.
func (s *Syncer) syncPBSServer(ctx context.Context, server db.PbsServer) (*PBSMetricResult, error) {
	client, err := s.pbsProxmoxClient(ctx, server)
	if err != nil {
		return nil, fmt.Errorf("sync PBS %s: %w", server.ID, err)
	}

	now := time.Now()
	result := &PBSMetricResult{
		PBSServerID: server.ID,
		CollectedAt: now,
	}

	// A server that cannot be reached fails every read the same way: two reads
	// in a row that could not connect end the pass, which pbsSyncFailed logs as
	// an outage. One alone (a slow datastore timing out) logs at debug and is
	// read again next pass.
	unanswered := 0
	unreachable := func(msg string, err error) bool {
		switch {
		case err == nil:
			unanswered = 0
		case errors.Is(err, proxmox.ErrConnectionFailed):
			unanswered++
			s.logger.Debug(msg, "pbs_id", server.ID, "error", err)
		default:
			unanswered = 0
			s.logger.Warn(msg, "pbs_id", server.ID, "error", err)
		}
		return unanswered >= 2
	}

	s.syncPBSIdentity(ctx, server, client)

	// Sync datastore status (metrics).
	dsStatus, err := client.GetDatastoreStatus(ctx)
	if unreachable("failed to get PBS datastore status", err) {
		return nil, fmt.Errorf("sync PBS %s: %w", server.ID, err)
	}
	statusListed := err == nil
	if err == nil {
		s.logger.Debug("PBS datastore status", "pbs_id", server.ID, "count", len(dsStatus))
		for _, ds := range dsStatus {
			// A datastore PBS cannot size (unmounted, offline, erroring, or
			// unreadable by the token) comes back without its figures; a
			// sample of zeros would read as an empty disk and drag the
			// capacity forecast.
			if !ds.Sized() {
				continue
			}
			result.DatastoreMetrics = append(result.DatastoreMetrics, pbsDatastoreMetricSnapshot{
				PBSServerID: server.ID,
				Datastore:   ds.Store,
				Total:       *ds.Total,
				Used:        *ds.Used,
				Avail:       *ds.Avail,
			})
		}
	}

	// Sync sync jobs. After a listing that succeeded, the jobs it lacked are
	// pruned below — a job it showed but failed to write is kept — and the
	// server's jobs are marked read whole (migrations/000126) only when every
	// one was written, since a job left unwritten would read as added when it
	// is written. A listing that failed prunes nothing: without that, a PBS
	// unreachable for longer than the grace lost every job row.
	syncJobs, err := client.GetSyncJobs(ctx)
	if unreachable("failed to get PBS sync jobs", err) {
		return nil, fmt.Errorf("sync PBS %s: %w", server.ID, err)
	}
	syncListed := err == nil
	syncKept := []string{}
	if err == nil {
		s.logger.Debug("PBS sync jobs", "pbs_id", server.ID, "count", len(syncJobs))
		for _, job := range syncJobs {
			_, uErr := s.queries.UpsertPBSSyncJob(ctx, db.UpsertPBSSyncJobParams{
				PbsServerID:    server.ID,
				JobID:          job.ID,
				Store:          job.Store,
				Remote:         job.Remote,
				RemoteStore:    job.RemoteStore,
				Schedule:       job.Schedule,
				LastRunState:   job.LastRunState,
				NextRun:        job.NextRun,
				Comment:        job.Comment,
				Config:         job.Config,
				LastRunEndtime: job.LastRunEndtime,
				LastRunUpid:    job.LastRunUpid,
			})
			if uErr != nil {
				s.logger.Warn("failed to upsert PBS sync job", "pbs_id", server.ID, "error", uErr)
				syncKept = append(syncKept, job.ID)
			}
		}
	}

	// Sync verify jobs, pruned and marked on the same conditions.
	verifyJobs, err := client.GetVerifyJobs(ctx)
	if unreachable("failed to get PBS verify jobs", err) {
		return nil, fmt.Errorf("sync PBS %s: %w", server.ID, err)
	}
	verifyListed := err == nil
	verifyKept := []string{}
	if err == nil {
		s.logger.Debug("PBS verify jobs", "pbs_id", server.ID, "count", len(verifyJobs))
		for _, job := range verifyJobs {
			_, uErr := s.queries.UpsertPBSVerifyJob(ctx, db.UpsertPBSVerifyJobParams{
				PbsServerID:    server.ID,
				JobID:          job.ID,
				Store:          job.Store,
				Schedule:       job.Schedule,
				LastRunState:   job.LastRunState,
				Comment:        job.Comment,
				Config:         job.Config,
				LastRunEndtime: job.LastRunEndtime,
				LastRunUpid:    job.LastRunUpid,
				NextRun:        job.NextRun,
			})
			if uErr != nil {
				s.logger.Warn("failed to upsert PBS verify job", "pbs_id", server.ID, "error", uErr)
				verifyKept = append(verifyKept, job.ID)
			}
		}
	}

	// Sync snapshots per datastore and namespace, after the jobs: a large
	// datastore's listing is the slow read, and one that runs into the
	// server's deadline must not cost the jobs their sync. PBS lists one
	// namespace a call, so a datastore's namespaces are listed first, then
	// each one's snapshots. They are pruned below only after the datastores
	// were listed, and only what a listing lacked: a snapshot a listing showed
	// but failed to write is kept, and a namespace whose snapshots could not
	// be listed keeps its rows for a day past the last listing that refreshed
	// them (DeleteStalePBSSnapshots). A datastore whose namespaces could not
	// be listed (a PBS before 2.2 has none) is read in its root namespace, as
	// it was before namespaces were read, and keeps the rows of the others
	// alike. Before this, a PBS unreachable for longer than the grace lost
	// every snapshot row, and a datastore that did not answer lost its own.
	datastores, err := client.GetDatastores(ctx)
	if unreachable("failed to get PBS datastores", err) {
		return nil, fmt.Errorf("sync PBS %s: %w", server.ID, err)
	}
	datastoresListed := err == nil
	unlistable := []pbsNamespaceKey{}
	var namespacesUnlisted []string
	kept := []pbsSnapshotKey{}
	// A datastore PBS lists as not mounted, or in maintenance offline or unmount,
	// is not read, and the prune spares its rows whatever their age: an unplugged
	// removable store is expected to come back with them.
	var unavailable []string
	if err == nil {
		s.logger.Debug("PBS datastores", "pbs_id", server.ID, "count", len(datastores))
		for _, ds := range datastores {
			if pbsDatastoreUnavailable(ds) {
				s.logger.Debug("PBS datastore not readable; its snapshots are kept",
					"pbs_id", server.ID, "datastore", ds.Name, "mount_status", ds.MountStatus, "maintenance", ds.Maintenance)
				unavailable = append(unavailable, ds.Name)
				continue
			}
			namespaces := []string{""}
			if listed, err := client.ListNamespaces(ctx, ds.Name, "", nil); err != nil {
				level := slog.LevelWarn
				if errors.Is(err, proxmox.ErrNotFound) { // a PBS before 2.2
					level = slog.LevelDebug
				}
				s.logger.Log(ctx, level, "failed to list PBS namespaces; reading the root namespace only",
					"pbs_id", server.ID, "datastore", ds.Name, "error", err)
				namespacesUnlisted = append(namespacesUnlisted, ds.Name)
			} else {
				namespaces = namespaces[:0]
				for _, n := range listed {
					namespaces = append(namespaces, n.NS)
				}
			}
			for _, ns := range namespaces {
				snaps, err := client.GetSnapshots(ctx, ds.Name, ns)
				if err != nil {
					s.logger.Warn("failed to get PBS snapshots",
						"pbs_id", server.ID,
						"datastore", ds.Name,
						"ns", ns,
						"error", err,
					)
					unlistable = append(unlistable, pbsNamespaceKey{Datastore: ds.Name, NS: ns})
					continue
				}
				s.logger.Debug("PBS snapshots", "pbs_id", server.ID, "datastore", ds.Name, "ns", ns, "count", len(snaps))
				for _, snap := range snaps {
					_, uErr := s.queries.UpsertPBSSnapshot(ctx, db.UpsertPBSSnapshotParams{
						PbsServerID: server.ID,
						Datastore:   ds.Name,
						Ns:          ns,
						BackupType:  snap.BackupType,
						BackupID:    snap.BackupID,
						BackupTime:  snap.BackupTime,
						Size:        snap.Size,
						Verified:    snap.VerifyState() == "ok",
						VerifyState: snap.VerifyState(),
						CryptMode:   snap.CryptMode(),
						Protected:   snap.Protected,
						Comment:     snap.Comment,
						Owner:       snap.Owner,
					})
					if uErr != nil {
						s.logger.Warn("failed to upsert PBS snapshot",
							"pbs_id", server.ID,
							"error", uErr,
						)
						kept = append(kept, pbsSnapshotKey{Datastore: ds.Name, NS: ns, BackupType: snap.BackupType,
							BackupID: snap.BackupID, BackupTime: snap.BackupTime})
					}
				}
			}
		}
	}

	// Warn if every listing answered with nothing — likely a token permissions
	// issue. Listings that failed say nothing about permissions.
	if statusListed && datastoresListed && syncListed && verifyListed &&
		len(dsStatus) == 0 && len(datastores) == 0 && len(syncJobs) == 0 && len(verifyJobs) == 0 {
		s.logger.Warn("PBS server returned no data — check API token permissions (ACLs)",
			"pbs_id", server.ID,
			"name", server.Name,
		)
	}

	// Prune stale inventory.
	if datastoresListed {
		keptJSON, _ := json.Marshal(kept)
		unlistableJSON, _ := json.Marshal(unlistable)
		if err := s.queries.DeleteStalePBSSnapshots(ctx, db.DeleteStalePBSSnapshotsParams{
			PbsServerID:        server.ID,
			GraceSeconds:       int32(staleInventoryGrace.Seconds()),
			Kept:               keptJSON,
			Unlistable:         unlistableJSON,
			NamespacesUnlisted: namespacesUnlisted,
			Unavailable:        unavailable,
		}); err != nil {
			s.logger.Warn("failed to prune stale PBS snapshots", "pbs_id", server.ID, "error", err)
		}
	}
	if syncListed {
		if err := s.queries.DeleteStalePBSSyncJobs(ctx, db.DeleteStalePBSSyncJobsParams{
			PbsServerID:  server.ID,
			Kept:         syncKept,
			GraceSeconds: int32(staleInventoryGrace.Seconds()),
		}); err != nil {
			s.logger.Warn("failed to prune stale PBS sync jobs", "pbs_id", server.ID, "error", err)
		}
		if len(syncKept) == 0 {
			s.markPBSJobBaseline(ctx, server, "sync")
		}
	}
	if verifyListed {
		if err := s.queries.DeleteStalePBSVerifyJobs(ctx, db.DeleteStalePBSVerifyJobsParams{
			PbsServerID:  server.ID,
			Kept:         verifyKept,
			GraceSeconds: int32(staleInventoryGrace.Seconds()),
		}); err != nil {
			s.logger.Warn("failed to prune stale PBS verify jobs", "pbs_id", server.ID, "error", err)
		}
		if len(verifyKept) == 0 {
			s.markPBSJobBaseline(ctx, server, "verify")
		}
	}

	// The outcomes of the tasks on record, then the server's own scheduled job runs: a run
	// is judged against its job's previous run, which must have ended by then.
	s.reconcilePBSTasks(ctx, server, client)
	s.ingestPBSJobTasks(ctx, server, client)

	// Emit pbs_change event so frontend caches auto-refresh.
	if s.eventPub != nil {
		s.eventPub.SystemEvent(ctx, events.KindPBSChange, "pbs_sync_complete")
	}

	return result, nil
}

// markPBSJobBaseline records that a server's jobs of one type were just listed
// and written whole: from the next listing on, a job that appears was made on
// the PBS (the triggers of migrations/000126), and its window starts now.
func (s *Syncer) markPBSJobBaseline(ctx context.Context, server db.PbsServer, jobType string) {
	if err := s.queries.MarkPBSJobBaseline(ctx, db.MarkPBSJobBaselineParams{
		PbsServerID: server.ID, JobType: jobType,
	}); err != nil {
		s.logger.Warn("failed to mark a PBS server's jobs as read", "pbs_id", server.ID, "job_type", jobType, "error", err)
	}
}

// syncNodeAddresses updates node IP addresses and quorum from the corosync
// cluster status, and the cluster ID Proxmox VE 9.3 reports there.
func (s *Syncer) syncNodeAddresses(ctx context.Context, clusterID uuid.UUID, entries []proxmox.ClusterStatusEntry, err error) {
	if err != nil {
		s.logger.Debug("failed to get cluster status for node addresses", "cluster_id", clusterID, "error", err)
		return
	}

	for _, entry := range entries {
		if entry.Type == "cluster" {
			_ = s.queries.UpdateClusterQuorate(ctx, db.UpdateClusterQuorateParams{
				ID:      clusterID,
				Quorate: entry.Quorate == 1,
			})
			continue
		}
		if entry.Type != "node" || entry.IP == "" {
			continue
		}
		_ = s.queries.UpdateNodeAddress(ctx, db.UpdateNodeAddressParams{
			ClusterID: clusterID,
			Name:      entry.Name,
			Address:   entry.IP,
		})
	}
	// A reading without one (a node older than 9.3 answering for a
	// half-upgraded cluster) writes nothing: it must not clear what an
	// upgraded node reported.
	if id := reportedClusterID(entries); id != "" {
		if err := s.queries.SetClusterPVEClusterID(ctx, db.SetClusterPVEClusterIDParams{
			ID: clusterID, PveClusterID: id,
		}); err != nil {
			s.logger.Warn("failed to record the cluster ID", "cluster_id", clusterID, "error", err)
		}
	}
}

// reportedClusterID is the cluster ID a /cluster/status reading carries: the
// cluster entry's, or a standalone node's on its one node entry (get_status in
// pve-manager PVE/API2/Cluster.pm). "" when it carries none.
func reportedClusterID(entries []proxmox.ClusterStatusEntry) string {
	for _, entry := range entries {
		if entry.Type == "cluster" {
			return entry.ClusterID
		}
	}
	if len(entries) == 1 && entries[0].Type == "node" {
		return entries[0].ClusterID
	}
	return ""
}

// skipFreezeFS is the job's skip-freeze-fs as the column stores it: 1 when set.
func skipFreezeFS(j proxmox.ReplicationJob) int32 {
	if j.SkipFreezeFS != nil && bool(*j.SkipFreezeFS) {
		return 1
	}
	return 0
}

// syncReplication collects storage-replication job status so failing jobs can
// surface in the health indicator. A runtime type assertion keeps the
// collector's ProxmoxClient interface (and its test fakes) unchanged.
func (s *Syncer) syncReplication(ctx context.Context, client ProxmoxClient, clusterID uuid.UUID, nodes []string) {
	rc, ok := client.(interface {
		ReplicationJobsWithStatus(context.Context, []string) ([]proxmox.ReplicationJob, error)
	})
	if !ok {
		return
	}
	jobs, err := rc.ReplicationJobsWithStatus(ctx, nodes)
	if err != nil {
		s.logger.Debug("failed to get replication jobs", "cluster_id", clusterID, "error", err)
		return
	}
	allWritten := true
	for _, j := range jobs {
		if upErr := s.queries.UpsertReplicationJob(ctx, db.UpsertReplicationJobParams{
			ClusterID: clusterID,
			JobID:     j.ID,
			Guest:     safeconv.Int32(j.Guest),
			Node:      j.Source,
			Target:    j.Target,
			FailCount: safeconv.Int32(j.FailCount),
			Error:     j.Error,
			Schedule:  j.Schedule,
			Rate:      j.Rate.String(),
			Disable:   safeconv.Int32(j.Disable),
			Comment:   j.Comment,
			// An unset key is 0, as in Proxmox's replication.cfg.
			SkipFreezeFs: skipFreezeFS(j),
			// An unread node must not wipe a failure already recorded.
			StatusKnown: j.StatusKnown,
		}); upErr != nil {
			s.logger.Debug("failed to upsert replication job",
				"cluster_id", clusterID, "job", j.ID, "error", upErr)
			allWritten = false
		}
	}
	_ = s.queries.DeleteStaleReplicationJobs(ctx, clusterID)
	// Only a listing that was written whole is the cluster's baseline: a job
	// that failed to write would otherwise be recorded as new when it lands.
	if allWritten {
		s.markObjectBaseline(ctx, clusterID, "replication")
	}
}

// SyncAll syncs every active cluster and hands each one's metric result to
// emit as soon as that cluster is done, so emit may run concurrently, once per
// cluster that synced. It returns when the clusters it started are done.
//
// Clusters sync in parallel, each under its own deadline, and a cluster whose
// last pass is still running is skipped: the caller starts a pass every tick
// without waiting for this one, so an endpoint that hangs holds back only its
// own cluster (it once held every cluster's next pass for its full timeout).
func (s *Syncer) SyncAll(ctx context.Context, emit func(*ClusterMetricResult)) {
	// Callers run it in a goroutine of its own, so nothing above would catch it.
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("cluster sync pass panicked", "panic", r)
		}
	}()
	clusters, err := s.queries.ListActiveClusters(ctx)
	if err != nil {
		s.logger.Error("failed to list active clusters", "error", err)
		return
	}

	var wg sync.WaitGroup
	for _, cluster := range clusters {
		if _, running := s.fullSyncInFlight.LoadOrStore(cluster.ID, struct{}{}); running {
			s.timings.Skipped(fullSyncWork, cluster.Name)
			continue
		}
		wg.Add(1)
		go func(cluster db.Cluster) {
			defer wg.Done()
			defer s.fullSyncInFlight.Delete(cluster.ID)
			started, failed := time.Now(), true
			defer func() { s.timings.Pass(fullSyncWork, cluster.Name, time.Since(started), failed) }()
			defer func() {
				if r := recover(); r != nil {
					s.logger.Error("cluster sync panicked",
						"cluster_id", cluster.ID, "name", cluster.Name, "panic", r)
				}
			}()

			syncCtx, cancel := context.WithTimeout(ctx, clusterSyncTimeout(cluster))
			defer cancel()

			s.logger.Debug("syncing cluster", "cluster_id", cluster.ID, "name", cluster.Name)
			result, err := s.SyncCluster(syncCtx, cluster)
			if err != nil {
				// Report with the parent ctx so a timed-out syncCtx doesn't
				// also suppress the audit entry.
				s.syncFailed(ctx, cluster, err)
				// Record failure for every known node so the health monitor
				// can mark them offline after the threshold is reached.
				if s.healthMonitor != nil {
					if nodes, listErr := s.queries.ListNodesByCluster(ctx, cluster.ID); listErr == nil {
						for _, n := range nodes {
							s.healthMonitor.RecordFailure(ctx, cluster.ID, n.ID, n.Name)
						}
					}
				}
				return
			}
			s.syncSucceeded(ctx, cluster)
			emit(result)
			failed = false
		}(cluster)
	}
	wg.Wait()
}

// clusterSyncTimeout bounds a single cluster's sync pass. Generous — large
// clusters legitimately take a while (per-node detail calls, task ingest) —
// but finite, so a wedged TCP connection can't pin its goroutine forever.
func clusterSyncTimeout(cluster db.Cluster) time.Duration {
	timeout := 4 * time.Duration(cluster.SyncIntervalSeconds) * time.Second
	if timeout < 2*time.Minute {
		timeout = 2 * time.Minute
	}
	return timeout
}

// ForgetOutages forgets every outage told so far. A leader term starts with
// it: what the last term told may have ended under another leader.
func (s *Syncer) ForgetOutages() {
	s.outages.reset()
	s.pbsOutages.reset()
}

// syncFailed records a failed pass of cluster. The Activity feed hears of the
// outage on its second failed pass in a row (one is a blip), at once when the
// endpoint serves a certificate other than the pinned one, and again only when
// it changes; the server log says so then, and every outageReminder.
func (s *Syncer) syncFailed(ctx context.Context, cluster db.Cluster, err error) {
	n := s.outages.fail(cluster.ID)
	if n < 2 && endpointFailureAction(err, "sync_failed") == "sync_failed" {
		s.logger.Warn("cluster sync failed; reported if the next pass fails too",
			"cluster_id", cluster.ID, "name", cluster.Name, "error", err)
		return
	}
	if s.reportSyncError(ctx, cluster, err) {
		s.logger.Error("cluster sync failing", "cluster_id", cluster.ID, "name", cluster.Name, "error", err)
		return
	}
	if lasting, due := s.outages.remind(cluster.ID); due {
		s.logger.Warn("cluster still failing to sync", "cluster_id", cluster.ID, "name", cluster.Name,
			"for", lasting.Round(time.Second).String(), "error", err)
		return
	}
	s.logger.Debug("cluster sync failed", "cluster_id", cluster.ID, "name", cluster.Name, "error", err)
}

// syncSucceeded records a pass of cluster that synced. One through another
// member tells the feed so, once per outage; one through its own endpoint ends
// the outage once it has stayed clear (outages.cleared) and tells the feed it
// is over. Without an "error" in its details that entry reads as info.
func (s *Syncer) syncSucceeded(ctx context.Context, cluster db.Cluster) {
	if sub, lasting := s.outages.took(cluster.ID); sub != nil {
		// A failover is told once it has lasted outageClearAfter: an endpoint
		// that drops for a moment (pveproxy restarting in an upgrade) keeps the
		// cache off it for a minute, and is no outage. A changed certificate
		// needs the operator, so it is told at once.
		if sub.action == "cluster_endpoint_failover" && lasting < outageClearAfter {
			return
		}
		if s.outages.due(cluster.ID, sub.action, false) && s.writeClusterRow(ctx, cluster, sub.action, map[string]string{
			"cluster_name":  cluster.Name,
			"primary_url":   cluster.ApiUrl,
			"failover_node": sub.member,
			"error":         sub.reason,
		}) {
			s.outages.told(cluster.ID, sub.action, false)
			s.logger.Warn("cluster syncing through another member", "cluster_id", cluster.ID, "name", cluster.Name,
				"member", sub.member, "reason", sub.reason)
		}
		return
	}
	o, over := s.outages.cleared(cluster.ID)
	if !over {
		return
	}
	action := "cluster_endpoint_restored"
	if o.failing {
		action = "sync_restored"
	}
	lasted := o.clear.Sub(o.since).Round(time.Second).String()
	if s.writeClusterRow(ctx, cluster, action, map[string]string{
		"cluster_name": cluster.Name,
		"after":        o.reported,
		"lasted":       lasted,
	}) {
		s.outages.close(cluster.ID)
		s.logger.Info("cluster sync restored", "cluster_id", cluster.ID, "name", cluster.Name,
			"after", o.reported, "lasted", lasted)
	}
}

// writeClusterRow files one system audit row about cluster and reports whether
// it was written.
func (s *Syncer) writeClusterRow(ctx context.Context, cluster db.Cluster, action string, details map[string]string) bool {
	raw, _ := json.Marshal(details)
	return audit.Write(ctx, s.queries, s.eventPub, db.InsertAuditLogParams{
		ClusterID:    pgtype.UUID{Bytes: cluster.ID, Valid: true},
		UserID:       pgtype.UUID{Bytes: auth.SystemUserID, Valid: true},
		ResourceType: "cluster",
		ResourceID:   cluster.ID.String(),
		Action:       action,
		Details:      raw,
	}) == nil
}

// endpointFailureAction names the audit action for a primary-endpoint failure.
// A certificate that no longer matches the pin is a different problem from a
// node being down — it needs the operator to verify and re-pin, not to wait —
// so it gets its own action rather than being filed as a generic failure.
func endpointFailureAction(err error, fallback string) string {
	if err != nil && strings.Contains(err.Error(), "fingerprint mismatch") {
		return "tls_fingerprint_mismatch"
	}
	return fallback
}

// noteCertificate keeps clusters.certificate_error, the source of the "TLS certificate not
// trusted" health issue, from what asking the configured endpoint gave: nothing else tells of a
// refused certificate, as the other members keep the cluster's data flowing. An error of another
// kind says nothing about the certificate, nor does an answer, whose text is the peer's. A pinned
// cluster has a check of its own (tls_fingerprint_changed).
func (s *Syncer) noteCertificate(ctx context.Context, cluster db.Cluster, err error) {
	if err != nil && !errors.Is(err, proxmox.ErrConnectionFailed) {
		return
	}
	why := castore.Explain(err)
	if why == cluster.CertificateError || err != nil && why == "" {
		return
	}
	if err := s.queries.SetClusterCertificateError(ctx, db.SetClusterCertificateErrorParams{ID: cluster.ID, CertificateError: why}); err != nil {
		s.logger.Warn("failed to store the state of the cluster's certificate", "cluster_id", cluster.ID, "error", err)
	}
}

// reportEndpointSubstitution records that the client cache is routing this
// cluster's traffic through a member other than its configured api_url.
//
// This exists because the reactive report below stopped firing once the cache
// learned to pick a healthy endpoint up front: GetNodes now succeeds on the
// first try, so failoverCluster is never reached and the condition went back
// to being invisible. The cluster is working, which is exactly what makes it
// easy to miss — it is running on a substitute, and only the audit trail says
// since when.
//
// It asks proxmox.SelectClusterEndpoint rather than inspecting the client, so
// it reports precisely what the cache decided and cannot drift from it. It
// answers whether it is.
func (s *Syncer) reportEndpointSubstitution(ctx context.Context, cluster db.Cluster) bool {
	nodes, err := s.queries.ListNodesByCluster(ctx, cluster.ID)
	if err != nil || len(nodes) == 0 {
		return false
	}

	// A host the cache just failed to reach is offline to it for a minute,
	// whatever the node table says, so it is to this report too.
	held := s.cache.HeldUnreachable(cluster.ID)
	endpoints := make([]proxmox.NodeEndpoint, 0, len(nodes))
	for _, n := range nodes {
		status := n.Status
		if held[strings.ToLower(n.Address)] {
			status = "offline"
		}
		endpoints = append(endpoints, proxmox.NodeEndpoint{
			Name:           n.Name,
			Address:        n.Address,
			SSLFingerprint: n.SslFingerprint,
			Status:         status,
		})
	}

	chosen := proxmox.SelectClusterEndpoint(cluster.ApiUrl, cluster.TlsFingerprint, endpoints)
	if chosen.ViaNode == "" {
		return false
	}

	// Name the cause, because the operator's next step differs: a rotated
	// certificate needs them to verify and re-pin, a down node needs nothing.
	action, reason := "cluster_endpoint_failover", "configured endpoint is not usable"
	primaryHost := proxmox.APIURLHost(cluster.ApiUrl)
	for _, ep := range endpoints {
		if strings.EqualFold(ep.Address, primaryHost) &&
			proxmox.EndpointCertificateChanged(cluster.TlsFingerprint, ep.SSLFingerprint) {
			action = "tls_fingerprint_mismatch"
			reason = "configured endpoint is serving a certificate other than the pinned one"
			break
		}
	}

	s.reportEndpointFailover(ctx, cluster, chosen.ViaNode, action, reason)
	return true
}

// reportEndpointFailover notes that this pass of cluster could not use its
// configured endpoint and is syncing through another member instead; if the
// pass succeeds, syncSucceeded tells the feed, once per outage. A pass that
// still fails tells the failure alone.
//
// Not reported as a sync failure: nothing was lost, the data is current, and
// the cluster is not degraded. It still reads as an error, in the audit log and
// in the Activity drawer's error count, because its details carry an "error":
// the endpoint the operator configured is broken and the cluster is running on
// substitutes — a state that looks entirely healthy until the last usable
// member goes too.
func (s *Syncer) reportEndpointFailover(_ context.Context, cluster db.Cluster, failoverNode, action, reason string) {
	s.outages.substitute(cluster.ID, substitution{action: action, reason: reason, member: failoverNode})
}

// reportSyncError writes an audit log entry and publishes an event when a
// cluster sync fails, once per outage and kind (outages.due); it reports
// whether it wrote one. An entry that could not be written is tried again on
// the next failed pass.
func (s *Syncer) reportSyncError(ctx context.Context, cluster db.Cluster, syncErr error) bool {
	action := endpointFailureAction(syncErr, "sync_failed")
	if !s.outages.due(cluster.ID, action, true) {
		return false
	}
	if !s.writeClusterRow(ctx, cluster, action, map[string]string{
		"cluster_name": cluster.Name,
		"error":        syncErr.Error(),
	}) {
		return false
	}
	s.outages.told(cluster.ID, action, true)
	return true
}

// syncPBSIdentity stores the instance id PBS reports for itself, so that two
// registrations of one server can be told apart from two servers. PBS offers it
// from 4.1.10 (CapPBSIdentity); an older server is not asked, and a failed read
// leaves the stored id as it was: it is read again on the next pass.
func (s *Syncer) syncPBSIdentity(ctx context.Context, server db.PbsServer, client PBSProxmoxClient) {
	ver, err := client.GetVersion(ctx)
	if err != nil {
		s.logger.Debug("failed to get PBS version", "pbs_id", server.ID, "error", err)
		return
	}
	s.storePBSServedFingerprint(ctx, server, client)
	if !proxmox.VersionAtLeast(ver.Full(), proxmox.CapPBSIdentity) {
		// Whatever id was stored belonged to another server at this address.
		s.storePBSInstanceID(ctx, server, "")
		return
	}
	id, err := client.GetIdentity(ctx)
	if err != nil {
		s.logger.Debug("failed to get PBS identity", "pbs_id", server.ID, "error", err)
		return
	}
	if id == "" {
		return
	}
	s.storePBSInstanceID(ctx, server, id)
}

// storePBSServedFingerprint records the certificate the server has just presented on a verified
// connection: with no pin, it is what ties a Proxmox storage that names the server another way
// (pbstie.StorageTie).
func (s *Syncer) storePBSServedFingerprint(ctx context.Context, server db.PbsServer, client PBSProxmoxClient) {
	c, ok := client.(interface{ ServedFingerprint() string })
	if !ok {
		return
	}
	served := c.ServedFingerprint()
	if served == "" || served == server.ServedFingerprint {
		return
	}
	if err := s.queries.SetPBSServerServedFingerprint(ctx, db.SetPBSServerServedFingerprintParams{
		ID: server.ID, ServedFingerprint: served,
	}); err != nil {
		s.logger.Warn("failed to store the PBS server's certificate", "pbs_id", server.ID, "error", err)
	}
}

// storePBSInstanceID writes a changed instance id.
func (s *Syncer) storePBSInstanceID(ctx context.Context, server db.PbsServer, id string) {
	if id == server.InstanceID {
		return
	}
	if err := s.queries.SetPBSServerInstanceID(ctx, db.SetPBSServerInstanceIDParams{ID: server.ID, InstanceID: id}); err != nil {
		s.logger.Warn("failed to store PBS instance id", "pbs_id", server.ID, "error", err)
	}
}
