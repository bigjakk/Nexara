import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { ApiClientError, apiClient, sessionScope } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";

/** A VNet firewall's options, from Proxmox (Firewall.pm $vnet_option_properties). */
export interface VNetFirewallOptions {
  enable?: boolean;
  policy_forward?: string;
  log_level_forward?: string;
  digest?: string;
}

/** One option's change, with the digest of the read on screen. */
export type VNetFirewallOptionsUpdate = Partial<{
  enable: number;
  policy_forward: string;
  log_level_forward: string;
}> & { digest: string };

function optionsKey(clusterId: string, vnet: string) {
  return ["clusters", clusterId, "sdn", "vnets", vnet, "firewall", "options"];
}

export function useVNetFirewallOptions(clusterId: string, vnet: string) {
  return useQuery({
    queryKey: optionsKey(clusterId, vnet),
    queryFn: () =>
      apiClient.get<VNetFirewallOptions>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets/${vnet}/firewall/options`,
      ),
    enabled: clusterId.length > 0 && vnet.length > 0,
  });
}

/**
 * Saves one option as it changes. A failure is toasted; options that changed
 * since they were read (409) are read again, so the card shows what Proxmox
 * holds now.
 */
export function useSetVNetFirewallOptions(clusterId: string, vnet: string) {
  const qc = useQueryClient();
  const reload = () =>
    qc.invalidateQueries({ queryKey: optionsKey(clusterId, vnet) });
  return useMutation({
    mutationFn: (opts: VNetFirewallOptionsUpdate) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets/${vnet}/firewall/options`,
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
