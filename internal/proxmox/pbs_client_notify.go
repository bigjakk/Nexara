package proxmox

// Notifications is the server's notification API (proxmox-backup, from 3.2): the
// same proxmox-notify one a Proxmox VE cluster serves, under /config/notifications.
// A server before 3.2 answers each call with a 404.
func (c *PBSClient) Notifications() *NotifyClient {
	return &NotifyClient{a: c.apiClient, base: "/config/notifications"}
}
