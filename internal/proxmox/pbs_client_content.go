package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// The calls behind PBS's own Content view (proxmox-backup www/datastore/Content.js)
// that the snapshot list does not make: a datastore's namespaces, added, removed
// and moved (src/api2/admin/namespace.rs).

// CreateNamespace adds namespace name below parent ("" the root) of a datastore
// and returns the new namespace as PBS answers it, its levels joined by "/".
// PBS refuses an existing one, and one more than 7 levels below the root.
func (c *PBSClient) CreateNamespace(ctx context.Context, store, parent, name string) (string, error) {
	if store == "" {
		return "", fmt.Errorf("store name is required")
	}
	form := url.Values{}
	form.Set("name", name)
	// As PBS's own Add Namespace sends it (window/NamespaceEdit.js): no parent
	// for the root.
	if parent != "" {
		form.Set("parent", parent)
	}
	var created string
	if err := c.doPost(ctx, "/admin/datastore/"+url.PathEscape(store)+"/namespace", form, &created); err != nil {
		return "", fmt.Errorf("create namespace on %s: %w", store, err)
	}
	return created, nil
}

// DeleteNamespace removes namespace ns of a datastore with every namespace
// below it. Without deleteGroups PBS removes only namespaces that hold no
// backup group and says it left the rest; with it every group goes too, but
// the protected snapshots, which PBS keeps and reports. PBS refuses the root
// (backup/hierarchy.rs check_ns_modification_privs), and so does this, before
// asking.
func (c *PBSClient) DeleteNamespace(ctx context.Context, store, ns string, deleteGroups bool) error {
	if store == "" {
		return fmt.Errorf("store name is required")
	}
	if ns == "" {
		return fmt.Errorf("%w: the root namespace cannot be removed", ErrInvalidInput)
	}
	q := url.Values{}
	q.Set("ns", ns)
	// As PBS's own Destroy Namespace sends it: only when ticked.
	if deleteGroups {
		q.Set("delete-groups", "true")
	}
	path := "/admin/datastore/" + url.PathEscape(store) + "/namespace?" + q.Encode()
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete namespace on %s: %w", store, err)
	}
	return nil
}

// MoveNamespace starts PBS's move of a namespace, with the groups and the
// namespaces below it, and returns the task's UPID. Neither end may be the root
// (check_ns_modification_privs), which this refuses before asking.
func (c *PBSClient) MoveNamespace(ctx context.Context, store string, move PBSMoveNamespace) (string, error) {
	if store == "" {
		return "", fmt.Errorf("store name is required")
	}
	if move.NS == "" || move.TargetNS == "" {
		return "", fmt.Errorf("%w: the root namespace cannot be moved, or moved onto", ErrInvalidInput)
	}
	form := url.Values{}
	form.Set("ns", move.NS)
	form.Set("target-ns", move.TargetNS)
	if move.MaxDepth != nil {
		form.Set("max-depth", strconv.Itoa(*move.MaxDepth))
	}
	if move.MergeGroups != nil {
		form.Set("merge-groups", strconv.FormatBool(*move.MergeGroups))
	}
	if move.DeleteSource != nil {
		form.Set("delete-source", strconv.FormatBool(*move.DeleteSource))
	}
	var upid string
	if err := c.doPost(ctx, "/admin/datastore/"+url.PathEscape(store)+"/move-namespace", form, &upid); err != nil {
		return "", fmt.Errorf("move namespace on %s: %w", store, err)
	}
	return upid, nil
}

// The backup group calls of the Content view (src/api2/admin/datastore.rs):
// a namespace's groups, and a group's removal, notes and move.

// groupQuery is the query naming one backup group of namespace ns ("" the root).
func groupQuery(ns, backupType, backupID string) url.Values {
	q := url.Values{}
	setNS(q, ns)
	q.Set("backup-type", backupType)
	q.Set("backup-id", backupID)
	return q
}

// ListBackupGroups lists the backup groups of namespace ns ("" the root) of a
// datastore that the token may see, with the first line of each one's notes.
// From proxmox-backup 4.1.9 a group without snapshots is listed too.
func (c *PBSClient) ListBackupGroups(ctx context.Context, store, ns string) ([]PBSGroup, error) {
	if store == "" {
		return nil, fmt.Errorf("store name is required")
	}
	q := url.Values{}
	setNS(q, ns)
	path := "/admin/datastore/" + url.PathEscape(store) + "/groups"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var groups []PBSGroup
	if err := c.do(ctx, path, &groups); err != nil {
		return nil, fmt.Errorf("list backup groups on %s: %w", store, err)
	}
	return groups, nil
}

// DeleteBackupGroup removes a backup group of namespace ns, every snapshot of
// it. PBS keeps the protected ones and refuses with "group only partially
// deleted due to protected snapshots" once it has removed the rest.
func (c *PBSClient) DeleteBackupGroup(ctx context.Context, store, ns, backupType, backupID string) error {
	if store == "" {
		return fmt.Errorf("store name is required")
	}
	path := "/admin/datastore/" + url.PathEscape(store) + "/groups?" + groupQuery(ns, backupType, backupID).Encode()
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete backup group on %s: %w", store, err)
	}
	return nil
}

// GetGroupNotes returns a backup group's whole note; the group list carries
// only its first line.
func (c *PBSClient) GetGroupNotes(ctx context.Context, store, ns, backupType, backupID string) (string, error) {
	if store == "" {
		return "", fmt.Errorf("store name is required")
	}
	path := "/admin/datastore/" + url.PathEscape(store) + "/group-notes?" + groupQuery(ns, backupType, backupID).Encode()
	var notes string
	if err := c.do(ctx, path, &notes); err != nil {
		return "", fmt.Errorf("get group notes on %s: %w", store, err)
	}
	return notes, nil
}

// UpdateGroupNotes replaces a backup group's whole note, sent in the form body
// as PBS's own notes editor sends it.
func (c *PBSClient) UpdateGroupNotes(ctx context.Context, store, ns, backupType, backupID, notes string) error {
	if store == "" {
		return fmt.Errorf("store name is required")
	}
	form := groupQuery(ns, backupType, backupID)
	form.Set("notes", notes)
	if err := c.doPut(ctx, "/admin/datastore/"+url.PathEscape(store)+"/group-notes", form, nil); err != nil {
		return fmt.Errorf("update group notes on %s: %w", store, err)
	}
	return nil
}

// MoveBackupGroup starts PBS's move of a backup group to another namespace of
// its datastore (proxmox-backup 4.1.9) and returns the task's UPID. The target
// is sent only when it is not the root, PBS's default.
func (c *PBSClient) MoveBackupGroup(ctx context.Context, store string, move PBSMoveGroup) (string, error) {
	if store == "" {
		return "", fmt.Errorf("store name is required")
	}
	form := groupQuery(move.NS, move.BackupType, move.BackupID)
	if move.TargetNS != "" {
		form.Set("target-ns", move.TargetNS)
	}
	if move.MergeGroup != nil {
		form.Set("merge-group", strconv.FormatBool(*move.MergeGroup))
	}
	var upid string
	if err := c.doPost(ctx, "/admin/datastore/"+url.PathEscape(store)+"/move-group", form, &upid); err != nil {
		return "", fmt.Errorf("move backup group on %s: %w", store, err)
	}
	return upid, nil
}
