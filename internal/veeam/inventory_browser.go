package veeam

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// InventoryObject is one row of Veeam's inventory browser, trimmed to what
// Nexara reads: POST /api/v1/inventory lists the virtualization servers Veeam
// knows, and POST /api/v1/inventory/{hostName} lists one server's objects.
//
// This is the only place the API tells Proxmox clusters apart. platformId
// cannot: it names Veeam's Proxmox plug-in, and every Proxmox cluster on a VBR
// server shares it (measured against 13.1 with two clusters). A Proxmox root
// here carries a stable ClusterID, its Name is the cluster's corosync name, and
// its HostName is the ClusterID again. Its VirtualMachine rows carry ObjectID
// "<smbios uuid>:<vmid>"; its Node rows are named by the address or FQDN Veeam
// registered the node under. Veeam's own worker appliances are not listed.
type InventoryObject struct {
	Type      string `json:"type"`
	Name      string `json:"name"`
	ObjectID  string `json:"objectId"`
	HostName  string `json:"hostName"`
	ClusterID string `json:"clusterId"`
	Platform  string `json:"platform"`
}

// EProxmoxInventoryType values the collector acts on (the spec also has Pool).
const (
	InventoryTypeCluster = "Cluster"
	InventoryTypeVM      = "VirtualMachine"
	InventoryTypeNode    = "Node"
)

// IsProxmox reports whether the row belongs to Veeam's Proxmox plug-in.
func (o InventoryObject) IsProxmox() bool { return o.Platform == ProxmoxPlatformName }

// Ref is the id a Proxmox root is keyed by: its clusterId, or its objectId for
// a root that carries none (a standalone host, which the lab has not shown).
func (o InventoryObject) Ref() string {
	if o.ClusterID != "" {
		return o.ClusterID
	}
	return o.ObjectID
}

// BrowseName is the {hostName} a root's objects are listed under.
func (o InventoryObject) BrowseName() string {
	if o.HostName != "" {
		return o.HostName
	}
	return o.Ref()
}

// ParseInventoryVMID splits a Proxmox VirtualMachine row's ObjectID,
// "<smbios uuid>:<vmid>", into the guest's lower-cased smbios uuid and its
// VMID. ok is false for anything else, which the caller skips rather than
// guessing at.
func ParseInventoryVMID(objectID string) (smbios string, vmid int, ok bool) {
	at := strings.LastIndexByte(objectID, ':')
	if at <= 0 {
		return "", 0, false
	}
	id, err := uuid.Parse(objectID[:at])
	if err != nil {
		return "", 0, false
	}
	n, err := strconv.Atoi(objectID[at+1:])
	if err != nil || n <= 0 {
		return "", 0, false
	}
	return id.String(), n, true
}

// ProxmoxInventoryRoots lists the Proxmox clusters (and any standalone hosts)
// Veeam's inventory holds. Rows of other platforms, and rows with no id to key
// them by, are dropped.
func (c *Client) ProxmoxInventoryRoots(ctx context.Context) ([]InventoryObject, error) {
	rows, err := listPagedPost[InventoryObject](ctx, c, "/api/v1/inventory", maxInventoryRows)
	if err != nil {
		return nil, err
	}
	roots := make([]InventoryObject, 0, len(rows))
	for _, r := range rows {
		if r.IsProxmox() && r.Ref() != "" {
			roots = append(roots, r)
		}
	}
	return roots, nil
}

// ProxmoxInventory lists one root's objects: its nodes, pools and VMs, and the
// root itself.
func (c *Client) ProxmoxInventory(ctx context.Context, hostName string) ([]InventoryObject, error) {
	if hostName == "" {
		return nil, fmt.Errorf("%w: hostName is required", ErrInvalidInput)
	}
	return listPagedPost[InventoryObject](ctx, c, "/api/v1/inventory/"+url.PathEscape(hostName), maxInventoryRows)
}

// inventoryPage is the InventoryBrowserFilters body: pagination only. Filters
// are applied by the caller, since the spec documents none for Proxmox.
type inventoryPage struct {
	Pagination struct {
		Skip  int `json:"skip"`
		Limit int `json:"limit"`
	} `json:"pagination"`
}

// listPagedPost is listPaged for the inventory browser, whose listings are
// POSTs carrying their pagination in the body. Same termination rules.
func listPagedPost[T any](ctx context.Context, c *Client, path string, maxRows int) ([]T, error) {
	limit := min(maxRows, pageSize)
	if limit <= 0 {
		limit = pageSize
	}

	var out []T
	skip := 0
	for page := range maxPages {
		var req inventoryPage
		req.Pagination.Skip = skip
		req.Pagination.Limit = limit

		var body struct {
			Data       []T        `json:"data"`
			Pagination pagination `json:"pagination"`
		}
		if err := c.postJSON(ctx, path, req, &body); err != nil {
			return nil, fmt.Errorf("veeam: list %s page %d: %w", path, page, err)
		}

		out = append(out, body.Data...)
		if maxRows > 0 && len(out) >= maxRows {
			return out[:maxRows], nil
		}
		if len(body.Data) < limit {
			return out, nil
		}
		skip += len(body.Data)
		if body.Pagination.Total > 0 && skip >= body.Pagination.Total {
			return out, nil
		}
	}
	return out, nil
}
