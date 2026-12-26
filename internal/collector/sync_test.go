package collector

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/timings"
)

// --- Test encryption key ---

const testEncryptionKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// --- Mock DB ---

type mockQueries struct {
	nodes          map[string]db.Node // keyed by "clusterID:name"
	nodeLookupErr  error              // when set, GetNodeByClusterAndName answers it
	vms            map[string]db.Vm   // keyed by "clusterID:vmid"
	storagePools   map[string]db.StoragePool
	clusters       []db.Cluster
	nodesByCluster []db.Node // returned by ListNodesByCluster (failover candidates)

	auditLogs                     []db.InsertAuditLogParams
	upsertNodeCalls               []db.UpsertNodeParams
	upsertVMCalls                 []db.UpsertVMParams
	upsertVMFailures              int // UpsertVM fails this many more calls, then succeeds
	unreportedVMCalls             []db.UpdateUnreportedVMParams
	pbsServers                    []db.PbsServer // ListActivePBSServers' answer
	pbsSyncJobsFor                []uuid.UUID    // the server of each sync job written
	slowReadsMu                   sync.Mutex     // guards the next two and deletedStoragePools: syncSlowReads writes them side by side
	nodeSettings                  []db.UpdateNodeSettingsParams
	upsertStorageCalls            []db.UpsertStoragePoolParams
	storageUpsertInserts          bool        // UpsertStoragePool reports a new row
	deletedStoragePools           []uuid.UUID // DeleteStoragePool calls
	replicationUpserts            []db.UpsertReplicationJobParams
	replicationUpsertErr          error
	deleteStaleReplicationCalls   int
	deleteStaleVMsForNodesCalls   []db.DeleteStaleVMsForNodesParams
	deleteStaleVMsForNodesRemoved int64
	nodeStatusFastCalls           []db.UpdateNodeStatusFastParams
	activeAlerts                  []db.AlertHistory   // ListActiveAlertsForNodes answers those on the nodes asked about
	enabledNodeRules              map[uuid.UUID]int64 // DetachNodeAlertRules turns these off
	detachedNodes                 []string            // the nodes DetachNodeAlertRules was asked about
	detachErr                     error               // DetachNodeAlertRules' answer, when set
	reattachCalls                 int
	corosync                      map[uuid.UUID]db.GetClusterCorosyncNameRow // clusters.corosync_name{,_reported}
	autoResolved                  []uuid.UUID
	resolvedElsewhere             map[uuid.UUID]bool // AutoResolveAlert finds these already resolved
	deleteAbsentCalls             []db.DeleteVMsAbsentFromClusterParams

	runningTasks   []db.TaskHistory
	runningPBS     []db.TaskHistory // ListRunningPBSTaskHistory's answer
	pbsExternal    []db.InsertExternalPBSTaskHistoryParams
	pbsPrevFailed  bool // PreviousPBSJobRunFailed's answer
	pbsShowFailed  []db.ShowFailedRoutinePBSTaskParams
	reconcileCalls []db.ReconcileTaskHistoryParams
	portalRecord   uuid.UUID // the handed-over record a destroy or restore finds; Nil: none
	portalDetaches []db.DetachPortalMachineOfDestroyedGuestParams
	portalReviews  []db.MarkPortalMachineRestoredParams
	portalRestore  uuid.UUID // the portal restore row a restore UPID is on; Nil: none
	portalOutcome  string    // that row's outcome
	portalEnds     []db.RecordPortalRestoreTaskEndParams
	portalNames    []db.FillBlankPortalMachineNamesParams
	showFailed     []db.ShowFailedRoutineTaskParams
	showFailedErr  error // when set, ShowFailedRoutineTask fails
	classifyCalls  []db.ClassifyGuestStatusChangesParams
	// The cluster page's objects: the baselines marked, the changes recorded
	// and the classification passes asked for.
	baselineMarks       []db.MarkClusterObjectBaselineParams
	objectChanges       []db.InsertClusterObjectChangeParams
	readings            map[string]db.SaveClusterObjectReadingParams // by cluster and kind
	readingLoadErr      error
	readingSaveErr      error
	classifyObjectCalls []db.ClassifyClusterObjectChangesParams

	// Backup job logs: the jobs ListUnreadBackupJobs answers, and what was
	// asked and written.
	unreadBackupJobs   []db.ListUnreadBackupJobsRow
	abandonBackupCalls []db.AbandonUnreadBackupJobsParams
	listBackupCalls    []db.ListUnreadBackupJobsParams
	backupJobRecords   []db.RecordBackupJobLogParams
	backupRecordFails  int // RecordBackupJobLog fails this many more calls, then succeeds

	existingTaskUPIDs   map[string]bool // ListExistingTaskHistoryUPIDs echoes these back
	existingAuditUPIDs  map[string]bool // ListExistingAuditLogUPIDs echoes these back
	auditUPIDClusters   []uuid.UUID     // the cluster each ListExistingAuditLogUPIDs call asked about
	crossClusterUPIDs   map[string]bool // ListCrossClusterMigrationUPIDs echoes these back
	sdnApplyLinks       []db.LinkSDNApplyNodeTasksParams
	linkCalls           []string    // the link queries linkRelatedTasks ran, in order
	linkSince           []time.Time // and how far back each was told to look
	linkCount           int64       // what each of them reports having linked
	onLink              func()      // called as each link query runs
	externalTaskCalls   []db.InsertExternalTaskHistoryParams
	taskHistUPIDErr     error // when set, ListExistingTaskHistoryUPIDs fails (dedup error)
	crossClusterUPIDErr error // when set, ListCrossClusterMigrationUPIDs fails
	upsertTaskSyncCalls []db.UpsertTaskSyncStateParams

	// Recorded so a test can assert what reached audit_log.details, which
	// ingestTask fills with the raw PVE task status alongside task_history.
	auditWithSourceCalls []db.InsertAuditLogWithSourceParams

	// Guest snapshot inventory
	vmsByCluster             []db.Vm            // returned by ListVMsByCluster
	guestSnapshotsByCluster  []db.GuestSnapshot // returned by ListGuestSnapshotsByCluster
	guestSnapUpserts         []db.UpsertGuestSnapshotParams
	guestSnapNotInSetCalls   []db.DeleteGuestSnapshotsNotInSetParams
	guestSnapNotInSetRemoved int64
	guestSnapVanishedCalls   []db.DeleteGuestSnapshotsForVanishedGuestsParams
	guestSnapVanishedRemoved int64

	// Guest SMBIOS cache (the Veeam correlation key)
	veeamLinkedClusters  []db.Cluster
	guestSmbiosByCluster []db.GuestSmbios
	smbiosUpserts        []db.UpsertGuestSmbiosParams
	smbiosVanishedCalls  []db.DeleteGuestSmbiosForVanishedGuestsParams

	// Node pressure: the newest stored step per node (none: no rows), and the
	// steps inserted.
	nodePressureNewest  map[uuid.UUID]time.Time
	nodePressureInserts []db.InsertNodePressureParams

	// PBS jobs: a sync job upsert's answer, and the prunes asked for. pbsMu
	// guards what the PBS pass writes, as its servers sync concurrently.
	pbsMu                   sync.Mutex
	pbsSyncJobUpsertErr     error
	pbsSyncJobPrunes        int
	pbsVerifyJobPrunes      int
	pbsSnapshotUpsertErrFor string // the datastore whose snapshots fail to write
	pbsSnapshots            []db.UpsertPBSSnapshotParams
	pbsSyncJobRows          []db.UpsertPBSSyncJobParams
	pbsVerifyJobRows        []db.UpsertPBSVerifyJobParams
	pbsSnapshotPrunes       []string // what each snapshot prune spared
	pbsSyncJobKept          []string // the jobs the sync job prune kept
	pbsInstanceIDs          []db.SetPBSServerInstanceIDParams
	pbsServed               []db.SetPBSServerServedFingerprintParams
	certificateErrors       []string

	// The observer's readings and what it filed (observer_test.go), and the
	// classifications of its changes asked for.
	observed          observeStore
	classifyObserved  []db.ClassifyObservedChangesParams
	realmSyncTasks    []db.ListRealmSyncTasksRow // ListRealmSyncTasks answers these
	classifyErrs      []error                    // the next ClassifyObservedChanges calls' errors, in turn
	classifyGlobalObs int
	pbsJobBaselines   []db.MarkPBSJobBaselineParams

	// The token expiries written; its clusters read in parallel.
	tokenExpiryMu sync.Mutex
	tokenExpiries []db.SetClusterTokenExpiryParams

	// The cluster IDs recorded (the slow pass syncs clusters in parallel) and
	// the guest identity writes asked for.
	clusterIDMu     sync.Mutex
	clusterIDWrites []db.SetClusterPVEClusterIDParams
	identityWrites  []db.SetVMIdentityParams
}

func newMockQueries() *mockQueries {
	return &mockQueries{
		nodes:        make(map[string]db.Node),
		vms:          make(map[string]db.Vm),
		storagePools: make(map[string]db.StoragePool),
	}
}

func (m *mockQueries) GetNewestNodePressureTime(_ context.Context, nodeID uuid.UUID) (time.Time, error) {
	if t, ok := m.nodePressureNewest[nodeID]; ok {
		return t, nil
	}
	return time.Time{}, pgx.ErrNoRows
}

func (m *mockQueries) InsertNodePressure(_ context.Context, arg db.InsertNodePressureParams) error {
	m.nodePressureInserts = append(m.nodePressureInserts, arg)
	return nil
}

func (m *mockQueries) ListActiveClusters(_ context.Context) ([]db.Cluster, error) {
	return m.clusters, nil
}

func (m *mockQueries) ListVMsByCluster(_ context.Context, _ uuid.UUID) ([]db.Vm, error) {
	return m.vmsByCluster, nil
}

func (m *mockQueries) ListGuestSnapshotsByCluster(_ context.Context, _ uuid.UUID) ([]db.GuestSnapshot, error) {
	return m.guestSnapshotsByCluster, nil
}

func (m *mockQueries) UpsertGuestSnapshot(_ context.Context, arg db.UpsertGuestSnapshotParams) (db.GuestSnapshot, error) {
	m.guestSnapUpserts = append(m.guestSnapUpserts, arg)
	return db.GuestSnapshot{ClusterID: arg.ClusterID, Vmid: arg.Vmid, Name: arg.Name}, nil
}

func (m *mockQueries) DeleteGuestSnapshotsNotInSet(_ context.Context, arg db.DeleteGuestSnapshotsNotInSetParams) (int64, error) {
	m.guestSnapNotInSetCalls = append(m.guestSnapNotInSetCalls, arg)
	return m.guestSnapNotInSetRemoved, nil
}

func (m *mockQueries) DeleteGuestSnapshotsForVanishedGuests(_ context.Context, arg db.DeleteGuestSnapshotsForVanishedGuestsParams) (int64, error) {
	m.guestSnapVanishedCalls = append(m.guestSnapVanishedCalls, arg)
	return m.guestSnapVanishedRemoved, nil
}

func (m *mockQueries) ListClustersWithVeeamCluster(_ context.Context) ([]db.Cluster, error) {
	return m.veeamLinkedClusters, nil
}

func (m *mockQueries) ListGuestSmbiosByCluster(_ context.Context, _ uuid.UUID) ([]db.GuestSmbios, error) {
	return m.guestSmbiosByCluster, nil
}

func (m *mockQueries) UpsertGuestSmbios(_ context.Context, arg db.UpsertGuestSmbiosParams) error {
	m.smbiosUpserts = append(m.smbiosUpserts, arg)
	return nil
}

func (m *mockQueries) DeleteGuestSmbiosForVanishedGuests(_ context.Context, arg db.DeleteGuestSmbiosForVanishedGuestsParams) (int64, error) {
	m.smbiosVanishedCalls = append(m.smbiosVanishedCalls, arg)
	return 0, nil
}

func (m *mockQueries) UpdateNodeSettings(_ context.Context, arg db.UpdateNodeSettingsParams) error {
	m.slowReadsMu.Lock()
	defer m.slowReadsMu.Unlock()
	m.nodeSettings = append(m.nodeSettings, arg)
	return nil
}

