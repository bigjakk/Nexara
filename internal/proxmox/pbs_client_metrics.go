package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// metricServerPath is the config path of one kind of metric server, refusing a
// kind PBS does not have so a caller's string never becomes part of a path.
func metricServerPath(kind string) (string, error) {
	switch kind {
	case PBSMetricInfluxHTTP, PBSMetricInfluxUDP:
		return "/config/metrics/" + kind, nil
	}
	return "", fmt.Errorf("%w: %q is not a metric server type", ErrInvalidInput, kind)
}

// ListPBSMetricServers lists the metric servers of both kinds (/admin/metrics,
// Sys.Audit on /). PBS answers the raw digest of metricserver.cfg beside the
// list; it is dropped here, because that file holds the tokens.
func (c *PBSClient) ListPBSMetricServers(ctx context.Context) ([]PBSMetricServer, error) {
	var wire []pbsMetricServerWire
	if err := c.do(ctx, "/admin/metrics", &wire); err != nil {
		return nil, fmt.Errorf("list PBS metric servers: %w", err)
	}
	out := make([]PBSMetricServer, 0, len(wire))
	for _, w := range wire {
		out = append(out, PBSMetricServer{
			Name: w.Name, Type: w.Type, Enable: w.Enable == nil || bool(*w.Enable), Server: w.Server, Comment: w.Comment,
		})
	}
	return out, nil
}

// GetPBSInfluxHTTP reads one InfluxDB HTTP server, its token already stripped
// by PBS, and the digest of metricserver.cfg.
func (c *PBSClient) GetPBSInfluxHTTP(ctx context.Context, name string) (*PBSInfluxHTTP, string, error) {
	if err := validatePathSegment("metric server name", name); err != nil {
		return nil, "", err
	}
	var wire pbsInfluxHTTPWire
	digest, err := c.doWithDigest(ctx, "/config/metrics/influxdb-http/"+url.PathEscape(name), &wire)
	if err != nil {
		return nil, "", fmt.Errorf("get PBS InfluxDB HTTP server %s: %w", name, err)
	}
	server := wire.server()
	return &server, digest, nil
}

// GetPBSInfluxUDP reads one InfluxDB UDP server and the digest of metricserver.cfg.
func (c *PBSClient) GetPBSInfluxUDP(ctx context.Context, name string) (*PBSInfluxUDP, string, error) {
	if err := validatePathSegment("metric server name", name); err != nil {
		return nil, "", err
	}
	var wire pbsInfluxUDPWire
	digest, err := c.doWithDigest(ctx, "/config/metrics/influxdb-udp/"+url.PathEscape(name), &wire)
	if err != nil {
		return nil, "", fmt.Errorf("get PBS InfluxDB UDP server %s: %w", name, err)
	}
	server := wire.server()
	return &server, digest, nil
}

// CreatePBSMetricServer adds a server of kind: form holds name and its
// settings, token included for an HTTP one. PBS tests the connection first when
// the server is enabled.
func (c *PBSClient) CreatePBSMetricServer(ctx context.Context, kind string, form url.Values) error {
	path, err := metricServerPath(kind)
	if err != nil {
		return err
	}
	if err := c.doPost(ctx, path, form, nil); err != nil {
		return fmt.Errorf("create PBS metric server %s: %w", form.Get("name"), err)
	}
	return nil
}

// UpdatePBSMetricServer changes a server: form holds what to set, the
// properties to clear as delete and the digest of metricserver.cfg.
func (c *PBSClient) UpdatePBSMetricServer(ctx context.Context, kind, name string, form url.Values) error {
	path, err := metricServerPath(kind)
	if err != nil {
		return err
	}
	if err := validatePathSegment("metric server name", name); err != nil {
		return err
	}
	if err := c.doPut(ctx, path+"/"+url.PathEscape(name), form, nil); err != nil {
		return fmt.Errorf("update PBS metric server %s: %w", name, err)
	}
	return nil
}

// DeletePBSMetricServer removes a server; digest, when set, is that of the read
// the removal was decided from.
func (c *PBSClient) DeletePBSMetricServer(ctx context.Context, kind, name, digest string) error {
	path, err := metricServerPath(kind)
	if err != nil {
		return err
	}
	if err := validatePathSegment("metric server name", name); err != nil {
		return err
	}
	path += "/" + url.PathEscape(name)
	if digest != "" {
		path += "?" + url.Values{"digest": {digest}}.Encode()
	}
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete PBS metric server %s: %w", name, err)
	}
	return nil
}
