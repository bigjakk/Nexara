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
