import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient, sessionScope } from "@/lib/api-client";
import { apiPath, keepColons } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import { onRuleWriteError, requireRuleDigest } from "./firewall-rule-digest";
import type {
  NodeInterfaces,
  NetworkInterface,
  CreateNetworkInterfaceRequest,
  UpdateNetworkInterfaceRequest,
  FirewallRule,
  FirewallRuleRequest,
  FirewallOptions,
  SDNZone,
  SDNVNet,
  SDNSubnet,
  SDNController,
  SDNIPAM,
  SDNDNS,
  CreateSDNZoneRequest,
  UpdateSDNZoneRequest,
  CreateSDNVNetRequest,
  UpdateSDNVNetRequest,
  CreateSDNSubnetRequest,
  UpdateSDNSubnetRequest,
  CreateSDNControllerRequest,
  UpdateSDNControllerRequest,
  CreateSDNIPAMRequest,
  UpdateSDNIPAMRequest,
  CreateSDNDNSRequest,
  UpdateSDNDNSRequest,
  FirewallTemplate,
  CreateTemplateRequest,
  ApplyTemplateResponse,
} from "../types/network";

// --- Network Interfaces ---

export function useNetworkInterfaces(clusterId: string) {
  return useQuery({
    queryKey: ["networks", "interfaces", clusterId],
    queryFn: () =>
      apiClient.list<NodeInterfaces>(
        apiPath`/api/v1/clusters/${clusterId}/networks`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useNodeNetworkInterfaces(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["networks", "interfaces", clusterId, nodeName],
    queryFn: () =>
      apiClient.list<NetworkInterface>(
        apiPath`/api/v1/clusters/${clusterId}/networks/${nodeName}`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
  });
}

export function useCreateNetworkInterface(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (params: CreateNetworkInterfaceRequest) =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/networks/${nodeName}`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["networks", "interfaces", clusterId],
      });
    },
  });
}

export function useUpdateNetworkInterface(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      iface,
      params,
    }: {
      iface: string;
      params: UpdateNetworkInterfaceRequest;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/networks/${nodeName}/${keepColons(iface)}`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["networks", "interfaces", clusterId],
      });
    },
  });
}

export function useDeleteNetworkInterface(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (iface: string) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/networks/${nodeName}/${keepColons(iface)}`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["networks", "interfaces", clusterId],
      });
    },
  });
}

export function useApplyNetworkConfig(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/networks/${nodeName}/apply`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["networks", "interfaces", clusterId],
      });
    },
  });
}

export function useRevertNetworkConfig(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/networks/${nodeName}/revert`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["networks", "interfaces", clusterId],
      });
    },
  });
}

// --- Cluster Firewall Rules ---

export function useClusterFirewallRules(clusterId: string) {
  return useQuery({
    queryKey: ["firewall", "rules", clusterId],
    queryFn: () =>
      apiClient.list<FirewallRule>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/rules`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useCreateClusterFirewallRule(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (rule: FirewallRuleRequest) =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/rules`,
        rule,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["firewall", "rules", clusterId],
      });
    },
  });
}

/** A positional rule write: the rule's position, and the digest of the list
 *  that position was read from (see firewall-rule-digest.ts). */
interface RuleAt {
  pos: number;
  digest: string;
}

export function useUpdateClusterFirewallRule(clusterId: string) {
  const queryClient = useQueryClient();
  const reload = () =>
    queryClient.invalidateQueries({
      queryKey: ["firewall", "rules", clusterId],
    });
  return useMutation({
    mutationFn: ({
      pos,
      digest,
      rule,
    }: RuleAt & { rule: FirewallRuleRequest }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/rules/${pos}`,
        { ...rule, digest: requireRuleDigest(digest) },
      ),
    onMutate: () => sessionScope(),
    onSuccess: reload,
    onError: (error, _variables, ended) =>
      onRuleWriteError(
        error,
        "Nothing was changed",
        "the cluster",
        reload,
        ended,
      ),
  });
}

export function useDeleteClusterFirewallRule(clusterId: string) {
  const queryClient = useQueryClient();
  const reload = () =>
    queryClient.invalidateQueries({
      queryKey: ["firewall", "rules", clusterId],
    });
  return useMutation({
    mutationFn: ({ pos, digest }: RuleAt) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/rules/${pos}?digest=${requireRuleDigest(digest)}`,
      ),
    onMutate: () => sessionScope(),
    // Returned, so the mutation stays pending — and the table's Delete
    // buttons disabled — until the list is refetched: a rule is deleted by
    // position, and a position read from the stale list names another rule.
    onSuccess: reload,
    onError: (error, _variables, ended) =>
      onRuleWriteError(
        error,
        "Nothing was deleted",
        "the cluster",
        reload,
        ended,
      ),
  });
}

// --- Guest (VM or container) Firewall Rules ---
// vmId is the guest's PROXMOX VMID, not Nexara's uuid. The URL is the same for
// both guest kinds: the server reads the guest's type from its own row and
// addresses Proxmox's qemu or lxc firewall tree itself.

export function useVMFirewallRules(clusterId: string, vmId: string) {
  return useQuery({
    queryKey: ["firewall", "vm-rules", clusterId, vmId],
    queryFn: () =>
      apiClient.list<FirewallRule>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/firewall/rules`,
      ),
    enabled: clusterId.length > 0 && vmId.length > 0,
  });
}

