package proxmox

// DirMapping is one entry of GET /cluster/mapping/dir.
//
// Map holds the per-node entries verbatim: node=<n>,path=<absolute path>,
// comma-separated in any order. Checks is set only when the listing was asked
// to check a node (check-node), under "checks" as PCI's is. Digest is the
// whole directory.cfg's, as USBMapping's is usb.cfg's.
type DirMapping struct {
	ID          string         `json:"id"`
	Description string         `json:"description"`
	Map         []string       `json:"map"`
	Checks      []MappingCheck `json:"checks"`
	Digest      string         `json:"digest"`
}
