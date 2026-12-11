package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// pbsMetricNameParam is a metric server's or traffic rule's name as a PATH
// parameter: METRIC_SERVER_ID_SCHEMA and TRAFFIC_CONTROL_ID_SCHEMA are both
// PROXMOX_SAFE_ID of 3 to 32, anchored so that "." and ".." are refused (the
// client builds the path by concatenation).
var pbsMetricNameParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     pbsSafeIDPattern,
	MinLength:   apischema.Ptr(3),
	MaxLength:   apischema.Ptr(32),
	Typetext:    "<name>",
	Description: "The name, as the list reports it.",
}

// pbsMetricCommentParam is a comment: PBS's single-line comment of 128.
var pbsMetricCommentParam = optString(128, "<comment>", "A single-line comment.")

// pbsMetricParams are the settings a metric server create and update share, by
// kind. create makes the address required, as PBS does.
func pbsMetricParams(kind string, create bool) apischema.Properties {
	enable := optTristateBool("Enabled. PBS tests the connection to an enabled server before it saves it.")
	params := apischema.Properties{"enable": enable, "comment": pbsMetricCommentParam}
	if kind == "influxdb-http" {
		url := optString(2048, "<url>", "The InfluxDB server's URL, http:// or https:// with an optional port.")
		if create {
			url.Optional = false
			url.MinLength = apischema.Ptr(1)
		}
		params["url"] = url
		params["organization"] = apischema.Property{
			Type: apischema.String, Optional: true, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(32),
			Typetext: "<organization>", Description: "The InfluxDB organization. PBS's default is proxmox.",
		}
		params["bucket"] = apischema.Property{
			Type: apischema.String, Optional: true, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(32),
			Typetext: "<bucket>", Description: "The InfluxDB bucket. PBS's default is proxmox.",
		}
		params["token"] = optString(4096, "<token>", "The API token. Write-only: never returned, logged or audited.")
		params["max-body-size"] = apischema.Property{
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(4294967295.0),
			Typetext: "<bytes>", Description: "The largest request body PBS sends. PBS's default is 25000000.",
		}
		params["verify-tls"] = optTristateBool("Validate the server's certificate. PBS's default is true.")
		return params
	}
	host := optString(512, "<host>:<port>", "The host, a name or an address, and its port.")
	if create {
		host.Optional = false
		host.MinLength = apischema.Ptr(1)
	}
	params["host"] = host
	params["mtu"] = apischema.Property{
		Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(65535.0),
		Typetext: "<bytes>", Description: "The MTU. PBS's default is 1500.",
	}
	return params
}

// pbsMetricDeleteParam is the delete list of an update, the properties PBS can
// clear for the kind.
func pbsMetricDeleteParam(values ...string) apischema.Property {
	return apischema.Property{
		Type: apischema.Array, Optional: true, MaxLength: apischema.Ptr(len(values)),
		Items:       &apischema.Property{Type: apischema.String, Enum: values},
		Typetext:    "<property>[,<property>...]",
		Description: "Settings to clear. delete=enable puts PBS's default back, which is enabled.",
	}
}