export function useCreateVMFirewallRule(clusterId: string, vmId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (rule: FirewallRuleRequest) =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/firewall/rules`,
        rule,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["firewall", "vm-rules", clusterId, vmId],
      });
    },
  });
}

export function useDeleteVMFirewallRule(clusterId: string, vmId: string) {
  const queryClient = useQueryClient();
  const reload = () =>
    queryClient.invalidateQueries({
      queryKey: ["firewall", "vm-rules", clusterId, vmId],
    });
  return useMutation({
    mutationFn: ({ pos, digest }: RuleAt) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/firewall/rules/${pos}?digest=${requireRuleDigest(digest)}`,
      ),
    onMutate: () => sessionScope(),
    onSuccess: reload,
    onError: (error, _variables, ended) =>
      onRuleWriteError(
        error,
        "Nothing was deleted",
        `guest ${vmId}`,
        reload,
        ended,
      ),
  });
}

// --- Firewall Options ---

export function useFirewallOptions(clusterId: string) {
  return useQuery({
    queryKey: ["firewall", "options", clusterId],
    queryFn: () =>
      apiClient.get<FirewallOptions>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/options`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useSetFirewallOptions(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (opts: FirewallOptions) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/options`,
        opts,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["firewall", "options", clusterId],
      });
    },
  });
}

// --- SDN ---

export function useSDNZones(clusterId: string) {
  return useQuery({
    queryKey: ["sdn", "zones", clusterId],
    queryFn: () =>
      apiClient.list<SDNZone>(apiPath`/api/v1/clusters/${clusterId}/sdn/zones`),
    enabled: clusterId.length > 0,
  });
}

export function useSDNVNets(clusterId: string) {
  return useQuery({
    queryKey: ["sdn", "vnets", clusterId],
    queryFn: () =>
      apiClient.list<SDNVNet>(apiPath`/api/v1/clusters/${clusterId}/sdn/vnets`),
    enabled: clusterId.length > 0,
  });
}

export function useCreateSDNZone(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (params: CreateSDNZoneRequest) =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/zones`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "zones", clusterId],
      });
    },
  });
}

export function useUpdateSDNZone(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      zone,
      params,
    }: {
      zone: string;
      params: UpdateSDNZoneRequest;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/zones/${zone}`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "zones", clusterId],
      });
    },
  });
}

export function useDeleteSDNZone(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (zone: string) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/zones/${zone}`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "zones", clusterId],
      });
    },
  });
}

export function useCreateSDNVNet(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (params: CreateSDNVNetRequest) =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "vnets", clusterId],
      });
    },
  });
}

export function useUpdateSDNVNet(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      vnet,
      params,
    }: {
      vnet: string;
      params: UpdateSDNVNetRequest;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets/${vnet}`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "vnets", clusterId],
      });
    },
  });
}

export function useDeleteSDNVNet(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (vnet: string) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets/${vnet}`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "vnets", clusterId],
      });
    },
  });
}

export function useSDNSubnets(clusterId: string, vnet: string) {
  return useQuery({
    queryKey: ["sdn", "subnets", clusterId, vnet],
    queryFn: () =>
      apiClient.list<SDNSubnet>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets/${vnet}/subnets`,
      ),
    enabled: clusterId.length > 0 && vnet.length > 0,
  });
}

export function useCreateSDNSubnet(clusterId: string, vnet: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (params: CreateSDNSubnetRequest) =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets/${vnet}/subnets`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "subnets", clusterId, vnet],
      });
    },
  });
}

export function useUpdateSDNSubnet(clusterId: string, vnet: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      subnet,
      params,
    }: {
      subnet: string;
      params: UpdateSDNSubnetRequest;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets/${vnet}/subnets/${keepColons(subnet)}`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "subnets", clusterId, vnet],
      });
    },
  });
}

