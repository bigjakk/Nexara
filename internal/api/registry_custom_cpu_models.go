package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// cpuModelNameParam is a custom CPU model's name on a route that addresses an
// existing one; Proxmox takes it with or without the custom- prefix.
var cpuModelNameParam = apischema.Property{
	Type:        apischema.String,
	MaxLength:   apischema.Ptr(47),
	Typetext:    "<name>",
	Description: "The model's name (40 characters at most); the custom- prefix is optional.",
}

// cpuModelProperties are the properties a custom model sets, from qemu-server's
// $cpu_fmt. Every one is optional here; the create requires reported-model
// itself.
func cpuModelProperties() apischema.Properties {
	return apischema.Properties{
		"reported-model": {
			Type:      apischema.String,
			Optional:  true,
			MaxLength: apischema.Ptr(64),
			Typetext:  "<model>",
			Description: "The CPU model and vendor reported to the guest, a model QEMU/KVM supports; Proxmox checks the name. " +
				"Required on create.",
		},
		"hidden": {
			Type:        apischema.Boolean,
			Optional:    true,
			Description: "Do not identify as a KVM virtual machine (x86-64 only).",
		},
		"hv-vendor-id": {
			Type:        apischema.String,
			Optional:    true,
			MaxLength:   apischema.Ptr(12),
			Typetext:    "<vendor-id>",
			Description: "The Hyper-V vendor id some Windows drivers expect: 1 to 12 letters or digits.",
		},
		"flags": {
			Type:      apischema.String,
			Optional:  true,
			MaxLength: apischema.Ptr(4096),
			Typetext:  "+FLAG[;-FLAG...]",
			Description: "Extra CPU flags separated by ';': +FLAG enables, -FLAG disables. A custom model may name " +
				"any flag QEMU/KVM supports; nested-virt is a shorthand for svm or vmx.",
		},
		"guest-phys-bits": {
			Type:        apischema.Integer,
			Optional:    true,
			Minimum:     apischema.Ptr(32.0),
			Maximum:     apischema.Ptr(64.0),
			Typetext:    "<32-64>",
			Description: "Physical address bits available to the guest.",
		},
		"phys-bits": {
			Type:        apischema.String,
			Optional:    true,
			MaxLength:   apischema.Ptr(4),
			Typetext:    "<8-64|host>",
			Description: "Physical address bits reported to the guest; host takes the host CPU's and breaks live migration to CPUs with other values.",
		},
		"level": {
			Type:        apischema.Integer,
			Optional:    true,
			Minimum:     apischema.Ptr(0.0),
			Maximum:     apischema.Ptr(4294967295.0),
			Typetext:    "<integer>",
			Description: "Highest basic CPUID leaf the guest can query (x86-64 only); 30 is a common workaround for Hyper-V boot failures.",
		},
	}
}

// registerCustomCPUModelEndpoints declares the cluster's custom CPU models and
// the flag list they draw on. Needs Proxmox VE 9.1.15 on the node answering;
// an older one answers 501, which is passed on with the version. Proxmox gates
// them on Mapping.* on /mapping/cpu; Nexara on manage:cluster and view:cluster
// as the resource mappings are.
func registerCustomCPUModelEndpoints(reg *Registry, h *handlers.VMHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/qemu/custom-cpu-models",
		Description: "List the cluster's custom CPU models (Proxmox VE " + proxmox.CapCustomCPUModels + "): the models the " +
			"token holds a Mapping privilege on, each with the properties it sets. digest is the whole file's; " +
			"an update sends it back. 501 when the node Proxmox is asked on is older.",
		Group:       "Clusters",
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListCustomCPUModels,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/qemu/cpu-flags",
		Description: "List every CPU flag QEMU/KVM understands, the set a custom CPU model may name, with the nodes " +
			"that support each (Proxmox VE " + proxmox.CapCustomCPUModels + "). arch defaults to the host's, accel to kvm.",
		Group:       "Clusters",
		Permissions: clusterCheck("view", "cluster"),
		Parameters: clusterParams(apischema.Properties{
			"arch": {
				Type: apischema.String, Optional: true, Enum: []string{"x86_64", "aarch64"}, Typetext: "<x86_64|aarch64>",
				Description: "Architecture to list the flags of.",
			},
			"accel": {
				Type: apischema.String, Optional: true, Enum: []string{"kvm", "tcg"}, Typetext: "<kvm|tcg>",
				Description: "Acceleration type to check node support for.",
			},
		}),
		Handler: h.ListClusterCPUFlags,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/qemu/custom-cpu-models",
		Description: "Create a custom CPU model, which a VM names as cputype custom-<name>. reported-model is required; " +
			"the other properties are sent only when given. 409 when the name is taken. Needs the token to hold " +
			"Mapping.Modify on /mapping/cpu; Nexara gates it on manage:cluster.",
		Group:       "Clusters",
		Permissions: clusterCheck("manage", "cluster"),
		Parameters: clusterParams(withParams(apischema.Properties{
			"cputype": {
				Type:        apischema.String,
				MaxLength:   apischema.Ptr(47),
				Typetext:    "<name>",
				Description: "Name for the model, 40 characters at most: a letter, then letters, digits, '_' and '-', 2 or more characters after the optional custom- prefix.",
			},
		}, cpuModelProperties())),
		Handler: h.CreateCustomCPUModel,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   clusterScope + "/qemu/custom-cpu-models/:cputype",
		Description: "Change a custom CPU model: only the properties sent are written, and delete names properties " +
			"to remove (hidden, hv-vendor-id, flags, guest-phys-bits, phys-bits, level); a property both sent and in " +
			"delete is refused with 400, and so is deleting reported-model. digest is the listing's: 409 when any " +
			"custom model changed since, 404 when no model has that name. VMs using the model pick the change up at " +
			"their next start. Needs Mapping.Modify on the model; Nexara gates it on manage:cluster.",
		Group:       "Clusters",
		Permissions: clusterCheck("manage", "cluster"),
		Parameters: clusterParams(withParams(apischema.Properties{
			"cputype": cpuModelNameParam,
			"delete": {
				Type:        apischema.Array,
				Optional:    true,
				Typetext:    "<property>[]",
				Items:       &apischema.Property{Type: apischema.String, Enum: []string{"hidden", "hv-vendor-id", "flags", "guest-phys-bits", "phys-bits", "level"}},
				Description: "Properties to remove from the model.",
			},
			"digest": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(64),
				Typetext:    "<digest>",
				Description: "digest of the listing this update is based on, exactly as the listing returns it.",
			},
		}, cpuModelProperties())),
		Handler: h.UpdateCustomCPUModel,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   clusterScope + "/qemu/custom-cpu-models/:cputype",
		Description: "Delete a custom CPU model. Proxmox does not check the VMs that use it: such a VM will not start " +
			"until a model of that name exists again. 404 when no model has that name. Needs Mapping.Modify on the " +
			"model; Nexara gates it on manage:cluster.",
		Group:       "Clusters",
		Permissions: clusterCheck("manage", "cluster"),
		Parameters:  clusterParams(apischema.Properties{"cputype": cpuModelNameParam}),
		Handler:     h.DeleteCustomCPUModel,
	})
}
