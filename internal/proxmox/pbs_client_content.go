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
