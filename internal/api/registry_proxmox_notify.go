package api

import (
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// Proxmox's own notification system, /cluster/notifications on the cluster: the
// endpoints that send, and the matchers that route to them. NOT Nexara's
// alert notification channels (registry_alerts.go), which share only the word.
// The shared vocabulary (clusterScope, clusterCheck, clusterParams, withParams,
// optString) lives in registry_vms.go.

// notifyScope is the collection the routes hang off.
const notifyScope = clusterScope + "/notifications"

// notifyGroup is the registry Group of these routes.
const notifyGroup = "Proxmox Notifications"

// notifyNameParam is an endpoint's, a matcher's or a target's name in a path.
//
// Looser than pve-configid for the reason metricServerIDParam gives: the object
// may have been made in Proxmox, and an id this API refuses would leave it
// un-gettable, un-editable and un-deletable.
func notifyNameParam(description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Source:      apischema.SourcePath,
		Pattern:     apischema.Rule("pve-object-id"),
		MaxLength:   apischema.Ptr(128),
		Typetext:    "<name>",
		Description: description,
	}
}

// notifyEndpointTypeParam is the kind in an endpoint's path.
func notifyEndpointTypeParam() apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Source:      apischema.SourcePath,
		Enum:        proxmox.NotifyEndpointTypes,
		Typetext:    "<sendmail|smtp|gotify|webhook>",
		Description: "The endpoint's kind.",
	}
}

// registerNotifyEndpoints declares NotifyHandler's routes. All are cluster-scoped:
// view:cluster for the lists, which hold names, kinds, comments and recipients
// never a secret; manage:cluster for an endpoint's detail, which holds a webhook's
// URL, headers and body, and for every write.
func registerNotifyEndpoints(reg *Registry, h *handlers.NotifyHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   notifyScope + "/targets",
		Description: "List Proxmox's notification targets, the endpoints that send, of any kind. " +
			"Proxmox VE 8.1 or later.",
		Group:       notifyGroup,
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListTargets,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   notifyScope + "/matchers",
		Description: "List Proxmox's notification matchers, which route notifications to targets. " +
			"The list carries no digest; a single matcher's read does.",
		Group:       notifyGroup,
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListMatchers,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        notifyScope + "/matcher-fields",
		Description: "List the metadata fields a matcher can match on, as Proxmox names them.",
		Group:       notifyGroup,
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListMatcherFields,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        notifyScope + "/matcher-field-values",
		Description: "List the values Proxmox knows for those fields: the notification types, the backup and replication job ids and the node names.",
		Group:       notifyGroup,
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListMatcherFieldValues,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   notifyScope + "/matchers/:name",
		Description: "Get one matcher, with the digest a write sends back. migrate_to_expression asks Proxmox " +
			"to answer a matcher built of match-* options as the equivalent expression; it is sent only when " +
			"true, and needs every node on pve-manager 9.2.26 or later.",
		Group:       notifyGroup,
		Permissions: clusterCheck("view", "cluster"),
		Parameters: clusterParams(apischema.Properties{
			"name": notifyNameParam("Matcher name, as the list reports it."),
			"migrate_to_expression": {
				Type:     apischema.Boolean,
				Optional: true,
				Source:   apischema.SourceQuery,
				Typetext: "<boolean>",
				Description: "Answer the matcher's match-*, mode and invert-match options as the equivalent " +
					"expression.",
			},
		}),
		Handler: h.GetMatcher,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   notifyScope + "/endpoints/:type/:name",
		Description: "Get one endpoint, with the digest a write sends back. Needs manage:cluster rather than " +
			"view:cluster, because a webhook's URL, headers and body can hold a credential inline. The SMTP " +
			"password, the Gotify token and a webhook's secret values are write-only: Proxmox never returns " +
			"them, and a webhook's secrets are listed by name.",
		Group:       notifyGroup,
		Permissions: clusterCheck("manage", "cluster"),
		Parameters: clusterParams(apischema.Properties{
			"type": notifyEndpointTypeParam(),
			"name": notifyNameParam("Endpoint name, as the targets list reports it."),
		}),
		Handler: h.GetEndpoint,
	})
	registerNotifyEndpointWrites(reg, h)
	registerNotifyMatcherWrites(reg, h)
}

