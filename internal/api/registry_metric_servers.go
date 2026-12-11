package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// The shared declaration vocabulary this file uses — clusterScope,
// clusterCheck, clusterParams, withParams, optString and optCount — lives in
// registry_vms.go, where the first migrated domain defined it.

// metricServerScope is the collection all five routes hang off.
const metricServerScope = clusterScope + "/metric-servers"

// metricServerIDParam is a metric server's id in status.cfg.
//
// Deliberately looser than pve-configid, for the reason poolIDParam gives: the
// section may have been created outside Nexara, and a format this API refuses
// would make an existing server un-gettable, un-editable and un-deletable. The
// bound matches the section-config ceiling Proxmox applies generally.
//
// The rule is the catalogue's pve-object-id, the same one the firewall and
// SDN object names take; its entry records that PVE's own rule for this id
// is pve-configid, which this is a superset of.
func metricServerIDParam(source apischema.Source, description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Source:      source,
		Pattern:     apischema.Rule("pve-object-id"),
		MaxLength:   apischema.Ptr(100),
		Typetext:    "<id>",
		Description: description,
	}
}

// metricServerPathParams is the pair every per-server route carries.
func metricServerPathParams() apischema.Properties {
	return clusterParams(apischema.Properties{
		"server_id": metricServerIDParam(apischema.SourcePath, "Metric server id, as the listing reports it."),
	})
}

// metricServerTokenParam is the InfluxDB v2 API token.
//
// WRITE-ONLY, and both halves of that are enforced elsewhere rather than here:
// the two read endpoints blank Token before responding, and the audit rows for
// all three writes record only the id (and the type, on create) rather than
// Params.Raw() — which matters because view:audit is a default Viewer grant, so
// a Raw() payload would publish this token to every Viewer on the instance.
var metricServerTokenParam = apischema.Property{
	Type:      apischema.String,
	Optional:  true,
	MaxLength: apischema.Ptr(1024),
	Typetext:  "<token>",
	Description: "InfluxDB 2 API token, for the HTTP(S) transports. Write-only: never returned by a read, and " +
		"never recorded in an audit row.",
}

// metricServerOTelHeadersParam is an OpenTelemetry server's HTTP headers,
// write-only as the token is: Proxmox stores them in status.cfg and returns
// them to any reader, and they can hold a bearer token, so Nexara's reads
// blank them (the operator's decision, the one deviation from Proxmox here).
var metricServerOTelHeadersParam = apischema.Property{
	Type:      apischema.String,
	Optional:  true,
	MaxLength: apischema.Ptr(1024),
	Typetext:  "<base64>",
	Description: "OpenTelemetry: extra HTTP headers, a JSON object encoded as base64. Write-only: never returned " +
		"by a read, and never recorded in an audit row; left out, the stored headers stay.",
}

// metricServerFlag is one of the PVE-style 0/1 flags, declared as an integer
// with NO default: see metricServerTransportParams.
func metricServerFlag(description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.Integer,
		Optional:    true,
		Minimum:     apischema.Ptr(0.0),
		Maximum:     apischema.Ptr(1.0),
		Typetext:    "<0|1>",
		Description: description,
	}
}

