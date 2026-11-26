package proxmox

// PBSDatastoreConfig represents the full configuration of a PBS datastore.
type PBSDatastoreConfig struct {
	Name            string `json:"name"`
	Path            string `json:"path,omitempty"`
	Comment         string `json:"comment,omitempty"`
	GCSchedule      string `json:"gc-schedule,omitempty"`
	PruneSchedule   string `json:"prune-schedule,omitempty"`
	KeepLast        int    `json:"keep-last,omitempty"`
	KeepHourly      int    `json:"keep-hourly,omitempty"`
	KeepDaily       int    `json:"keep-daily,omitempty"`
	KeepWeekly      int    `json:"keep-weekly,omitempty"`
	KeepMonthly     int    `json:"keep-monthly,omitempty"`
	KeepYearly      int    `json:"keep-yearly,omitempty"`
	NotifyUser      string `json:"notify-user,omitempty"`
	Notify          string `json:"notify,omitempty"`
	VerifyNew       bool   `json:"verify-new,omitempty"`
	MaintenanceMode string `json:"maintenance-mode,omitempty"`
	// PBS 3.x replaced the notify/notify-user pair above with a single mode.
	NotificationMode string `json:"notification-mode,omitempty"`
}
