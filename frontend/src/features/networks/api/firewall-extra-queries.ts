import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  ApiClientError,
  apiClient,
  sessionScope,
  type ListResponse,
} from "@/lib/api-client";
import { apiPath, type ApiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import { isStaleRuleList } from "./firewall-rule-digest";

export interface FirewallAlias {
  name: string;
  cidr: string;
  comment?: string;
  /** Digest of the alias list, the same on every alias of one listing. */
  digest?: string;
  [key: string]: unknown;
}

export interface FirewallIPSet {
  name: string;
  comment?: string;
  /** Digest of the IP set list. */
  digest?: string;
  [key: string]: unknown;
}

export interface FirewallIPSetEntry {
  cidr: string;
  nomatch?: number;
  comment?: string;
  /** What Proxmox could not resolve (an alias that is gone), with its message. */
  errors?: Record<string, string>;
  /** Digest of the set's entries. */
  digest?: string;
  [key: string]: unknown;
}

export interface FirewallSecurityGroup {
  group: string;
  comment?: string;
  /** Digest of the security group list. */
  digest?: string;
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

/** An alias's edit: rename, address and comment, with the list's digest.
 *  The dialog shows a failure itself. */
export function useUpdateFirewallAlias(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      name,
      ...data
    }: {
      name: string;
      rename?: string;
      cidr: string;
      comment: string;
      digest: string;
    }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/firewall/aliases/${name}`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "firewall", "aliases"],
      });
    },
  });
}

/** A delete refused because its list changed since it was read (409). */
function isStale(error: Error | null): boolean {
  return error !== null && isStaleRuleList(error);
}

/**
 * Deletes an alias with the digest of the list it was listed in (decision 8;
 * Proxmox's own GUI sends none). A failure is toasted by the app's net; on a
 * stale list (409) the list is read again.
 */
export function useDeleteFirewallAlias(clusterId: string) {
  const qc = useQueryClient();
  const reload = () =>
    qc.invalidateQueries({
      queryKey: ["clusters", clusterId, "firewall", "aliases"],
    });
  return useMutation({
    mutationFn: ({
      name,
      digest,
    }: {
      name: string;
      digest?: string | undefined;
    }) =>
      apiClient.delete(
        digest
          ? apiPath`/api/v1/clusters/${clusterId}/firewall/aliases/${name}?digest=${digest}`
          : apiPath`/api/v1/clusters/${clusterId}/firewall/aliases/${name}`,
      ),
    onMutate: () => sessionScope(),
    onSuccess: reload,
    onSettled: (_data, error, _vars, ended) =>
      isStale(error) && ended !== undefined && !ended() ? reload() : undefined,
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

/** An IP set's rename or comment edit, with the list's digest. The dialog
 *  shows a failure itself. */
export function useUpdateFirewallIPSet(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      name,
      ...data
    }: {
      name: string;
      rename?: string;
      comment: string;
      digest: string;
    }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/firewall/ipset/${name}`,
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

/** Adds an entry. The dialog shows a failure itself. */
export function useAddFirewallIPSetEntry(clusterId: string, setName: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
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

/** An entry's edit: nomatch and comment both, as Proxmox replaces both, with
 *  the set's digest. The dialog shows a failure itself. */
export function useUpdateFirewallIPSetEntry(
  clusterId: string,
  setName: string,
) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      cidr,
      ...data
    }: {
      cidr: string;
      nomatch: number;
      comment: string;
      digest: string;
    }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/firewall/ipset/${setName}/entries/${cidr}`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "firewall", "ipset", setName],
      });
    },
  });
}

/** Removes an entry with the digest of the set's entries as listed; see
 *  useDeleteFirewallAlias. */
export function useDeleteFirewallIPSetEntry(
  clusterId: string,
  setName: string,
) {
  const qc = useQueryClient();
  const reload = () =>
    qc.invalidateQueries({
      queryKey: ["clusters", clusterId, "firewall", "ipset", setName],
    });
  return useMutation({
    mutationFn: ({
      cidr,
      digest,
    }: {
      cidr: string;
      digest?: string | undefined;
    }) =>
      apiClient.delete(
        digest
          ? apiPath`/api/v1/clusters/${clusterId}/firewall/ipset/${setName}/entries/${cidr}?digest=${digest}`
          : apiPath`/api/v1/clusters/${clusterId}/firewall/ipset/${setName}/entries/${cidr}`,
      ),
    onMutate: () => sessionScope(),
    onSuccess: reload,
    onSettled: (_data, error, _vars, ended) =>
      isStale(error) && ended !== undefined && !ended() ? reload() : undefined,
  });
}

// Security Groups

/** The security groups. `fresh` is an editor's read (usePinnedRead pins it):
 *  read afresh as it opens, so the list digest it sends back is that read's. */
export function useFirewallSecurityGroups(clusterId: string, fresh = false) {
  return useQuery({
    queryKey: ["clusters", clusterId, "firewall", "groups"],
    queryFn: () =>
      apiClient.list<FirewallSecurityGroup>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/groups`,
      ),
    enabled: clusterId.length > 0,
    ...(fresh ? { staleTime: 0 } : {}),
  });
}

