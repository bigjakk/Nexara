package proxmox

// PBSPermissions is PBS's answer to GET /access/permissions: an ACL path, then
// each privilege the caller holds on it, then whether that privilege
// propagates to the paths below.
type PBSPermissions map[string]map[string]bool
