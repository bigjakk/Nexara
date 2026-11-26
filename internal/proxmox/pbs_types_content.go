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
