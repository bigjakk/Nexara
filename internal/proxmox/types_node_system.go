package proxmox

import "encoding/json"

// ZFSPoolDetail is GET /nodes/{node}/disks/zfs/{name}: `zpool status`'s own
// fields beside the pool's vdev tree (pve-storage API2/Disks/ZFS.pm). A field
// zpool does not print is null.
type ZFSPoolDetail struct {
	Name     string    `json:"name"`
	State    *string   `json:"state"`
	Status   *string   `json:"status"`
	Action   *string   `json:"action"`
	Scan     *string   `json:"scan"`
	Errors   *string   `json:"errors"`
	Children []ZFSVdev `json:"children"`
}

// ZFSVdev is one device of the tree: a section (spares, cache), a vdev
// (mirror, raidz) or a disk. The error counters are numbers in Proxmox's
// schema, and zpool prints a large one as 1.2K, which Proxmox reads as 1.2.
type ZFSVdev struct {
	Name     string    `json:"name"`
	State    *string   `json:"state"`
	Read     *float64  `json:"read"`
	Write    *float64  `json:"write"`
	Cksum    *float64  `json:"cksum"`
	Msg      *string   `json:"msg"`
	Children []ZFSVdev `json:"children"`
}

// NodeHosts is GET /nodes/{node}/hosts: the whole /etc/hosts and the digest
// Proxmox compares a write against (pve-manager API2/Nodes.pm).
type NodeHosts struct {
	Data   string `json:"data"`
	Digest string `json:"digest"`
}

// FlexStrings is a list Proxmox sends as an array and, for a single entry on
// some releases, as one string. Null and absent are no entries.
type FlexStrings []string

func (f *FlexStrings) UnmarshalJSON(b []byte) error {
	var list []string
	if err := json.Unmarshal(b, &list); err == nil {
		*f = list
		return nil
	}
	var one string
	if err := json.Unmarshal(b, &one); err != nil {
		return err
	}
	if one == "" {
		*f = nil
		return nil
	}
	*f = FlexStrings{one}
	return nil
}