func (m *mockQueries) UpsertNode(_ context.Context, arg db.UpsertNodeParams) (db.Node, error) {
	m.upsertNodeCalls = append(m.upsertNodeCalls, arg)
	key := arg.ClusterID.String() + ":" + arg.Name
	// Like the real ON CONFLICT upsert, an existing row keeps its id and
	// created_at, and every write sets last_seen_at.
	id, now := uuid.New(), time.Now()
	created := now
	if existing, ok := m.nodes[key]; ok {
		id, created = existing.ID, existing.CreatedAt
	}
	node := db.Node{
		ID:             id,
		ClusterID:      arg.ClusterID,
		Name:           arg.Name,
		Status:         arg.Status,
		CpuCount:       arg.CpuCount,
		MemTotal:       arg.MemTotal,
		DiskTotal:      arg.DiskTotal,
		PveVersion:     arg.PveVersion,
		SslFingerprint: arg.SslFingerprint,
		Uptime:         arg.Uptime,
		HaState:        arg.HaState,
		CreatedAt:      created,
		LastSeenAt:     now,
	}
	m.nodes[key] = node
	return node, nil
}

func (m *mockQueries) UpsertVM(_ context.Context, arg db.UpsertVMParams) (db.Vm, error) {
	m.upsertVMCalls = append(m.upsertVMCalls, arg)
	if m.upsertVMFailures > 0 {
		m.upsertVMFailures--
		return db.Vm{}, fmt.Errorf("upsert failed")
	}
	key := fmt.Sprintf("%s:%d", arg.ClusterID.String(), arg.Vmid)
	// Like the real ON CONFLICT (cluster_id, vmid) upsert, an existing row
	// keeps its id across syncs.
	id, status, lock := uuid.New(), arg.Status, arg.LockState
	var uid string
	var rtime int64
	if existing, ok := m.vms[key]; ok {
		id, uid, rtime = existing.ID, existing.Uid, existing.Rtime // never the upsert's to write
		if existing.LockState == "create" && uid != "" {
			lock = existing.LockState
		}
		// Like the real upsert's CASE (queries/vms.sql): a container kept
		// "suspended" stays so while listed stopped on its node.
		if existing.Type == "lxc" && arg.Type == "lxc" && existing.Status == "suspended" &&
			arg.Status == "stopped" && existing.NodeID == arg.NodeID {
			status = existing.Status
		}
	}
	vm := db.Vm{
		ID:        id,
		ClusterID: arg.ClusterID,
		NodeID:    arg.NodeID,
		Vmid:      arg.Vmid,
		Name:      arg.Name,
		Type:      arg.Type,
		Status:    status,
		CpuCount:  arg.CpuCount,
		MemTotal:  arg.MemTotal,
		DiskTotal: arg.DiskTotal,
		Uptime:    arg.Uptime,
		Template:  arg.Template,
		Tags:      arg.Tags,
		HaState:   arg.HaState,
		Pool:      arg.Pool,
		LockState: lock,
		RunState:  arg.RunState,
		Uid:       uid,
		Rtime:     rtime,
	}
	m.vms[key] = vm
	return vm, nil
}

func (m *mockQueries) SetVMOSType(_ context.Context, arg db.SetVMOSTypeParams) error {
	for k, vm := range m.vms {
		if vm.ID == arg.ID {
			vm.Ostype = arg.Ostype
			m.vms[k] = vm
			break
		}
	}
	return nil
}

func (m *mockQueries) SetVMConfigOSType(_ context.Context, arg db.SetVMConfigOSTypeParams) error {
	for k, vm := range m.vms {
		if vm.ID == arg.ID {
			vm.ConfigOstype = arg.ConfigOstype
			m.vms[k] = vm
			break
		}
	}
	return nil
}

func (m *mockQueries) UpsertStoragePool(_ context.Context, arg db.UpsertStoragePoolParams) (db.UpsertStoragePoolRow, error) {
	m.slowReadsMu.Lock()
	defer m.slowReadsMu.Unlock()
	m.upsertStorageCalls = append(m.upsertStorageCalls, arg)
	row := db.UpsertStoragePoolRow{
		ID:        uuid.New(),
		ClusterID: arg.ClusterID,
		NodeID:    arg.NodeID,
		Storage:   arg.Storage,
		Type:      arg.Type,
		Inserted:  m.storageUpsertInserts,
	}
	return row, nil
}

func (m *mockQueries) DeleteStoragePool(_ context.Context, id uuid.UUID) error {
	m.slowReadsMu.Lock()
	defer m.slowReadsMu.Unlock()
	m.deletedStoragePools = append(m.deletedStoragePools, id)
	return nil
}

func (m *mockQueries) GetNodeByClusterAndName(_ context.Context, arg db.GetNodeByClusterAndNameParams) (db.Node, error) {
	key := arg.ClusterID.String() + ":" + arg.Name
	if m.nodeLookupErr != nil {
		return db.Node{}, m.nodeLookupErr
	}
	node, ok := m.nodes[key]
	if !ok {
		// What the real :one query answers for no row, which callers such
		// as nodemember.Check tell apart from a failed lookup.
		return db.Node{}, pgx.ErrNoRows
	}
	return node, nil
}

func (m *mockQueries) ListVMStatusesByCluster(_ context.Context, clusterID uuid.UUID) ([]db.ListVMStatusesByClusterRow, error) {
	var rows []db.ListVMStatusesByClusterRow
	for _, vm := range m.vms {
		if vm.ClusterID != clusterID {
			continue
		}
		rows = append(rows, db.ListVMStatusesByClusterRow{
			ID:        vm.ID,
			Vmid:      vm.Vmid,
			NodeID:    vm.NodeID,
			Status:    vm.Status,
			Name:      vm.Name,
			Template:  vm.Template,
			Pool:      vm.Pool,
			HaState:   vm.HaState,
			Tags:      vm.Tags,
			LockState: vm.LockState,
			RunState:  vm.RunState,
			Type:      vm.Type,
			Uid:       vm.Uid,
			Rtime:     vm.Rtime,
		})
	}
	return rows, nil
}

func (m *mockQueries) ListStoragePoolsByCluster(_ context.Context, clusterID uuid.UUID) ([]db.StoragePool, error) {
	var pools []db.StoragePool
	for _, p := range m.storagePools {
		if p.ClusterID == clusterID {
			pools = append(pools, p)
		}
	}
	return pools, nil
}

func (m *mockQueries) DeleteStaleVMs(_ context.Context, _ db.DeleteStaleVMsParams) error {
	return nil
}

func (m *mockQueries) UpdateNodeStatusFast(_ context.Context, arg db.UpdateNodeStatusFastParams) (int64, error) {
	m.nodeStatusFastCalls = append(m.nodeStatusFastCalls, arg)
	// Mirror the real rowcount-guarded UPDATE against the stateful node map.
	key := arg.ClusterID.String() + ":" + arg.Name
	node, ok := m.nodes[key]
	if !ok || node.Status == arg.Status {
		return 0, nil
	}
	node.Status = arg.Status
	m.nodes[key] = node
	return 1, nil
}

// UpdateUnreportedVM sets only what the real UPDATE sets: the row keeps its
// name, sizes and template flag, and its uptime unless "unknown" is written.
func (m *mockQueries) UpdateUnreportedVM(_ context.Context, arg db.UpdateUnreportedVMParams) error {
	m.unreportedVMCalls = append(m.unreportedVMCalls, arg)
	for k, vm := range m.vms {
		if vm.ID == arg.ID {
			vm.NodeID, vm.Status, vm.Tags, vm.HaState, vm.Pool, vm.LockState, vm.RunState = arg.NodeID, arg.Status, arg.Tags, arg.HaState, arg.Pool, arg.LockState, arg.RunState
			vm.Type = arg.Type
			if arg.Status == "unknown" {
				vm.Uptime = 0
			}
			m.vms[k] = vm
			break
		}
	}
	return nil
}

func (m *mockQueries) DeleteVMsAbsentFromCluster(_ context.Context, arg db.DeleteVMsAbsentFromClusterParams) (int64, error) {
	m.deleteAbsentCalls = append(m.deleteAbsentCalls, arg)
	keep := make(map[int32]bool, len(arg.Vmids))
	for _, id := range arg.Vmids {
		keep[id] = true
	}
	var removed int64
	for k, vm := range m.vms {
		if vm.ClusterID == arg.ClusterID && !keep[vm.Vmid] {
			delete(m.vms, k)
			removed++
		}
	}
	return removed, nil
}

func (m *mockQueries) DeleteClusterNodes(_ context.Context, arg db.DeleteClusterNodesParams) ([]db.DeleteClusterNodesRow, error) {
	var out []db.DeleteClusterNodesRow
	for k, n := range m.nodes {
		if n.ClusterID == arg.ClusterID && slices.Contains(arg.Ids, n.ID) {
			delete(m.nodes, k)
			out = append(out, db.DeleteClusterNodesRow{ID: n.ID, Name: n.Name})
		}
	}
	return out, nil
}

func (m *mockQueries) ListActiveAlertsForNodes(_ context.Context, nodeIDs []uuid.UUID) ([]db.AlertHistory, error) {
	var out []db.AlertHistory
	for _, a := range m.activeAlerts {
		if a.NodeID.Valid && slices.Contains(nodeIDs, uuid.UUID(a.NodeID.Bytes)) {
			out = append(out, a)
		}
	}
	return out, nil
}

func (m *mockQueries) DetachNodeAlertRules(_ context.Context, arg db.DetachNodeAlertRulesParams) (int64, error) {
	m.detachedNodes = append(m.detachedNodes, arg.NodeName)
	if m.detachErr != nil {
		return 0, m.detachErr
	}
	n := m.enabledNodeRules[uuid.UUID(arg.NodeID.Bytes)]
	delete(m.enabledNodeRules, uuid.UUID(arg.NodeID.Bytes))
	return n, nil
}

func (*mockQueries) DetachNodeMaintenanceWindows(context.Context, db.DetachNodeMaintenanceWindowsParams) (int64, error) {
	return 0, nil
}

func (m *mockQueries) ReattachNodeAlertRules(context.Context, uuid.UUID) (int64, error) {
	m.reattachCalls++
	return 0, nil
}

func (*mockQueries) ReattachNodeMaintenanceWindows(context.Context, uuid.UUID) (int64, error) {
	return 0, nil
}

// The corosync-name queries, as queries/clusters.sql writes them.
func (m *mockQueries) GetClusterCorosyncName(_ context.Context, id uuid.UUID) (db.GetClusterCorosyncNameRow, error) {
	return m.corosync[id], nil
}

func (m *mockQueries) RecordClusterCorosyncName(_ context.Context, arg db.RecordClusterCorosyncNameParams) (int64, error) {
	cur := m.corosync[arg.ID]
	if arg.Name == "" || (cur.CorosyncName != "" && cur.CorosyncName != arg.Name) ||
		(cur.CorosyncName == arg.Name && cur.CorosyncNameReported == "") {
		return 0, nil
	}
	m.setCorosync(arg.ID, db.GetClusterCorosyncNameRow{CorosyncName: arg.Name})
	return 1, nil
}

func (m *mockQueries) ReportClusterCorosyncNameMismatch(_ context.Context, arg db.ReportClusterCorosyncNameMismatchParams) (int64, error) {
	cur := m.corosync[arg.ID]
	if cur.CorosyncName == "" || cur.CorosyncName == arg.Reported || cur.CorosyncNameReported == arg.Reported {
		return 0, nil
	}
	cur.CorosyncNameReported, cur.CorosyncNameAccepted = arg.Reported, false
	m.setCorosync(arg.ID, cur)
	return 1, nil
}

func (m *mockQueries) ClearClusterCorosyncNameAccepted(_ context.Context, id uuid.UUID) error {
	cur := m.corosync[id]
	cur.CorosyncNameAccepted = false
	m.setCorosync(id, cur)
	return nil
}

func (m *mockQueries) setCorosync(id uuid.UUID, row db.GetClusterCorosyncNameRow) {
	if m.corosync == nil {
		m.corosync = make(map[uuid.UUID]db.GetClusterCorosyncNameRow)
	}
	m.corosync[id] = row
}

func (m *mockQueries) AutoResolveAlert(_ context.Context, id uuid.UUID) (int64, error) {
	m.autoResolved = append(m.autoResolved, id)
	if m.resolvedElsewhere[id] {
		return 0, nil
	}
	return 1, nil
}

