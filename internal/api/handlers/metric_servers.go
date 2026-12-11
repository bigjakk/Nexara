package handlers

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
)

// All five routes are declared in internal/api/registry_metric_servers.go,
// which states their cluster-scoped permission (view:cluster for the two reads,
// manage:cluster for the three writes) and their parameters; nothing below
// re-checks either.
//
// What stays here is what the declaration cannot do: blanking the write-only
// InfluxDB token and OpenTelemetry headers on every read, mapping PVE's several
// spellings of "no such server" onto a 404, and recording an audit row that
// names the server and never its credentials.

// metricServerMissingPhrases are the ways PVE reports a metric server id that
// is not in status.cfg, from pve-manager PVE/API2/Cluster/MetricServer.pm:
//
//	read    "status server entry '<id>' does not exist"
//	update  "no such server '<id>'"
//	delete  no check at all — it reads the absent entry, then hands its undef
//	        type to PVE::Status::Plugin->lookup, which croaks "cannot lookup
//	        undefined type!" (pve-common src/PVE/SectionConfig.pm).
//
// The croak is safe to read as "no entry with that id" here: a parsed section
// always has a type, because the type *is* the section header, so on this
// endpoint an undefined one means the lookup found nothing.
//
// "no such server" is spelled out rather than shortened to "no such ": the same
// update sub also dies "no such option '<k>'" for a bad delete=, which is the
// operator's own parameter and must keep its 400/502 rather than becoming a 404.
var metricServerMissingPhrases = []string{
	"does not exist",
	"no such server",
	"cannot lookup undefined type",
}

// mapMetricServerError is the metric-server half of mapMissingObjectError. One
// sentence covers read, update and delete: the operator's next move is the same
// whichever verb found the id gone.
func mapMetricServerError(err error) error {
	return mapMissingObjectError("No metric server with that ID — the list may be out of date",
		metricServerMissingPhrases, err)
}

// MetricServerHandler handles metric server configuration endpoints.
type MetricServerHandler struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher
}

// NewMetricServerHandler creates a new MetricServerHandler.
func NewMetricServerHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *MetricServerHandler {
	return &MetricServerHandler{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub}
}

func (h *MetricServerHandler) createProxmoxClient(c fiber.Ctx, clusterID uuid.UUID) (*proxmox.Client, error) {
	return CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
}

