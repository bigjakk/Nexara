package proxmox

// PBSNodeConfig is the server's node.cfg as GET /nodes/localhost/config answers
// it (proxmox-backup src/api2/node/config.rs, pbs-api-types NodeConfig), under
// PBS's own names. The ACME keys (acme, acmedomain0 to 4) belong to the
// certificates area and are left out. A key PBS does not hold is empty.
type PBSNodeConfig struct {
	EmailFrom      string   `json:"email-from,omitempty"`
	HTTPProxy      string   `json:"http-proxy,omitempty"`
	DefaultLang    string   `json:"default-lang,omitempty"`
	ConsentText    string   `json:"consent-text,omitempty"`
	Location       string   `json:"location,omitempty"`
	CiphersTLS12   string   `json:"ciphers-tls-1.2,omitempty"`
	CiphersTLS13   string   `json:"ciphers-tls-1.3,omitempty"`
	TaskLogMaxDays *FlexInt `json:"task-log-max-days,omitempty"`
	Description    string   `json:"description,omitempty"`
}

// PBSDNSConfig is /etc/resolv.conf as GET /nodes/localhost/dns answers it. A
// resolver the file does not name is empty.
type PBSDNSConfig struct {
	Search string `json:"search,omitempty"`
	DNS1   string `json:"dns1,omitempty"`
	DNS2   string `json:"dns2,omitempty"`
	DNS3   string `json:"dns3,omitempty"`
	// Digest is the file's, which PBS answers inside data here (dns.rs
	// read_etc_resolv_conf), unlike a config file's, beside it.
	Digest string `json:"digest,omitempty"`
}

// PBSTime is the server's clock and zone as GET /nodes/localhost/time answers
// it: epoch seconds in UTC and shifted to the zone.
type PBSTime struct {
	Timezone  string `json:"timezone"`
	Time      int64  `json:"time"`
	Localtime int64  `json:"localtime"`
}

// PBSWebAuthnConfig is the server's WebAuthn relying party as GET
// /config/access/tfa/webauthn answers it (proxmox-tfa WebauthnConfig). PBS
// answers null when none is configured; origin and allow-subdomains are
// optional.
type PBSWebAuthnConfig struct {
	RP              string `json:"rp,omitempty"`
	Origin          string `json:"origin,omitempty"`
	ID              string `json:"id,omitempty"`
	AllowSubdomains *bool  `json:"allow-subdomains,omitempty"`
}