// registerPBSMetricEndpoints declares the Metric Server and Traffic Control
// routes of a PBS server: each a host route of the "PBS Server" group, gated
// through requirePBSHostPerm (resource pbs).
func registerPBSMetricEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/metric-servers",
		Description: "List the metric servers of a PBS server, both kinds: name, type (influxdb-http or " +
			"influxdb-udp), enable, server (the URL or the host and port) and comment. PBS's digest of the file " +
			"that holds the tokens is not passed on. Requires view:pbs on the server's cluster, or the " +
			"instance-wide view:pbs when it is standalone; PBS asks Nexara's token for Sys.Audit on /.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListPBSMetricServers,
	})
	kinds := []struct {
		kind, label string
		get         func(fiber.Ctx, *apischema.Params) error
		create      func(fiber.Ctx, *apischema.Params) error
		update      func(fiber.Ctx, *apischema.Params) error
		del         func(fiber.Ctx, *apischema.Params) error
		clearable   []string
	}{
		{"influxdb-http", "InfluxDB HTTP", h.GetPBSInfluxHTTP, h.CreatePBSInfluxHTTP, h.UpdatePBSInfluxHTTP,
			h.DeletePBSInfluxHTTP, []string{"enable", "token", "bucket", "organization", "max-body-size", "verify-tls", "comment"}},
		{"influxdb-udp", "InfluxDB UDP", h.GetPBSInfluxUDP, h.CreatePBSInfluxUDP, h.UpdatePBSInfluxUDP,
			h.DeletePBSInfluxUDP, []string{"enable", "mtu", "comment"}},
	}
	for _, k := range kinds {
		base := pbsBackupScope + "/metric-servers/" + k.kind
		reg.Register(Endpoint{
			Method: fiber.MethodGet,
			Path:   base + "/:name",
			Description: "Read one " + k.label + " metric server and the save_token of metricserver.cfg, answered as " +
				"{\"server\", \"save_token\"}. PBS never returns a token and neither does Nexara. Requires view:pbs on " +
				"the server's cluster, or the instance-wide view:pbs when it is standalone; PBS asks Nexara's token " +
				"for Sys.Audit on /.",
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters:  pbsParams(apischema.Properties{"name": pbsMetricNameParam}),
			Handler:     k.get,
		})
		createParams := pbsMetricParams(k.kind, true)
		createParams["name"] = pbsMetricNameParam
		reg.Register(Endpoint{
			Method: fiber.MethodPost,
			Path:   base,
			Description: "Add a " + k.label + " metric server. enable is always sent (true when the body omits it), " +
				"so what PBS tests is what the caller chose; PBS tests an enabled server's connection first and " +
				"refuses it when it cannot connect. A write PBS does not answer in time is 504: it may have saved the " +
				"server. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is " +
				"standalone; PBS asks Nexara's token for Sys.Modify on /. Audited as pbs_metric_server_created, " +
				"naming the fields and never the token.",
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters:  pbsParams(createParams),
			Handler:     k.create,
		})
		updateParams := pbsMetricParams(k.kind, false)
		updateParams["name"] = pbsMetricNameParam
		updateParams["save_token"] = pbsSaveTokenParam
		updateParams["delete"] = pbsMetricDeleteParam(k.clearable...)
		reg.Register(Endpoint{
			Method: fiber.MethodPut,
			Path:   base + "/:name",
			Description: "Change a " + k.label + " metric server: only what the body names is sent, delete clears " +
				"settings, and save_token, the one the read answered, makes the change fail with 409 when " +
				"metricserver.cfg has changed since. An InfluxDB HTTP change that moves the url or turns verify-tls off " +
				"without a new token (or delete=token) is refused with 400: the stored token goes only to the address it was " +
				"saved for. PBS tests an enabled server's connection first. A write PBS " +
				"does not answer in time is 504. Requires manage:pbs on the server's cluster, or the instance-wide " +
				"manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /. Audited as " +
				"pbs_metric_server_updated, naming the fields and never the token.",
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters:  pbsParams(updateParams),
			Handler:     k.update,
		})
		reg.Register(Endpoint{
			Method: fiber.MethodDelete,
			Path:   base + "/:name",
			Description: "Remove a " + k.label + " metric server. save_token, the one the read answered, makes the " +
				"removal fail with 409 when metricserver.cfg has changed since. Requires manage:pbs on the " +
				"server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token " +
				"for Sys.Modify on /. Audited as pbs_metric_server_deleted.",
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters: pbsParams(apischema.Properties{
				"name": pbsMetricNameParam, "save_token": pbsSaveTokenParam}),
			Handler: k.del,
		})
	}
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/pull-metrics",
		Description: "Read PBS's own metrics, the ones it sends its metric servers (PBS 3.2.8; an older server " +
			"answers 501), live: the latest of each, or with history the last 30 minutes of them, those after " +
			"start-time. Answered as items {id, metric, timestamp, type, value}, id being host or " +
			"datastore/<name>. PBS lists the host's to a token holding Sys.Audit on /system/status and a " +
			"datastore's to Datastore.Audit, and nothing to one holding neither. Requires view:pbs and " +
			"view:backup on the server's cluster, or the instance-wide ones when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"history": optTristateBool("Include the last 30 minutes. Omitted, the latest values only."),
			"start-time": {
				Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(0.0), Typetext: "<unix time>",
				Description: "With history, only the values after this time. Without it, no effect.",
			},
		}),
		Handler: h.GetPBSPullMetrics,
	})
	registerPBSTrafficEndpoints(reg, h)
}

// pbsTrafficSizeParam is a rate or burst: a byte size with an optional unit
// (B, KB, MB, GB, KiB, MiB, GiB...), up to PBS's 64 characters.
func pbsTrafficSizeParam(description string) apischema.Property {
	return apischema.Property{
		Type: apischema.String, Optional: true, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(64),
		Typetext: "<size>", Description: description,
	}
}

// pbsTrafficListParam is an array of strings, sent to PBS as repeated keys.
func pbsTrafficListParam(maxLen int, typetext, description string) apischema.Property {
	return apischema.Property{
		Type: apischema.Array, Optional: true, MaxLength: apischema.Ptr(maxLen),
		Items:    &apischema.Property{Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(512)},
		Typetext: typetext, Description: description,
	}
}

