package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// PBSNamespace is one namespace of a datastore, an entry of GET
// /admin/datastore/{store}/namespace (pbs-api-types NamespaceListItem). NS is
// its levels joined by "/", "" for the root. Comment is the first line of its
// notes, which PBS 4.2 leaves out (proxmox-backup src/api2/admin/namespace.rs
// list_namespaces).
type PBSNamespace struct {
	NS      string `json:"ns"`
	Comment string `json:"comment,omitempty"`
}

// ListNamespaces lists a datastore's namespaces from parent ("" for the root)
// down, maxDepth levels below it (nil: every level), keeping those the token
// may see. PBS answers the parent itself first, then the rest depth first
// (pbs-datastore src/hierarchy.rs ListNamespacesRecursive). A PBS before 2.2
// has no namespaces and answers 404.
func (c *PBSClient) ListNamespaces(ctx context.Context, store, parent string, maxDepth *int) ([]PBSNamespace, error) {
	if store == "" {
		return nil, fmt.Errorf("store name is required")
	}
	q := url.Values{}
	if parent != "" {
		q.Set("parent", parent)
	}
	if maxDepth != nil {
		q.Set("max-depth", strconv.Itoa(*maxDepth))
	}
	path := "/admin/datastore/" + url.PathEscape(store) + "/namespace"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var namespaces []PBSNamespace
	if err := c.do(ctx, path, &namespaces); err != nil {
		return nil, fmt.Errorf("list namespaces on %s: %w", store, err)
	}
	return namespaces, nil
}

// setNS sets ns, the namespace a PBS datastore call works in, only when it
// names one, as PBS's own GUI does (www/datastore/Content.js reload): the root
// is PBS's default, and a PBS before 2.2 knows no ns parameter at all.
func setNS(form url.Values, ns string) {
	if ns != "" {
		form.Set("ns", ns)
	}
}
