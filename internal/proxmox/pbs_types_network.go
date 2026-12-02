package proxmox

// PBSInterface is one network interface as PBS's node network calls answer it
// (proxmox-backup src/api2/node/network.rs, pbs-api-types Interface), under
// PBS's own names. Its ports and slaves are lists, which a write sends
// comma-separated. The list answer names the interface Iface and every
// answer carries the digest of /etc/network/interfaces, which holds no secret.
type PBSInterface struct {
	Name               string   `json:"name,omitempty"`
	Iface              string   `json:"iface,omitempty"`
	Type               string   `json:"type"`
	Method             string   `json:"method,omitempty"`
	Method6            string   `json:"method6,omitempty"`
	CIDR               string   `json:"cidr,omitempty"`
	CIDR6              string   `json:"cidr6,omitempty"`
	Gateway            string   `json:"gateway,omitempty"`
	Gateway6           string   `json:"gateway6,omitempty"`
	MTU                *int     `json:"mtu,omitempty"`
	Autostart          bool     `json:"autostart"`
	Active             bool     `json:"active"`
	BridgePorts        []string `json:"bridge_ports,omitempty"`
	BridgeVLANAware    *bool    `json:"bridge_vlan_aware,omitempty"`
	Slaves             []string `json:"slaves,omitempty"`
	BondMode           string   `json:"bond_mode,omitempty"`
	BondPrimary        string   `json:"bond-primary,omitempty"`
	BondXmitHashPolicy string   `json:"bond_xmit_hash_policy,omitempty"`
	VLANID             *int     `json:"vlan-id,omitempty"`
	VLANRawDevice      string   `json:"vlan-raw-device,omitempty"`
	Comments           string   `json:"comments,omitempty"`
	Comments6          string   `json:"comments6,omitempty"`
	Options            []string `json:"options,omitempty"`
	Options6           []string `json:"options6,omitempty"`
	Altnames           []string `json:"altnames,omitempty"`
	Digest             string   `json:"digest,omitempty"`
}
