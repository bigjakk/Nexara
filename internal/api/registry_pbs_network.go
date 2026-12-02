package api

import (
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// pbsIfaceParam is an interface name in the path, PBS's NETWORK_INTERFACE_NAME_SCHEMA.
var pbsIfaceParam = apischema.Property{
	Type: apischema.String, Pattern: `^[A-Za-z0-9_][A-Za-z0-9._\-]*$`, MinLength: apischema.Ptr(1),
	MaxLength: apischema.Ptr(15), Typetext: "<iface>", Description: "The interface's name.",
}

// pbsInterfaceDeletable are the options a change may clear (api2/node/network.rs DeletableProperty).
var pbsInterfaceDeletable = []string{
	"cidr", "cidr6", "gateway", "gateway6", "method", "method6", "comments", "comments6", "mtu", "autostart",
	"bridge_ports", "bridge_vlan_aware", "slaves", "bond-primary", "bond_xmit_hash_policy",
}

// pbsInterfaceParams are the options a create or change sets, under PBS's own
// names (the schema's), each judged by PBS itself.
func pbsInterfaceParams() apischema.Properties {
	text := func(typetext, description string) apischema.Property {
		return apischema.Property{
			Type: apischema.String, Optional: true, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(256),
			Typetext: typetext, Description: description,
		}
	}
	list := func(description string) apischema.Property {
		return apischema.Property{
			Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String, MaxLength: apischema.Ptr(15)},
			Description: description,
		}
	}
	return apischema.Properties{
		"type": {
			Type: apischema.String, Optional: true, Enum: []string{"bridge", "bond", "vlan", "eth", "alias", "loopback", "unknown"},
			Description: "The interface's type; PBS creates a bridge, a bond or a VLAN.",
		},
		"method":    {Type: apischema.String, Optional: true, Enum: []string{"manual", "static", "dhcp", "loopback", "auto"}, Description: "The IPv4 method (auto from PBS 4.2.7)."},
		"method6":   {Type: apischema.String, Optional: true, Enum: []string{"manual", "static", "dhcp", "loopback", "auto"}, Description: "The IPv6 method (auto from PBS 4.2.7)."},
		"cidr":      text("<ip/prefix>", "The IPv4 address with its prefix length."),
		"cidr6":     text("<ip/prefix>", "The IPv6 address with its prefix length."),
		"gateway":   text("<ip>", "The IPv4 gateway."),
		"gateway6":  text("<ip>", "The IPv6 gateway."),
		"comments":  text("<text>", "A comment on the IPv4 configuration."),
		"comments6": text("<text>", "A comment on the IPv6 configuration."),
		"mtu": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(46.0), Maximum: apischema.Ptr(65535.0), Typetext: "<46-65535>",
			Description: "The MTU.",
		},
		"autostart":         {Type: apischema.Boolean, Optional: true, Description: "Bring the interface up at boot."},
		"bridge_vlan_aware": {Type: apischema.Boolean, Optional: true, Description: "Enable VLAN support on a bridge."},
		"bridge_ports":      list("A bridge's ports. An empty list clears them."),
		"slaves":            list("A bond's slaves. An empty list clears them."),
		"bond_mode": {
			Type: apischema.String, Optional: true,
			Enum:        []string{"balance-rr", "active-backup", "balance-xor", "broadcast", "802.3ad", "balance-tlb", "balance-alb"},
			Description: "A bond's mode.",
		},
		"bond-primary": text("<iface>", "A bond's primary slave."),
		"bond_xmit_hash_policy": {
			Type: apischema.String, Optional: true, Enum: []string{"layer2", "layer2+3", "layer3+4"},
			Description: "A bond's transmit hash policy (802.3ad).",
		},
		"vlan-id":         {Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(4094.0), Description: "A VLAN's tag."},
		"vlan-raw-device": text("<iface>", "The device a VLAN runs on (PBS 3.2.1)."),
	}
}

// registerPBSNetworkEndpoints declares the routes of a PBS server's network
// interfaces. A write is staged on the server until Apply.
func registerPBSNetworkEndpoints(reg *Registry, h *handlers.BackupHandler) {
	iface := apischema.Properties{"iface": pbsIfaceParam}
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/node/network",
		Description: "List the server's network interfaces as staged, the diff of what is staged against what " +
			"runs (empty when nothing is), and the digest of /etc/network/interfaces, answered as " +
			"{\"interfaces\", \"changes\", \"digest\"}. Requires view:pbs on the server's cluster, or the " +
			"instance-wide view:pbs when it is standalone; PBS asks Nexara's token for Sys.Audit on " +
			"/system/network/interfaces.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ListPBSInterfaces,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/node/network/:iface",
		Description: "Read one network interface as staged, with the file's digest. Requires view:pbs on the " +
			"server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(iface),
		Handler:     h.GetPBSInterface,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/node/network",
		Description: "Stage a new bridge, bond or VLAN, as PBS's Create does, under PBS's own names; a list is " +
			"sent comma-separated. Nothing changes on the server until the configuration is applied. Requires " +
			"manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone; PBS " +
			"asks Nexara's token for Sys.Modify on /system/network/interfaces. Audited as pbs_interface_created.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(withParams(iface, pbsInterfaceParams())),
		Handler:     h.CreatePBSInterface,
	})
	change := pbsInterfaceParams()
	change["delete"] = apischema.Property{
		Type: apischema.Array, Optional: true, Description: "The options to clear.",
		Items: &apischema.Property{Type: apischema.String, Enum: slices.Clone(pbsInterfaceDeletable)},
	}
	change["digest"] = pbsDigestParam
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/node/network/:iface",
		Description: "Stage a change to an interface: only what the body names is sent, delete clears the options " +
			"it names, and digest, the one the read answered, makes PBS refuse the change (409) when the file " +
			"has changed since. Nothing changes on the server until the configuration is applied. Requires " +
			"manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. " +
			"Audited as pbs_interface_updated.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(withParams(iface, change)),
		Handler:     h.UpdatePBSInterface,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/node/network/:iface",
		Description: "Stage the removal of an interface; digest, the one the read answered, makes PBS refuse " +
			"(409) when the file has changed since. Requires delete:pbs on the server's cluster, or the " +
			"instance-wide delete:pbs when it is standalone. Audited as pbs_interface_deleted.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(withParams(iface, apischema.Properties{"digest": pbsDigestParam})),
		Handler:     h.DeletePBSInterface,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/node/network",
		Description: "Apply the staged network configuration, a reload that needs ifupdown2 and answers the task " +
			"that does it as {\"status\", \"upid\"}. It can change or cut the address Nexara reaches the server " +
			"on: the task is then left running until the server answers again. Requires manage:pbs on the " +
			"server's cluster, or the instance-wide manage:pbs when it is standalone. Recorded as a task " +
			"(pbs_network_applied).",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.ApplyPBSNetwork,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/node/network",
		Description: "Revert the staged network configuration, dropping what was staged and not applied. Requires " +
			"manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone. Audited " +
			"as pbs_network_reverted.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.RevertPBSNetwork,
	})
}
