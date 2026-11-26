package proxmox

// PBSRemote is one remote of a PBS, an entry of GET /config/remote
// (pbs-api-types RemoteWithoutPassword). It has no password field on purpose:
// PBS leaves the remote's password out of its list, and a typed decode keeps
// one out of Nexara's answer even if a PBS sent it. UseNodeProxy is PBS
// 4.1.6's; nil when PBS leaves it out.
type PBSRemote struct {
	Name         string `json:"name"`
	Comment      string `json:"comment,omitempty"`
	Host         string `json:"host"`
	Port         *int   `json:"port,omitempty"`
	AuthID       string `json:"auth-id"`
	Fingerprint  string `json:"fingerprint,omitempty"`
	UseNodeProxy *bool  `json:"use-node-proxy,omitempty"`
}
