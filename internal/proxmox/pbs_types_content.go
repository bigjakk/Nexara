package proxmox

// The shapes of the Content view's calls (pbs_client_content.go).

// PBSMoveNamespace is what POST /admin/datastore/{store}/move-namespace takes
// (proxmox-backup 4.1.9): NS moves to TargetNS, MaxDepth levels of the
// namespaces below it (nil: all). MergeGroups and DeleteSource are PBS's
// options, each true when left nil.
type PBSMoveNamespace struct {
	NS           string
	TargetNS     string
	MaxDepth     *int
	MergeGroups  *bool
	DeleteSource *bool
}

// PBSGroup is one backup group of a namespace, an entry of GET
// /admin/datastore/{store}/groups (pbs-api-types GroupListItem): its type, id,
// last backup time (0 for a group with no snapshot), snapshot count and
// owner, and Comment, the first line of its notes.
type PBSGroup struct {
	PBSBackupGroup
	Comment string `json:"comment,omitempty"`
}

// PBSMoveGroup is what POST /admin/datastore/{store}/move-group takes
// (proxmox-backup 4.1.9): the group of NS goes to TargetNS ("" the root).
// MergeGroup is PBS's option, true when left nil.
type PBSMoveGroup struct {
	NS         string
	BackupType string
	BackupID   string
	TargetNS   string
	MergeGroup *bool
}

// PBSVerify is what POST /admin/datastore/{store}/verify takes: namespace NS
// ("" the root), or a group of it (BackupType and BackupID), or one snapshot
// (BackupTime too, 0 for none). The rest are PBS's options, its default when
// nil: IgnoreVerified true, every level of MaxDepth, and ReadThreads and
// VerifyThreads from the datastore's tuning.
type PBSVerify struct {
	NS             string
	BackupType     string
	BackupID       string
	BackupTime     int64
	IgnoreVerified *bool
	OutdatedAfter  *int
	MaxDepth       *int
	ReadThreads    *int
	VerifyThreads  *int
}

// PBSPruneDatastore is what POST /admin/datastore/{store}/prune-datastore
// takes (pbs-api-types PruneJobOptions): namespace NS ("" the root), MaxDepth
// levels below it (nil: all), the keeps, each sent when set, and DryRun.
type PBSPruneDatastore struct {
	NS          string
	MaxDepth    *int
	KeepLast    *int
	KeepHourly  *int
	KeepDaily   *int
	KeepWeekly  *int
	KeepMonthly *int
	KeepYearly  *int
	DryRun      bool
}