func (m *mockQueries) DeleteStaleVMsForNodes(_ context.Context, arg db.DeleteStaleVMsForNodesParams) (int64, error) {
	m.deleteStaleVMsForNodesCalls = append(m.deleteStaleVMsForNodesCalls, arg)
	return m.deleteStaleVMsForNodesRemoved, nil
}

func (m *mockQueries) DeleteStaleStoragePools(_ context.Context, _ db.DeleteStaleStoragePoolsParams) (int64, error) {
	return 0, nil
}

func (m *mockQueries) UpdateNodeAddress(_ context.Context, _ db.UpdateNodeAddressParams) error {
	return nil
}

func (m *mockQueries) UpdateClusterQuorate(_ context.Context, _ db.UpdateClusterQuorateParams) error {
	return nil
}

func (m *mockQueries) SetClusterPVEClusterID(_ context.Context, arg db.SetClusterPVEClusterIDParams) error {
	m.clusterIDMu.Lock()
	defer m.clusterIDMu.Unlock()
	m.clusterIDWrites = append(m.clusterIDWrites, arg)
	return nil
}

// SetVMIdentity writes only a change, as the real UPDATE's IS DISTINCT FROM does.
func (m *mockQueries) SetVMIdentity(_ context.Context, arg db.SetVMIdentityParams) (int64, error) {
	m.identityWrites = append(m.identityWrites, arg)
	key := fmt.Sprintf("%s:%d", arg.ClusterID, arg.Vmid)
	vm, ok := m.vms[key]
	if !ok || (vm.Uid == arg.Uid && vm.Rtime == arg.Rtime && vm.LockState == arg.LockState) {
		return 0, nil
	}
	vm.Uid, vm.Rtime, vm.LockState = arg.Uid, arg.Rtime, arg.LockState
	m.vms[key] = vm
	return 1, nil
}

func (m *mockQueries) SetClusterTokenExpiry(_ context.Context, arg db.SetClusterTokenExpiryParams) error {
	m.tokenExpiryMu.Lock()
	defer m.tokenExpiryMu.Unlock()
	m.tokenExpiries = append(m.tokenExpiries, arg)
	return nil
}

func (m *mockQueries) UpsertReplicationJob(_ context.Context, arg db.UpsertReplicationJobParams) error {
	m.replicationUpserts = append(m.replicationUpserts, arg)
	return m.replicationUpsertErr
}

func (m *mockQueries) DeleteStaleReplicationJobs(_ context.Context, _ uuid.UUID) error {
	m.deleteStaleReplicationCalls++
	return nil
}

// PBS mock methods (no-op stubs for interface compliance).
func (m *mockQueries) ListActivePBSServers(_ context.Context) ([]db.PbsServer, error) {
	return m.pbsServers, nil
}

func (m *mockQueries) UpsertPBSSnapshot(_ context.Context, arg db.UpsertPBSSnapshotParams) (db.PbsSnapshot, error) {
	if m.pbsSnapshotUpsertErrFor != "" && arg.Datastore == m.pbsSnapshotUpsertErrFor {
		return db.PbsSnapshot{}, errors.New("snapshot not written")
	}
	m.pbsMu.Lock()
	defer m.pbsMu.Unlock()
	m.pbsSnapshots = append(m.pbsSnapshots, arg)
	return db.PbsSnapshot{}, nil
}

func (m *mockQueries) SetPBSServerServedFingerprint(_ context.Context, arg db.SetPBSServerServedFingerprintParams) error {
	m.pbsMu.Lock()
	defer m.pbsMu.Unlock()
	m.pbsServed = append(m.pbsServed, arg)
	return nil
}

func (m *mockQueries) SetClusterCertificateError(_ context.Context, arg db.SetClusterCertificateErrorParams) error {
	m.pbsMu.Lock()
	defer m.pbsMu.Unlock()
	m.certificateErrors = append(m.certificateErrors, arg.CertificateError)
	return nil
}

func (m *mockQueries) SetPBSServerInstanceID(_ context.Context, arg db.SetPBSServerInstanceIDParams) error {
	m.pbsMu.Lock()
	defer m.pbsMu.Unlock()
	m.pbsInstanceIDs = append(m.pbsInstanceIDs, arg)
	return nil
}

func (m *mockQueries) UpsertPBSSyncJob(_ context.Context, arg db.UpsertPBSSyncJobParams) (db.PbsSyncJob, error) {
	m.pbsMu.Lock()
	defer m.pbsMu.Unlock()
	m.pbsSyncJobsFor = append(m.pbsSyncJobsFor, arg.PbsServerID)
	m.pbsSyncJobRows = append(m.pbsSyncJobRows, arg)
	return db.PbsSyncJob{}, m.pbsSyncJobUpsertErr
}

func (m *mockQueries) UpsertPBSVerifyJob(_ context.Context, arg db.UpsertPBSVerifyJobParams) (db.PbsVerifyJob, error) {
	m.pbsMu.Lock()
	defer m.pbsMu.Unlock()
	m.pbsVerifyJobRows = append(m.pbsVerifyJobRows, arg)
	return db.PbsVerifyJob{}, nil
}

func (m *mockQueries) DeleteStalePBSSnapshots(_ context.Context, arg db.DeleteStalePBSSnapshotsParams) error {
	m.pbsMu.Lock()
	defer m.pbsMu.Unlock()
	m.pbsSnapshotPrunes = append(m.pbsSnapshotPrunes, fmt.Sprintf("unlistable %s namespaces %v kept %s",
		arg.Unlistable, arg.NamespacesUnlisted, arg.Kept))
	if len(arg.Unavailable) > 0 {
		m.pbsSnapshotPrunes[len(m.pbsSnapshotPrunes)-1] += fmt.Sprintf(" unavailable %v", arg.Unavailable)
	}
	return nil
}

func (m *mockQueries) DeleteStalePBSSyncJobs(_ context.Context, arg db.DeleteStalePBSSyncJobsParams) error {
	m.pbsMu.Lock()
	defer m.pbsMu.Unlock()
	m.pbsSyncJobPrunes++
	m.pbsSyncJobKept = arg.Kept
	return nil
}

func (m *mockQueries) DeleteStalePBSVerifyJobs(_ context.Context, _ db.DeleteStalePBSVerifyJobsParams) error {
	m.pbsMu.Lock()
	defer m.pbsMu.Unlock()
	m.pbsVerifyJobPrunes++
	return nil
}

func (m *mockQueries) InsertAuditLog(_ context.Context, arg db.InsertAuditLogParams) error {
	m.auditLogs = append(m.auditLogs, arg)
	return nil
}

func (m *mockQueries) InsertAuditLogWithSource(_ context.Context, arg db.InsertAuditLogWithSourceParams) error {
	m.auditWithSourceCalls = append(m.auditWithSourceCalls, arg)
	return nil
}

func (m *mockQueries) GetTaskSyncState(_ context.Context, _ uuid.UUID) (int64, error) {
	return 0, errors.New("no sync state")
}

func (m *mockQueries) UpsertTaskSyncState(_ context.Context, arg db.UpsertTaskSyncStateParams) error {
	m.upsertTaskSyncCalls = append(m.upsertTaskSyncCalls, arg)
	return nil
}

func (m *mockQueries) ListExistingTaskHistoryUPIDs(_ context.Context, upids []string) ([]string, error) {
	if m.taskHistUPIDErr != nil {
		return nil, m.taskHistUPIDErr
	}
	var out []string
	for _, u := range upids {
		if m.existingTaskUPIDs[u] {
			out = append(out, u)
		}
	}
	return out, nil
}

func (m *mockQueries) ListExistingAuditLogUPIDs(_ context.Context, arg db.ListExistingAuditLogUPIDsParams) ([]string, error) {
	m.auditUPIDClusters = append(m.auditUPIDClusters, arg.ClusterID)
	var out []string
	for _, u := range arg.Upids {
		if m.existingAuditUPIDs[u] {
			out = append(out, u)
		}
	}
	return out, nil
}

func (m *mockQueries) LinkSDNApplyNodeTasks(_ context.Context, arg db.LinkSDNApplyNodeTasksParams) (int64, error) {
	m.sdnApplyLinks = append(m.sdnApplyLinks, arg)
	return 0, nil
}

func (m *mockQueries) LinkMigrationTargetStarts(_ context.Context, arg db.LinkMigrationTargetStartsParams) (int64, error) {
	m.linkCalls, m.linkSince = append(m.linkCalls, "target starts"), append(m.linkSince, arg.Since)
	if m.onLink != nil {
		m.onLink()
	}
	return m.linkCount, nil
}

func (m *mockQueries) LinkHAWorkerTasks(_ context.Context, arg db.LinkHAWorkerTasksParams) (int64, error) {
	m.linkCalls, m.linkSince = append(m.linkCalls, "ha workers"), append(m.linkSince, arg.Since)
	if m.onLink != nil {
		m.onLink()
	}
	return m.linkCount, nil
}

func (m *mockQueries) ListCrossClusterMigrationUPIDs(_ context.Context, upids []string) ([]string, error) {
	if m.crossClusterUPIDErr != nil {
		return nil, m.crossClusterUPIDErr
	}
	var out []string
	for _, u := range upids {
		if m.crossClusterUPIDs[u] {
			out = append(out, u)
		}
	}
	return out, nil
}

func (m *mockQueries) InsertExternalTaskHistory(_ context.Context, arg db.InsertExternalTaskHistoryParams) error {
	m.externalTaskCalls = append(m.externalTaskCalls, arg)
	return nil
}

func (m *mockQueries) ListRunningTaskHistoryByCluster(_ context.Context, _ uuid.UUID) ([]db.TaskHistory, error) {
	return m.runningTasks, nil
}

func (m *mockQueries) ListRunningPBSTaskHistory(context.Context, db.ListRunningPBSTaskHistoryParams) ([]db.TaskHistory, error) {
	return m.runningPBS, nil
}

func (m *mockQueries) InsertExternalPBSTaskHistory(_ context.Context, arg db.InsertExternalPBSTaskHistoryParams) (int64, error) {
	m.pbsExternal = append(m.pbsExternal, arg)
	return 1, nil
}

func (m *mockQueries) PreviousPBSJobRunFailed(context.Context, db.PreviousPBSJobRunFailedParams) (bool, error) {
	return m.pbsPrevFailed, nil
}

func (m *mockQueries) ShowFailedRoutinePBSTask(_ context.Context, arg db.ShowFailedRoutinePBSTaskParams) error {
	m.pbsShowFailed = append(m.pbsShowFailed, arg)
	return nil
}

func (m *mockQueries) ReconcileTaskHistory(_ context.Context, arg db.ReconcileTaskHistoryParams) (int64, error) {
	m.reconcileCalls = append(m.reconcileCalls, arg)
	return 1, nil
}

func (m *mockQueries) DetachPortalMachineOfDestroyedGuest(_ context.Context, arg db.DetachPortalMachineOfDestroyedGuestParams) (uuid.UUID, error) {
	m.portalDetaches = append(m.portalDetaches, arg)
	if m.portalRecord == uuid.Nil {
		return uuid.Nil, pgx.ErrNoRows
	}
	return m.portalRecord, nil
}

func (m *mockQueries) RecordPortalRestoreTaskEnd(_ context.Context, arg db.RecordPortalRestoreTaskEndParams) (db.RecordPortalRestoreTaskEndRow, error) {
	m.portalEnds = append(m.portalEnds, arg)
	if m.portalRestore == uuid.Nil {
		return db.RecordPortalRestoreTaskEndRow{}, pgx.ErrNoRows
	}
	return db.RecordPortalRestoreTaskEndRow{ID: m.portalRestore, Outcome: m.portalOutcome}, nil
}

func (m *mockQueries) MarkPortalMachineRestored(_ context.Context, arg db.MarkPortalMachineRestoredParams) ([]uuid.UUID, error) {
	m.portalReviews = append(m.portalReviews, arg)
	if m.portalRecord == uuid.Nil {
		return nil, nil
	}
	return []uuid.UUID{m.portalRecord}, nil
}

func (m *mockQueries) FillBlankPortalMachineNames(_ context.Context, arg db.FillBlankPortalMachineNamesParams) (int64, error) {
	m.portalNames = append(m.portalNames, arg)
	return 0, nil
}