// notifyCreateNameParam is the name of a new endpoint or matcher: pve-configid,
// as Notifications.pm declares it. Proxmox's ENTITY_NAME_SCHEMA holds it to 32
// characters, which Proxmox says in its own words and this declaration does
// not repeat.
func notifyCreateNameParam(description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Source:      apischema.SourceAuto,
		Format:      "pve-configid",
		Typetext:    "<name>",
		Description: description,
	}
}

// notifyStrings is an optional list of strings, sent to Proxmox one key each.
func notifyStrings(maxLen int, typetext, description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.Array,
		Optional:    true,
		Items:       &apischema.Property{Type: apischema.String, MaxLength: apischema.Ptr(maxLen)},
		MaxLength:   apischema.Ptr(64), // entries
		Typetext:    typetext,
		Description: description,
	}
}

// notifyEntryPattern is the form of a header or secret entry:
// name=<name>[,value=<base64>]. It refuses a quote and an empty value, which
// proxmox-schema reads as unset: proxmox-notify would keep the stored secret
// while the entry looked like a replacement.
const notifyEntryPattern = `^name=[^,"=]+(,value=[A-Za-z0-9+/]+={0,2})?$`

// notifyEntries is notifyStrings for the header and secret entries.
func notifyEntries(typetext, description string) apischema.Property {
	p := notifyStrings(8192, typetext, description)
	items := *p.Items
	items.Pattern = notifyEntryPattern
	p.Items = &items
	return p
}

// notifyDeleteParam is the settings an update clears, as Proxmox's
// Deletable*Property enums name them.
func notifyDeleteParam(options ...string) apischema.Property {
	return apischema.Property{
		Type:        apischema.Array,
		Optional:    true,
		Items:       &apischema.Property{Type: apischema.String, Enum: options},
		MaxLength:   apischema.Ptr(len(options)),
		Typetext:    "<setting>[,<setting>...]",
		Description: "Settings to clear: " + strings.Join(options, ", ") + ".",
	}
}

// notifyDigestParam pins an update to the configuration the caller read.
func notifyDigestParam() apischema.Property {
	return optString(128, "<digest>", "The digest of the configuration the edit was based on, as the single read "+
		"returns it. If Proxmox's configuration changed since, the update is refused with 409.")
}

// notifyCommonParams are the fields every endpoint and matcher has.
func notifyCommonParams() apischema.Properties {
	return apischema.Properties{
		"comment": optString(1024, "<string>", "A comment."),
		"disable": optTristateBool("Disable it without removing it. Omitted leaves the stored value alone."),
	}
}

// notifyMailParams are the recipients and the sender of sendmail and smtp.
func notifyMailParams() apischema.Properties {
	return apischema.Properties{
		"mailto": notifyStrings(256, "<address>[,<address>...]", "E-mail recipients."),
		"mailto-user": notifyStrings(256, "<userid>[,<userid>...]",
			"Proxmox users whose e-mail address receives it."),
		"author": optString(256, "<string>", "Author of the mail. Proxmox's default is Proxmox VE."),
	}
}

// notifyEndpointParams is one kind's create or update body: the fields shared by
// every kind and the kind's own, with name where it belongs. An update's are all
// optional and add delete and digest.
func notifyEndpointParams(create bool, own apischema.Properties, required ...string) apischema.Properties {
	params := withParams(notifyCommonParams(), own)
	if create {
		for _, name := range required {
			prop := params[name]
			prop.Optional = false
			params[name] = prop
		}
		return clusterParams(withParams(params, apischema.Properties{
			"name": notifyCreateNameParam("The name of the new endpoint."),
		}))
	}
	return clusterParams(withParams(params, apischema.Properties{
		"name":   notifyNameParam("Endpoint name, as the targets list reports it."),
		"digest": notifyDigestParam(),
	}))
}

// notifyWriteOnly is the sentence every secret-bearing parameter ends with.
const notifyWriteOnly = " Write-only: no read returns it, and no audit row or error text repeats it."

func sendmailBody() apischema.Properties {
	return withParams(notifyMailParams(), apischema.Properties{
		"from-address": optString(256, "<address>", "The From address of the mail."),
	})
}

