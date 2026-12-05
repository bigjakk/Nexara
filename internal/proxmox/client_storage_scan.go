package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
)

// The scans below are the discovery calls the PVE GUI makes to fill the Add
// storage pickers (GET /nodes/{node}/scan/{nfs,cifs,lvm,lvmthin,zfs}). Each
// makes the node reach out to an address the caller typed, and the CIFS
// one carries a credential Proxmox only takes as a GET parameter: it goes
// through doQuery, which scrubs it from every error text.

// NFSExport is one entry of GET /nodes/{node}/scan/nfs.
type NFSExport struct {
	Path    string `json:"path"`
	Options string `json:"options"`
}

// CIFSShare is one entry of GET /nodes/{node}/scan/cifs.
type CIFSShare struct {
	Share       string `json:"share"`
	Description string `json:"description"`
}

// LVMScanVG is one entry of GET /nodes/{node}/scan/lvm.
type LVMScanVG struct {
	VG string `json:"vg"`
}

// LVMScanThinPool is one entry of GET /nodes/{node}/scan/lvmthin.
type LVMScanThinPool struct {
	LV string `json:"lv"`
}

// ZFSScanPool is one entry of GET /nodes/{node}/scan/zfs.
type ZFSScanPool struct {
	Pool string `json:"pool"`
}

// CIFSScan is what a CIFS scan sends. Username, Password and Domain are
// optional (a guest share needs none); Password is never logged or echoed.
type CIFSScan struct {
	Server   string
	Username string
	Password string
	Domain   string
}

// scanVGPattern is Proxmox's pattern of the lvmthin scan's vg (maxLength 100).
var scanVGPattern = regexp.MustCompile(`^[a-zA-Z0-9.+_][a-zA-Z0-9.+_-]+$`)

func scanPath(node, kind string) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	return "/nodes/" + url.PathEscape(node) + "/scan/" + kind, nil
}

// validateScanServer is ValidateISCSIPortal's rule for the server a node is made to dial.
func validateScanServer(server string) error {
	if server == "" {
		return fmt.Errorf("%w: server is required", ErrInvalidInput)
	}
	if err := ValidateISCSIPortal(server); err != nil {
		return fmt.Errorf("%w: server is not a host name or address", ErrInvalidInput)
	}
	return nil
}

// ScanNFS lists a server's NFS exports.
func (c *Client) ScanNFS(ctx context.Context, node, server string) ([]NFSExport, error) {
	path, err := scanPath(node, "nfs")
	if err != nil {
		return nil, err
	}
	if err := validateScanServer(server); err != nil {
		return nil, err
	}
	var out []NFSExport
	if err := c.doQuery(ctx, path, url.Values{"server": {server}}, &out); err != nil {
		return nil, fmt.Errorf("scan nfs server %s on %s: %w", server, node, err)
	}
	return out, nil
}

// ScanCIFS lists a server's CIFS shares. The target is what the user typed in
// the dialog; no stored secret is sent, so there is no credential-redirect gate.
func (c *Client) ScanCIFS(ctx context.Context, node string, scan CIFSScan) ([]CIFSShare, error) {
	path, err := scanPath(node, "cifs")
	if err != nil {
		return nil, err
	}
	if err := validateScanServer(scan.Server); err != nil {
		return nil, err
	}
	q := url.Values{"server": {scan.Server}}
	for key, v := range map[string]string{"username": scan.Username, "password": scan.Password, "domain": scan.Domain} {
		if v != "" {
			q.Set(key, v)
		}
	}
	var out []CIFSShare
	if err := c.doQuery(ctx, path, q, &out); err != nil {
		return nil, fmt.Errorf("scan cifs server %s on %s: %w", scan.Server, node, err)
	}
	return out, nil
}

// ScanLVM lists the node's LVM volume groups.
func (c *Client) ScanLVM(ctx context.Context, node string) ([]LVMScanVG, error) {
	path, err := scanPath(node, "lvm")
	if err != nil {
		return nil, err
	}
	var out []LVMScanVG
	if err := c.doQuery(ctx, path, nil, &out); err != nil {
		return nil, fmt.Errorf("scan lvm on %s: %w", node, err)
	}
	return out, nil
}

// ScanLVMThin lists the thin pools of one volume group of the node.
func (c *Client) ScanLVMThin(ctx context.Context, node, vg string) ([]LVMScanThinPool, error) {
	path, err := scanPath(node, "lvmthin")
	if err != nil {
		return nil, err
	}
	if len(vg) > 100 || !scanVGPattern.MatchString(vg) {
		return nil, fmt.Errorf("%w: vg %q is not a volume group name", ErrInvalidInput, vg)
	}
	var out []LVMScanThinPool
	if err := c.doQuery(ctx, path, url.Values{"vg": {vg}}, &out); err != nil {
		return nil, fmt.Errorf("scan lvmthin %s on %s: %w", vg, node, err)
	}
	return out, nil
}

// ScanZFS lists the node's ZFS pools.
func (c *Client) ScanZFS(ctx context.Context, node string) ([]ZFSScanPool, error) {
	path, err := scanPath(node, "zfs")
	if err != nil {
		return nil, err
	}
	var out []ZFSScanPool
	if err := c.doQuery(ctx, path, nil, &out); err != nil {
		return nil, fmt.Errorf("scan zfs on %s: %w", node, err)
	}
	return out, nil
}
