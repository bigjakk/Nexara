import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { ApiClientError, apiClient, sessionScope } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";

export interface FirewallAlias {
  name: string;
  cidr: string;
  comment?: string;
  [key: string]: unknown;
}

export interface FirewallIPSet {
  name: string;
  comment?: string;
  [key: string]: unknown;
}

export interface FirewallIPSetEntry {
  cidr: string;
  nomatch?: number;
  comment?: string;
  [key: string]: unknown;
}

export interface FirewallSecurityGroup {
  group: string;
  comment?: string;
  [key: string]: unknown;
}

export interface FirewallLogEntry {
  n: number;
  t: string;
  [key: string]: unknown;
}

// Aliases
export function useFirewallAliases(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "firewall", "aliases"],
    queryFn: () =>
      apiClient.list<FirewallAlias>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/aliases`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useCreateFirewallAlias(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: { name: string; cidr: string; comment?: string }) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/firewall/aliases`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "firewall", "aliases"],
      });
    },
  });
}

export function useDeleteFirewallAlias(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (name: string) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/firewall/aliases/${name}`,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "firewall", "aliases"],
      });
    },
  });
}

// IP Sets
export function useFirewallIPSets(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "firewall", "ipset"],
    queryFn: () =>
      apiClient.list<FirewallIPSet>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/ipset`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useCreateFirewallIPSet(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: { name: string; comment?: string }) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/firewall/ipset`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "firewall", "ipset"],
      });
    },
  });
}

export function useDeleteFirewallIPSet(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (name: string) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/firewall/ipset/${name}`,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "firewall", "ipset"],
      });
    },
  });
}

export function useFirewallIPSetEntries(clusterId: string, setName: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "firewall", "ipset", setName, "entries"],
    queryFn: () =>
      apiClient.list<FirewallIPSetEntry>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/ipset/${setName}/entries`,
      ),
    enabled: clusterId.length > 0 && setName.length > 0,
  });
}

export function useAddFirewallIPSetEntry(clusterId: string, setName: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: { cidr: string; nomatch?: number; comment?: string }) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/firewall/ipset/${setName}/entries`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "firewall", "ipset", setName],
      });
    },
  });
}

export function useDeleteFirewallIPSetEntry(
  clusterId: string,
  setName: string,
) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (cidr: string) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/firewall/ipset/${setName}/entries/${cidr}`,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "firewall", "ipset", setName],
      });
    },
  });
}

// Security Groups
export function useFirewallSecurityGroups(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "firewall", "groups"],
    queryFn: () =>
      apiClient.list<FirewallSecurityGroup>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/groups`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useCreateFirewallSecurityGroup(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: { group: string; comment?: string }) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/firewall/groups`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "firewall", "groups"],
      });
    },
  });
}

export function useDeleteFirewallSecurityGroup(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (group: string) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/firewall/groups/${group}`,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "firewall", "groups"],
      });
    },
  });
}

// A guest's options. vmid is the guest's Proxmox VMID, as on its rule routes.

/** A guest's firewall options as Proxmox holds them; an option left out is at
 *  its default. */
export interface GuestFirewallOptions {
  enable?: boolean;
  dhcp?: boolean;
  ndp?: boolean;
  radv?: boolean;
  macfilter?: boolean;
  ipfilter?: boolean;
  policy_in?: string;
  policy_out?: string;
  log_level_in?: string;
  log_level_out?: string;
  digest?: string;
}

/** A change of some of them: the flags as 0 or 1, with the digest read. */
export type GuestFirewallOptionsUpdate = Partial<
  Record<"enable" | "dhcp" | "ndp" | "radv" | "macfilter" | "ipfilter", number>
> &
  Partial<
    Record<
      "policy_in" | "policy_out" | "log_level_in" | "log_level_out",
      string
    >
  > & { digest: string };

function guestOptionsKey(clusterId: string, vmid: string) {
  return ["firewall", "vm-options", clusterId, vmid];
}

export function useGuestFirewallOptions(clusterId: string, vmid: string) {
  return useQuery({
    queryKey: guestOptionsKey(clusterId, vmid),
    queryFn: () =>
      apiClient.get<GuestFirewallOptions>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmid}/firewall/options`,
      ),
    enabled: clusterId.length > 0 && vmid.length > 0,
  });
}

/**
 * Saves one option as it changes. A failure is toasted; an options set that
 * changed since it was read (409) is read again, so the card shows what
 * Proxmox holds now.
 */
export function useSetGuestFirewallOptions(clusterId: string, vmid: string) {
  const qc = useQueryClient();
  const reload = () =>
    qc.invalidateQueries({ queryKey: guestOptionsKey(clusterId, vmid) });
  return useMutation({
    mutationFn: (opts: GuestFirewallOptionsUpdate) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmid}/firewall/options`,
        opts,
      ),
    onMutate: () => sessionScope(),
    onSuccess: reload,
    onError: (error, _variables, ended) => {
      if (ended === undefined || ended()) return undefined;
      toast.error(error.message.length > 0 ? error.message : "Request failed");
      return error instanceof ApiClientError && error.status === 409
        ? reload()
        : undefined;
    },
  });
}

// Firewall Log
export function useFirewallLog(clusterId: string, node: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "firewall", "log", node],
    queryFn: () =>
      apiClient.list<FirewallLogEntry>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/log?node=${node}`,
      ),
    enabled: clusterId.length > 0 && node.length > 0,
    refetchInterval: 10_000,
  });
}
