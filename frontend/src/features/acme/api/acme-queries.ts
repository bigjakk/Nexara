import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";

/**
 * Opts a mutation out of the global error toast in lib/query-client.ts.
 *
 * That toast is a safety net for mutations with no error handling of their own.
 * It checks `mutation.options.onError`, which only sees callbacks given to
 * useMutation — not the per-call ones passed to mutate(). So a mutation whose
 * component already renders the failure gets it reported twice without this.
 *
 * Apply it ONLY where the component surfaces the error somewhere the operator
 * is looking at the moment it happens — an open dialog, or a banner in the
 * section body. Applying it to a mutation that relies on the toast makes the
 * failure silent, which is strictly worse than reporting it twice.
 *
 * "The moment it happens" can come after that place is gone, and then nothing
 * else reports it: TanStack runs the callbacks given to mutate() only while the
 * component is mounted, and the toast above is what this opts out of. So the
 * caller reads the outcome from mutateAsync's promise instead, and toasts a
 * failure that outlives the place that would have shown it (saveDomain in
 * ClusterACMETab) — while the session the save was sent in is still the
 * current one, as the toast above is (sessionScope): past a sign-out it would be
 * shown to whoever is signed in by then.
 */
const errorsHandledLocally = { onError: () => undefined };

export interface ACMEAccount {
  name?: string;
  account?: unknown;
  directory?: string;
  location?: string;
  tos?: string;
  [key: string]: unknown;
}

/**
 * A challenge plugin as the list gives it. Its DNS credentials (`data`) and the
 * digest of the file they are kept in are never returned.
 */
export interface ACMEPlugin {
  plugin: string;
  type: string;
  api?: string;
  /** Seconds; absent is Proxmox's 30. */
  "validation-delay"?: number;
  disable?: boolean;
  /** A pve-node-list, when set. */
  nodes?: string;
  [key: string]: unknown;
}

export interface ACMEChallengeSchemaField {
  description?: string;
  type?: string;
  optional?: number;
  default?: unknown;
  [key: string]: unknown;
}

export interface ACMEChallengeSchemaDetail {
  name?: string;
  description?: string;
  fields?: Record<string, ACMEChallengeSchemaField>;
  [key: string]: unknown;
}

export interface ACMEChallengeSchema {
  id: string;
  name: string;
  type: string;
  schema?: ACMEChallengeSchemaDetail;
  [key: string]: unknown;
}

export interface ACMEDirectory {
  name: string;
  url: string;
  [key: string]: unknown;
}

export interface NodeCertificate {
  filename?: string;
  fingerprint?: string;
  issuer?: string;
  notafter?: number;
  notbefore?: number;
  subject?: string;
  san?: string;
  "public-key-type"?: string;
  "public-key-bits"?: number;
  /** The certificate itself, PEM-encoded (public; never a key). */
  pem?: string;
  [key: string]: unknown;
}

export function useACMEAccounts(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "acme", "accounts"],
    queryFn: () =>
      apiClient.list<ACMEAccount>(
        apiPath`/api/v1/clusters/${clusterId}/acme/accounts`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useCreateACMEAccount(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: {
      name?: string;
      contact: string;
      directory?: string;
      tos_url?: string;
    }) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/acme/accounts`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "acme"] });
    },
  });
}

export function useDeleteACMEAccount(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (name: string) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/acme/accounts/${name}`,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "acme"] });
    },
  });
}

export function useACMEPlugins(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "acme", "plugins"],
    queryFn: () =>
      apiClient.list<ACMEPlugin>(
        apiPath`/api/v1/clusters/${clusterId}/acme/plugins`,
      ),
    enabled: clusterId.length > 0,
  });
}

/** One plugin as its editor reads it: never the DNS credentials, only whether any are stored. */
export interface ACMEPluginForEdit extends ACMEPlugin {
  has_data: boolean;
  /** The save token to send back on PUT (not Proxmox's digest); absent for a plugin file with none. */
  digest?: string;
}

/** One plugin, read afresh for its editor; dropped from the cache once the editor closes. */
export function useACMEPlugin(clusterId: string, id: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "acme", "plugin", id],
    queryFn: () =>
      apiClient.get<ACMEPluginForEdit>(
        apiPath`/api/v1/clusters/${clusterId}/acme/plugins/${id}`,
      ),
    enabled: clusterId.length > 0 && id.length > 0,
    staleTime: 0,
    gcTime: 0,
  });
}

export interface ACMEPluginUpdate {
  api?: string;
  /** The whole set of DNS credentials, KEY=VALUE per line; replaces the stored set. */
  data?: string;
  "validation-delay"?: number;
  delete?: string[];
  digest?: string;
}

export function useUpdateACMEPlugin(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    // The variables hold the credentials the user typed: dropped once the dialog lets go.
    gcTime: 0,
    mutationFn: ({ id, body }: { id: string; body: ACMEPluginUpdate }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/acme/plugins/${id}`,
        body,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "acme"] });
    },
  });
}

export function useCreateACMEPlugin(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (data: {
      id: string;
      type: string;
      api?: string;
      data?: string;
      "validation-delay"?: number;
    }) =>
      apiClient.post(apiPath`/api/v1/clusters/${clusterId}/acme/plugins`, data),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "acme"] });
    },
  });
}

export function useDeleteACMEPlugin(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/acme/plugins/${id}`,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "acme"] });
    },
  });
}