func (m *mockQueries) ShowFailedRoutineTask(_ context.Context, arg db.ShowFailedRoutineTaskParams) error {
	m.showFailed = append(m.showFailed, arg)
	return m.showFailedErr
}

func (m *mockQueries) MarkClusterObjectBaseline(_ context.Context, arg db.MarkClusterObjectBaselineParams) error {
	m.baselineMarks = append(m.baselineMarks, arg)
	return nil
}

func (m *mockQueries) GetClusterObjectReading(_ context.Context, arg db.GetClusterObjectReadingParams) (db.GetClusterObjectReadingRow, error) {
	if m.readingLoadErr != nil {
		return db.GetClusterObjectReadingRow{}, m.readingLoadErr
	}
	saved, ok := m.readings[arg.ClusterID.String()+"/"+arg.ResourceType]
	if !ok {
		return db.GetClusterObjectReadingRow{}, pgx.ErrNoRows
	}
	return db.GetClusterObjectReadingRow{Reading: saved.Reading, LastReadAt: saved.ReadAt}, nil
}

func (m *mockQueries) SaveClusterObjectReading(_ context.Context, arg db.SaveClusterObjectReadingParams) error {
	if m.readingSaveErr != nil {
		return m.readingSaveErr
	}
	if m.readings == nil {
		m.readings = map[string]db.SaveClusterObjectReadingParams{}
	}
	m.readings[arg.ClusterID.String()+"/"+arg.ResourceType] = arg
	return nil
}

func (m *mockQueries) InsertClusterObjectChange(_ context.Context, arg db.InsertClusterObjectChangeParams) error {
	m.objectChanges = append(m.objectChanges, arg)
	return nil
}

func (m *mockQueries) ClassifyClusterObjectChanges(_ context.Context, arg db.ClassifyClusterObjectChangesParams) (int64, error) {
	m.classifyObjectCalls = append(m.classifyObjectCalls, arg)
	return 0, nil
}

func (m *mockQueries) ListRealmSyncTasks(_ context.Context, _ db.ListRealmSyncTasksParams) ([]db.ListRealmSyncTasksRow, error) {
	return m.realmSyncTasks, nil
}

func (m *mockQueries) ClassifyObservedChanges(_ context.Context, arg db.ClassifyObservedChangesParams) (int64, error) {
	m.classifyObserved = append(m.classifyObserved, arg)
	if len(m.classifyErrs) > 0 {
		err := m.classifyErrs[0]
		m.classifyErrs = m.classifyErrs[1:]
		return 0, err
	}
	return 0, nil
}

func (m *mockQueries) ClassifyGlobalObjectChanges(_ context.Context, _ db.ClassifyGlobalObjectChangesParams) (int64, error) {
	m.pbsMu.Lock()
	defer m.pbsMu.Unlock()
	m.classifyGlobalObs++
	return 0, nil
}

func (m *mockQueries) ShowUnclassifiedObservedChanges(context.Context, time.Time) (int64, error) {
	m.observed.mu.Lock()
	defer m.observed.mu.Unlock()
	m.observed.shown++
	return 0, nil
}

func (m *mockQueries) MarkPBSJobBaseline(_ context.Context, arg db.MarkPBSJobBaselineParams) error {
	m.pbsMu.Lock()
	defer m.pbsMu.Unlock()
	m.pbsJobBaselines = append(m.pbsJobBaselines, arg)
	return nil
}

func (m *mockQueries) ClassifyGuestStatusChanges(_ context.Context, arg db.ClassifyGuestStatusChangesParams) (int64, error) {
	m.classifyCalls = append(m.classifyCalls, arg)
	return 0, nil
}

func (m *mockQueries) AbandonUnreadBackupJobs(_ context.Context, arg db.AbandonUnreadBackupJobsParams) (int64, error) {
	m.abandonBackupCalls = append(m.abandonBackupCalls, arg)
	return 0, nil
}

func (m *mockQueries) ListUnreadBackupJobs(_ context.Context, arg db.ListUnreadBackupJobsParams) ([]db.ListUnreadBackupJobsRow, error) {
	m.listBackupCalls = append(m.listBackupCalls, arg)
	return m.unreadBackupJobs, nil
}

func (m *mockQueries) RecordBackupJobLog(_ context.Context, arg db.RecordBackupJobLogParams) error {
	m.backupJobRecords = append(m.backupJobRecords, arg)
	if m.backupRecordFails > 0 {
		m.backupRecordFails--
		return fmt.Errorf("record backup job log: injected failure")
	}
	return nil
}

func (m *mockQueries) GetVMByClusterAndVmid(_ context.Context, _ db.GetVMByClusterAndVmidParams) (db.Vm, error) {
	return db.Vm{}, fmt.Errorf("not found")
}

func (m *mockQueries) ListNodesByCluster(_ context.Context, clusterID uuid.UUID) ([]db.Node, error) {
	// Failover tests pin an explicit candidate list; otherwise derive from
	// the stateful node map so pre/post-sync snapshots see upserts.
	if m.nodesByCluster != nil {
		return m.nodesByCluster, nil
	}
	var nodes []db.Node
	for _, n := range m.nodes {
		if n.ClusterID == clusterID {
			nodes = append(nodes, n)
		}
	}
	return nodes, nil
}

func (m *mockQueries) UpdateClusterPVEVersion(_ context.Context, _ db.UpdateClusterPVEVersionParams) error {
	return nil
}

func (m *mockQueries) UpsertNodeDisks(_ context.Context, _ db.UpsertNodeDisksParams) error {
	return nil
}

func (m *mockQueries) DeleteStaleNodeDisks(_ context.Context, _ db.DeleteStaleNodeDisksParams) error {
	return nil
}

func (m *mockQueries) UpsertNodeNetworkInterfaces(_ context.Context, _ db.UpsertNodeNetworkInterfacesParams) error {
	return nil
}

func (m *mockQueries) DeleteStaleNodeNetworkInterfaces(_ context.Context, _ db.DeleteStaleNodeNetworkInterfacesParams) error {
	return nil
}

func (m *mockQueries) UpsertNodePCIDevices(_ context.Context, _ db.UpsertNodePCIDevicesParams) error {
	return nil
}

func (m *mockQueries) DeleteStaleNodePCIDevices(_ context.Context, _ db.DeleteStaleNodePCIDevicesParams) error {
	return nil
}

// --- Test helpers ---

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
}

func jsonResponse(w http.ResponseWriter, data interface{}) {
	raw, _ := json.Marshal(data)
	resp := map[string]json.RawMessage{"data": raw}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func newTestServer(t *testing.T, routes map[string]http.HandlerFunc) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	for pattern, handler := range routes {
		mux.HandleFunc(pattern, handler)
	}
	return httptest.NewServer(mux)
}

func makeCluster(t *testing.T, serverURL string) db.Cluster {
	t.Helper()
	encrypted, err := crypto.Encrypt("secret-token-value", testEncryptionKey)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	return db.Cluster{
		ID:                   uuid.New(),
		Name:                 "test-cluster",
		ApiUrl:               serverURL,
		TokenID:              "user@pam!test",
		TokenSecretEncrypted: encrypted,
		TlsFingerprint:       "",
		SyncIntervalSeconds:  30,
		IsActive:             true,
	}
}

func newTestSyncer(queries SyncQueries) *Syncer {
	return &Syncer{
		queries:       queries,
		encryptionKey: testEncryptionKey,
		clientFactory: DefaultClientFactory,
		logger:        testLogger(),
	}
}

// --- Tests ---

