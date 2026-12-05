package proxmox

// NodeFirewallOptions are one node's firewall options, from GET
// /nodes/{node}/firewall/options. A key Proxmox leaves out is at its default;
// the flags may come as 0/1 or as JSON booleans, the integers as numbers or
// strings.
type NodeFirewallOptions struct {
	Enable                       *FlexBool `json:"enable,omitempty"`
	NoSmurfs                     *FlexBool `json:"nosmurfs,omitempty"`
	TCPFlags                     *FlexBool `json:"tcpflags,omitempty"`
	NDP                          *FlexBool `json:"ndp,omitempty"`
	NFConntrackAllowInvalid      *FlexBool `json:"nf_conntrack_allow_invalid,omitempty"`
	ProtectionSynflood           *FlexBool `json:"protection_synflood,omitempty"`
	LogNFConntrack               *FlexBool `json:"log_nf_conntrack,omitempty"`
	NFTables                     *FlexBool `json:"nftables,omitempty"`
	NFConntrackMax               *FlexInt  `json:"nf_conntrack_max,omitempty"`
	NFConntrackTCPTimeoutEstab   *FlexInt  `json:"nf_conntrack_tcp_timeout_established,omitempty"`
	NFConntrackTCPTimeoutSynRecv *FlexInt  `json:"nf_conntrack_tcp_timeout_syn_recv,omitempty"`
	ProtectionSynfloodRate       *FlexInt  `json:"protection_synflood_rate,omitempty"`
	ProtectionSynfloodBurst      *FlexInt  `json:"protection_synflood_burst,omitempty"`
	NFConntrackHelpers           string    `json:"nf_conntrack_helpers,omitempty"`
	LogLevelIn                   string    `json:"log_level_in,omitempty"`
	LogLevelOut                  string    `json:"log_level_out,omitempty"`
	LogLevelForward              string    `json:"log_level_forward,omitempty"`
	TCPFlagsLogLevel             string    `json:"tcp_flags_log_level,omitempty"`
	SmurfLogLevel                string    `json:"smurf_log_level,omitempty"`
	Digest                       string    `json:"digest,omitempty"`
}

// NodeFirewallFlagKeys, NodeFirewallIntKeys and NodeFirewallStringKeys are the
// 19 options a node's options PUT sets and may reset with delete (pve-firewall
// Firewall.pm $host_option_properties), by the kind of value each takes.
var (
	NodeFirewallFlagKeys = []string{
		"enable", "nosmurfs", "tcpflags", "ndp", "nf_conntrack_allow_invalid",
		"protection_synflood", "log_nf_conntrack", "nftables",
	}
	NodeFirewallIntKeys = []string{
		"nf_conntrack_max", "nf_conntrack_tcp_timeout_established", "nf_conntrack_tcp_timeout_syn_recv",
		"protection_synflood_rate", "protection_synflood_burst",
	}
	NodeFirewallStringKeys = []string{
		"nf_conntrack_helpers", "log_level_in", "log_level_out", "log_level_forward",
		"tcp_flags_log_level", "smurf_log_level",
	}
)

// NodeFirewallOptionKeys is every option of a node's firewall, the values the
// delete list accepts.
func NodeFirewallOptionKeys() []string {
	out := make([]string, 0, 19)
	out = append(out, NodeFirewallFlagKeys...)
	out = append(out, NodeFirewallIntKeys...)
	return append(out, NodeFirewallStringKeys...)
}

// NodeFirewallOptionsUpdate is a node options PUT: a key absent from Set is
// not sent (Proxmox's update_options merges), Delete resets the options it
// names. Set holds each value as the form carries it: a flag as 0 or 1, an
// integer in decimal.
type NodeFirewallOptionsUpdate struct {
	Set    map[string]string
	Delete []string
	Digest string
}

// FirewallConntrackHelpers are the values nf_conntrack_helpers takes, a
// comma-separated list of them (pve-firewall Firewall.pm $pve_fw_helpers).
var FirewallConntrackHelpers = []string{"amanda", "ftp", "irc", "netbios-ns", "pptp", "sane", "sip", "snmp", "tftp"}