// ListServers handles GET /clusters/:cluster_id/metric-servers.
func (h *MetricServerHandler) ListServers(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	servers, err := pxClient.GetMetricServers(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	for i := range servers {
		withholdMetricServerSecrets(&servers[i])
	}
	return RespondItems(c, servers)
}

// CreateServer handles POST /clusters/:cluster_id/metric-servers.
func (h *MetricServerHandler) CreateServer(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	req := proxmox.CreateMetricServerParams{
		ID:     p.String("server_id"),
		Type:   p.String("type"),
		Server: p.String("server"),
		Port:   int(p.Int("port")),
	}
	t := readMetricServerTransport(p)
	req.Disable, req.VerifyCert = t.Disable, t.VerifyCert
	req.MTU, req.Timeout, req.MaxBodySize = t.MTU, t.Timeout, t.MaxBodySize
	req.Proto, req.Path, req.InfluxDBProto = t.Proto, t.Path, t.InfluxDBProto
	req.Organization, req.Bucket, req.Token = t.Organization, t.Bucket, t.Token
	req.APIPathPrefix, req.MetricServerOTel = t.APIPathPrefix, t.OTel

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.CreateMetricServer(c.Context(), req); err != nil {
		return mapDuplicateNameError("A metric server with that ID already exists", err)
	}
	// Names only. The token and the headers are write-only and view:audit is a
	// default Viewer grant, so the details payload is picked field by field
	// rather than taken from Params.Raw().
	details, _ := json.Marshal(map[string]string{"id": req.ID, "type": req.Type})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "metric_server", req.ID, "created", details)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// GetServer handles GET /clusters/:cluster_id/metric-servers/:server_id.
func (h *MetricServerHandler) GetServer(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	serverID := p.String("server_id")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	server, err := pxClient.GetMetricServer(c.Context(), serverID)
	if err != nil {
		return mapMetricServerError(err)
	}
	if server != nil {
		withholdMetricServerSecrets(server)
	}
	return c.JSON(server)
}

// UpdateServer handles PUT /clusters/:cluster_id/metric-servers/:server_id.
func (h *MetricServerHandler) UpdateServer(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	serverID := p.String("server_id")
	// Proxmox requires server and port on every update (the base plugin
	// declares both, pve-common SectionConfig.pm updateSchema), and so does
	// the declaration.
	port := int(p.Int("port"))
	req := proxmox.UpdateMetricServerParams{
		Server: p.String("server"),
		Port:   &port,
		Delete: p.String("delete"),
	}
	t := readMetricServerTransport(p)
	req.Disable, req.VerifyCert = t.Disable, t.VerifyCert
	req.MTU, req.Timeout, req.MaxBodySize = t.MTU, t.Timeout, t.MaxBodySize
	req.Proto, req.Path, req.InfluxDBProto = t.Proto, t.Path, t.InfluxDBProto
	req.Organization, req.Bucket, req.Token = t.Organization, t.Bucket, t.Token
	req.APIPathPrefix, req.MetricServerOTel = t.APIPathPrefix, t.OTel

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := h.metricServerSecretRedirectGate(c, pxClient, clusterID, serverID, req); err != nil {
		return err
	}
	before := readBefore(c.Context(), pxClient)(proxmox.ObserveMetricServer(serverID))
	if err := pxClient.UpdateMetricServer(c.Context(), serverID, req); err != nil {
		return mapMetricServerError(err)
	}
	details, _ := json.Marshal(auditFields(map[string]any{"id": serverID}, auditSentOf(req), before, pvefield.MetricServer))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "metric_server", serverID, "updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteServer handles DELETE /clusters/:cluster_id/metric-servers/:server_id.
func (h *MetricServerHandler) DeleteServer(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	serverID := p.String("server_id")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteMetricServer(c.Context(), serverID); err != nil {
		return mapMetricServerError(err)
	}
	details, _ := json.Marshal(map[string]string{"id": serverID})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "metric_server", serverID, "deleted", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// metricServerTransport is the block of status.cfg options create and update
// share, read once out of the validated parameters.
//
// One reader for both so the two cannot drift on which fields they accept —
// they are the same block, declared once in metricServerTransportParams
// (internal/api/registry_metric_servers.go), so a field added there has exactly
// one place to be wired in.
//
// Disable and VerifyCert are *int because Proxmox reads "absent" as "leave the
// stored value alone" and "0" as "turn it off"; collapsing the two would write
// disable=0 onto every server whose editor never touched the checkbox. The
// OpenTelemetry options are sent only when given, for the same reason and
// because a Proxmox VE older than 9.0 refuses each of them.
type metricServerTransport struct {
	Disable       *int
	VerifyCert    *int
	MTU           int
	Timeout       int
	MaxBodySize   int
	Proto         string
	Path          string
	InfluxDBProto string
	Organization  string
	Bucket        string
	Token         string
	APIPathPrefix string
	OTel          proxmox.MetricServerOTel
}

func readMetricServerTransport(p *apischema.Params) metricServerTransport {
	return metricServerTransport{
		Disable:       optIntPtr(p.OptInt("disable")),
		VerifyCert:    optIntPtr(p.OptInt("verify-certificate")),
		MTU:           int(p.Int("mtu")),
		Timeout:       int(p.Int("timeout")),
		MaxBodySize:   int(p.Int("max-body-size")),
		Proto:         p.String("proto"),
		Path:          p.String("path"),
		InfluxDBProto: p.String("influxdbproto"),
		Organization:  p.String("organization"),
		Bucket:        p.String("bucket"),
		Token:         p.String("token"),
		APIPathPrefix: p.String("api-path-prefix"),
		OTel: proxmox.MetricServerOTel{
			OTelProtocol:           p.String("otel-protocol"),
			OTelPath:               p.String("otel-path"),
			OTelTimeout:            optIntPtr(p.OptInt("otel-timeout")),
			OTelHeaders:            p.String("otel-headers"),
			OTelVerifySSL:          optIntPtr(p.OptInt("otel-verify-ssl")),
			OTelMaxBodySize:        optIntPtr(p.OptInt("otel-max-body-size")),
			OTelResourceAttributes: p.String("otel-resource-attributes"),
			OTelCompression:        p.String("otel-compression"),
		},
	}
}

// withholdMetricServerSecrets blanks what a read must not return: the
// InfluxDB token, which Proxmox keeps in /etc/pve/priv and never returns
// anyway, and the OpenTelemetry headers, which it returns to any reader and
// which can hold a bearer token. Nexara treats both as write-only: an edit
// that leaves one blank keeps the stored value.
func withholdMetricServerSecrets(s *proxmox.MetricServerConfig) {
	s.Token, s.OTelHeaders = "", ""
}

// metricServerDeleteSplit splits an update's delete list as Proxmox does
// (the property list format: NUL, semicolon, comma or whitespace).
var metricServerDeleteSplit = regexp.MustCompile(`[\x00;,\s]+`)

// metricServerSecretRedirectGate is the credential-redirect gate of a metric
// server update (credential_redirect.go). The stored secret, an InfluxDB token
// or OpenTelemetry headers, is only ever sent to the address it was saved for,
// so moving the server, port, protocol or path, or turning the certificate
// check off, takes the secret entered again (or cleared). Proxmox never returns
// the token, so one stored by somebody else cannot be seen, only kept; the
// OpenTelemetry headers are read from Proxmox, which does return them. An
// InfluxDB server that speaks UDP after the update sends no token, so it is not
// gated. The comparison is against a fresh read, unnormalised, and the refusal
// is audited by field name alone.
func (h *MetricServerHandler) metricServerSecretRedirectGate(c fiber.Ctx, pxClient *proxmox.Client,
	clusterID uuid.UUID, serverID string, req proxmox.UpdateMetricServerParams) error {
	deleted := map[string]bool{}
	for _, name := range metricServerDeleteSplit.Split(req.Delete, -1) {
		deleted[name] = true
	}
	influxResent := req.Token != "" || deleted["token"]
	otelResent := req.OTelHeaders != "" || deleted["otel-headers"]
	if influxResent && otelResent {
		return nil
	}
	stored, err := pxClient.GetMetricServer(c.Context(), serverID)
	if err != nil {
		return mapMetricServerError(err)
	}
	field := ""
	switch {
	case stored.Type == "influxdb" && !influxResent:
		field = influxRedirectField(stored, req, deleted)
	case stored.Type == "opentelemetry" && !otelResent && otelHeadersStored(stored.OTelHeaders):
		field = otelRedirectField(stored, req, deleted)
	}
	if field == "" {
		return nil
	}
	details, _ := json.Marshal(map[string]string{"id": serverID, "field": field})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "metric_server", serverID, "credential_redirect_refused", details)
	if stored.Type == "influxdb" {
		return errCredentialRedirect("server address or connection settings", "token")
	}
	return errCredentialRedirect("server address or connection settings", "headers")
}

// otelHeadersStored reports whether a stored otel-headers value holds any
// header: Proxmox keeps base64 of JSON, and "{}" is how they are removed.
func otelHeadersStored(b64 string) bool {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return b64 != ""
	}
	t := strings.TrimSpace(string(raw))
	return t != "" && t != "{}"
}

// certCheckOff reports an update turning a verification flag off that was on
// (an unset one is on: Proxmox's default is 1).
func certCheckOff(sent, stored *int) bool {
	return sent != nil && *sent == 0 && (stored == nil || *stored != 0)
}

func influxRedirectField(stored *proxmox.MetricServerConfig, req proxmox.UpdateMetricServerParams, deleted map[string]bool) string {
	proto := func(p string) string {
		if p == "" {
			return "udp"
		}
		return p
	}
	after := proto(stored.InfluxDBProto)
	switch {
	case req.InfluxDBProto != "":
		after = req.InfluxDBProto
	case deleted["influxdbproto"]:
		after = "udp"
	}
	if after == "udp" {
		return ""
	}
	switch {
	case credentialRedirected(req.Server, stored.Server, "stored", ""):
		return "server"
	case req.Port != nil && *req.Port != stored.Port:
		return "port"
	case after != proto(stored.InfluxDBProto):
		return "influxdbproto"
	case req.Path != "" && req.Path != stored.Path:
		return "path"
	case (req.APIPathPrefix != "" && req.APIPathPrefix != stored.APIPathPrefix) ||
		(deleted["api-path-prefix"] && stored.APIPathPrefix != ""):
		return "api-path-prefix"
	case certCheckOff(req.VerifyCert, stored.VerifyCert):
		return "verify-certificate"
	}
	return ""
}

func otelRedirectField(stored *proxmox.MetricServerConfig, req proxmox.UpdateMetricServerParams, deleted map[string]bool) string {
	switch {
	case credentialRedirected(req.Server, stored.Server, "stored", ""):
		return "server"
	case req.Port != nil && *req.Port != stored.Port:
		return "port"
	case req.OTelProtocol != "" && req.OTelProtocol != stored.OTelProtocol:
		return "otel-protocol"
	case (req.OTelPath != "" && req.OTelPath != stored.OTelPath) || (deleted["otel-path"] && stored.OTelPath != ""):
		return "otel-path"
	case deleted["otel-protocol"] && stored.OTelProtocol != "":
		return "otel-protocol"
	case certCheckOff(req.OTelVerifySSL, stored.OTelVerifySSL):
		return "otel-verify-ssl"
	}
	return ""
}
