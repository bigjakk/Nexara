package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerCephConfigEndpoints declares the Ceph configuration reads (ceph.conf,
// the configuration database, the CRUSH map). The generic
// `cfg/value` key read is not planned: nothing in Proxmox's GUI but the pool
// defaults reads it, and /ceph/pool-defaults covers that.
func registerCephConfigEndpoints(reg *Registry, h *handlers.CephHandler) {
	for _, r := range []struct {
		suffix, description string
		handler             Handler
	}{
		{"/config/raw", "Read the text of the cluster's ceph.conf, as {text}, from the first member running Ceph. " +
			"The value of any key that names a credential (password, secret, token, key) and any PEM block is " +
			"replaced by (set), and the userinfo and query of a URL in it likewise. The token needs Sys.Audit or " +
			"Datastore.Audit on /.", h.GetConfigRaw},
		{"/config/db", "Read Ceph's configuration database (`ceph config dump`): section, name, value, level, " +
			"can_update_at_runtime and mask of each option, from the first member running Ceph. A value under a " +
			"name that holds a credential (a mgr module's password, an RGW secret or key) is never sent: value is " +
			"empty and masked is true; masked is also true for a value whose URL had its userinfo or query " +
			"removed. The token needs Sys.Audit or Datastore.Audit on /.", h.GetConfigDB},
		{"/crush", "Read the CRUSH map in crushtool's text form, as {text}, from the first member running Ceph. " +
			"The token needs Sys.Audit or Datastore.Audit on /.", h.GetCrush},
	} {
		reg.Register(Endpoint{
			Method:      fiber.MethodGet,
			Path:        cephScope + r.suffix,
			Description: r.description,
			Group:       "Ceph",
			Permissions: clusterCheck("view", "ceph"),
			Parameters:  clusterParams(nil),
			Handler:     r.handler,
		})
	}
}