// metricServerTransportParams are the fields create and update share.
//
// They are Proxmox's own status.cfg vocabulary, and the values are theirs to
// version and reject — so this closes the parameter SET without restating an
// enum that would date on the next PVE release. What it does pin is the
// PVE-style 0/1 flags, declared as integers with NO default. "The caller said
// nothing" and "the caller said 0" stay distinguishable either way — the
// handler forwards them as *int built from p.OptInt, which a default cannot
// fool (apischema.Property.Default) — but a declared default would document
// every save that never touched the checkbox as writing it.
//
// The otel-* keys are pve-manager 9.0's (PVE/Status/OpenTelemetry.pm). No
// version check: status.cfg is cluster-wide, and an older Proxmox refuses a
// key it does not know and writes nothing.
func metricServerTransportParams() apischema.Properties {
	return apischema.Properties{
		"disable": metricServerFlag("1 stops Proxmox sending to this server without removing it. Omitted leaves " +
			"the stored value alone."),
		"verify-certificate": metricServerFlag("InfluxDB over HTTPS: 0 accepts the server's TLS certificate without " +
			"verifying it. Omitted leaves the stored value alone."),
		"mtu": optCount(65536, "InfluxDB or Graphite over UDP: the MTU of the datagrams sent. Proxmox takes 512 "+
			"to 65536."),
		"timeout": optCount(86400, "Graphite over TCP: the socket timeout; InfluxDB over HTTP(S): the request "+
			"timeout. In seconds."),
		"proto":         optString(16, "<udp|tcp>", "Graphite's transport."),
		"path":          optString(256, "<path>", "Graphite's root metric path, such as proxmox."),
		"influxdbproto": optString(32, "<udp|http|https>", "InfluxDB's transport: UDP, or InfluxDB 2's HTTP(S) API."),
		"organization":  optString(256, "<string>", "InfluxDB 2 organization, for the HTTP(S) transports."),
		"bucket":        optString(256, "<string>", "InfluxDB 2 bucket, for the HTTP(S) transports."),
		"token":         metricServerTokenParam,
		"max-body-size": optCount(1<<30, "InfluxDB over HTTP(S): the batch size, in bytes."),
		"api-path-prefix": optString(1024, "<path>", "InfluxDB over HTTP(S): a path Proxmox puts between "+
			"<host>:<port>/ and /api2/, for a server behind a reverse proxy."),
		"otel-protocol": optString(16, "<http|https>", "OpenTelemetry: the protocol of the OTLP endpoint."),
		"otel-path":     optString(1024, "<path>", "OpenTelemetry: the path of the OTLP endpoint."),
		"otel-timeout": {
			Type:        apischema.Integer,
			Optional:    true,
			Minimum:     apischema.Ptr(1.0),
			Maximum:     apischema.Ptr(10.0),
			Typetext:    "<integer>",
			Description: "OpenTelemetry: the request timeout, in seconds.",
		},
		"otel-headers": metricServerOTelHeadersParam,
		"otel-verify-ssl": metricServerFlag("OpenTelemetry over HTTPS: 0 accepts the server's TLS certificate " +
			"without verifying it. Omitted leaves the stored value alone."),
		"otel-max-body-size": {
			Type:        apischema.Integer,
			Optional:    true,
			Minimum:     apischema.Ptr(1024.0),
			Typetext:    "<integer>",
			Description: "OpenTelemetry: the largest request body, in bytes.",
		},
		"otel-resource-attributes": optString(1024, "<base64>", "OpenTelemetry: extra resource attributes, a "+
			"JSON object encoded as base64."),
		"otel-compression": optString(16, "<none|gzip>", "OpenTelemetry: how the requests are compressed."),
	}
}

