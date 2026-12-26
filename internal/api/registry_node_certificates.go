package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// The caps on a certificate chain and a private key. MaxLength runs AFTER the
// body is decoded, so it is not the memory bound: the server's 10 MiB body guard
// is. These are what a real chain (a few KiB) and key (an RSA 4096 key is about
// 3 KiB) never reach; pveproxy refuses a body over 512 KiB itself
// (proxmox.checkRequestSize).
const (
	maxCertificatesBytes = 256 << 10
	maxPrivateKeyBytes   = 64 << 10
)

// nodeCertificatePerms is manage:certificate AND manage:cluster, as the PBS
// certificate routes and VerifyCertificate are. Whoever chooses the key a member
// serves chooses the fingerprint Nexara's endpoint failover then trusts, read by
// the collector without an operator: manage:certificate alone would let that
// caller put an on-path attacker in front of the API token.
func nodeCertificatePerms() Permissions {
	return Permissions{AllOf: []Check{
		{Action: "manage", Resource: acmeCertificateResource, Scope: ScopeCluster},
		{Action: "manage", Resource: "cluster", Scope: ScopeCluster},
	}}
}

// registerNodeCertificateEndpoints declares a node's custom certificate: the
// upload and the delete of PVE/API2/Certificates.pm (`custom`). Both are
// manage:certificate AND manage:cluster (nodeCertificatePerms).
//
// Either one changes what the node's pveproxy serves, and Nexara pins each
// cluster's TLS fingerprint. The answer says when the node is the one Nexara
// reaches the cluster through; nothing here re-pins.
func registerNodeCertificateEndpoints(reg *Registry, h *handlers.ACMEHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   acmeNodeScope + "/certificates/custom",
		Description: "Install a custom certificate chain as the certificate one node serves, replacing its " +
			"self-signed one. `key` is the PEM private key: required unless the node already holds one, " +
			"write-only, and never logged, audited or returned. Proxmox refuses to overwrite a custom or " +
			"ACME certificate without `force`. `restart` reloads pveproxy, which serves the web UI and the " +
			"API, so the node serves the new certificate at once. Needs manage:certificate and manage:cluster. " +
			"The answer's `affects_pin` is \"yes\" when the node is the one Nexara's api_url names, \"may\" " +
			"when that cannot be told (a host name, a proxy, an address not yet learned) and \"no\" only when " +
			"api_url is another member's direct address. It is \"ca\" instead of the first two for a cluster with " +
			"no pin: live calls go on only if a CA Nexara trusts issued the new certificate. `affects_failover` is true when failover would trust " +
			"the node's new fingerprint as the collector reads it. Nexara never re-pins by itself.",
		Group:       "Certificates",
		Permissions: nodeCertificatePerms(),
		Parameters: acmeNodeParams(apischema.Properties{
			"certificates": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(maxCertificatesBytes),
				Typetext:    "<pem-certificate-chain>",
				Description: "PEM encoded certificate chain, the node's own certificate first.",
			},
			"key": optString(maxPrivateKeyBytes, "<pem-string>",
				"PEM encoded private key. Omit it to keep the key the node already holds. Never read back."),
			"force": acmeForceParam("Overwrite an existing custom or ACME certificate."),
			"restart": optFlag("Reload pveproxy so the node serves the new certificate now. Proxmox's own " +
				"window sends it."),
		}),
		Handler: h.UploadNodeCustomCertificate,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   acmeNodeScope + "/certificates/custom",
		Description: "Delete one node's custom certificate and key. The node serves its self-signed " +
			"certificate again once pveproxy reloads (`restart`), so every client that pinned the custom " +
			"one will warn. Needs manage:certificate and manage:cluster; the answer carries `affects_pin` " +
			"and `affects_failover` as the upload's does. Nexara never re-pins by itself.",
		Group:       "Certificates",
		Permissions: nodeCertificatePerms(),
		Parameters: acmeNodeParams(apischema.Properties{
			"restart": optFlag("Reload pveproxy so the node serves its own certificate now. Proxmox's own " +
				"window sends it."),
		}),
		Handler: h.DeleteNodeCustomCertificate,
	})
}
