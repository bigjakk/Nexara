package handlers

// NotificationsHistory is the Notifications section's kind: Proxmox's own
// notification targets and matchers, told apart by type.
func NotificationsHistory() HistoryKind {
	return HistoryKind{
		Name:       "notifications",
		Categories: []string{"targets", "matchers", "other"},
		Default:    "other",
		Rules: []HistoryRule{
			typeRule("targets", "notification_target"),
			typeRule("matchers", "notification_matcher"),
		},
		Select:        SelectTypes("notification_target", "notification_matcher"),
		ObjectTypes:   []string{"notification_target", "notification_matcher"},
		ObservedTypes: observedOf("notification_target", "notification_matcher"),
	}
}

// NotificationTargetHistory is one notification target's kind: its creation,
// changes, removal, and the test notifications sent through it.
func NotificationTargetHistory() HistoryKind {
	return objectHistory("notification-target", "name", []string{"notification_target"}, "notification_target")
}

// NotificationMatcherHistory is one notification matcher's kind.
func NotificationMatcherHistory() HistoryKind {
	return objectHistory("notification-matcher", "name", []string{"notification_matcher"}, "notification_matcher")
}
