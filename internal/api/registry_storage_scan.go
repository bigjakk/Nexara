package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// scanNodeParam is the node a scan runs on, which Proxmox's GUI lets the user pick
// for the local scans (LVM, LVM-Thin, ZFS) and answers from the API node for the
// network ones. Omitted, the cluster's first online node runs it.
func scanNodeParam() apischema.Property {
	p := apischema.StdOption("node-name")
	p.Optional = true
	p.Description = "The node that runs the scan; omitted, the first online node of the cluster."
	return p
}

// scanServerParam is the host a node is made to dial; the rule (no whitespace, no
// "/?#") is proxmox.ValidateISCSIPortal's, which owns it.
func scanServerParam() apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		MinLength:   apischema.Ptr(1),
		MaxLength:   apischema.Ptr(255),
		Typetext:    "<host>",
		Description: "The server address (name or IP) the node scans.",
	}
}

// registerStorageScanEndpoints declares the discovery calls of the Add storage dialog's
// pickers. All need manage:storage (Datastore.Allocate on /storage in Proxmox); the NFS and CIFS
// scans make a node open an outbound connection to an address the caller typed.
//
// The CIFS scan is POST, not GET: it carries a password, and a body never
// reaches a Nexara URL or log or the browser's history (Proxmox itself takes it as a GET
// parameter, so the node's pveproxy access log records it). Nothing is stored or
// changed by any of them. What they send is only what the caller typed in the
// request, so there is no stored secret to protect with the credential-redirect gate.
func registerStorageScanEndpoints(reg *Registry, h *handlers.StorageHandler) {
	const permissionNote = " Requires manage:storage."
	const dialNote = " The node connects to a caller-supplied address."
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        clusterScope + "/scan/nfs",
		Description: "List the NFS exports a server offers, each {path, options}." + permissionNote + dialNote,
		Group:       "Storage",
		Permissions: clusterCheck("manage", "storage"),
		Parameters:  clusterParams(apischema.Properties{"server": scanServerParam(), "node": scanNodeParam()}),
		Handler:     h.ScanNFS,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/scan/cifs",
		Description: "List the CIFS shares a server offers, each {share, description}. A POST so that the password " +
			"travels in the body. Nexara neither returns nor logs it; the node's pveproxy access log records it, as with " +
			"Proxmox's own GUI. Changes nothing." + permissionNote + dialNote,
		Group:       "Storage",
		Permissions: clusterCheck("manage", "storage"),
		Parameters: clusterParams(apischema.Properties{
			"server":   scanServerParam(),
			"username": optString(256, "<string>", "User name."),
			"password": optString(1024, "<string>", "User password. Write-only."),
			"domain":   optString(256, "<string>", "SMB domain (workgroup)."),
			"node":     scanNodeParam(),
		}),
		Handler: h.ScanCIFS,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        clusterScope + "/scan/lvm",
		Description: "List the LVM volume groups of a node, each {vg}." + permissionNote,
		Group:       "Storage",
		Permissions: clusterCheck("manage", "storage"),
		Parameters:  clusterParams(apischema.Properties{"node": scanNodeParam()}),
		Handler:     h.ScanLVM,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        clusterScope + "/scan/lvmthin",
		Description: "List the thin pools of one LVM volume group of a node, each {lv}." + permissionNote,
		Group:       "Storage",
		Permissions: clusterCheck("manage", "storage"),
		Parameters: clusterParams(apischema.Properties{
			"vg": {
				// The name's pattern stays in proxmox.ScanLVMThin, which owns it.
				Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(100), Typetext: "<volume group>", Description: "The volume group to list the thin pools of.",
			},
			"node": scanNodeParam(),
		}),
		Handler: h.ScanLVMThin,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        clusterScope + "/scan/zfs",
		Description: "List the ZFS pools of a node, each {pool}." + permissionNote,
		Group:       "Storage",
		Permissions: clusterCheck("manage", "storage"),
		Parameters:  clusterParams(apischema.Properties{"node": scanNodeParam()}),
		Handler:     h.ScanZFS,
	})
}
