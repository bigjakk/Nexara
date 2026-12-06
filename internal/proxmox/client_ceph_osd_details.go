package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// CephOSDDetails is GET /nodes/{node}/ceph/osd/{id}/metadata (pve-manager
// PVE/API2/Ceph/OSD.pm osddetails). It answers only on the OSD's own host.
type CephOSDDetails struct {
	OSD     CephOSDGeneral  `json:"osd"`
	Devices []CephOSDDevice `json:"devices"`
}

// CephOSDGeneral is the `osd` object. PID is absent while the unit is down and
// Encrypted before pve-manager 9.1.18.
type CephOSDGeneral struct {
	Hostname       string    `json:"hostname"`
	ID             FlexInt   `json:"id"`
	MemUsage       FlexInt   `json:"mem_usage"`
	OSDData        string    `json:"osd_data"`
	OSDObjectstore string    `json:"osd_objectstore"`
	PID            *FlexInt  `json:"pid,omitempty"`
	Version        string    `json:"version"`
	FrontAddr      string    `json:"front_addr"`
	BackAddr       string    `json:"back_addr"`
	HBFrontAddr    string    `json:"hb_front_addr"`
	HBBackAddr     string    `json:"hb_back_addr"`
	Encrypted      *FlexBool `json:"encrypted,omitempty"`
}

// CephOSDDevice is one of an OSD's block, db and wal devices.
type CephOSDDevice struct {
	Device         string   `json:"device"`
	DevNode        string   `json:"dev_node"`
	PhysicalDevice string   `json:"physical_device"`
	Size           FlexInt  `json:"size"`
	SupportDiscard FlexBool `json:"support_discard"`
	Type           string   `json:"type"`
}

// CephOSDLVInfo is GET /nodes/{node}/ceph/osd/{id}/lv-info (OSD.pm osdvolume).
type CephOSDLVInfo struct {
	CreationTime string  `json:"creation_time"`
	LVName       string  `json:"lv_name"`
	LVPath       string  `json:"lv_path"`
	LVSize       FlexInt `json:"lv_size"`
	LVUUID       string  `json:"lv_uuid"`
	VGName       string  `json:"vg_name"`
}

// CephOSDDevices are the `type` values lv-info takes.
var CephOSDDevices = []string{"block", "db", "wal"}

func cephOSDPath(node string, osdID int, leaf string) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if osdID < 0 {
		return "", fmt.Errorf("%w: OSD ID %d", ErrInvalidInput, osdID)
	}
	return "/nodes/" + url.PathEscape(node) + "/ceph/osd/" + strconv.Itoa(osdID) + "/" + leaf, nil
}

// GetCephOSDMetadata reads one OSD's details from its own host.
func (c *Client) GetCephOSDMetadata(ctx context.Context, node string, osdID int) (*CephOSDDetails, error) {
	path, err := cephOSDPath(node, osdID, "metadata")
	if err != nil {
		return nil, err
	}
	var out CephOSDDetails
	if err := c.do(ctx, path, &out); err != nil {
		return nil, fmt.Errorf("get osd.%d metadata on %s: %w", osdID, node, err)
	}
	return &out, nil
}

// GetCephOSDLVInfo reads the logical volume behind one of an OSD's devices
// (block, db or wal) from its own host.
func (c *Client) GetCephOSDLVInfo(ctx context.Context, node string, osdID int, device string) (*CephOSDLVInfo, error) {
	path, err := cephOSDPath(node, osdID, "lv-info")
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	if device != "" {
		q.Set("type", device)
	}
	var out CephOSDLVInfo
	if err := c.doQuery(ctx, path, q, &out); err != nil {
		return nil, fmt.Errorf("get osd.%d lv-info on %s: %w", osdID, node, err)
	}
	return &out, nil
}

// ScrubCephOSD asks Ceph to scrub one OSD through POST .../osd/{id}/scrub
// (a mon command; Proxmox answers null, no task). deep is sent only when set.
func (c *Client) ScrubCephOSD(ctx context.Context, node string, osdID int, deep bool) error {
	path, err := cephOSDPath(node, osdID, "scrub")
	if err != nil {
		return err
	}
	var form url.Values
	if deep {
		form = url.Values{"deep": {"1"}}
	}
	if err := c.doPost(ctx, path, form, nil); err != nil {
		return fmt.Errorf("scrub osd.%d on %s: %w", osdID, node, err)
	}
	return nil
}
