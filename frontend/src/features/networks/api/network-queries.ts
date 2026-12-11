import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient, ApiClientError, sessionScope } from "@/lib/api-client";
import { apiPath, keepColons, queryParams } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type {
  NodeInterfaces,
  NetworkInterface,
  NetworkInterfaceConfig,
  CreateNetworkInterfaceRequest,
  UpdateNetworkInterfaceRequest,
  FirewallOptions,
  FirewallOptionsUpdate,
  SDNZone,
  SDNVNet,
  SDNSubnet,
  SDNController,
  SDNIPAM,
  SDNIPMapping,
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

/** One interface's own read, which an edit opens from (usePinnedRead pins the
 *  first). Under the node's interfaces key, so a save's invalidation reaches
 *  it; staleTime 0, so an editor reads afresh. */
export function useNodeNetworkInterface(
  clusterId: string,
  nodeName: string,
  iface: string,
) {
  return useQuery({
    queryKey: ["networks", "interfaces", clusterId, nodeName, "one", iface],
    queryFn: () =>
      apiClient.get<NetworkInterfaceConfig>(
        apiPath`/api/v1/clusters/${clusterId}/networks/${nodeName}/${keepColons(iface)}`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0 && iface.length > 0,
    staleTime: 0,
  });
}

/** A node's pending network changes: Proxmox's diff of interfaces.new. */
export interface NodeNetworkPending {
  pending: boolean;
  diff: string;
}

// Under the node's interfaces key, so every interface write, Apply and Revert
// reads it again; read afresh on every mount too, since Apply and Revert are
// off on its answer and a change staged in Proxmox or elsewhere reaches no
// cache here.
export function useNodeNetworkPending(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["networks", "interfaces", clusterId, nodeName, "pending"],
    queryFn: () =>
      apiClient.get<NodeNetworkPending>(
        apiPath`/api/v1/clusters/${clusterId}/networks/${nodeName}/pending`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
    staleTime: 0,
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

// --- Firewall Options ---

/** The cluster firewall's options. `fresh` is an editor's read (usePinnedRead
 *  pins it): read afresh as it opens, so the digest it sends back is that
 *  read's. */
export function useFirewallOptions(clusterId: string, fresh = false) {
  return useQuery({
    queryKey: ["firewall", "options", clusterId],
    queryFn: () =>
      apiClient.get<FirewallOptions>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/options`,
      ),
    enabled: clusterId.length > 0,
    ...(fresh ? { staleTime: 0 } : {}),
  });
}

/**
 * The options card's inline changes, each with the digest of the read on
 * screen. A failure is toasted by the app's net; options that changed since
 * they were read (409) are read again, so the card shows what Proxmox holds.
 */
export function useSetFirewallOptions(clusterId: string) {
  const queryClient = useQueryClient();
  const reload = () =>
    queryClient.invalidateQueries({
      queryKey: ["firewall", "options", clusterId],
    });
  return useMutation({
    mutationFn: (opts: FirewallOptionsUpdate) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/options`,
        opts,
      ),
    onMutate: () => sessionScope(),
    onSuccess: reload,
    onSettled: (_data, error, _opts, ended) =>
      error instanceof ApiClientError &&
      error.status === 409 &&
      ended !== undefined &&
      !ended()
        ? reload()
        : undefined,
  });
}

/** The log rate limit editor's save; the dialog shows a failure itself. */
export function useSaveFirewallOptions(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (opts: FirewallOptionsUpdate) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/options`,
        opts,
      ),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: ["firewall", "options", clusterId],
      }),
  });
}

// --- SDN ---

/** An SDN list as a picker reads it ("plain": the configuration as edited),
 *  as a grid does ("pending": the applied values with each change not yet
 *  applied beside them, and an object deleted but not applied still listed),
 *  or as it runs ("running": only what has been applied, `?running=1`). */
export type SDNListView = "plain" | "pending" | "running";

const viewKey = (view: SDNListView) => (view === "plain" ? [] : [view]);

/** The list view as query parameters (empty for plain, which apiPath drops). */
const viewParams = (view: SDNListView) =>
  new URLSearchParams(view === "plain" ? {} : { [view]: "1" });

export function useSDNZones(clusterId: string, view: SDNListView = "plain") {
  return useQuery({
    queryKey: ["sdn", "zones", clusterId, ...viewKey(view)],
    queryFn: () =>
      apiClient.list<SDNZone>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/zones?${viewParams(view)}`,
      ),
    // Objects are made in Proxmox's own UI too; reopening the view re-reads.
    staleTime: 0,
    enabled: clusterId.length > 0,
  });
}

export function useSDNVNets(clusterId: string, view: SDNListView = "plain") {
  return useQuery({
    queryKey: ["sdn", "vnets", clusterId, ...viewKey(view)],
    queryFn: () =>
      apiClient.list<SDNVNet>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets?${viewParams(view)}`,
      ),
    // Objects are made in Proxmox's own UI too; reopening the view re-reads.
    staleTime: 0,
    enabled: clusterId.length > 0,
  });
}

// The single reads an SDN editor opens with (usePinnedRead pins the first), each
// under its list's key so a save's invalidation reaches it. staleTime 0: an
// editor reads afresh, and the digest it sends back is that read's.

export function useSDNZone(clusterId: string, zone: string) {
  return useQuery({
    queryKey: ["sdn", "zones", clusterId, "one", zone],
    queryFn: () =>
      apiClient.get<SDNZone>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/zones/${zone}`,
      ),
    enabled: clusterId.length > 0 && zone.length > 0,
    staleTime: 0,
  });
}