func smtpBody() apischema.Properties {
	return withParams(notifyMailParams(), apischema.Properties{
		"server": optString(256, "<host>", "The address of the SMTP server."),
		"port": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(65535.0),
			Typetext: "<integer>",
			Description: "The port. Proxmox's default is 465 for tls, 587 for starttls and 25 for insecure; " +
				"changing it without re-entering the password is refused while a password may be stored.",
		},
		"mode":     {Type: apischema.String, Optional: true, Enum: []string{"insecure", "starttls", "tls"}, Typetext: "<insecure|starttls|tls>", Description: "The encryption of the connection. Proxmox's default is tls."},
		"username": optString(256, "<string>", "Username for SMTP authentication."),
		"password": optString(1024, "<password>", "Password for SMTP authentication."+notifyWriteOnly),
		"from-address": optString(256, "<address>",
			"The From address of the mail; required on create."),
	})
}

func gotifyBody() apischema.Properties {
	return apischema.Properties{
		"server": optString(1024, "<url>", "The Gotify server's URL; required on create. Changing it without re-entering "+
			"the token is refused."),
		"token": optString(1024, "<token>", "The Gotify application token; required on create."+notifyWriteOnly),
	}
}

func webhookBody() apischema.Properties {
	return apischema.Properties{
		"url": optString(2048, "<url>", "The URL the webhook calls; required on create. Changing it while stored "+
			"secrets are kept is refused: send every secret with its value again."),
		"method": {Type: apischema.String, Optional: true, Enum: []string{"post", "put", "get"},
			Typetext: "<post|put|get>", Description: "The HTTP method; required on create."},
		"header": notifyEntries("name=<name>,value=<base64>",
			"HTTP headers, one entry each, as Proxmox formats them: name=<name>,value=<base64 of the value>. "+
				"Their values can hold a credential, so they are returned only to manage:cluster."),
		"body": optString(65536, "<base64>", "The HTTP body, base64 encoded."),
		"secret": notifyEntries("name=<name>,value=<base64>",
			"Secrets that Proxmox substitutes into the URL, headers and body, one entry each: "+
				"name=<name>,value=<base64 of the value>. An entry on an update with no value keeps the stored "+
				"secret of that name; leaving secret out keeps them all; delete=secret removes them."+notifyWriteOnly),
	}
}

// registerNotifyEndpointWrites declares the endpoint writes. Every one needs
// manage:cluster, which is the datacenter-wide configuration right as for the
// metric servers; Proxmox asks Mapping.Modify on /mapping/notifications and for a
// target also Sys.Audit and Sys.Modify on /, and says so if the token lacks it.
func registerNotifyEndpointWrites(reg *Registry, h *handlers.NotifyHandler) {
	kinds := []struct {
		kind, label, guard  string
		create, update      Handler
		body                apischema.Properties
		required, deletable []string
	}{
		{"sendmail", "sendmail (the node's mail setup)", "", h.CreateSendmail, h.UpdateSendmail, sendmailBody(), nil,
			[]string{"author", "comment", "disable", "from-address", "mailto", "mailto-user"}},
		{"smtp", "SMTP", " Changing the server, port or mode is refused unless the same update sends a new password or deletes the stored one.", h.CreateSMTP, h.UpdateSMTP, smtpBody(), []string{"server", "from-address"},
			[]string{"author", "comment", "disable", "mailto", "mailto-user", "password", "port", "username"}},
		{"gotify", "Gotify", " Changing the server without entering the token again is refused.", h.CreateGotify, h.UpdateGotify, gotifyBody(), []string{"server", "token"},
			[]string{"comment", "disable"}},
		{"webhook", "webhook", " Changing the URL, body or headers, or a secret's value, while stored secrets are kept is refused until every secret is sent with its value again.", h.CreateWebhook, h.UpdateWebhook, webhookBody(), []string{"url", "method"},
			[]string{"body", "comment", "disable", "header", "secret"}},
	}
	for _, k := range kinds {
		reg.Register(Endpoint{
			Method: fiber.MethodPost,
			Path:   notifyScope + "/endpoints/" + k.kind,
			Description: "Create a " + k.label + " notification endpoint. Only the fields given are sent to Proxmox. " +
				"The name is shared with the matchers.",
			Group:       notifyGroup,
			Permissions: clusterCheck("manage", "cluster"),
			Parameters:  notifyEndpointParams(true, k.body, k.required...),
			Handler:     k.create,
		})
		update := notifyEndpointParams(false, k.body)
		update["delete"] = notifyDeleteParam(k.deletable...)
		reg.Register(Endpoint{
			Method: fiber.MethodPut,
			Path:   notifyScope + "/endpoints/" + k.kind + "/:name",
			Description: "Update a " + k.label + " notification endpoint, sending Proxmox only what is given. " +
				"delete names the settings to clear and digest makes the write a compare-and-swap, a stale one " +
				"answering 409." + k.guard,
			Group:       notifyGroup,
			Permissions: clusterCheck("manage", "cluster"),
			Parameters:  update,
			Handler:     k.update,
		})
	}
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   notifyScope + "/endpoints/:type/:name",
		Description: "Delete a notification endpoint. Proxmox removes a builtin one too, and restores the default " +
			"on the next read; it refuses an endpoint a matcher still names.",
		Group:       notifyGroup,
		Permissions: clusterCheck("manage", "cluster"),
		Parameters: clusterParams(apischema.Properties{
			"type": notifyEndpointTypeParam(),
			"name": notifyNameParam("Endpoint name, as the targets list reports it."),
		}),
		Handler: h.DeleteEndpoint,
	})
}

