package proxmox

// SyncAccessRealmParams are the options of POST /access/domains/{realm}/sync
// (pve-access-control API2/Domains.pm). A nil or empty field is not sent, and
// Proxmox then takes the realm's sync-defaults-options, and past those its own
// defaults (enable-new 1, remove-vanished none).
type SyncAccessRealmParams struct {
	Scope          string // users, groups or both; required unless the realm's defaults name one
	EnableNew      *bool
	RemoveVanished string // "acl;properties;entry" in any selection and order, or "none"
	DryRun         *bool
}