export function useACMEChallengeSchema(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "acme", "challenge-schema"],
    queryFn: () =>
      apiClient.list<ACMEChallengeSchema>(
        apiPath`/api/v1/clusters/${clusterId}/acme/challenge-schema`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useACMETOS(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "acme", "tos"],
    queryFn: () =>
      apiClient.get<{ url: string }>(
        apiPath`/api/v1/clusters/${clusterId}/acme/tos`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useACMEDirectories(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "acme", "directories"],
    queryFn: () =>
      apiClient.list<ACMEDirectory>(
        apiPath`/api/v1/clusters/${clusterId}/acme/directories`,
      ),
    enabled: clusterId.length > 0,
  });
}

export interface NodeACMEConfig {
  acme?: string;
  acmedomain0?: string;
  acmedomain1?: string;
  acmedomain2?: string;
  acmedomain3?: string;
  acmedomain4?: string;
  acmedomain5?: string;
  /**
   * Keys to clear, on PUT only. Omitting a field leaves it as it was and there
   * is no value that means "remove", so removing a domain means naming its key
   * here. The server accepts `acme` and `acmedomain0`..`acmedomain5`, and
   * rejects a key that is also being given a value in the same request.
   */
  delete?: string[];
  /** An opaque save token for the node's config file, returned by GET to
   * callers with manage:certificate (it is a write's token, and a caller who
   * cannot write is given none). It changes whenever any part of the file does
   * — the options and the notes as well as the ACME keys — and is absent while
   * the node has no config file, or an empty one. It is not Proxmox's own
   * digest, and not for the client to compute or compare: send it back as it
   * was read, on PUT, to make the write a compare-and-swap (Nexara re-reads the
   * node and compares it before Proxmox's own check); omit it to overwrite
   * unconditionally. */
  digest?: string;
  [key: string]: unknown;
}

export function useNodeACMEConfig(clusterId: string, node: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", node, "acme-config"],
    queryFn: () =>
      apiClient.get<NodeACMEConfig>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${node}/acme-config`,
      ),
    enabled: clusterId.length > 0 && node.length > 0,
  });
}

export function useSetNodeACMEConfig(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ node, config }: { node: string; config: NodeACMEConfig }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${node}/acme-config`,
        config,
      ),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "nodes", vars.node],
      });
    },
    // ClusterACMETab's CertificatesTab renders this failure itself, in the
    // domain dialog while it is open and on the card once it closes, and a
    // digest conflict is a routine outcome here rather than an exception.
    // That tab is the ONLY place it is rendered: a second caller of this hook
    // gets its own mutation instance, so it must render the error too or the
    // failure is silent. A failure that lands once the tab has been left, or
    // its dialog replaced, is toasted by the tab itself (saveDomain); a second
    // caller must do the same, for this opt-out is what keeps the global toast
    // from doing it — and must say nothing once the session the save was sent
    // in has ended (sessionScope), as the global toast would not.
    ...errorsHandledLocally,
  });
}

export function useNodeCertificates(clusterId: string, node: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", node, "certificates"],
    queryFn: () =>
      apiClient.list<NodeCertificate>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${node}/certificates`,
      ),
    enabled: clusterId.length > 0 && node.length > 0,
  });
}

export function useOrderNodeCertificate(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ node, force }: { node: string; force?: boolean }) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${node}/certificates/order`,
        { force },
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId] });
    },
  });
}

export function useRenewNodeCertificate(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ node, force }: { node: string; force?: boolean }) =>
      apiClient.put<{ upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${node}/certificates/renew`,
        { force },
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId] });
    },
  });
}

/** What an upload or a delete of a node's custom certificate answers. */
export interface CustomCertificateAnswer {
  certificate?: NodeCertificate;
  /** "yes": the node api_url names; "no": another member's direct address; "may": cannot be told. */
  affects_pin: "yes" | "may" | "no" | "ca";
  /** Failover trusts the node's new fingerprint as the collector reads it. */
  affects_failover: boolean;
  restarted: boolean;
}

/**
 * Installs a custom certificate. The mutation carries the private key, so it is
 * dropped the moment it settles (gcTime 0) and the dialog reads the outcome from
 * the promise instead of the toast.
 */
export function useUploadNodeCertificate(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    gcTime: 0,
    mutationFn: ({
      node,
      ...body
    }: {
      node: string;
      certificates: string;
      key?: string;
      force?: boolean;
      restart?: boolean;
    }) =>
      apiClient.post<CustomCertificateAnswer>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${node}/certificates/custom`,
        body,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId] });
    },
  });
}

export function useDeleteNodeCertificate(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ node, restart }: { node: string; restart?: boolean }) =>
      apiClient.delete<CustomCertificateAnswer>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${node}/certificates/custom?${queryParams({ restart: restart === true ? "true" : undefined })}`,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId] });
    },
  });
}