func TestSyncCluster_Success(t *testing.T) {
	balloon := &proxmox.BalloonInfo{TotalMem: json.RawMessage("8217534464"), FreeMem: json.RawMessage("3922567168")}
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeListEntry{
				{Node: "pve1", Status: "online", CPU: 0.25, MaxCPU: 8, MaxMem: 17179869184, MaxDisk: 107374182400, Uptime: 86400, SSLFingerprint: "abc123"},
				{Node: "pve2", Status: "online", MaxCPU: 16, MaxMem: 34359738368, MaxDisk: 214748364800, Uptime: 172800},
			})
		},
		"/api2/json/nodes/pve1/status": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, proxmox.NodeStatus{
				Node:       "pve1",
				PVEVersion: "pve-manager/8.1.3",
				CPUInfo:    proxmox.CPUInfo{CPUs: 8},
				CPU:        0, // a fresh pveproxy worker's first answer; the list's 0.25 is the reading
				Memory:     proxmox.Memory{Total: 17179869184, Used: 8589934592},
				RootFS:     proxmox.RootFS{Total: 107374182400},
			})
		},
		"/api2/json/nodes/pve2/status": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, proxmox.NodeStatus{
				Node:       "pve2",
				PVEVersion: "pve-manager/8.1.3",
				CPUInfo:    proxmox.CPUInfo{CPUs: 16},
				CPU:        0.10,
				Memory:     proxmox.Memory{Total: 34359738368, Used: 17179869184},
				RootFS:     proxmox.RootFS{Total: 214748364800},
			})
		},
		"/api2/json/nodes/pve1/qemu": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.VirtualMachine{
				{VMID: 100, Name: "web-server", Status: "running", CPUs: 4, MaxMem: 4294967296, MaxDisk: 53687091200, Uptime: 3600,
					CPU: 0.5, Mem: 2147483648, NetIn: 1000, NetOut: 2000, DiskRead: 3000, DiskWrite: 4000},
			})
		},
		"/api2/json/nodes/pve2/qemu": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.VirtualMachine{
				{VMID: 101, Name: "db-server", Status: "running", QMPStatus: "io-error", CPUs: 8, MaxMem: 8589934592, MaxDisk: 107374182400, Template: 0,
					CPU: 0.8, Mem: 4294967296, NetIn: 5000, NetOut: 6000, DiskRead: 7000, DiskWrite: 8000,
					BalloonInfo: balloon},
			})
		},
		"/api2/json/nodes/pve1/lxc": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.Container{
				{VMID: 200, Name: "dns-ct", Status: "running", Lock: "backup", CPUs: 1, MaxMem: 536870912, MaxDisk: 10737418240,
					CPU: 0.1, Mem: 268435456, NetIn: 500, NetOut: 600, DiskRead: 700, DiskWrite: 800},
			})
		},
		"/api2/json/nodes/pve2/lxc": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.Container{})
		},
		"/api2/json/nodes/pve1/storage": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.StoragePool{
				{Storage: "local", Type: "dir", Content: "images,rootdir", Active: 1, Enabled: 1, Total: 107374182400, Used: 21474836480, Avail: 85899345920},
			})
		},
		"/api2/json/nodes/pve2/storage": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.StoragePool{
				{Storage: "local-lvm", Type: "lvmthin", Content: "images", Active: 1, Enabled: 1, Shared: 0, Total: 214748364800, Used: 42949672960, Avail: 171798691840},
			})
		},
		// pvestatd's figure, which lags: the list's live 0.5 is the reading.
		"/api2/json/cluster/resources": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.ClusterResource{{Type: "qemu", VMID: 100, CPU: 0.9}})
		},
		// Both nodes list their tasks, so the pass's task ingest is complete.
		"/api2/json/nodes/pve1/tasks": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeTask{})
		},
		"/api2/json/nodes/pve2/tasks": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeTask{})
		},
	})
	defer srv.Close()

	mq := newMockQueries()
	syncer := newTestSyncer(mq)
	cluster := makeCluster(t, srv.URL)

	result, err := syncer.SyncCluster(context.Background(), cluster)
	if err != nil {
		t.Fatalf("SyncCluster: %v", err)
	}

	// Verify nodes.
	if len(mq.upsertNodeCalls) != 2 {
		t.Fatalf("expected 2 node upserts, got %d", len(mq.upsertNodeCalls))
	}
	if mq.upsertNodeCalls[0].Name != "pve1" {
		t.Errorf("node[0].Name = %q, want %q", mq.upsertNodeCalls[0].Name, "pve1")
	}
	if mq.upsertNodeCalls[0].PveVersion != "pve-manager/8.1.3" {
		t.Errorf("node[0].PveVersion = %q, want %q", mq.upsertNodeCalls[0].PveVersion, "pve-manager/8.1.3")
	}
	if mq.upsertNodeCalls[0].CpuCount != 8 {
		t.Errorf("node[0].CpuCount = %d, want 8", mq.upsertNodeCalls[0].CpuCount)
	}
	if mq.upsertNodeCalls[1].Name != "pve2" {
		t.Errorf("node[1].Name = %q, want %q", mq.upsertNodeCalls[1].Name, "pve2")
	}

	// Verify VMs: 2 QEMU + 1 LXC = 3.
	if len(mq.upsertVMCalls) != 3 {
		t.Fatalf("expected 3 VM upserts, got %d", len(mq.upsertVMCalls))
	}
	// First VM on pve1: QEMU 100.
	if mq.upsertVMCalls[0].Vmid != 100 || mq.upsertVMCalls[0].Type != "qemu" {
		t.Errorf("vm[0]: vmid=%d type=%q, want vmid=100 type=qemu", mq.upsertVMCalls[0].Vmid, mq.upsertVMCalls[0].Type)
	}
	// LXC container on pve1.
	if mq.upsertVMCalls[1].Vmid != 200 || mq.upsertVMCalls[1].Type != "lxc" {
		t.Errorf("vm[1]: vmid=%d type=%q, want vmid=200 type=lxc", mq.upsertVMCalls[1].Vmid, mq.upsertVMCalls[1].Type)
	}
	// A container's config lock is stored like a VM's.
	if got := mq.upsertVMCalls[1].LockState; got != "backup" {
		t.Errorf("vm[1]: lock_state=%q, want backup", got)
	}
	// QEMU 101 on pve2.
	if mq.upsertVMCalls[2].Vmid != 101 || mq.upsertVMCalls[2].Type != "qemu" {
		t.Errorf("vm[2]: vmid=%d type=%q, want vmid=101 type=qemu", mq.upsertVMCalls[2].Vmid, mq.upsertVMCalls[2].Type)
	}
	// Paused on a write error: still "running", with QEMU's state beside it.
	if got := mq.upsertVMCalls[2]; got.Status != "running" || got.RunState != "io-error" {
		t.Errorf("vm[2]: status=%q run_state=%q, want running/io-error", got.Status, got.RunState)
	}

	// Verify storage.
	if len(mq.upsertStorageCalls) != 2 {
		t.Fatalf("expected 2 storage upserts, got %d", len(mq.upsertStorageCalls))
	}
	// The two nodes' lists are read side by side, so their rows land in no order.
	slices.SortFunc(mq.upsertStorageCalls, func(a, b db.UpsertStoragePoolParams) int { return cmp.Compare(a.Storage, b.Storage) })
	if mq.upsertStorageCalls[0].Storage != "local" {
		t.Errorf("storage[0] = %q, want %q", mq.upsertStorageCalls[0].Storage, "local")
	}
	if !mq.upsertStorageCalls[0].Active {
		t.Error("storage[0].Active should be true")
	}

	// Verify metric result.
	if result == nil {
		t.Fatal("expected non-nil metric result")
	}
	if len(result.NodeMetrics) != 2 {
		t.Fatalf("expected 2 node metrics, got %d", len(result.NodeMetrics))
	}
	if len(result.VMMetrics) != 3 {
		t.Fatalf("expected 3 VM metrics, got %d", len(result.VMMetrics))
	}

	// Verify pve1 node metrics.
	nm1 := result.NodeMetrics[0]
	if nm1.CPUUsage != 0.25 {
		t.Errorf("pve1 CPUUsage = %f, want 0.25", nm1.CPUUsage)
	}
	if nm1.MemUsed != 8589934592 {
		t.Errorf("pve1 MemUsed = %d, want 8589934592", nm1.MemUsed)
	}
	if nm1.MemTotal != 17179869184 {
		t.Errorf("pve1 MemTotal = %d, want 17179869184", nm1.MemTotal)
	}
	// pve1 disk I/O = VM 100 (3000/4000) + CT 200 (700/800) = 3700/4800.
	if nm1.DiskRead != 3700 {
		t.Errorf("pve1 DiskRead = %d, want 3700", nm1.DiskRead)
	}
	if nm1.DiskWrite != 4800 {
		t.Errorf("pve1 DiskWrite = %d, want 4800", nm1.DiskWrite)
	}
	// pve1 net I/O = VM 100 (1000/2000) + CT 200 (500/600) = 1500/2600.
	if nm1.NetIn != 1500 {
		t.Errorf("pve1 NetIn = %d, want 1500", nm1.NetIn)
	}
	if nm1.NetOut != 2600 {
		t.Errorf("pve1 NetOut = %d, want 2600", nm1.NetOut)
	}

	// Verify pve2 node metrics.
	nm2 := result.NodeMetrics[1]
	if nm2.CPUUsage != 0.10 {
		t.Errorf("pve2 CPUUsage = %f, want 0.10", nm2.CPUUsage)
	}
	if nm2.DiskRead != 7000 {
		t.Errorf("pve2 DiskRead = %d, want 7000", nm2.DiskRead)
	}
	if nm2.NetIn != 5000 {
		t.Errorf("pve2 NetIn = %d, want 5000", nm2.NetIn)
	}

	// Verify VM metric snapshots have correct CPU values.
	if result.VMMetrics[0].CPUUsage != 0.5 {
		t.Errorf("VM 100 CPUUsage = %f, want 0.5", result.VMMetrics[0].CPUUsage)
	}
	if result.VMMetrics[1].CPUUsage != 0.1 {
		t.Errorf("CT 200 CPUUsage = %f, want 0.1", result.VMMetrics[1].CPUUsage)
	}
	if result.VMMetrics[2].CPUUsage != 0.8 {
		t.Errorf("VM 101 CPUUsage = %f, want 0.8", result.VMMetrics[2].CPUUsage)
	}
	// Whose memory figure each reading is: VM 100 has no balloon statistics,
	// VM 101 does, and a container's is always its own.
	for i, want := range []bool{false, true, true} {
		if got := result.VMMetrics[i].MemGuest; got == nil {
			t.Errorf("VMMetrics[%d].MemGuest = nil, want %v", i, want)
		} else if *got != want {
			t.Errorf("VMMetrics[%d].MemGuest = %v, want %v", i, *got, want)
		}
	}

	// The pass classifies the cluster's settled status changes, once, and only
	// those older than the settle window: a younger one may still be waiting
	// for its task to be ingested. (TestSyncCluster_VMMigration's nodes list no
	// tasks, and that pass decides nothing on them.)
	if len(mq.classifyCalls) != 1 || mq.classifyCalls[0].ClusterID != cluster.ID ||
		!slices.Equal(mq.classifyCalls[0].ListedNodes, []string{"pve1", "pve2"}) || len(mq.classifyCalls[0].OfflineNodes) != 0 {
		t.Fatalf("status change classification calls = %+v, want one for cluster %s, nodes pve1 and pve2",
			mq.classifyCalls, cluster.ID)
	}
	if age := time.Since(mq.classifyCalls[0].SettledBefore); age < statusChangeSettle || age > statusChangeSettle+time.Minute {
		t.Errorf("classified changes settled before %v ago, want %v", age, statusChangeSettle)
	}
	if age := time.Since(mq.classifyCalls[0].GiveUpBefore); age < statusChangeGiveUp || age > statusChangeGiveUp+time.Minute {
		t.Errorf("gave up on unlisted nodes' changes after %v, want %v", age, statusChangeGiveUp)
	}
	// The same pass decides the changes to the cluster page's objects, on the
	// same terms.
	if len(mq.classifyObjectCalls) != 1 || mq.classifyObjectCalls[0].ClusterID != cluster.ID ||
		!slices.Equal(mq.classifyObjectCalls[0].ListedNodes, []string{"pve1", "pve2"}) {
		t.Errorf("object change classification calls = %+v, want one for cluster %s, nodes pve1 and pve2",
			mq.classifyObjectCalls, cluster.ID)
	}
	// And the edits the observer found, both online nodes having listed.
	if len(mq.classifyObserved) != 1 || mq.classifyObserved[0].ClusterID != cluster.ID || !mq.classifyObserved[0].AllNodesListed {
		t.Errorf("observed change classification calls = %+v, want one for cluster %s with every node listed",
			mq.classifyObserved, cluster.ID)
	}
	// A handed-over machine with a blank name takes its guest's from this pass, never a Proxmox default.
	if want := (db.FillBlankPortalMachineNamesParams{ClusterID: cluster.ID, DefaultName: portal.DefaultNamePattern}); !slices.Equal(mq.portalNames, []db.FillBlankPortalMachineNamesParams{want}) {
		t.Errorf("portal name fills = %+v, want one for cluster %s", mq.portalNames, cluster.ID)
	}
}

func TestSyncCluster_VMMigration(t *testing.T) {
	// VM 100 is on pve1 in first sync, then moves to pve2 in second sync.
	callCount := 0
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeListEntry{
				{Node: "pve1", Status: "online", MaxCPU: 8, MaxMem: 17179869184, MaxDisk: 107374182400},
				{Node: "pve2", Status: "online", MaxCPU: 16, MaxMem: 34359738368, MaxDisk: 214748364800},
			})
		},
		"/api2/json/nodes/pve1/status": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, proxmox.NodeStatus{Node: "pve1", CPUInfo: proxmox.CPUInfo{CPUs: 8}, Memory: proxmox.Memory{Total: 17179869184}, RootFS: proxmox.RootFS{Total: 107374182400}})
		},
		"/api2/json/nodes/pve2/status": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, proxmox.NodeStatus{Node: "pve2", CPUInfo: proxmox.CPUInfo{CPUs: 16}, Memory: proxmox.Memory{Total: 34359738368}, RootFS: proxmox.RootFS{Total: 214748364800}})
		},
		"/api2/json/nodes/pve1/qemu": func(w http.ResponseWriter, _ *http.Request) {
			callCount++
			if callCount <= 1 {
				// First sync: VM on pve1.
				jsonResponse(w, []proxmox.VirtualMachine{
					{VMID: 100, Name: "web-server", Status: "running", CPUs: 4, MaxMem: 4294967296},
				})
			} else {
				// Second sync: VM migrated away.
				jsonResponse(w, []proxmox.VirtualMachine{})
			}
		},
		"/api2/json/nodes/pve2/qemu": func(w http.ResponseWriter, _ *http.Request) {
			if callCount <= 1 {
				jsonResponse(w, []proxmox.VirtualMachine{})
			} else {
				// Second sync: VM now on pve2.
				jsonResponse(w, []proxmox.VirtualMachine{
					{VMID: 100, Name: "web-server", Status: "running", CPUs: 4, MaxMem: 4294967296},
				})
			}
		},
		"/api2/json/nodes/pve1/lxc": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.Container{})
		},
		"/api2/json/nodes/pve2/lxc": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.Container{})
		},
		"/api2/json/nodes/pve1/storage": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.StoragePool{})
		},
		"/api2/json/nodes/pve2/storage": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.StoragePool{})
		},
	})
	defer srv.Close()

	mq := newMockQueries()
	syncer := newTestSyncer(mq)
	cluster := makeCluster(t, srv.URL)

	// First sync.
	_, err := syncer.SyncCluster(context.Background(), cluster)
	if err != nil {
		t.Fatalf("first sync: %v", err)
	}

	firstNodeID := mq.upsertVMCalls[0].NodeID

	// Second sync (VM migrated to pve2).
	_, err = syncer.SyncCluster(context.Background(), cluster)
	if err != nil {
		t.Fatalf("second sync: %v", err)
	}

	// The last upsert for VMID 100 should have a different NodeID.
	var lastVMCall db.UpsertVMParams
	for _, call := range mq.upsertVMCalls {
		if call.Vmid == 100 {
			lastVMCall = call
		}
	}

	if lastVMCall.NodeID == firstNodeID {
		t.Error("VM should have migrated to a different node_id after second sync")
	}

	// Neither node lists its tasks here, so neither pass may decide a change on
	// them yet — only one that has waited a day (ClassifyGuestStatusChanges).
	for _, call := range mq.classifyCalls {
		if len(call.ListedNodes) != 0 {
			t.Errorf("classified changes on nodes whose tasks were not listed: %+v", call)
		}
	}
}

