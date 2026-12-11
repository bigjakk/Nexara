package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// cephServiceNameParam is the id of one Ceph monitor, manager or metadata
// server in a path: Proxmox's SERVICE_REGEX, capped where the client's
// cephServicePattern caps it.
var cephServiceNameParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     apischema.Rule("ceph-service-id"),
	MaxLength:   apischema.Ptr(200),
	Typetext:    "<name>",
	Description: "The daemon's id: the Name column of the matching list.",
}

// cephServiceOverrideParam is the safety override of a monitor or metadata
// server stop or restart (see cephSafetyDescription for the OSD's).
var cephServiceOverrideParam = apischema.Property{
	Type:     apischema.Boolean,
	Optional: true,
	Typetext: "<boolean>",
	Description: "Proceed although Ceph says it is not safe, or could not be asked. " +
		"Recorded in the audit entry with Ceph's verdict.",
}

// registerCephServiceEndpoints declares the Ceph manager and metadata server
// lists and the per-daemon start, stop and restart of monitors, managers and
// metadata servers (11 routes, all on CephHandler). Whole-node and whole-type
// actions are not offered: Proxmox's own GUI acts on one daemon, and the
// guarded way to restart many is the bulk restart.
func registerCephServiceEndpoints(reg *Registry, h *handlers.CephHandler) {
	for _, r := range []struct {
		suffix, description string
		handler             Handler
	}{
		{"/managers", "List the cluster's Ceph managers: name, host, addr, state (active or standby, stopped or " +
			"unknown for a configured one Ceph does not see), ceph_version, ceph_version_short, service (its systemd " +
			"unit is enabled) and direxists.", h.ListManagers},
		{"/mds", "List the cluster's Ceph metadata servers: name, host, addr, state (Ceph's up:active, up:standby, " +
			"up:standby-replay, or stopped or unknown), rank (-1 for a standby), standby_replay, fs_name (absent for a " +
			"standby), ceph_version, ceph_version_short, service and direxists.", h.ListMDS},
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

	for _, kind := range []struct {
		segment, noun string
		asks          bool
		start, stop   Handler
		restart       Handler
	}{
		{"monitors", "monitor", true, h.StartMonitor, h.StopMonitor, h.RestartMonitor},
		{"managers", "manager", true, h.StartManager, h.StopManager, h.RestartManager},
		{"mds", "metadata server", true, h.StartMDS, h.StopMDS, h.RestartMDS},
	} {
		for _, a := range []struct {
			action  string
			handler Handler
		}{{"start", kind.start}, {"stop", kind.stop}, {"restart", kind.restart}} {
			props := apischema.Properties{"name": cephServiceNameParam}
			desc := map[string]string{"start": "Start", "stop": "Stop", "restart": "Restart"}[a.action] +
				" one Ceph " + kind.noun + "'s daemon on its own host, found in Ceph's list first (404 for a name " +
				"that is not there, 422 for a host that is not a node of the cluster). The answer is 200 with the task's upid."
			if kind.asks && a.action != "start" {
				props["override_ceph_safety"] = cephServiceOverrideParam
				if kind.noun == "manager" {
					desc += " Stopping or restarting the active manager while no manager is on standby is refused " +
						"with 409 ceph_not_ok_to_stop (Proxmox's own rule: it would cause a manager outage), and " +
						"override_ceph_safety=true proceeds anyway."
				} else {
					desc += " For a " + kind.noun + " that is not already stopped, Ceph is asked first " +
						"(GET /nodes/{host}/ceph/cmd-safety, needing Sys.Audit on /): a \"not safe\" answer, such as the " +
						"last monitor or the last active metadata server, is refused with 409 ceph_not_ok_to_stop and " +
						"Ceph's text, a question that could not be put with 503 ceph_safety_unavailable, and " +
						"override_ceph_safety=true proceeds anyway."
				}
			}
			reg.Register(Endpoint{
				Method:      fiber.MethodPost,
				Path:        cephScope + "/" + kind.segment + "/:name/" + a.action,
				Description: desc,
				Group:       "Ceph",
				Permissions: clusterCheck("manage", "ceph"),
				Parameters:  clusterParams(props),
				Handler:     a.handler,
			})
		}
	}

	registerCephServiceLifecycleEndpoints(reg, h)
}

// registerCephServiceLifecycleEndpoints declares the creation of a monitor,
// manager or metadata server on a node and the destruction of one on its host
// (6 routes, Sys.Modify on / at Proxmox). Both are Proxmox tasks: 202 with the
// upid.
func registerCephServiceLifecycleEndpoints(reg *Registry, h *handlers.CephHandler) {
	for _, kind := range []struct {
		segment, noun, tail string
		create, destroy     Handler
	}{
		{"monitors", "monitor", " Proxmox makes the first monitor's manager as well. mon-address overrides the detected " +
			"address(es), which must be in Ceph's public network. While another monitor create or destroy that Nexara " +
			"tracked is still running, 409.", h.CreateMonitor, h.DestroyMonitor},
		{"managers", "manager", "", h.CreateManager, h.DestroyManager},
		{"mds", "metadata server", " The id cannot start with a number (400). A filesystem needs a standby one, so " +
			"create another per host before a CephFS.", h.CreateMDS, h.DestroyMDS},
	} {
		optName := cephServiceNameParam
		optName.Optional = true
		optName.Description = "The daemon's id. Omitted: the node's name, as Proxmox does; several metadata servers " +
			"can share a node under different ids."
		create := apischema.Properties{"node": apischema.StdOption("node-name"), "name": optName}
		if kind.noun == "monitor" {
			create["mon-address"] = optString(200, "<ip>[,<ip>...]",
				"Overwrite the autodetected monitor address(es), IPs in Ceph's public network. Omitted: Proxmox picks.")
		}
		reg.Register(Endpoint{
			Method: fiber.MethodPost,
			Path:   cephScope + "/" + kind.segment,
			Description: "Create a Ceph " + kind.noun + " on a node of the cluster (the node must have Ceph installed " +
				"and initialised, else Proxmox's text is relayed). The answer is 202 with the task's upid." + kind.tail,
			Group:       "Ceph",
			Permissions: clusterCheck("manage", "ceph"),
			Parameters:  clusterParams(create),
			Handler:     kind.create,
		})

		destroy := apischema.Properties{"name": cephServiceNameParam}
		desc := "Destroy one Ceph " + kind.noun + " on its host, found in Ceph's list first (404 for a name that is " +
			"not there, 422 for a host that is not a node of the cluster). The answer is 202 with the task's upid."
		destroy["override_ceph_safety"] = cephServiceOverrideParam
		switch kind.noun {
		case "monitor":
			desc += " Ceph is asked first (GET /nodes/{host}/ceph/cmd-safety with action destroy, needing Sys.Audit on /), " +
				"as Proxmox's GUI does: a \"not safe\" answer is refused with 409 ceph_not_ok_to_stop and Ceph's text, a " +
				"question that could not be put with 503 ceph_safety_unavailable, and override_ceph_safety=true proceeds " +
				"anyway. Proxmox refuses the last monitor of the cluster itself, whatever is sent. While another " +
				"monitor create or destroy that Nexara tracked is still running, 409."
		case "manager":
			desc += " Proxmox stops the daemon first, so Nexara applies the manager Stop rule: destroying the active " +
				"manager while none is on standby is refused with 409 ceph_not_ok_to_stop, and override_ceph_safety=true " +
				"proceeds anyway."
		default:
			desc += " Proxmox stops the daemon first, so Nexara asks Ceph what a Stop asks (cmd-safety, unless the " +
				"daemon is already stopped): the only active metadata server is refused with 409 ceph_not_ok_to_stop, " +
				"an unanswered question with 503 ceph_safety_unavailable, and override_ceph_safety=true proceeds anyway."
		}
		reg.Register(Endpoint{
			Method:      fiber.MethodDelete,
			Path:        cephScope + "/" + kind.segment + "/:name",
			Description: desc,
			Group:       "Ceph",
			Permissions: clusterCheck("manage", "ceph"),
			Parameters:  clusterParams(destroy),
			Handler:     kind.destroy,
		})
	}
}
