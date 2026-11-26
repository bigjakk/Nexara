package proxmox

import "encoding/json"

// PBSDatastoreConfig represents the full configuration of a PBS datastore.
type PBSDatastoreConfig struct {
	Name            string `json:"name"`
	Path            string `json:"path,omitempty"`
	Comment         string `json:"comment,omitempty"`
	GCSchedule      string `json:"gc-schedule,omitempty"`
	PruneSchedule   string `json:"prune-schedule,omitempty"`
	KeepLast        int    `json:"keep-last,omitempty"`
	KeepHourly      int    `json:"keep-hourly,omitempty"`
	KeepDaily       int    `json:"keep-daily,omitempty"`
	KeepWeekly      int    `json:"keep-weekly,omitempty"`
	KeepMonthly     int    `json:"keep-monthly,omitempty"`
	KeepYearly      int    `json:"keep-yearly,omitempty"`
	NotifyUser      string `json:"notify-user,omitempty"`
	Notify          string `json:"notify,omitempty"`
	VerifyNew       bool   `json:"verify-new,omitempty"`
	MaintenanceMode string `json:"maintenance-mode,omitempty"`
	// PBS 3.x replaced the notify/notify-user pair above with a single mode.
	NotificationMode string `json:"notification-mode,omitempty"`
	// Digest is not one of the datastore's keys: PBS answers its config file's
	// digest beside them (response.Digest), GetDatastoreConfig sets it, and a
	// change sends it back so that PBS refuses it if the file changed since.
	Digest string `json:"digest,omitempty"`
}

// PBSGarbageCollectionStatus is a datastore's garbage collection status, GET
// /admin/datastore/{store}/gc: pbs-api-types' GarbageCollectionJobStatus, the
// last run's GarbageCollectionStatus flattened into it. Every PBS answers the
// last run's figures. The store, schedule, next run and the last run's outcome
// came with PBS 3.2, and PBS leaves each out when there is none (no schedule,
// no run yet), so they are pointers Nexara leaves out in turn, never a 0 that
// reads as a run at the epoch.
type PBSGarbageCollectionStatus struct {
	Store string `json:"store,omitempty"`
	// UPID is the last run's task, or the running one's; null before any run.
	UPID           *string `json:"upid"`
	Schedule       *string `json:"schedule,omitempty"`
	NextRun        *int64  `json:"next-run,omitempty"`
	LastRunEndtime *int64  `json:"last-run-endtime,omitempty"`
	LastRunState   *string `json:"last-run-state,omitempty"`
	Duration       *int64  `json:"duration,omitempty"`
	IndexFileCount int64   `json:"index-file-count"`
	IndexDataBytes int64   `json:"index-data-bytes"`
	DiskBytes      int64   `json:"disk-bytes"`
	DiskChunks     int64   `json:"disk-chunks"`
	RemovedBytes   int64   `json:"removed-bytes"`
	RemovedChunks  int64   `json:"removed-chunks"`
	PendingBytes   int64   `json:"pending-bytes"`
	PendingChunks  int64   `json:"pending-chunks"`
	RemovedBad     int64   `json:"removed-bad"`
	StillBad       int64   `json:"still-bad"`
	// CacheStats is the GC's chunk cache use (PBS 4), passed through as PBS
	// sends it.
	CacheStats json.RawMessage `json:"cache-stats,omitempty"`
}