// pbsTrafficParams are the settings a rule create and update share, PBS's names.
func pbsTrafficParams(create bool) apischema.Properties {
	network := pbsTrafficListParam(64, "<cidr>[,<cidr>...]",
		"The networks (CIDR) whose source addresses the rule applies to. PBS requires at least one on a new rule.")
	if create {
		network.Optional = false
		network.MinLength = apischema.Ptr(1)
	}
	return apischema.Properties{
		"comment":   pbsMetricCommentParam,
		"rate-in":   pbsTrafficSizeParam("The ingress rate limit per second, such as 10 MiB. Omitted, unlimited."),
		"burst-in":  pbsTrafficSizeParam("The ingress burst size. Omitted, PBS uses the rate."),
		"rate-out":  pbsTrafficSizeParam("The egress rate limit per second, such as 10 MiB. Omitted, unlimited."),
		"burst-out": pbsTrafficSizeParam("The egress burst size. Omitted, PBS uses the rate."),
		"network":   network,
		"timeframe": pbsTrafficListParam(64, "<timeframe>[,<timeframe>...]",
			"When the rule is active, such as mon..fri 8-12. Omitted, always."),
		"users": pbsTrafficListParam(64, "<userid>[,<userid>...]",
			"The users whose authenticated requests the rule applies to (PBS 4.0.21). Omitted, all users."),
	}
}

// registerPBSTrafficEndpoints declares the traffic control routes of a PBS server.
func registerPBSTrafficEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/traffic-control",
		Description: "List the traffic control rules of a PBS server with their current ingress and egress rates " +
			"(cur-rate-in and cur-rate-out, bytes per second), answered as {\"items\", \"total\", \"digest\"}: the " +
			"digest of traffic-control.cfg, which holds no secret, goes back with a change. Read through PBS's " +
			"/admin/traffic-control, which asks Sys.Audit where its config list asks Sys.Modify. Requires " +
			"view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone; PBS asks " +
			"Nexara's token for Sys.Audit on /.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListPBSTrafficRules,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/traffic-control/:name",
		Description: "Read one traffic control rule and the digest of the file. Requires view:pbs on the server's " +
			"cluster, or the instance-wide view:pbs when it is standalone; PBS asks Nexara's token for Sys.Audit on /.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(apischema.Properties{"name": pbsMetricNameParam}),
		Handler:     h.GetPBSTrafficRule,
	})
	createParams := pbsTrafficParams(true)
	createParams["name"] = pbsMetricNameParam
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/traffic-control",
		Description: "Add a traffic control rule: network (at least one CIDR) and any of rate-in, burst-in, rate-out, " +
			"burst-out, timeframe, users (PBS 4.0.21, refused with a 400 by an older server) and comment, under PBS's names. Requires manage:pbs on the " +
			"server's cluster, or the instance-wide manage:pbs when it is standalone; PBS asks Nexara's token for " +
			"Sys.Modify on /. Audited as pbs_traffic_rule_created.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(createParams),
		Handler:     h.CreatePBSTrafficRule,
	})
	updateParams := pbsTrafficParams(false)
	updateParams["name"] = pbsMetricNameParam
	updateParams["digest"] = pbsDigestParam
	updateParams["delete"] = apischema.Property{
		Type: apischema.Array, Optional: true, MaxLength: apischema.Ptr(7),
		Items: &apischema.Property{Type: apischema.String, Enum: []string{
			"rate-in", "burst-in", "rate-out", "burst-out", "comment", "timeframe", "users"}},
		Typetext:    "<property>[,<property>...]",
		Description: "Settings to clear: rate-in, burst-in, rate-out, burst-out, comment, timeframe, users.",
	}
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/traffic-control/:name",
		Description: "Change a traffic control rule: only what the body names is sent, a list replaces the whole of it, " +
			"delete clears settings, and digest, the one the read answered, makes the change fail with 409 when " +
			"the rules changed since. Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs " +
			"when it is standalone; PBS asks Nexara's token for Sys.Modify on /. Audited as pbs_traffic_rule_updated.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(updateParams),
		Handler:     h.UpdatePBSTrafficRule,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/traffic-control/:name",
		Description: "Remove a traffic control rule; digest, the one the read answered, makes the removal fail with 409 " +
			"when the rules changed since. Requires manage:pbs on the server's cluster, or the instance-wide " +
			"manage:pbs when it is standalone; PBS asks Nexara's token for Sys.Modify on /. Audited as " +
			"pbs_traffic_rule_deleted.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(apischema.Properties{"name": pbsMetricNameParam, "digest": pbsDigestParam}),
		Handler:     h.DeletePBSTrafficRule,
	})
}