export function useSDNVNet(clusterId: string, vnet: string) {
  return useQuery({
    queryKey: ["sdn", "vnets", clusterId, "one", vnet],
    queryFn: () =>
      apiClient.get<SDNVNet>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets/${vnet}`,
      ),
    enabled: clusterId.length > 0 && vnet.length > 0,
    staleTime: 0,
  });
}

export function useSDNSubnet(clusterId: string, vnet: string, subnet: string) {
  return useQuery({
    queryKey: ["sdn", "subnets", clusterId, vnet, "one", subnet],
    queryFn: () =>
      apiClient.get<SDNSubnet>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets/${vnet}/subnets/${keepColons(subnet)}`,
      ),
    enabled: clusterId.length > 0 && vnet.length > 0 && subnet.length > 0,
    staleTime: 0,
  });
}

export function useSDNController(clusterId: string, controller: string) {
  return useQuery({
    queryKey: ["sdn", "controllers", clusterId, "one", controller],
    queryFn: () =>
      apiClient.get<SDNController>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/controllers/${controller}`,
      ),
    enabled: clusterId.length > 0 && controller.length > 0,
    staleTime: 0,
  });
}

/** An SDN save refused because the configuration changed since its read. */
export const isStaleSDNSave = (err: unknown): boolean =>
  err instanceof ApiClientError && err.status === 409;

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

export function useSDNSubnets(
  clusterId: string,
  vnet: string,
  view: SDNListView = "plain",
) {
  return useQuery({
    queryKey: ["sdn", "subnets", clusterId, vnet, ...viewKey(view)],
    queryFn: () =>
      apiClient.list<SDNSubnet>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets/${vnet}/subnets?${viewParams(view)}`,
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

/** What an SDN apply would change on one node: unified diffs, empty when unchanged. */
export interface SDNDryRun {
  "frr-diff"?: string;
  "interfaces-diff"?: string;
}

/** The apply's dry-run on one node; the server has masked credentials in it. */
export function useSDNDryRun(clusterId: string, node: string) {
  return useQuery({
    queryKey: ["sdn", "dry-run", clusterId, node],
    queryFn: () =>
      apiClient.get<SDNDryRun>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/dry-run?node=${node}`,
      ),
    enabled: clusterId.length > 0 && node.length > 0,
    // A diff is read afresh each time, and not kept.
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

/** What a revert would discard, and the fingerprint it must quote. */
export interface SDNPendingList {
  pending: Record<string, { id: string; state: string }[]>;
  fingerprint: string;
}

export function useSDNPending(clusterId: string, enabled: boolean) {
  return useQuery({
    queryKey: ["sdn", "pending", clusterId],
    queryFn: () =>
      apiClient.get<SDNPendingList>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/pending`,
      ),
    enabled: enabled && clusterId.length > 0,
    // The list is the one the caller confirms: read afresh, never kept.
    gcTime: 0,
    staleTime: 0,
  });
}

/**
 * Revert: discards every pending SDN change in the cluster (POST
 * /cluster/sdn/rollback). The lock-token is the API's, not the app's.
 */
export function useRevertSDN(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (confirm: string) =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/rollback`,
        { confirm },
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["sdn"] });
    },
  });
}

// --- SDN Controllers ---

export function useSDNControllers(
  clusterId: string,
  view: SDNListView = "plain",
) {
  return useQuery({
    queryKey: ["sdn", "controllers", clusterId, ...viewKey(view)],
    queryFn: () =>
      apiClient.list<SDNController>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/controllers?${viewParams(view)}`,
      ),
    // Objects are made in Proxmox's own UI too; reopening the view re-reads.
    staleTime: 0,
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

// --- SDN IPAM mappings (the built-in IPAM's DHCP table) ---

export function useSDNIPMappings(clusterId: string, enabled: boolean) {
  return useQuery({
    queryKey: ["sdn", "ip-mappings", clusterId],
    queryFn: () =>
      apiClient.list<SDNIPMapping>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/ipams/pve/status`,
      ),
    enabled: enabled && clusterId.length > 0,
  });
}

interface SDNIPMappingInput {
  vnet: string;
  /** The VNet's zone: PVE 8 requires it, newer Proxmox ignores it. */
  zone: string;
  ip: string;
  mac: string;
  vmid?: number;
}

/** Adds (no `existing`) or moves (`existing`) a mapping; Proxmox's edit takes
 *  the MAC as the key and the new IP. */
export function useSaveSDNIPMapping(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      vnet,
      update,
      ...body
    }: SDNIPMappingInput & { update: boolean }) => {
      const path = apiPath`/api/v1/clusters/${clusterId}/sdn/vnets/${vnet}/ips`;
      return update
        ? apiClient.put<{ status: string }>(path, body)
        : apiClient.post<{ status: string }>(path, body);
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "ip-mappings", clusterId],
      });
    },
  });
}

export function useDeleteSDNIPMapping(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ vnet, zone, ip, mac }: Omit<SDNIPMappingInput, "vmid">) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets/${vnet}/ips?${queryParams({ zone, ip, mac })}`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["sdn", "ip-mappings", clusterId],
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
