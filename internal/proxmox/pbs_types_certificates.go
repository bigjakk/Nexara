package proxmox

// PBSCertificateInfo is a certificate PBS serves, as GET
// /nodes/{node}/certificates/info answers (proxmox-backup
// src/api2/node/certificates.rs, CertificateInfo). PBS has the one,
// proxy.pem. The times are Unix seconds, and PEM is the public certificate
// chain, never a key.
type PBSCertificateInfo struct {
	Filename      string   `json:"filename"`
	Fingerprint   string   `json:"fingerprint,omitempty"`
	Subject       string   `json:"subject"`
	Issuer        string   `json:"issuer"`
	NotBefore     *int64   `json:"notbefore,omitempty"`
	NotAfter      *int64   `json:"notafter,omitempty"`
	SAN           []string `json:"san"`
	PublicKeyType string   `json:"public-key-type"`
	PublicKeyBits *int     `json:"public-key-bits,omitempty"`
	PEM           string   `json:"pem,omitempty"`
}