// A storage deleted between a pass's list read and its upsert has had its rows
// removed by the delete handler; the upsert must not bring one back for the
// stale-prune grace window. A storage that is still there is kept.
func TestSyncStorageDropsARowDeletedDuringThePass(t *testing.T) {
	t.Parallel()
	pool := proxmox.StoragePool{Storage: "store01", Type: "dir", Active: 1, Enabled: 1}
	tests := []struct {
		name      string
		reread    []proxmox.StoragePool
		wantDrops int
	}{
		{"deleted after the read", []proxmox.StoragePool{}, 1},
		{"still there", []proxmox.StoragePool{pool}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var reads atomic.Int32
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/api2/json/nodes/pve-01/storage": func(w http.ResponseWriter, _ *http.Request) {
					if reads.Add(1) == 1 {
						jsonResponse(w, []proxmox.StoragePool{pool})
						return
					}
					jsonResponse(w, tt.reread)
				},
			})
			defer srv.Close()
			client, err := DefaultClientFactory(srv.URL, "nexara@pve!token", "secret", "")
			if err != nil {
				t.Fatal(err)
			}
			mq := newMockQueries()
			mq.storageUpsertInserts = true
			added, err := newTestSyncer(mq).syncStorage(context.Background(), client, uuid.New(), uuid.New(), "pve-01")
			if err != nil {
				t.Fatal(err)
			}
			// A dropped row still reports a change: a browser may have fetched it.
			if len(mq.deletedStoragePools) != tt.wantDrops || !added {
				t.Errorf("dropped %d rows, added=%v; want %d, true", len(mq.deletedStoragePools), added, tt.wantDrops)
			}
		})
	}
}

func TestSyncCluster_EmptyCluster(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeListEntry{})
		},
	})
	defer srv.Close()

	mq := newMockQueries()
	syncer := newTestSyncer(mq)
	cluster := makeCluster(t, srv.URL)

	result, err := syncer.SyncCluster(context.Background(), cluster)
	if err != nil {
		t.Fatalf("SyncCluster with empty cluster: %v", err)
	}

	if len(mq.upsertNodeCalls) != 0 {
		t.Errorf("expected 0 node upserts, got %d", len(mq.upsertNodeCalls))
	}

	if result == nil {
		t.Fatal("expected non-nil result even for empty cluster")
	}
	if len(result.NodeMetrics) != 0 {
		t.Errorf("expected 0 node metrics, got %d", len(result.NodeMetrics))
	}
}

func TestSyncCluster_AuthFailure(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("permission denied"))
		},
	})
	defer srv.Close()

	mq := newMockQueries()
	syncer := newTestSyncer(mq)
	cluster := makeCluster(t, srv.URL)

	_, err := syncer.SyncCluster(context.Background(), cluster)
	if err == nil {
		t.Fatal("expected error for auth failure")
	}

	if !errors.Is(err, proxmox.ErrForbidden) {
		t.Errorf("expected ErrForbidden wrapped in error, got: %v", err)
	}
}

func TestSyncCluster_PartialNodeFailure(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeListEntry{
				{Node: "pve1", Status: "online", MaxCPU: 8, MaxMem: 17179869184, MaxDisk: 107374182400},
				{Node: "pve2", Status: "online", MaxCPU: 16, MaxMem: 34359738368, MaxDisk: 214748364800},
			})
		},
		// pve1 status works.
		"/api2/json/nodes/pve1/status": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, proxmox.NodeStatus{Node: "pve1", CPUInfo: proxmox.CPUInfo{CPUs: 8}, Memory: proxmox.Memory{Total: 17179869184}, RootFS: proxmox.RootFS{Total: 107374182400}})
		},
		// pve2 status fails — node unreachable.
		"/api2/json/nodes/pve2/status": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("node unreachable"))
		},
		"/api2/json/nodes/pve1/qemu": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.VirtualMachine{
				{VMID: 100, Name: "web-server", Status: "running"},
			})
		},
		"/api2/json/nodes/pve1/lxc": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.Container{})
		},
		"/api2/json/nodes/pve1/storage": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.StoragePool{})
		},
		// pve2 qemu fails.
		"/api2/json/nodes/pve2/qemu": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("node unreachable"))
		},
		"/api2/json/nodes/pve2/lxc": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("node unreachable"))
		},
		"/api2/json/nodes/pve2/storage": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("node unreachable"))
		},
	})
	defer srv.Close()

	mq := newMockQueries()
	syncer := newTestSyncer(mq)
	cluster := makeCluster(t, srv.URL)

	// Should not return an error — partial failure is logged but doesn't fail the cluster sync.
	result, err := syncer.SyncCluster(context.Background(), cluster)
	if err != nil {
		t.Fatalf("SyncCluster with partial failure: %v", err)
	}

	// pve1 should still be synced successfully.
	if len(mq.upsertNodeCalls) != 2 {
		t.Fatalf("expected 2 node upserts (both attempted), got %d", len(mq.upsertNodeCalls))
	}

	// pve1's VM should be synced.
	foundVM100 := false
	for _, call := range mq.upsertVMCalls {
		if call.Vmid == 100 {
			foundVM100 = true
		}
	}
	if !foundVM100 {
		t.Error("expected VM 100 to be synced from pve1")
	}

	// Metric result should have both nodes (pve2 used fallback data).
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if len(result.NodeMetrics) != 2 {
		t.Errorf("expected 2 node metrics, got %d", len(result.NodeMetrics))
	}

	// Stale-VM pruning must exclude pve2's node ID — its VM/CT fetch
	// failed, so we cannot tell which of its VMs are gone vs which we
	// just couldn't see. Pruning it would briefly wipe pve2's inventory
	// in the UI on the next event-driven refetch. Pre-fix this delete
	// ran cluster-wide and caused exactly that flicker on Docker Swarm.
	if len(mq.deleteStaleVMsForNodesCalls) != 1 {
		t.Fatalf("expected 1 stale-VM prune call, got %d", len(mq.deleteStaleVMsForNodesCalls))
	}
	prune := mq.deleteStaleVMsForNodesCalls[0]
	pve1ID := mq.nodes[cluster.ID.String()+":pve1"].ID
	pve2ID := mq.nodes[cluster.ID.String()+":pve2"].ID
	var sawPve1, sawPve2 bool
	for _, id := range prune.NodeIds {
		if id == pve1ID {
			sawPve1 = true
		}
		if id == pve2ID {
			sawPve2 = true
		}
	}
	if !sawPve1 {
		t.Error("prune call should include pve1 (synced successfully)")
	}
	if sawPve2 {
		t.Error("prune call must exclude pve2 (VM fetch failed) — including it would wipe pve2's inventory on the next sync's frontend refetch")
	}
	// The grace window is what lets folder membership survive the brief vms-row
	// churn of a live migration (DRS/rolling/HA) without the guest being pruned
	// and re-discovered. Pin it so a regression that zeroes it can't slip by.
	if prune.GraceSeconds != int32(staleVMGrace.Seconds()) {
		t.Errorf("prune GraceSeconds = %d, want %d (staleVMGrace)", prune.GraceSeconds, int32(staleVMGrace.Seconds()))
	}
	// pve2's guest lists failed, so its disk sums miss its guests: marked.
	for _, nm := range result.NodeMetrics {
		if want := nm.NodeID == pve2ID; nm.DiskUnreported != want {
			t.Errorf("node %v DiskUnreported = %v, want %v", nm.NodeID, nm.DiskUnreported, want)
		}
	}
}

func TestSyncCluster_DecryptFailure(t *testing.T) {
	mq := newMockQueries()
	syncer := &Syncer{
		queries:       mq,
		encryptionKey: testEncryptionKey,
		clientFactory: DefaultClientFactory,
		logger:        testLogger(),
	}

	cluster := db.Cluster{
		ID:                   uuid.New(),
		Name:                 "bad-cluster",
		TokenSecretEncrypted: "not-valid-base64-encrypted-data!!",
	}

	_, err := syncer.SyncCluster(context.Background(), cluster)
	if err == nil {
		t.Fatal("expected error for decrypt failure")
	}
}

func TestSyncAll(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeListEntry{})
		},
	})
	defer srv.Close()

	cluster := makeCluster(t, srv.URL)
	mq := newMockQueries()
	mq.clusters = []db.Cluster{cluster}
	syncer := newTestSyncer(mq)

	var results []*ClusterMetricResult
	syncer.SyncAll(context.Background(), func(r *ClusterMetricResult) {
		results = append(results, r)
	})
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].ClusterID != cluster.ID {
		t.Errorf("result cluster ID = %s, want %s", results[0].ClusterID, cluster.ID)
	}
}

// stuckClient is a cluster whose first call hangs until released, the way a
// node going down mid-request does. Any later call fails at once and counts.
type stuckClient struct {
	ProxmoxClient
	calls   atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (c *stuckClient) hang(ctx context.Context) error {
	if c.calls.Add(1) > 1 {
		return errors.New("stuck cluster asked again")
	}
	close(c.entered)
	select {
	case <-c.release:
	case <-ctx.Done():
	}
	return errors.New("stuck cluster gave up")
}

func (c *stuckClient) GetNodes(ctx context.Context) ([]proxmox.NodeListEntry, error) {
	return nil, c.hang(ctx)
}

func (c *stuckClient) GetClusterResources(ctx context.Context, _ string) ([]proxmox.ClusterResource, error) {
	return nil, c.hang(ctx)
}

// A cluster that hangs held every cluster's next pass for its whole timeout:
// a shut-down cluster froze another's status for up to 30 s, its full sync for
// 2 min. The next pass must sync the others, and leave the stuck one alone.
func TestSyncPasses_AStuckClusterHoldsBackNoOther(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		path  string // what the healthy cluster's pass asks once
		run   func(*Syncer, context.Context, func(*ClusterMetricResult))
		emits bool
	}{
		{"fast", "/api2/json/cluster/resources", func(s *Syncer, ctx context.Context, _ func(*ClusterMetricResult)) {
			s.SyncAllResources(ctx)
		}, false},
		{"full", "/api2/json/version", func(s *Syncer, ctx context.Context, emit func(*ClusterMetricResult)) {
			s.SyncAll(ctx, emit)
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var healthyPasses atomic.Int32
			answer := func(body any) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == tc.path {
						healthyPasses.Add(1)
					}
					jsonResponse(w, body)
				}
			}
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/api2/json/cluster/resources": answer([]proxmox.ClusterResource{{Type: "node", Node: "pve-01", Status: "online"}}),
				"/api2/json/nodes":             answer([]proxmox.NodeListEntry{}),
				"/api2/json/version":           answer(map[string]string{"version": "9.0"}),
			})
			defer srv.Close()
			stuck := makeCluster(t, "https://stuck.example.com")
			healthy := makeCluster(t, srv.URL)
			stuck.Name, healthy.Name = "stuck", "healthy"
			client := &stuckClient{entered: make(chan struct{}), release: make(chan struct{})}
			mq := newMockQueries()
			mq.clusters = []db.Cluster{stuck}
			s := newTestSyncer(mq)
			var log bytes.Buffer
			s.SetTimings(timings.New(slog.New(slog.NewTextHandler(&log, nil)), nil))
			s.clientFactory = func(apiURL, tokenID, secret, fp string) (ProxmoxClient, error) {
				if apiURL == stuck.ApiUrl {
					return client, nil
				}
				return DefaultClientFactory(apiURL, tokenID, secret, fp)
			}
			ctx := context.Background()

			firstDone := make(chan struct{})
			go func() {
				tc.run(s, ctx, func(*ClusterMetricResult) {})
				close(firstDone)
			}()
			<-client.entered
			mq.clusters = []db.Cluster{stuck, healthy}

			var emitted []uuid.UUID
			var mu sync.Mutex
			tc.run(s, ctx, func(r *ClusterMetricResult) {
				mu.Lock()
				defer mu.Unlock()
				emitted = append(emitted, r.ClusterID)
			})
			close(client.release)
			<-firstDone

			s.timings.Log()
			for _, want := range []string{"name=stuck skipped=1 count=1 failed=1", "name=healthy skipped=0 count=1 failed=0"} {
				if !strings.Contains(log.String(), want) {
					t.Errorf("the timings have no %q:\n%s", want, log.String())
				}
			}
			if got := healthyPasses.Load(); got != 1 {
				t.Errorf("the healthy cluster synced %d times while the other hung, want 1", got)
			}
			if got := client.calls.Load(); got != 1 {
				t.Errorf("the stuck cluster was asked %d times, want 1: its running pass was not skipped", got)
			}
			if tc.emits && !slices.Equal(emitted, []uuid.UUID{healthy.ID}) {
				t.Errorf("emitted %v, want the healthy cluster's result alone", emitted)
			}
			// A slot its finished pass kept would skip that cluster for good.
			tc.run(s, ctx, func(*ClusterMetricResult) {})
			if got := client.calls.Load(); got != 2 {
				t.Errorf("after its pass ended the stuck cluster was asked %d times, want 2", got)
			}
		})
	}
}

