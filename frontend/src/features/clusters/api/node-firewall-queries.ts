import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { ApiClientError, apiClient, sessionScope } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";

/** A node's firewall options as Proxmox holds them; an option left out is at
 *  its default (pve-firewall $host_option_properties). */
export interface NodeFirewallOptions {
  enable?: boolean;
  nosmurfs?: boolean;
  tcpflags?: boolean;
  ndp?: boolean;
  nf_conntrack_allow_invalid?: boolean;
  protection_synflood?: boolean;
  log_nf_conntrack?: boolean;
  nftables?: boolean;
  nf_conntrack_max?: number;
  nf_conntrack_tcp_timeout_established?: number;
  nf_conntrack_tcp_timeout_syn_recv?: number;
  protection_synflood_rate?: number;
  protection_synflood_burst?: number;
  nf_conntrack_helpers?: string;
  log_level_in?: string;
  log_level_out?: string;
  log_level_forward?: string;
  tcp_flags_log_level?: string;
  smurf_log_level?: string;
  digest?: string;
}

type FlagKey =
  | "enable"
  | "nosmurfs"
  | "tcpflags"
  | "ndp"
  | "nftables"
  | "nf_conntrack_allow_invalid"
  | "protection_synflood"
  | "log_nf_conntrack";
type NumberKey =
  | "nf_conntrack_max"
  | "nf_conntrack_tcp_timeout_established"
  | "nf_conntrack_tcp_timeout_syn_recv"
  | "protection_synflood_rate"
  | "protection_synflood_burst";
type LevelKey =
  | "log_level_in"
  | "log_level_out"
  | "log_level_forward"
  | "tcp_flags_log_level"
  | "smurf_log_level";

/** A change of some of them: flags as 0 or 1, an option to reset named in
 *  `delete`, and the digest of the read it was made from. */
export type NodeFirewallOptionsUpdate = Partial<Record<FlagKey, number>> &
  Partial<Record<NumberKey, number>> &
  Partial<Record<LevelKey, string>> & { delete?: string[]; digest: string };

function nodeOptionsKey(clusterId: string, node: string) {
  return ["clusters", clusterId, "nodes", node, "firewall", "options"];
}

export function useNodeFirewallOptions(clusterId: string, node: string) {
  return useQuery({
    queryKey: nodeOptionsKey(clusterId, node),
    queryFn: () =>
      apiClient.get<NodeFirewallOptions>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${node}/firewall/options`,
      ),
    enabled: clusterId.length > 0 && node.length > 0,
  });
}

/**
 * Saves one option as it changes. A failure is toasted; options that changed
 * since they were read (409) are read again, so the card shows what Proxmox
 * holds now.
 */
export function useSetNodeFirewallOptions(clusterId: string, node: string) {
  const qc = useQueryClient();
  const reload = () =>
    qc.invalidateQueries({ queryKey: nodeOptionsKey(clusterId, node) });
  return useMutation({
    mutationFn: (opts: NodeFirewallOptionsUpdate) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${node}/firewall/options`,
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
