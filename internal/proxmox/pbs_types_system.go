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