// A pass asks nothing of a node the listing reports offline: pveproxy forwards
// each /nodes/{node}/… call to it, and on a node that is down each waited out
// the forward, enough to run the pass out of its deadline. Its row is still
// written from the listing, Ceph is read from another node and its unread tasks
// hold the watermark back; a node listed "unknown", usually up, is still read.
func TestSyncCluster_AsksNothingOfAnOfflineNode(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	asked := map[string][]string{}
	record := func(node string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			asked[node] = append(asked[node], r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeListEntry{{Node: "pve-02", Status: "offline", MaxCPU: 8},
				{Node: "pve-01", Status: "online"}, {Node: "pve-03", Status: "unknown"}})
		},
		"/api2/json/nodes/pve-02/": record("pve-02"),
		"/api2/json/nodes/pve-03/": record("pve-03"),
		"/api2/json/nodes/pve-03/tasks": func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			asked["pve-03"] = append(asked["pve-03"], r.URL.Path)
			jsonResponse(w, []proxmox.NodeTask{}) // so only the offline node holds the watermark back
		},
		"/api2/json/nodes/pve-01/ceph/status": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, proxmox.CephStatus{Health: proxmox.CephHealth{Status: "HEALTH_OK"}})
		},
		"/api2/json/nodes/pve-01/tasks": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeTask{{UPID: "UPID:pve-01:00000001:00000001:00000001:qmstart:100:root@pam:",
				Type: "qmstart", ID: "100", User: "root@pam", Status: "OK", StartTime: time.Now().Unix()}})
		},
	})
	defer srv.Close()
	mq := newMockQueries()
	unknownTask := "UPID:pve-03:00000004:00000004:00000004:qmstart:102:root@pam:"
	mq.runningTasks = []db.TaskHistory{runningRow("UPID:pve-02:00000002:00000002:00000002:qmstart:101:root@pam:", time.Now()),
		runningRow(unknownTask, time.Now())}
	mq.realmSyncTasks = []db.ListRealmSyncTasksRow{{Node: "pve-02", Status: "completed",
		Upid: "UPID:pve-02:00000003:00000003:00000003:auth-realm-sync:realm01:root@pam:"}}
	s := newTestSyncer(mq)
	s.objectObserveInterval = time.Hour // so realm syncs' logs are read

	result, err := s.SyncCluster(context.Background(), makeCluster(t, srv.URL))
	if err != nil {
		t.Fatalf("SyncCluster: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked["pve-02"]) != 0 {
		t.Errorf("asked the offline node %v", asked["pve-02"])
	}
	for _, read := range []string{"/status", "/tasks", "/tasks/" + unknownTask + "/status"} {
		if !slices.Contains(asked["pve-03"], "/api2/json/nodes/pve-03"+read) {
			t.Errorf("asked the node listed unknown %v, want its %s read", asked["pve-03"], read)
		}
	}
	if i := slices.IndexFunc(mq.upsertNodeCalls, func(p db.UpsertNodeParams) bool { return p.Name == "pve-02" }); i < 0 ||
		mq.upsertNodeCalls[i].Status != "offline" || mq.upsertNodeCalls[i].CpuCount != 8 {
		t.Errorf("node rows written %+v, want the offline node's from the listing", mq.upsertNodeCalls)
	}
	if result.CephCluster == nil {
		t.Error("no Ceph reading, want one from a node not offline")
	}
	if len(mq.upsertTaskSyncCalls) != 0 {
		t.Errorf("task watermark advanced to %+v past the offline node's unread tasks", mq.upsertTaskSyncCalls)
	}
}

func TestSyncCluster_MetricSnapshots(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeListEntry{
				{Node: "pve1", Status: "online", MaxCPU: 4, MaxMem: 8589934592, MaxDisk: 53687091200},
			})
		},
		"/api2/json/nodes/pve1/status": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, proxmox.NodeStatus{
				Node:    "pve1",
				CPUInfo: proxmox.CPUInfo{CPUs: 4},
				CPU:     0.75,
				Memory:  proxmox.Memory{Total: 8589934592, Used: 6442450944},
				RootFS:  proxmox.RootFS{Total: 53687091200},
			})
		},
		"/api2/json/nodes/pve1/qemu": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.VirtualMachine{
				{VMID: 100, Name: "vm1", Status: "running", CPUs: 2, MaxMem: 4294967296,
					CPU: 0, Mem: 2147483648, DiskRead: 100, DiskWrite: 200, NetIn: 300, NetOut: 400},
				{VMID: 101, Name: "vm2", Status: "stopped", CPUs: 1, MaxMem: 2147483648,
					CPU: 0, Mem: 0, DiskRead: 0, DiskWrite: 0, NetIn: 0, NetOut: 0},
			})
		},
		"/api2/json/nodes/pve1/lxc": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.Container{
				{VMID: 200, Name: "ct1", Status: "running", CPUs: 1, MaxMem: 1073741824,
					CPU: 0, Mem: 536870912, DiskRead: 50, DiskWrite: 60, NetIn: 70, NetOut: 80},
			})
		},
		// The lists come from a fresh pveproxy worker, which reads every running
		// guest's CPU as 0. These are pvestatd's figures; VM 101's is from before
		// it stopped.
		"/api2/json/cluster/resources": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.ClusterResource{
				{Type: "qemu", VMID: 100, CPU: 0.50}, {Type: "qemu", VMID: 101, CPU: 0.40}, {Type: "lxc", VMID: 200, CPU: 0.20},
			})
		},
		"/api2/json/nodes/pve1/storage": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.StoragePool{})
		},
	})
	defer srv.Close()

	mq := newMockQueries()
	syncer := newTestSyncer(mq)
	cluster := makeCluster(t, srv.URL)

	result, err := syncer.SyncCluster(context.Background(), cluster)
	if err != nil {
		t.Fatalf("SyncCluster: %v", err)
	}

	// 1 node metric.
	if len(result.NodeMetrics) != 1 {
		t.Fatalf("expected 1 node metric, got %d", len(result.NodeMetrics))
	}
	nm := result.NodeMetrics[0]
	if nm.CPUUsage != 0.75 {
		t.Errorf("node CPUUsage = %f, want 0.75", nm.CPUUsage)
	}
	if nm.MemUsed != 6442450944 {
		t.Errorf("node MemUsed = %d, want 6442450944", nm.MemUsed)
	}
	// Node disk I/O = VM1 (100/200) + CT1 (50/60) = 150/260.
	if nm.DiskRead != 150 {
		t.Errorf("node DiskRead = %d, want 150", nm.DiskRead)
	}
	if nm.DiskWrite != 260 {
		t.Errorf("node DiskWrite = %d, want 260", nm.DiskWrite)
	}
	// Node net I/O = VM1 (300/400) + CT1 (70/80) = 370/480.
	if nm.NetIn != 370 {
		t.Errorf("node NetIn = %d, want 370", nm.NetIn)
	}
	if nm.NetOut != 480 {
		t.Errorf("node NetOut = %d, want 480", nm.NetOut)
	}

	// 3 VM metrics (2 QEMU + 1 LXC).
	if len(result.VMMetrics) != 3 {
		t.Fatalf("expected 3 VM metrics, got %d", len(result.VMMetrics))
	}
	// VM1.
	if result.VMMetrics[0].CPUUsage != 0.50 {
		t.Errorf("VM1 CPUUsage = %f, want 0.50", result.VMMetrics[0].CPUUsage)
	}
	if result.VMMetrics[0].MemUsed != 2147483648 {
		t.Errorf("VM1 MemUsed = %d, want 2147483648", result.VMMetrics[0].MemUsed)
	}
	// VM2 (stopped): no reading, so no memory source either.
	if result.VMMetrics[1].CPUUsage != 0 {
		t.Errorf("VM2 CPUUsage = %f, want 0", result.VMMetrics[1].CPUUsage)
	}
	if result.VMMetrics[1].MemGuest != nil {
		t.Errorf("VM2 MemGuest = %v, want nil for a stopped guest", *result.VMMetrics[1].MemGuest)
	}
	// CT1.
	if result.VMMetrics[2].CPUUsage != 0.20 {
		t.Errorf("CT1 CPUUsage = %f, want 0.20", result.VMMetrics[2].CPUUsage)
	}
	if result.VMMetrics[2].MemUsed != 536870912 {
		t.Errorf("CT1 MemUsed = %d, want 536870912", result.VMMetrics[2].MemUsed)
	}
}

// A VM whose disk counters PVE leaves unreported is stored at its last
// reported ones and marked, and so is its node's sum, which no longer dips by
// the guest's lifetime of bytes.
func TestSyncCluster_CarriesUnreportedDiskCounters(t *testing.T) {
	t.Parallel()
	var cycle atomic.Int32
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeListEntry{{Node: "pve1", Status: "online", MaxCPU: 4, MaxMem: 8589934592}})
		},
		"/api2/json/nodes/pve1/status": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, proxmox.NodeStatus{Node: "pve1", CPUInfo: proxmox.CPUInfo{CPUs: 4}, Memory: proxmox.Memory{Total: 8589934592}})
		},
		"/api2/json/nodes/pve1/qemu": func(w http.ResponseWriter, _ *http.Request) {
			vm := proxmox.VirtualMachine{VMID: 100, Name: "linux01", Status: "running", PID: 4242, CPU: 0.5, Mem: 1 << 30, MaxMem: 2 << 30, NetIn: 300, NetOut: 400}
			if cycle.Load() == 0 {
				vm.DiskRead, vm.DiskWrite = 5000, 7000
			}
			jsonResponse(w, []proxmox.VirtualMachine{vm})
		},
		"/api2/json/nodes/pve1/lxc": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.Container{})
		},
		"/api2/json/nodes/pve1/storage": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.StoragePool{})
		},
	})
	defer srv.Close()

	syncer := newTestSyncer(newMockQueries())
	cluster := makeCluster(t, srv.URL)
	if _, err := syncer.SyncCluster(context.Background(), cluster); err != nil {
		t.Fatalf("SyncCluster: %v", err)
	}
	cycle.Store(1)
	result, err := syncer.SyncCluster(context.Background(), cluster)
	if err != nil {
		t.Fatalf("SyncCluster: %v", err)
	}

	vm, node := result.VMMetrics[0], result.NodeMetrics[0]
	if vm.DiskRead != 5000 || vm.DiskWrite != 7000 || !vm.DiskUnreported {
		t.Errorf("VM disk = %d/%d unreported %v, want 5000/7000 unreported", vm.DiskRead, vm.DiskWrite, vm.DiskUnreported)
	}
	if node.DiskRead != 5000 || node.DiskWrite != 7000 || !node.DiskUnreported {
		t.Errorf("node disk = %d/%d unreported %v, want 5000/7000 unreported", node.DiskRead, node.DiskWrite, node.DiskUnreported)
	}
}

// A node's IO wait is stored as not reported (NULL) when the status call failed
// or came from a fresh pveproxy worker (status CPU 0 while the list's is above
// 0, whose wait is a 0 that measured nothing), and a reported 0 stays 0.
func TestSyncCluster_StoresUnreportedIOWaitAsNull(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		status    *proxmox.NodeStatus // nil: the status call fails
		want      float64
		wantValid bool
	}{
		{"reported", &proxmox.NodeStatus{CPU: 0.1, Wait: 0.05}, 0.05, true},
		{"a reported zero", &proxmox.NodeStatus{CPU: 0.1, Wait: 0}, 0, true},
		{"a fresh worker's first answer", &proxmox.NodeStatus{CPU: 0, Wait: 0}, 0, false},
		{"the status call failed", nil, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := map[string]http.HandlerFunc{
				"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
					jsonResponse(w, []proxmox.NodeListEntry{{Node: "pve1", Status: "online", CPU: 0.3, MaxCPU: 4}})
				},
				"/api2/json/nodes/pve1/qemu":    func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, []proxmox.VirtualMachine{}) },
				"/api2/json/nodes/pve1/lxc":     func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, []proxmox.Container{}) },
				"/api2/json/nodes/pve1/storage": func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, []proxmox.StoragePool{}) },
			}
			if tc.status != nil {
				routes["/api2/json/nodes/pve1/status"] = func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, *tc.status) }
			}
			srv := newTestServer(t, routes)
			defer srv.Close()
			mq := newMockQueries()
			if _, err := newTestSyncer(mq).SyncCluster(context.Background(), makeCluster(t, srv.URL)); err != nil {
				t.Fatalf("SyncCluster: %v", err)
			}
			if len(mq.upsertNodeCalls) != 1 {
				t.Fatalf("node upserts = %d, want 1", len(mq.upsertNodeCalls))
			}
			if got := mq.upsertNodeCalls[0].IoWait; got.Valid != tc.wantValid || got.Float64 != tc.want {
				t.Errorf("IoWait = %+v, want {%v %v}", got, tc.want, tc.wantValid)
			}
		})
	}
}