// matcherBody is a matcher's fields, shared by create and update.
func matcherBody() apischema.Properties {
	return withParams(notifyCommonParams(), apischema.Properties{
		"mode": {Type: apischema.String, Optional: true, Enum: []string{"all", "any"}, Typetext: "<all|any>",
			Description: "Whether all or any of the match-* options must match. Proxmox's default is all."},
		"invert-match": optTristateBool("Invert the match of the whole matcher. Omitted leaves the stored value alone."),
		"match-field": notifyStrings(1024, "(regex|exact):<field>=<value>",
			"Metadata fields to match, one entry each: regex or exact, then the field and its value."),
		"match-severity": notifyStrings(64, "<severity>", "The severities to match: info, notice, warning, error or unknown."),
		"match-calendar": notifyStrings(256, "<calendar event>", "Calendar events the notification's time must fall in."),
		"target":         notifyStrings(128, "<name>", "The targets a match notifies."),
		"expression": optString(65536, "<json>", "A match expression, as JSON: nested all-of, any-of, not and "+
			"field, severity and calendar conditions, or {\"constant\": true}. Exclusive with the match-*, mode and "+
			"invert-match options, and refused while any node is older than pve-manager 9.2.26."),
	})
}

// registerNotifyMatcherWrites declares the matcher writes and Test: manage:cluster.
func registerNotifyMatcherWrites(reg *Registry, h *handlers.NotifyHandler) {
	create := matcherBody()
	create["name"] = notifyCreateNameParam("The name of the new matcher.")
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   notifyScope + "/matchers",
		Description: "Create a notification matcher, sending Proxmox only what is given. An expression is refused " +
			"unsent, in Proxmox's words, while a node of the cluster reports pve-manager older than 9.2.26. The name " +
			"is shared with the endpoints.",
		Group:       notifyGroup,
		Permissions: clusterCheck("manage", "cluster"),
		Parameters:  clusterParams(create),
		Handler:     h.CreateMatcher,
	})
	update := matcherBody()
	update["name"] = notifyNameParam("Matcher name, as the list reports it.")
	update["digest"] = notifyDigestParam()
	update["delete"] = notifyDeleteParam("comment", "disable", "invert-match", "match-calendar", "match-field",
		"match-severity", "mode", "expression", "target")
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   notifyScope + "/matchers/:name",
		Description: "Update a notification matcher, sending Proxmox only what is given. delete names the settings " +
			"to clear and digest makes the write a compare-and-swap, a stale one answering 409. An expression is " +
			"refused as on create.",
		Group:       notifyGroup,
		Permissions: clusterCheck("manage", "cluster"),
		Parameters:  clusterParams(update),
		Handler:     h.UpdateMatcher,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        notifyScope + "/matchers/:name",
		Description: "Delete a notification matcher; Proxmox resets a modified builtin one to its default instead.",
		Group:       notifyGroup,
		Permissions: clusterCheck("manage", "cluster"),
		Parameters:  clusterParams(apischema.Properties{"name": notifyNameParam("Matcher name, as the list reports it.")}),
		Handler:     h.DeleteMatcher,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   notifyScope + "/targets/:name/test",
		Description: "Send a test notification through a target. It reaches whoever the target is set to notify, " +
			"so it needs manage:cluster and is audited; Proxmox answers nothing but success or its error.",
		Group:       notifyGroup,
		Permissions: clusterCheck("manage", "cluster"),
		Parameters:  clusterParams(apischema.Properties{"name": notifyNameParam("Target name, as the targets list reports it.")}),
		Handler:     h.TestTarget,
	})
}
