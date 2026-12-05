package api

import (
	"maps"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// A Proxmox Backup Server's notifications: the proxmox-notify API Proxmox VE
// serves under /cluster/notifications, on the server's /config/notifications
// (3.2 and later). The bodies are the cluster's (registry_proxmox_notify.go); the
// differences are the ones PBS's schema has: a name of 2 to 32 characters that
// starts with a word character, a comment of at most 128, and "Proxmox Backup
// Server - $hostname" as the mail author's default.

const (
	pbsNotifyScope = pbsBackupScope + "/notifications"

	// pbsNotifyNamePattern is PBS's ENTITY_NAME_SCHEMA (proxmox-notify). Its
	// first character keeps "." and ".." out of a path segment.
	pbsNotifyNamePattern = `^[A-Za-z0-9_][A-Za-z0-9._\-]*$`
)

// The sentences that end a route's description.
const (
	pbsNotifyViewRequires = " PBS needs Sys.Audit on /system/notifications. Requires view:pbs on the server's cluster, " +
		"or the instance-wide view:pbs when it is standalone."
	pbsNotifyManageRequires = " PBS needs Sys.Modify on /system/notifications. Requires manage:pbs on the server's " +
		"cluster, or the instance-wide manage:pbs when it is standalone."
)

func pbsNotifyName(description string, path bool) apischema.Property {
	p := apischema.Property{
		Type:        apischema.String,
		Pattern:     pbsNotifyNamePattern,
		MinLength:   apischema.Ptr(2),
		MaxLength:   apischema.Ptr(32),
		Typetext:    "<name>",
		Description: description,
	}
	if path {
		p.Source = apischema.SourcePath
	}
	return p
}

// pbsNotifyBody is a cluster body (the endpoint kinds', the matcher's) with
// PBS's comment limit and mail author default.
func pbsNotifyBody(body apischema.Properties) apischema.Properties {
	out := maps.Clone(body)
	if c, ok := out["comment"]; ok {
		c.MaxLength = apischema.Ptr(128)
		out["comment"] = c
	}
	if a, ok := out["author"]; ok {
		a.Description = "Author of the mail. PBS's default is \"Proxmox Backup Server - $hostname\"."
		out["author"] = a
	}
	return out
}

// registerPBSNotifyEndpoints declares a PBS server's notification routes. Each is
// a host route (resource pbs), Deferred through requirePBSHostPerm: the lists
// need view:pbs, an endpoint's detail and every write manage:pbs.
func registerPBSNotifyEndpoints(reg *Registry, h *handlers.BackupHandler) {
	for _, r := range []struct {
		path, description string
		handler           Handler
	}{
		{"/targets", "List a PBS server's notification targets, the endpoints that send, of any kind. PBS 3.2 or later.", h.ListPBSNotifyTargets},
		{"/matchers", "List a PBS server's notification matchers, which route notifications to targets. The list carries no digest; a single matcher's read does.", h.ListPBSNotifyMatchers},
		{"/matcher-fields", "List the metadata fields a matcher on a PBS server can match on.", h.ListPBSNotifyMatcherFields},
		{"/matcher-field-values", "List the values a PBS server knows for those fields: the notification types and the job ids.", h.ListPBSNotifyMatcherFieldValues},
	} {
		reg.Register(Endpoint{
			Method:      fiber.MethodGet,
			Path:        pbsNotifyScope + r.path,
			Description: r.description + pbsNotifyViewRequires,
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters:  pbsParams(nil),
			Handler:     r.handler,
		})
	}
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsNotifyScope + "/matchers/:name",
		Description: "Get one matcher of a PBS server, with the digest a write sends back. migrate_to_expression asks PBS " +
			"to answer a matcher built of match-* options as the equivalent expression; it is sent only when true, " +
			"and a server known to be older than " + proxmox.CapPBSNotifyMatchExpression + " refuses it with a 400." +
			pbsNotifyViewRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"name": pbsNotifyName("Matcher name, as the list reports it.", true),
			"migrate_to_expression": {
				Type:     apischema.Boolean,
				Optional: true,
				Source:   apischema.SourceQuery,
				Typetext: "<boolean>",
				Description: "Answer the matcher's match-*, mode and invert-match options as the equivalent " +
					"expression.",
			},
		}),
		Handler: h.GetPBSNotifyMatcher,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsNotifyScope + "/endpoints/:type/:name",
		Description: "Get one endpoint of a PBS server, with the digest a write sends back. It is read only by those who " +
			"may change the server, because a webhook's URL, headers and body can hold a credential inline. The SMTP password, the " +
			"Gotify token and a webhook's secret values are write-only: PBS never returns them, and a webhook's " +
			"secrets are listed by name. PBS needs Sys.Audit on /system/notifications. Requires manage:pbs on the " +
			"server's cluster, or the instance-wide manage:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"type": notifyEndpointTypeParam(),
			"name": pbsNotifyName("Endpoint name, as the targets list reports it.", true),
		}),
		Handler: h.GetPBSNotifyEndpoint,
	})
	registerPBSNotifyEndpointWrites(reg, h)
	registerPBSNotifyMatcherWrites(reg, h)
}