// registerMetricServerEndpoints declares MetricServerHandler's five routes.
//
// Every one is a plain cluster-scoped Check, and the resource is CLUSTER rather
// than a metric_server of its own: these endpoints edit the cluster's
// status.cfg, so the permission that opens them is the one that edits the
// cluster. view:cluster for the two reads, manage:cluster for the three writes.
// That was the hand-placed check and it is carried across unchanged — widening
// or narrowing it is a separate decision, not a migration.
func registerMetricServerEndpoints(reg *Registry, h *handlers.MetricServerHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   metricServerScope,
		Description: "List the cluster's external metric servers (InfluxDB, Graphite, OpenTelemetry). The InfluxDB " +
			"token (token) and the OpenTelemetry headers (otel-headers) are blanked on every row — they are write-only.",
		Group:       "Metrics",
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListServers,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   metricServerScope,
		Description: "Register an external metric server on the cluster. Proxmox first tests the connection to " +
			"an enabled server, and to an OpenTelemetry one even when disabled, and saves nothing if that fails. " +
			"The OpenTelemetry options are sent only when given, because a Proxmox VE older than 9.0 " +
			"refuses each of them.",
		Group:       "Metrics",
		Permissions: clusterCheck("manage", "cluster"),
		Parameters: clusterParams(withParams(apischema.Properties{
			// Named server_id rather than "id", with "id" kept as an ALIAS so
			// every existing caller and Nexara's own dialog keep working.
			// checkPathParams refuses a parameter NAMED id that resolves to
			// anything but the path, because clusterIDFromParam falls back to
			// that name when a route has no :cluster_id — and the refusal is
			// about the NAME rather than about whether this particular path
			// happens to make it safe. An "id" alias stays legal for the same
			// reason registry_replication.go's job_id does: it does not claim
			// to name a cluster.
			"server_id": func() apischema.Property {
				p := metricServerIDParam(apischema.SourceAuto, "Id for the new server, as it will appear in status.cfg. Also accepted as \"id\".")
				p.Alias = "id"
				return p
			}(),
			"type": {
				Type:      apischema.String,
				MinLength: apischema.Ptr(1),
				MaxLength: apischema.Ptr(32),
				Typetext:  "<influxdb|graphite|opentelemetry>",
				Description: "Server kind; opentelemetry needs Proxmox VE 9.0. Proxmox owns this vocabulary and " +
					"rejects one it does not know.",
			},
			"server": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(256),
				Typetext:    "<host>",
				Description: "Hostname or address Proxmox sends to.",
			},
			"port": {
				Type:        apischema.Integer,
				Minimum:     apischema.Ptr(1.0),
				Maximum:     apischema.Ptr(65535.0),
				Typetext:    "<integer>",
				Description: "Destination port.",
			},
		}, metricServerTransportParams())),
		Handler: h.CreateServer,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   metricServerScope + "/:server_id",
		Description: "Get one metric server's configuration. The InfluxDB token and the OpenTelemetry headers " +
			"are blanked — they are write-only.",
		Group:       "Metrics",
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  metricServerPathParams(),
		Handler:     h.GetServer,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   metricServerScope + "/:server_id",
		Description: "Update a metric server. Proxmox requires server and port on every update; any other field " +
			"left out keeps its stored value, and delete names the options to reset, comma-separated. Proxmox " +
			"first tests the connection, as on create. If that fails it keeps none of the update but a new or " +
			"cleared InfluxDB token, which it writes before the test (InfluxDB.pm on_update_hook). A blank " +
			"token or otel-headers keeps the stored one, and a change that would send it to another address (server, " +
			"port, protocol or path, or a certificate check turned off) is refused (400) until the token or " +
			"headers are sent again or deleted; an InfluxDB UDP server sends no token and is not gated.",
		Group:       "Metrics",
		Permissions: clusterCheck("manage", "cluster"),
		// server and port are required because Proxmox requires them: its
		// update schema keeps a property the base plugin declares required
		// (pve-common SectionConfig.pm updateSchema; PVE/Status/Plugin.pm), so a
		// PUT without either is Proxmox's 400.
		Parameters: withParams(metricServerPathParams(), withParams(apischema.Properties{
			"server": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(256),
				Typetext:    "<host>",
				Description: "Hostname or address Proxmox sends to; required on every update, as Proxmox requires it.",
			},
			"port": {
				Type:        apischema.Integer,
				Minimum:     apischema.Ptr(1.0),
				Maximum:     apischema.Ptr(65535.0),
				Typetext:    "<integer>",
				Description: "Destination port; required on every update, as Proxmox requires it.",
			},
			"delete": optString(1024, "<option[,option...]>", "Options to reset to their defaults, comma-separated, as Proxmox spells them."),
		}, metricServerTransportParams())),
		Handler: h.UpdateServer,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        metricServerScope + "/:server_id",
		Description: "Remove a metric server from the cluster's status.cfg.",
		Group:       "Metrics",
		Permissions: clusterCheck("manage", "cluster"),
		Parameters:  metricServerPathParams(),
		Handler:     h.DeleteServer,
	})
}
