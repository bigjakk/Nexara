package proxmox

import (
	"context"
	"fmt"
)

// GetReport generates the server's system report (GET /nodes/localhost/report,
// proxmox-backup src/api2/node/report.rs get_report): one plain-text document
// that PBS wraps in its JSON envelope as a string, made synchronously, so a
// caller gives the client a long timeout. It needs Sys.Audit on /system/status,
// and the text is a full disclosure of the host: nothing here logs it.
func (c *PBSClient) GetReport(ctx context.Context) (string, error) {
	var report string
	if err := c.do(ctx, "/nodes/localhost/report", &report); err != nil {
		return "", fmt.Errorf("get PBS report: %w", err)
	}
	return report, nil
}