/** A security group's rename or comment edit, with the list's digest. Proxmox
 *  renames the group in every rule naming it, so every rule list of the cluster
 *  is read again. The dialog shows a failure itself. */
export function useUpdateFirewallSecurityGroup(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      group,
      ...data
    }: {
      group: string;
      rename?: string;
      comment: string;
      digest: string;
    }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/firewall/groups/${group}`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "firewall", "groups"],
      });
      // The rule lists' keys (firewall-rule-queries.ts rulesKey): the
      // cluster's, the guests' and each node's.
      void qc.invalidateQueries({
        predicate: ({ queryKey: [a, b, c, , e, f] }) =>
          (a === "firewall" &&
            (b === "rules" || b === "vm-rules") &&
            c === clusterId) ||
          (a === "clusters" &&
            b === clusterId &&
            c === "nodes" &&
            e === "firewall" &&
            f === "rules"),
      });
    },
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

/** The lines a page of a firewall log holds. */
export const FIREWALL_LOG_PAGE = 500;

/** A page of a node's firewall log: its first line's offset (null for the
 *  newest lines), and a window in epoch seconds (Proxmox then reads the
 *  rotated logs too). */
export interface FirewallLogPage {
  start: number | null;
  since?: number | undefined;
  until?: number | undefined;
}

/**
 * Reads a page through `path`, the route's path with these parameters. Proxmox
 * counts lines from the oldest (pve-common dump_logfile), so the newest page
 * needs the total first: the first page is read, and past one page the last
 * FIREWALL_LOG_PAGE lines, as Proxmox's live log view does (LogView.js).
 */
export async function readFirewallLog(
  path: (params: URLSearchParams) => ApiPath,
  page: FirewallLogPage,
): Promise<ListResponse<FirewallLogEntry>> {
  const read = (start: number) => {
    const params = new URLSearchParams({
      start: String(start),
      limit: String(FIREWALL_LOG_PAGE),
    });
    if (page.since !== undefined) params.set("since", String(page.since));
    if (page.until !== undefined) params.set("until", String(page.until));
    return apiClient.page<FirewallLogEntry>(path(params));
  };
  if (page.start !== null) return read(page.start);
  const first = await read(0);
  return first.total <= FIREWALL_LOG_PAGE
    ? first
    : read(first.total - FIREWALL_LOG_PAGE);
}

/**
 * A node's firewall log through the cluster's log route. `live` polls the
 * newest page every 10 s, a log tail's own rate (lib/refresh-interval.ts).
 */
export function useFirewallLog(
  clusterId: string,
  node: string,
  page: FirewallLogPage,
  live: boolean,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "firewall", "log", node, page],
    queryFn: () =>
      readFirewallLog((params) => {
        params.set("node", node);
        return apiPath`/api/v1/clusters/${clusterId}/firewall/log?${params}`;
      }, page),
    enabled: clusterId.length > 0 && node.length > 0,
    refetchInterval: live ? 10_000 : false,
    placeholderData: (prev) => prev,
  });
}
