package collector

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// nodeMetricSnapshot holds metric data collected from a Proxmox node.
type nodeMetricSnapshot struct {
	NodeID    uuid.UUID `json:"node_id"`
	CPUUsage  float64   `json:"cpu_usage"`
	MemUsed   int64     `json:"mem_used"`
	MemTotal  int64     `json:"mem_total"`
	DiskRead  int64     `json:"disk_read"`
	DiskWrite int64     `json:"disk_write"`
	NetIn     int64     `json:"net_in"`
	NetOut    int64     `json:"net_out"`
	// DiskUnreported is node_metrics.disk_unreported: the disk sums include a
	// guest whose disk counters are carried forward, or miss guests that could
	// not be listed.
	DiskUnreported bool `json:"disk_unreported"`
}

// vmMetricSnapshot holds metric data collected from a VM or container.
type vmMetricSnapshot struct {
	VMID      uuid.UUID `json:"vm_id"`
	CPUUsage  float64   `json:"cpu_usage"`
	MemUsed   int64     `json:"mem_used"`
	MemTotal  int64     `json:"mem_total"`
	DiskRead  int64     `json:"disk_read"`
	DiskWrite int64     `json:"disk_write"`
	NetIn     int64     `json:"net_in"`
	NetOut    int64     `json:"net_out"`
	// MemGuest is vm_metrics.mem_guest: whether MemUsed is the guest's own
	// figure or the host's view of it, nil when the guest is not running.
	MemGuest *bool `json:"mem_guest"`
	// DiskUnreported is vm_metrics.disk_unreported: PVE left the disk counters
	// unreported and they are carried forward (see diskCarry).
	DiskUnreported bool `json:"disk_unreported"`
	// Pressure is vm_metrics.pressure_*: the guest's pressure stall figures,
	// each nil when PVE did not report it.
	Pressure guestPressure `json:"-"`
}

// guestPressure is a guest's pressure stall figures, percent of the last ten
// seconds, in vm_metrics' column order.
type guestPressure struct {
	CPUSome, CPUFull, IOSome, IOFull, MemSome, MemFull *float64
}

func pressureOf(p proxmox.GuestPressure) guestPressure {
	return guestPressure{
		CPUSome: p.PressureCPUSome.Ptr(), CPUFull: p.PressureCPUFull.Ptr(),
		IOSome: p.PressureIOSome.Ptr(), IOFull: p.PressureIOFull.Ptr(),
		MemSome: p.PressureMemorySome.Ptr(), MemFull: p.PressureMemoryFull.Ptr(),
	}
}

// memGuest is a reading's MemGuest: nil when the guest is not running, so
// there is no reading, else guestsOwn.
func memGuest(running, guestsOwn bool) *bool {
	if !running {
		return nil
	}
	return &guestsOwn
}

// nodeCollectionResult holds all data collected from syncing a single node.
type nodeCollectionResult struct {
	Node         uuid.UUID
	Name         string
	NodeMetric   nodeMetricSnapshot
	VMMetrics    []vmMetricSnapshot
	StorageAdded bool
	// SyncOK is true only when both the VM and container fetches succeeded
	// for this node. Used to gate stale-VM pruning so a transient Proxmox
	// API failure on one node doesn't briefly wipe its inventory.
	SyncOK bool
	// reads is what the pass reads the node through; nil for a node listed
	// offline, which it asks nothing.
	reads *nodeClient
}

// cephClusterMetricSnapshot holds cluster-wide Ceph metrics.
type cephClusterMetricSnapshot struct {
	ClusterID    uuid.UUID
	HealthStatus string
	// HealthChecks is the JSON-encoded []proxmox.CephHealthCheckItem explaining
	// the current status (empty array when healthy).
	HealthChecks []byte
	OSDsTotal    int
	OSDsUp       int
	OSDsIn       int
	PGsTotal     int
	BytesUsed    int64
	BytesAvail   int64
	BytesTotal   int64
	ReadOpsSec   int64
	WriteOpsSec  int64
	ReadBytesSec int64
	WritBytesSec int64
}

// cephOSDMetricSnapshot holds per-OSD metrics.
type cephOSDMetricSnapshot struct {
	ClusterID   uuid.UUID
	OSDID       int
	OSDName     string
	Host        string
	StatusUp    bool
	StatusIn    bool
	CrushWeight float64
}

// cephPoolMetricSnapshot holds per-pool metrics.
type cephPoolMetricSnapshot struct {
	ClusterID   uuid.UUID
	PoolID      int
	PoolName    string
	Size        int
	MinSize     int
	PGNum       int
	PGNumMin    int
	PGAutoscale string
	// The CRUSH rule (its name, its id where it has none) and the autoscaler's
	// targets; nil in a reading stored before Nexara kept them, which compares
	// with nothing.
	CrushRule       *string
	TargetSize      *int64
	TargetSizeRatio *float64
	BytesUsed       int64
	PercentUsed     float64
	ReadOpsSec      int64
	WriteOpsSec     int64
	ReadBytesSec    int64
	WritBytesSec    int64
}