func registerPBSNotifyEndpointWrites(reg *Registry, h *handlers.BackupHandler) {
	kinds := []struct {
		kind, label, guard  string
		create, update      Handler
		body                apischema.Properties
		required, deletable []string
	}{
		{"sendmail", "sendmail (the server's mail setup)", "", h.CreatePBSNotifySendmail, h.UpdatePBSNotifySendmail,
			sendmailBody(), nil, []string{"author", "comment", "disable", "from-address", "mailto", "mailto-user"}},
		{"smtp", "SMTP", " Changing the server, port or mode is refused unless the same update sends a new password or deletes the stored one.",
			h.CreatePBSNotifySMTP, h.UpdatePBSNotifySMTP, smtpBody(), []string{"server", "from-address"},
			[]string{"author", "comment", "disable", "mailto", "mailto-user", "password", "port", "username"}},
		{"gotify", "Gotify", " Changing the server without entering the token again is refused.",
			h.CreatePBSNotifyGotify, h.UpdatePBSNotifyGotify, gotifyBody(), []string{"server", "token"},
			[]string{"comment", "disable"}},
		{"webhook", "webhook (PBS 3.2.13 or later)", " Changing the URL, body or headers, or a secret's value, while stored secrets are kept is refused until every secret is sent with its value again.",
			h.CreatePBSNotifyWebhook, h.UpdatePBSNotifyWebhook, webhookBody(), []string{"url", "method"},
			[]string{"body", "comment", "disable", "header", "secret"}},
	}
	for _, k := range kinds {
		body := pbsNotifyBody(withParams(notifyCommonParams(), k.body))
		create := maps.Clone(body)
		for _, name := range k.required {
			prop := create[name]
			prop.Optional = false
			create[name] = prop
		}
		create["name"] = pbsNotifyName("The name of the new endpoint.", false)
		reg.Register(Endpoint{
			Method: fiber.MethodPost,
			Path:   pbsNotifyScope + "/endpoints/" + k.kind,
			Description: "Create a " + k.label + " notification endpoint on a PBS server. Only the fields given are " +
				"sent to PBS. The name is shared with the matchers." + pbsNotifyManageRequires,
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters:  pbsParams(create),
			Handler:     k.create,
		})
		update := maps.Clone(body)
		update["name"] = pbsNotifyName("Endpoint name, as the targets list reports it.", true)
		update["digest"] = notifyDigestParam()
		update["delete"] = notifyDeleteParam(k.deletable...)
		reg.Register(Endpoint{
			Method: fiber.MethodPut,
			Path:   pbsNotifyScope + "/endpoints/" + k.kind + "/:name",
			Description: "Update a " + k.label + " notification endpoint on a PBS server, sending PBS only what is " +
				"given. delete names the settings to clear and digest makes the write a compare-and-swap, a stale " +
				"one answering 409." + k.guard + pbsNotifyManageRequires,
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters:  pbsParams(update),
			Handler:     k.update,
		})
	}
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsNotifyScope + "/endpoints/:type/:name",
		Description: "Delete a notification endpoint of a PBS server. PBS removes a builtin one too, and restores the " +
			"default on the next read; it refuses an endpoint a matcher still names." + pbsNotifyManageRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"type": notifyEndpointTypeParam(),
			"name": pbsNotifyName("Endpoint name, as the targets list reports it.", true),
		}),
		Handler: h.DeletePBSNotifyEndpoint,
	})
}

func registerPBSNotifyMatcherWrites(reg *Registry, h *handlers.BackupHandler) {
	body := pbsNotifyBody(matcherBody())
	create := maps.Clone(body)
	create["name"] = pbsNotifyName("The name of the new matcher.", false)
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsNotifyScope + "/matchers",
		Description: "Create a notification matcher on a PBS server, sending PBS only what is given. An expression " +
			"is refused unsent, with a 400, by a server known to be older than " + proxmox.CapPBSNotifyMatchExpression +
			". The name is shared with the endpoints." + pbsNotifyManageRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(create),
		Handler:     h.CreatePBSNotifyMatcher,
	})
	update := maps.Clone(body)
	update["name"] = pbsNotifyName("Matcher name, as the list reports it.", true)
	update["digest"] = notifyDigestParam()
	update["delete"] = notifyDeleteParam("comment", "disable", "invert-match", "match-calendar", "match-field",
		"match-severity", "mode", "expression", "target")
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsNotifyScope + "/matchers/:name",
		Description: "Update a notification matcher on a PBS server, sending PBS only what is given. delete names " +
			"the settings to clear and digest makes the write a compare-and-swap, a stale one answering 409. An " +
			"expression is refused as on create." + pbsNotifyManageRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(update),
		Handler:     h.UpdatePBSNotifyMatcher,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsNotifyScope + "/matchers/:name",
		Description: "Delete a notification matcher of a PBS server; PBS resets a modified builtin one to its " +
			"default instead." + pbsNotifyManageRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(apischema.Properties{"name": pbsNotifyName("Matcher name, as the list reports it.", true)}),
		Handler:     h.DeletePBSNotifyMatcher,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsNotifyScope + "/targets/:name/test",
		Description: "Send a test notification through a target of a PBS server. It reaches whoever the target is " +
			"set to notify, so it needs manage:pbs and is audited; PBS answers nothing but success or its error." +
			pbsNotifyManageRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(apischema.Properties{"name": pbsNotifyName("Target name, as the targets list reports it.", true)}),
		Handler:     h.TestPBSNotifyTarget,
	})
}
