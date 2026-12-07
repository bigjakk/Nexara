package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerCephConfigEndpoints declares the Ceph configuration reads (ceph.conf,
// the configuration database, the CRUSH map) and the Ceph log. The generic
// `cfg/value` key read is not planned: nothing in Proxmox's GUI but the pool
// defaults reads it, and /ceph/pool-defaults covers that.
func registerCephConfigEndpoints(reg *Registry, h *handlers.CephHandler) {
	for _, r := range []struct {
		suffix, description string
		action              string
		handler             Handler
	}{
		{"/config/raw", "Read the text of the cluster's ceph.conf, as {text}, from the first member running Ceph. Needs " +
			"manage:ceph, and each read is audited, because masking cannot be complete. " +
			"The value of any key that names a credential (password, secret, token, key) and any PEM block is " +
			"replaced by (set), and the userinfo and query of a URL in it likewise. The token needs Sys.Audit or " +
			"Datastore.Audit on /.", "manage", h.GetConfigRaw},
		{"/config/db", "Read Ceph's configuration database (`ceph config dump`): section, name, value, level, " +
			"can_update_at_runtime and mask of each option, from the first member running Ceph. Needs manage:ceph, " +
			"and each read is audited, because masking cannot be complete. A value under a " +
			"name that holds a credential (a mgr module's password, an RGW secret or key), a JSON value holding " +
			"such a key, or a value shaped like a cephx key, JWT or PEM block is never sent: value is " +
			"empty and masked is true; masked is also true for a value whose URL had its userinfo or query " +
			"removed. The token needs Sys.Audit or Datastore.Audit on /.", "manage", h.GetConfigDB},
		{"/crush", "Read the CRUSH map in crushtool's text form, as {text}, from the first member running Ceph. " +
			"The token needs Sys.Audit or Datastore.Audit on /.", "view", h.GetCrush},
	} {
		reg.Register(Endpoint{
			Method:      fiber.MethodGet,
			Path:        cephScope + r.suffix,
			Description: r.description,
			Group:       "Ceph",
			Permissions: clusterCheck(r.action, "ceph"),
			Parameters:  clusterParams(nil),
			Handler:     r.handler,
		})
	}

	logParams := syslogParams()
	node := requiredNode("The node whose Ceph log to read. Omitted: the first node running a monitor.")
	node.Optional = true
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   cephScope + "/log",
		Description: "Read a page of the Ceph cluster log (/var/log/ceph/ceph.log) of one node, as node, lines " +
			"({n, t}) and total. start -1, the default, is the newest page. 409 for a node that runs no Ceph. " +
			"The token needs Sys.Syslog on /nodes/{node}.",
		Group:       "Ceph",
		Permissions: clusterCheck("view", "ceph"),
		Parameters: clusterParams(apischema.Properties{
			"node":  node,
			"start": logParams["start"],
			"limit": logParams["limit"],
		}),
		Handler: h.GetLog,
	})
}
