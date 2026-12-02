package proxmox

// PBSPermissions is PBS's answer to GET /access/permissions: an ACL path, then
// each privilege the caller holds on it, then whether that privilege
// propagates to the paths below.
type PBSPermissions map[string]map[string]bool

// PBSNodeRRDEntry is one point of the server's own RRD (GET
// /nodes/localhost/rrd, proxmox-backup src/api2/node/rrd.rs get_node_stats).
// PBS leaves out a value its RRD lacks for that moment, hence a pointer per
// field; the last seven are the root disk's.
type PBSNodeRRDEntry struct {
	Time       int64    `json:"time"`
	CPU        *float64 `json:"cpu,omitempty"`
	IOWait     *float64 `json:"iowait,omitempty"`
	MemTotal   *float64 `json:"memtotal,omitempty"`
	MemUsed    *float64 `json:"memused,omitempty"`
	SwapTotal  *float64 `json:"swaptotal,omitempty"`
	SwapUsed   *float64 `json:"swapused,omitempty"`
	NetIn      *float64 `json:"netin,omitempty"`
	NetOut     *float64 `json:"netout,omitempty"`
	LoadAvg    *float64 `json:"loadavg,omitempty"`
	Total      *float64 `json:"total,omitempty"`
	Used       *float64 `json:"used,omitempty"`
	ReadIOs    *float64 `json:"read_ios,omitempty"`
	ReadBytes  *float64 `json:"read_bytes,omitempty"`
	WriteIOs   *float64 `json:"write_ios,omitempty"`
	WriteBytes *float64 `json:"write_bytes,omitempty"`
	IOTicks    *float64 `json:"io_ticks,omitempty"`
}