// pbsDatastoreMetricSnapshot holds metric data from a PBS datastore.
type pbsDatastoreMetricSnapshot struct {
	PBSServerID uuid.UUID
	Datastore   string
	Total       int64
	Used        int64
	Avail       int64
}

// PBSMetricResult holds all metric data from a single PBS server sync cycle.
type PBSMetricResult struct {
	PBSServerID      uuid.UUID
	CollectedAt      time.Time
	DatastoreMetrics []pbsDatastoreMetricSnapshot
}

// ClusterMetricResult holds all metric data from a single cluster sync cycle.
type ClusterMetricResult struct {
	ClusterID   uuid.UUID
	CollectedAt time.Time
	NodeMetrics []nodeMetricSnapshot
	VMMetrics   []vmMetricSnapshot
	CephCluster *cephClusterMetricSnapshot
	CephOSDs    []cephOSDMetricSnapshot
	CephPools   []cephPoolMetricSnapshot
}

// MetricCollector orchestrates batch insertion and publishing of collected metrics.
type MetricCollector struct {
	copier    CopyFromer
	publisher *Publisher
	logger    *slog.Logger
}

// NewMetricCollector creates a MetricCollector.
func NewMetricCollector(copier CopyFromer, publisher *Publisher, logger *slog.Logger) *MetricCollector {
	return &MetricCollector{
		copier:    copier,
		publisher: publisher,
		logger:    logger,
	}
}

// ProcessPBSResults batch-inserts PBS datastore metrics for each PBS server result.
func (mc *MetricCollector) ProcessPBSResults(ctx context.Context, results []*PBSMetricResult) {
	for _, result := range results {
		if result == nil || len(result.DatastoreMetrics) == 0 {
			continue
		}

		inserted, err := batchInsertPBSDatastoreMetrics(ctx, mc.copier, result.CollectedAt, result.DatastoreMetrics)
		if err != nil {
			mc.logger.Error("failed to insert PBS datastore metrics",
				"pbs_id", result.PBSServerID,
				"error", err,
			)
		} else {
			mc.logger.Debug("inserted PBS datastore metrics",
				"pbs_id", result.PBSServerID,
				"count", inserted,
			)
		}
	}
}

// ProcessResults batch-inserts metrics and publishes summaries for each cluster result.
func (mc *MetricCollector) ProcessResults(ctx context.Context, results []*ClusterMetricResult) {
	for _, result := range results {
		if result == nil {
			continue
		}

		inserted, err := batchInsertNodeMetrics(ctx, mc.copier, result.CollectedAt, result.NodeMetrics)
		if err != nil {
			mc.logger.Error("failed to insert node metrics",
				"cluster_id", result.ClusterID,
				"error", err,
			)
		} else {
			mc.logger.Debug("inserted node metrics",
				"cluster_id", result.ClusterID,
				"count", inserted,
			)
		}

		inserted, err = batchInsertVMMetrics(ctx, mc.copier, result.CollectedAt, result.VMMetrics)
		if err != nil {
			mc.logger.Error("failed to insert VM metrics",
				"cluster_id", result.ClusterID,
				"error", err,
			)
		} else {
			mc.logger.Debug("inserted VM metrics",
				"cluster_id", result.ClusterID,
				"count", inserted,
			)
		}

		// Batch insert Ceph metrics.
		if result.CephCluster != nil {
			inserted, err = batchInsertCephClusterMetrics(ctx, mc.copier, result.CollectedAt, []cephClusterMetricSnapshot{*result.CephCluster})
			if err != nil {
				mc.logger.Error("failed to insert ceph cluster metrics",
					"cluster_id", result.ClusterID,
					"error", err,
				)
			} else {
				mc.logger.Debug("inserted ceph cluster metrics",
					"cluster_id", result.ClusterID,
					"count", inserted,
				)
			}
		}

		if len(result.CephOSDs) > 0 {
			inserted, err = batchInsertCephOSDMetrics(ctx, mc.copier, result.CollectedAt, result.CephOSDs)
			if err != nil {
				mc.logger.Error("failed to insert ceph OSD metrics",
					"cluster_id", result.ClusterID,
					"error", err,
				)
			} else {
				mc.logger.Debug("inserted ceph OSD metrics",
					"cluster_id", result.ClusterID,
					"count", inserted,
				)
			}
		}

		if len(result.CephPools) > 0 {
			inserted, err = batchInsertCephPoolMetrics(ctx, mc.copier, result.CollectedAt, result.CephPools)
			if err != nil {
				mc.logger.Error("failed to insert ceph pool metrics",
					"cluster_id", result.ClusterID,
					"error", err,
				)
			} else {
				mc.logger.Debug("inserted ceph pool metrics",
					"cluster_id", result.ClusterID,
					"count", inserted,
				)
			}
		}

		if mc.publisher != nil {
			mc.publisher.PublishClusterMetrics(ctx, result)
		}
	}
}