export function useDeleteSDNSubnet(clusterId: string, vnet: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (subnet: string) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets/${vnet}/subnets/${keepColons(subnet)}`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "subnets", clusterId, vnet],
      });
    },
  });
}

export interface SDNApplyImpactNode {
  node: string;
  pending: boolean;
  diff?: string;
  error?: string;
}

/** Nodes holding a staged network change that an SDN apply would also apply. */
export function useSDNApplyImpact(clusterId: string, enabled: boolean) {
  return useQuery({
    queryKey: ["sdn", "apply-impact", clusterId],
    queryFn: () =>
      apiClient.get<{ nodes: SDNApplyImpactNode[] }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/apply-impact`,
      ),
    enabled: enabled && clusterId.length > 0,
    // Read afresh each time the dialog opens.
    gcTime: 0,
    staleTime: 0,
  });
}

export function useApplySDN(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/apply`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn"],
      });
    },
  });
}

// --- SDN Controllers ---

export function useSDNControllers(clusterId: string) {
  return useQuery({
    queryKey: ["sdn", "controllers", clusterId],
    queryFn: () =>
      apiClient.list<SDNController>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/controllers`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useCreateSDNController(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (req: CreateSDNControllerRequest) =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/controllers`,
        req,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "controllers", clusterId],
      });
    },
  });
}

export function useUpdateSDNController(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      controller,
      params,
    }: {
      controller: string;
      params: UpdateSDNControllerRequest;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/controllers/${controller}`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "controllers", clusterId],
      });
    },
  });
}

export function useDeleteSDNController(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (controller: string) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/controllers/${controller}`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "controllers", clusterId],
      });
    },
  });
}

// --- SDN IPAM ---

export function useSDNIPAMs(clusterId: string) {
  return useQuery({
    queryKey: ["sdn", "ipams", clusterId],
    queryFn: () =>
      apiClient.list<SDNIPAM>(apiPath`/api/v1/clusters/${clusterId}/sdn/ipams`),
    enabled: clusterId.length > 0,
  });
}

export function useCreateSDNIPAM(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (req: CreateSDNIPAMRequest) =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/ipams`,
        req,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "ipams", clusterId],
      });
    },
  });
}

export function useUpdateSDNIPAM(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      ipam,
      params,
    }: {
      ipam: string;
      params: UpdateSDNIPAMRequest;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/ipams/${ipam}`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "ipams", clusterId],
      });
    },
  });
}

export function useDeleteSDNIPAM(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (ipam: string) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/ipams/${ipam}`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "ipams", clusterId],
      });
    },
  });
}

// --- SDN DNS ---

export function useSDNDNSPlugins(clusterId: string) {
  return useQuery({
    queryKey: ["sdn", "dns", clusterId],
    queryFn: () =>
      apiClient.list<SDNDNS>(apiPath`/api/v1/clusters/${clusterId}/sdn/dns`),
    enabled: clusterId.length > 0,
  });
}

export function useCreateSDNDNS(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (req: CreateSDNDNSRequest) =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/dns`,
        req,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "dns", clusterId],
      });
    },
  });
}

export function useUpdateSDNDNS(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      dns,
      params,
    }: {
      dns: string;
      params: UpdateSDNDNSRequest;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/dns/${dns}`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "dns", clusterId],
      });
    },
  });
}

export function useDeleteSDNDNS(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (dns: string) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/dns/${dns}`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "dns", clusterId],
      });
    },
  });
}

// --- Firewall Templates ---

export function useFirewallTemplates() {
  return useQuery({
    queryKey: ["firewall", "templates"],
    queryFn: () =>
      apiClient.list<FirewallTemplate>(apiPath`/api/v1/firewall-templates`),
  });
}

export function useFirewallTemplate(templateId: string) {
  return useQuery({
    queryKey: ["firewall", "templates", templateId],
    queryFn: () =>
      apiClient.get<FirewallTemplate>(
        apiPath`/api/v1/firewall-templates/${templateId}`,
      ),
    enabled: templateId.length > 0,
  });
}

export function useCreateFirewallTemplate() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (req: CreateTemplateRequest) =>
      apiClient.post<FirewallTemplate>(
        apiPath`/api/v1/firewall-templates`,
        req,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["firewall", "templates"],
      });
    },
  });
}

export function useUpdateFirewallTemplate(templateId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (req: CreateTemplateRequest) =>
      apiClient.put<FirewallTemplate>(
        apiPath`/api/v1/firewall-templates/${templateId}`,
        req,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["firewall", "templates"],
      });
    },
  });
}

export function useDeleteFirewallTemplate() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (templateId: string) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/firewall-templates/${templateId}`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["firewall", "templates"],
      });
    },
  });
}

export function useApplyFirewallTemplate(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (templateId: string) =>
      apiClient.post<ApplyTemplateResponse>(
        apiPath`/api/v1/clusters/${clusterId}/firewall-templates/${templateId}/apply`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["firewall", "rules", clusterId],
      });
    },
  });
}
