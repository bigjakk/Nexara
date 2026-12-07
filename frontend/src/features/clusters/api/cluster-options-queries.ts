import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/** A property-string option as Nexara reads it: each key's value as text (a boolean as "1"/"0"). */
export type DatacenterPropertyObject = Record<string, string>;

export interface ClusterOptions {
  console?: string;
  keyboard?: string;
  language?: string;
  email_from?: string;
  http_proxy?: string;
  mac_prefix?: string;
  migration?: string;
  replication?: DatacenterPropertyObject;
  bwlimit?: string;
  "next-id"?: string;
  ha?: string;
  fencing?: string;
  crs?: string;
  max_workers?: number;
  description?: string;
  u2f?: DatacenterPropertyObject;
  webauthn?: DatacenterPropertyObject;
  "token-policy"?: DatacenterPropertyObject;
  /** Base64, as Proxmox stores it. */
  "consent-text"?: string;
  /** "latitude=…,longitude=…[,name=…]". */
  location?: string;
  "registered-tags"?: string;
  "user-tag-access"?: string;
  "tag-style"?: string;
  /** The tags Nexara's token may set (read-only; Proxmox derives it per caller). */
  "allowed-tags"?: string[];
  digest?: string;
  [key: string]: unknown;
}

export interface TagsResponse {
  registered_tags: string;
  user_tag_access: unknown;
  tag_style: unknown;
  [key: string]: unknown;
}

export interface ClusterConfig {
  nodes?: CorosyncNode[];
  totem?: unknown;
  version?: number;
  [key: string]: unknown;
}

export interface ClusterJoinInfo {
  config_digest?: string;
  /** The node the answer is for: a new node joins through its address and fingerprint. */
  preferred_node?: string;
  /** The newest pve-manager of the nodes (pve-cluster 9.1.17). */
  "pve-version"?: string;
  nodelist?: CorosyncNode[];
  totem?: unknown;
  [key: string]: unknown;
}

/** A corosync node; ringN_addr is its address on link N (0 to 7). */
export interface CorosyncNode {
  name: string;
  nodeid?: string | number;
  pve_addr?: string;
  pve_fp?: string;
  quorum_votes?: string | number;
  ring0_addr?: string;
  ring1_addr?: string;
  ring2_addr?: string;
  ring3_addr?: string;
  ring4_addr?: string;
  ring5_addr?: string;
  ring6_addr?: string;
  ring7_addr?: string;
  [key: string]: unknown;
}

export function useClusterOptions(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "options"],
    queryFn: () =>
      apiClient.get<ClusterOptions>(
        apiPath`/api/v1/clusters/${clusterId}/options`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useUpdateClusterOptions(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (data: Partial<ClusterOptions>) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/options`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "options"],
      });
    },
  });
}

/**
 * Reads the datacenter's notes. The route answers 403 to anyone who cannot
 * manage the cluster (notes often hold credentials), so `enabled` is that
 * permission: a viewer's Notes view must not ask at all.
 */
export function useClusterDescription(clusterId: string, enabled = true) {
  return useQuery({
    queryKey: ["clusters", clusterId, "description"],
    queryFn: () =>
      apiClient.get<{ description: string }>(
        apiPath`/api/v1/clusters/${clusterId}/description`,
      ),
    enabled: enabled && clusterId.length > 0,
  });
}

export function useUpdateClusterDescription(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    // Its one caller (the notes dialog) settles it through useSaveOutcome.
    ...errorsHandledLocally,
    mutationFn: (description: string) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/description`,
        { description },
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "description"],
      });
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "options"],
      });
    },
  });
}

export function useClusterTags(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "tags"],
    queryFn: () =>
      apiClient.get<TagsResponse>(apiPath`/api/v1/clusters/${clusterId}/tags`),
    enabled: clusterId.length > 0,
  });
}

export function useUpdateClusterTags(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: {
      registered_tags?: string;
      user_tag_access?: string;
      tag_style?: string;
      delete?: string;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/tags`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "tags"] });
      // The guests' tag chips and editor read the style and lists from the options.
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "options"],
      });
    },
  });
}

export function useClusterConfig(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "config"],
    queryFn: () =>
      apiClient.get<ClusterConfig>(
        apiPath`/api/v1/clusters/${clusterId}/config`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useClusterJoinInfo(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "config", "join"],
    queryFn: () =>
      apiClient.get<ClusterJoinInfo>(
        apiPath`/api/v1/clusters/${clusterId}/config/join`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useCorosyncNodes(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "config", "nodes"],
    queryFn: () =>
      apiClient.list<CorosyncNode>(
        apiPath`/api/v1/clusters/${clusterId}/config/nodes`,
      ),
    enabled: clusterId.length > 0,
  });
}
