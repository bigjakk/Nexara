package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// PBSMetricPoint is one value of GET /status/metrics (pbs-api-types
// MetricDataPoint): the object it measures (host, datastore/<name>), the
// metric's name and type (gauge, counter or derive), and when it was read.
type PBSMetricPoint struct {
	ID        string  `json:"id"`
	Metric    string  `json:"metric"`
	Timestamp int64   `json:"timestamp"`
	Type      string  `json:"type"`
	Value     float64 `json:"value"`
}

// GetPullMetrics reads PBS's own metrics, as its metric servers receive them
// (PBS 3.2.8, CapPBSPullMetrics): the latest value of each, or with history the
// last 30 minutes of them, those after startTime (a Unix time) when it is not
// 0. PBS answers the host's to Sys.Audit on /system/status and a datastore's to
// Datastore.Audit, and an empty list to a token with neither.
func (c *PBSClient) GetPullMetrics(ctx context.Context, history bool, startTime int64) ([]PBSMetricPoint, error) {
	q := url.Values{}
	if history {
		q.Set("history", "true")
		if startTime != 0 {
			q.Set("start-time", strconv.FormatInt(startTime, 10))
		}
	}
	path := "/status/metrics"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var wire struct {
		Data []PBSMetricPoint `json:"data"`
	}
	if err := c.do(ctx, path, &wire); err != nil {
		return nil, fmt.Errorf("get PBS pull metrics: %w", err)
	}
	return wire.Data, nil
}
