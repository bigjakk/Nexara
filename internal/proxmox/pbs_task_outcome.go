package proxmox

import "strings"

// What task_history stores as a PBS task's exit text where PBS gave no verdict.
// Both go with status "failed" (the column holds running, completed and failed
// only), and every reader that counts failures skips them: the text says the
// verdict is unknown, not that the task failed.
const (
	// PBSExitUnknown is PBS's own: its task status could not read the worker's
	// outcome (get_task_status answers exitstatus "unknown").
	PBSExitUnknown = "unknown"
	// PBSOutcomeUnknownExit is Nexara's: the server's certificate no longer
	// matched the pin while the task ran, so no verdict can be read. A new
	// certificate does this on purpose. A server that merely stops answering
	// keeps its tasks running until it answers again, or for a day, after which
	// they end as vanished.
	PBSOutcomeUnknownExit = "outcome unknown, check the server"
)

// IsCertificateMismatch reports whether err is a connection refused because the
// server's certificate no longer matches the pinned fingerprint.
func IsCertificateMismatch(err error) bool {
	return err != nil && strings.Contains(err.Error(), "fingerprint mismatch")
}
