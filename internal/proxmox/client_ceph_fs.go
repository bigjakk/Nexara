package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// CephFSCreateParams are createfs's options (pve-manager PVE/API2/Ceph/FS.pm).
// Name defaults to Proxmox's "cephfs" at Proxmox; PGNum and AddStorage are sent
// only when set.
type CephFSCreateParams struct {
	Name       string
	PGNum      *int
	AddStorage *bool
}

// CephFSDestroyParams are destroyfs's options (pve-manager 9.1.18). Each is
// sent only when set; Proxmox's own default is 0 for both.
type CephFSDestroyParams struct {
	RemoveStorages *bool
	RemovePools    *bool
}

// validateCephFSName is createfs's own pattern for the name, which also becomes
// a path segment: no colon, slash or white space.
func validateCephFSName(name string) error {
	if err := validatePathSegment("ceph fs name", name); err != nil {
		return err
	}
	if strings.ContainsRune(name, ':') || strings.IndexFunc(name, unicode.IsSpace) >= 0 {
		return fmt.Errorf("%w: ceph fs name %q must not contain a colon or white space", ErrInvalidInput, name)
	}
	return nil
}

// CreateCephFS creates a CephFS via POST /nodes/{node}/ceph/fs/{name} and
// returns the UPID of its task (cephfscreate). Proxmox makes <name>_data and
// <name>_metadata pools and needs a standby metadata server, which it checks
// before it forks the task. A blank name is Proxmox's default, "cephfs".
func (c *Client) CreateCephFS(ctx context.Context, node string, params CephFSCreateParams) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	name := params.Name
	if name == "" {
		name = "cephfs"
	}
	if err := validateCephFSName(name); err != nil {
		return "", err
	}
	form := url.Values{}
	if params.PGNum != nil {
		form.Set("pg_num", strconv.Itoa(*params.PGNum))
	}
	if params.AddStorage != nil {
		form.Set("add-storage", boolToPVE(*params.AddStorage))
	}
	var upid string
	path := "/nodes/" + url.PathEscape(node) + "/ceph/fs/" + url.PathEscape(name)
	if err := c.doPost(ctx, path, form, &upid); err != nil {
		return "", fmt.Errorf("create ceph fs %s on %s: %w", name, node, err)
	}
	return upid, nil
}

// DestroyCephFS destroys a CephFS via DELETE /nodes/{node}/ceph/fs/{name} and
// returns the UPID of its task (cephdestroyfs). Proxmox refuses while an
// enabled cephfs storage still uses it.
func (c *Client) DestroyCephFS(ctx context.Context, node, name string, params CephFSDestroyParams) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if err := validateCephFSName(name); err != nil {
		return "", err
	}
	q := url.Values{}
	if params.RemoveStorages != nil {
		q.Set("remove-storages", boolToPVE(*params.RemoveStorages))
	}
	if params.RemovePools != nil {
		q.Set("remove-pools", boolToPVE(*params.RemovePools))
	}
	path := "/nodes/" + url.PathEscape(node) + "/ceph/fs/" + url.PathEscape(name)
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var upid string
	if err := c.doDelete(ctx, path, &upid); err != nil {
		return "", fmt.Errorf("destroy ceph fs %s on %s: %w", name, node, err)
	}
	return upid, nil
}