// The node row's threads are per core, cpus ÷ cores: Proxmox's cores counts every
// socket's cores and it sends no thread count (pve-common ProcFSTools.pm read_cpuinfo).
func TestSyncCluster_StoresThreadsPerCore(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeListEntry{{Node: "pve1", Status: "online", CPU: 0.3, MaxCPU: 48}})
		},
		"/api2/json/nodes/pve1/status": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, json.RawMessage(`{"cpu":0.1,"cpuinfo":{"cpus":48,"cores":24,"sockets":2,"model":"Example CPU"}}`))
		},
		"/api2/json/nodes/pve1/qemu":    func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, []proxmox.VirtualMachine{}) },
		"/api2/json/nodes/pve1/lxc":     func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, []proxmox.Container{}) },
		"/api2/json/nodes/pve1/storage": func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, []proxmox.StoragePool{}) },
	})
	defer srv.Close()
	mq := newMockQueries()
	if _, err := newTestSyncer(mq).SyncCluster(context.Background(), makeCluster(t, srv.URL)); err != nil {
		t.Fatalf("SyncCluster: %v", err)
	}
	if len(mq.upsertNodeCalls) != 1 {
		t.Fatalf("node upserts = %d, want 1", len(mq.upsertNodeCalls))
	}
	if got := mq.upsertNodeCalls[0]; got.CpuCores != 24 || got.CpuSockets != 2 || got.CpuThreads != 2 {
		t.Errorf("cores %d, sockets %d, threads %d; want 24, 2, 2", got.CpuCores, got.CpuSockets, got.CpuThreads)
	}
}

// With the fast pass off (RESOURCE_SYNC_INTERVAL=0) nothing else records a guest's uid, or ends the create lock
// that the upsert keeps beside a restore's temporary one. The node's own list is read later, so its lock wins.
func TestSyncCluster_WritesTheGuestsIdentities(t *testing.T) {
	t.Parallel()
	guest := proxmox.ClusterResource{Type: "lxc", VMID: 100, Node: "pve1", Status: "stopped", Name: "linux01"}
	var onNode string // the lock in the node's own list
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeListEntry{{Node: "pve1", Status: "online"}})
		},
		"/api2/json/nodes/pve1/status": func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, proxmox.NodeStatus{}) },
		"/api2/json/nodes/pve1/qemu":   func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, []proxmox.VirtualMachine{}) },
		"/api2/json/nodes/pve1/lxc": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.Container{{VMID: 100, Status: "stopped", Name: "linux01", Lock: onNode}})
		},
		"/api2/json/nodes/pve1/storage": func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, []proxmox.StoragePool{}) },
		"/api2/json/cluster/resources":  func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, []proxmox.ClusterResource{guest}) },
	})
	defer srv.Close()
	mq, pub, cluster := newMockQueries(), &mockEventPub{}, makeCluster(t, srv.URL)
	seedFastSync(mq, cluster, "online", "stopped", "linux01")
	s := newTestSyncer(mq)
	s.SetEventPublisher(pub)
	for i, step := range []struct {
		uid, listed, onNode, want string
		events                    int // in all
	}{
		{"bcdefghij234567klmna", "create", "create", "create", 1},
		{"abcdefghij234567klmn", "", "", "", 2},
		{"abcdefghij234567klmn", "", "", "", 2},
		{"abcdefghij234567klmn", "", "backup", "backup", 2},
	} {
		guest.UID, guest.Lock, onNode = step.uid, step.listed, step.onNode
		if _, err := s.SyncCluster(context.Background(), cluster); err != nil {
			t.Fatal(err)
		}
		got := mq.vms[fmt.Sprintf("%s:%d", cluster.ID, 100)]
		if n := pub.countKind(events.KindInventoryChange); got.Uid != step.uid || got.LockState != step.want || n != step.events {
			t.Errorf("pass %d: uid %q with lock %q and %d events, want %q with %q and %d", i+1, got.Uid, got.LockState, n, step.uid, step.want, step.events)
		}
	}
}

// --- Inventory change event tests ---

type mockEvent struct {
	ClusterID    string
	Kind         string
	ResourceType string
	ResourceID   string
	Action       string
}

type mockEventPub struct {
	mu     sync.Mutex
	events []mockEvent
}

func (m *mockEventPub) ClusterEvent(_ context.Context, clusterID, kind, resourceType, resourceID, action string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, mockEvent{clusterID, kind, resourceType, resourceID, action})
}

func (m *mockEventPub) SystemEvent(_ context.Context, kind, action string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, mockEvent{Kind: kind, Action: action})
}

func (m *mockEventPub) countKind(kind string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, e := range m.events {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

// newInventoryEventServer fakes a one-node PVE cluster with a single QEMU
// guest whose reported node status, name, and status are parameterized.
func newInventoryEventServer(t *testing.T, nodeStatus, vmName, vmStatus string) *httptest.Server {
	t.Helper()
	return newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.NodeListEntry{
				{Node: "pve1", Status: nodeStatus, MaxCPU: 8, MaxMem: 17179869184, MaxDisk: 107374182400},
			})
		},
		"/api2/json/nodes/pve1/status": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, proxmox.NodeStatus{Node: "pve1", CPUInfo: proxmox.CPUInfo{CPUs: 8}, Memory: proxmox.Memory{Total: 17179869184}, RootFS: proxmox.RootFS{Total: 107374182400}})
		},
		"/api2/json/nodes/pve1/qemu": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.VirtualMachine{
				{VMID: 100, Name: vmName, Status: vmStatus, CPUs: 4, MaxMem: 4294967296},
			})
		},
		"/api2/json/nodes/pve1/lxc": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.Container{})
		},
		"/api2/json/nodes/pve1/storage": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []proxmox.StoragePool{})
		},
	})
}

func TestSyncCluster_InventoryChangeEvents(t *testing.T) {
	const baseName = "web-server"

	cases := []struct {
		name           string
		seededVMStatus string
		seededVMName   string
		seededNodeStat string
		pveNodeStatus  string
		pveVMName      string
		pveVMStatus    string
		pruneRemoved   int64
		wantStateEvts  int
		wantInvEvts    int
	}{
		{
			name:           "no_changes_no_events",
			seededVMStatus: "running", seededVMName: baseName, seededNodeStat: "online",
			pveNodeStatus: "online", pveVMName: baseName, pveVMStatus: "running",
			wantStateEvts: 0, wantInvEvts: 0,
		},
		{
			name:           "status_change_publishes_both",
			seededVMStatus: "running", seededVMName: baseName, seededNodeStat: "online",
			pveNodeStatus: "online", pveVMName: baseName, pveVMStatus: "stopped",
			wantStateEvts: 1, wantInvEvts: 1,
		},
		{
			name:           "rename_publishes_inventory_only",
			seededVMStatus: "running", seededVMName: "old-name", seededNodeStat: "online",
			pveNodeStatus: "online", pveVMName: baseName, pveVMStatus: "running",
			wantStateEvts: 0, wantInvEvts: 1,
		},
		{
			name:           "node_status_change_publishes_inventory",
			seededVMStatus: "running", seededVMName: baseName, seededNodeStat: "offline",
			pveNodeStatus: "online", pveVMName: baseName, pveVMStatus: "running",
			wantStateEvts: 0, wantInvEvts: 1,
		},
		{
			name:           "stale_prune_publishes_inventory",
			seededVMStatus: "running", seededVMName: baseName, seededNodeStat: "online",
			pveNodeStatus: "online", pveVMName: baseName, pveVMStatus: "running",
			pruneRemoved:  1,
			wantStateEvts: 0, wantInvEvts: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newInventoryEventServer(t, tc.pveNodeStatus, tc.pveVMName, tc.pveVMStatus)
			defer srv.Close()

			mq := newMockQueries()
			mq.deleteStaleVMsForNodesRemoved = tc.pruneRemoved
			pub := &mockEventPub{}
			syncer := newTestSyncer(mq)
			syncer.SetEventPublisher(pub)
			cluster := makeCluster(t, srv.URL)

			// Seed pre-sync DB state: one node with one guest on it.
			nodeID := uuid.New()
			mq.nodes[cluster.ID.String()+":pve1"] = db.Node{
				ID: nodeID, ClusterID: cluster.ID, Name: "pve1", Status: tc.seededNodeStat,
			}
			mq.vms[fmt.Sprintf("%s:%d", cluster.ID.String(), 100)] = db.Vm{
				ID: uuid.New(), ClusterID: cluster.ID, NodeID: nodeID,
				Vmid: 100, Name: tc.seededVMName, Type: "qemu", Status: tc.seededVMStatus,
			}

			if _, err := syncer.SyncCluster(context.Background(), cluster); err != nil {
				t.Fatalf("SyncCluster: %v", err)
			}

			if got := pub.countKind(events.KindVMStateChange); got != tc.wantStateEvts {
				t.Errorf("vm_state_change events = %d, want %d (events: %+v)", got, tc.wantStateEvts, pub.events)
			}
			if got := pub.countKind(events.KindInventoryChange); got != tc.wantInvEvts {
				t.Errorf("inventory_change events = %d, want %d (events: %+v)", got, tc.wantInvEvts, pub.events)
			}
		})
	}
}

// The cluster ID Proxmox VE 9.3 reports on the cluster entry, or a standalone
// node's on its node entry, is recorded; a reading without one (an older node of
// a half-upgraded cluster) writes nothing. Raw JSON in get_status' shape
// (pve-manager PVE/API2/Cluster.pm:991-1046).
func TestSyncNodeAddresses_RecordsTheClusterID(t *testing.T) {
	t.Parallel()
	const id = "abcdefghij234567klmn"
	for _, tc := range []struct {
		name, status, want string
	}{
		{"the cluster entry's", `[{"type":"cluster","id":"cluster","nodes":2,"version":3,"name":"cluster01","quorate":1,"cluster-id":"` + id + `"},
			{"type":"node","id":"node/pve-01","name":"pve-01","nodeid":1,"local":1,"online":1,"ip":"192.0.2.11","level":""},
			{"type":"node","id":"node/pve-02","name":"pve-02","nodeid":2,"local":0,"online":1,"ip":"192.0.2.12","level":""}]`, id},
		{"a standalone node's", `[{"type":"node","id":"node/pve-01","name":"pve-01","ip":"192.0.2.11","local":1,"nodeid":0,"online":1,"level":"","cluster-id":"` + id + `"}]`, id},
		{"none reported", `[{"type":"cluster","id":"cluster","nodes":1,"version":1,"name":"cluster01","quorate":1},
			{"type":"node","id":"node/pve-01","name":"pve-01","nodeid":1,"local":1,"online":1,"ip":"192.0.2.11","level":""}]`, ""},
	} {
		var entries []proxmox.ClusterStatusEntry
		if err := json.Unmarshal([]byte(tc.status), &entries); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		mq := newMockQueries()
		clusterID := uuid.New()
		newTestSyncer(mq).syncNodeAddresses(context.Background(), clusterID, entries, nil)
		var got []string
		for _, w := range mq.clusterIDWrites {
			if w.ID == clusterID {
				got = append(got, w.PveClusterID)
			}
		}
		var want []string
		if tc.want != "" {
			want = []string{tc.want}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: cluster IDs recorded %q, want %q", tc.name, got, want)
		}
	}
}
