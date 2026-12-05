package proxmox

// PBS metric servers and traffic control rules (proxmox-backup
// src/api2/admin/metrics.rs, config/metrics/*.rs, config/traffic_control.rs).

// Metric server kinds, the path segment under /config/metrics and the list's type.
const (
	PBSMetricInfluxHTTP = "influxdb-http"
	PBSMetricInfluxUDP  = "influxdb-udp"
)

// PBSMetricServer is an entry of the metric server list: PBS leaves enable out
// for an enabled server, so Enable is true unless PBS said false.
type PBSMetricServer struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Enable  bool   `json:"enable"`
	Server  string `json:"server"`
	Comment string `json:"comment,omitempty"`
}

type pbsMetricServerWire struct {
	Name    string    `json:"name"`
	Type    string    `json:"type"`
	Enable  *FlexBool `json:"enable"`
	Server  string    `json:"server"`
	Comment string    `json:"comment"`
}

// PBSInfluxHTTP is an InfluxDB HTTP server as PBS reads it. PBS strips the
// token on every read, and so does Nexara: there is no field for it.
type PBSInfluxHTTP struct {
	Name         string `json:"name"`
	URL          string `json:"url"`
	Enable       bool   `json:"enable"`
	Organization string `json:"organization,omitempty"`
	Bucket       string `json:"bucket,omitempty"`
	MaxBodySize  *int64 `json:"max-body-size,omitempty"`
	VerifyTLS    *bool  `json:"verify-tls,omitempty"`
	Comment      string `json:"comment,omitempty"`
}

type pbsInfluxHTTPWire struct {
	Name         string    `json:"name"`
	URL          string    `json:"url"`
	Enable       *FlexBool `json:"enable"`
	Organization string    `json:"organization"`
	Bucket       string    `json:"bucket"`
	MaxBodySize  *int64    `json:"max-body-size"`
	VerifyTLS    *FlexBool `json:"verify-tls"`
	Comment      string    `json:"comment"`
}

func (w pbsInfluxHTTPWire) server() PBSInfluxHTTP {
	out := PBSInfluxHTTP{
		Name: w.Name, URL: w.URL, Enable: w.Enable == nil || bool(*w.Enable),
		Organization: w.Organization, Bucket: w.Bucket, MaxBodySize: w.MaxBodySize, Comment: w.Comment,
	}
	if w.VerifyTLS != nil {
		v := bool(*w.VerifyTLS)
		out.VerifyTLS = &v
	}
	return out
}

// PBSInfluxUDP is an InfluxDB UDP server as PBS reads it.
type PBSInfluxUDP struct {
	Name    string `json:"name"`
	Host    string `json:"host"`
	Enable  bool   `json:"enable"`
	MTU     *int64 `json:"mtu,omitempty"`
	Comment string `json:"comment,omitempty"`
}

type pbsInfluxUDPWire struct {
	Name    string    `json:"name"`
	Host    string    `json:"host"`
	Enable  *FlexBool `json:"enable"`
	MTU     *int64    `json:"mtu"`
	Comment string    `json:"comment"`
}

func (w pbsInfluxUDPWire) server() PBSInfluxUDP {
	return PBSInfluxUDP{
		Name: w.Name, Host: w.Host, Enable: w.Enable == nil || bool(*w.Enable), MTU: w.MTU, Comment: w.Comment,
	}
}

// PBSTrafficRule is a traffic control rule. Rates are PBS's own text ("10 MiB",
// bytes per second with an optional unit); the current rates are bytes per
// second and come only with the list.
type PBSTrafficRule struct {
	Name       string     `json:"name"`
	Comment    string     `json:"comment,omitempty"`
	Network    []string   `json:"network"`
	RateIn     FlexString `json:"rate-in,omitempty"`
	BurstIn    FlexString `json:"burst-in,omitempty"`
	RateOut    FlexString `json:"rate-out,omitempty"`
	BurstOut   FlexString `json:"burst-out,omitempty"`
	Timeframe  []string   `json:"timeframe,omitempty"`
	Users      []string   `json:"users,omitempty"`
	CurRateIn  *int64     `json:"cur-rate-in,omitempty"`
	CurRateOut *int64     `json:"cur-rate-out,omitempty"`
}
