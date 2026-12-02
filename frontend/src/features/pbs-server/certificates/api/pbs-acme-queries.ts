import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type {
  ACMEChallengeSchema,
  ACMEDirectory,
} from "@/features/acme/api/acme-queries";

const acmeKey = (pbsId: string) => [...pbsHostKey(pbsId), "acme"] as const;

export interface PBSACMEAccount {
  name: string;
}

/** An account as its ACME directory reports it. */
export interface PBSACMEAccountInfo {
  account: Record<string, unknown>;
  directory: string;
  location: string;
  tos?: string;
}

/** A challenge plugin: its credentials are never read, only the names of its keys. */
export interface PBSACMEPlugin {
  plugin: string;
  type: string;
  api?: string;
  disable?: boolean;
  "validation-delay"?: number;
  data_keys: string[];
  /** Sent back with a change, so a plugin file that changed since is refused. */
  save_token: string;
  [key: string]: unknown;
}

/** The ACME part of the node's configuration, and node.cfg's save token. */
export interface PBSNodeACMEConfig {
  acme?: string;
  acmedomain0?: string;
  acmedomain1?: string;
  acmedomain2?: string;
  acmedomain3?: string;
  acmedomain4?: string;
  save_token: string;
  [key: string]: unknown;
}

/** The slots PBS has: one fewer than Proxmox VE (pbs-api-types NodeConfig). */
export const PBS_ACME_DOMAIN_KEYS = [
  "acmedomain0",
  "acmedomain1",
  "acmedomain2",
  "acmedomain3",
  "acmedomain4",
] as const;

export function usePBSACMEAccounts(pbsId: string) {
  return useQuery({
    queryKey: [...acmeKey(pbsId), "accounts"],
    queryFn: () =>
      apiClient.list<PBSACMEAccount>(
        apiPath`/api/v1/pbs-servers/${pbsId}/acme/accounts`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
  });
}

export function usePBSACMEAccount(pbsId: string, name: string | null) {
  return useQuery({
    queryKey: [...acmeKey(pbsId), "accounts", name],
    queryFn: () =>
      apiClient.get<PBSACMEAccountInfo>(
        apiPath`/api/v1/pbs-servers/${pbsId}/acme/accounts/${name ?? ""}`,
      ),
    enabled: pbsId.length > 0 && name !== null,
    retry: false,
  });
}

export function usePBSACMEDirectories(pbsId: string) {
  return useQuery({
    queryKey: [...acmeKey(pbsId), "directories"],
    queryFn: () =>
      apiClient.list<ACMEDirectory>(
        apiPath`/api/v1/pbs-servers/${pbsId}/acme/directories`,
      ),
    enabled: pbsId.length > 0,
    staleTime: 3_600_000,
  });
}

/** The terms of service of one directory; PBS fetches it, so naming one takes manage:certificate. */
export function usePBSACMETOS(pbsId: string, directory: string) {
  return useQuery({
    queryKey: [...acmeKey(pbsId), "tos", directory],
    queryFn: () =>
      apiClient.get<{ url: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/acme/tos?directory=${directory}`,
      ),
    enabled: pbsId.length > 0 && directory.length > 0,
    staleTime: 3_600_000,
    retry: false,
  });
}

export function usePBSACMEChallengeSchema(pbsId: string) {
  return useQuery({
    queryKey: [...acmeKey(pbsId), "challenge-schema"],
    queryFn: () =>
      apiClient.list<ACMEChallengeSchema>(
        apiPath`/api/v1/pbs-servers/${pbsId}/acme/challenge-schema`,
      ),
    enabled: pbsId.length > 0,
    staleTime: 3_600_000,
  });
}

export function usePBSACMEPlugins(pbsId: string) {
  return useQuery({
    queryKey: [...acmeKey(pbsId), "plugins"],
    queryFn: () =>
      apiClient.list<PBSACMEPlugin>(
        apiPath`/api/v1/pbs-servers/${pbsId}/acme/plugins`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
  });
}

export function usePBSNodeACMEConfig(pbsId: string) {
  return useQuery({
    queryKey: [...acmeKey(pbsId), "node-config"],
    queryFn: () =>
      apiClient.get<PBSNodeACMEConfig>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/acme-config`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
  });
}

function useACMEWrite<V, T>(
  pbsId: string,
  mutationFn: (vars: V) => Promise<T>,
  handledLocally: boolean,
  secret = false,
) {
  const qc = useQueryClient();
  return useMutation({
    ...(handledLocally ? errorsHandledLocally : {}),
    // A mutation that carries credentials is not kept once it settles.
    ...(secret ? { gcTime: 0 } : {}),
    mutationFn,
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: acmeKey(pbsId) });
    },
  });
}

export interface PBSACMERegistration {
  name?: string;
  contact: string;
  directory?: string;
  tos_url?: string;
}

/** Register an account: a task, whose UPID is answered. The dialog shows a failure. */
export function useRegisterPBSACMEAccount(pbsId: string) {
  return useACMEWrite(
    pbsId,
    (body: PBSACMERegistration) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/acme/accounts`,
        body,
      ),
    true,
  );
}

/** Remove (deactivate) an account: a task. A failure is the app's toast. */
export function useRemovePBSACMEAccount(pbsId: string) {
  return useACMEWrite(
    pbsId,
    (name: string) =>
      apiClient.delete<{ upid: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/acme/accounts/${name}`,
      ),
    false,
  );
}

export interface PBSACMEPluginSave {
  /** Set on create only. */
  plugin_id: string;
  type?: string;
  api?: string;
  /** KEY=value lines; replaces all of the plugin's data. */
  data?: string;
  disable?: boolean;
  "validation-delay"?: number;
  delete?: string[];
  save_token?: string;
}

/** Create (POST) or change (PUT) a plugin; the dialog shows a failure. */
export function useSavePBSACMEPlugin(pbsId: string) {
  return useACMEWrite(
    pbsId,
    ({ create, ...body }: PBSACMEPluginSave & { create: boolean }) =>
      create
        ? apiClient.post(
            apiPath`/api/v1/pbs-servers/${pbsId}/acme/plugins`,
            body,
          )
        : apiClient.put(
            apiPath`/api/v1/pbs-servers/${pbsId}/acme/plugins/${body.plugin_id}`,
            body,
          ),
    true,
    true,
  );
}

export function useDeletePBSACMEPlugin(pbsId: string) {
  return useACMEWrite(
    pbsId,
    (id: string) =>
      apiClient.delete(
        apiPath`/api/v1/pbs-servers/${pbsId}/acme/plugins/${id}`,
      ),
    false,
  );
}

export interface PBSNodeACMESave {
  acme?: string;
  acmedomain0?: string;
  acmedomain1?: string;
  acmedomain2?: string;
  acmedomain3?: string;
  acmedomain4?: string;
  delete?: string[];
  save_token?: string;
}

/** Set the account and domains; the dialogs show a failure. */
export function useSavePBSNodeACMEConfig(pbsId: string) {
  return useACMEWrite(
    pbsId,
    (body: PBSNodeACMESave) =>
      apiClient.put(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/acme-config`,
        body,
      ),
    true,
  );
}

/** Order a certificate: a task that replaces it. A failure is the app's toast. */
export function useOrderPBSCertificate(pbsId: string) {
  return useACMEWrite(
    pbsId,
    (force: boolean) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/certificates/acme`,
        force ? { force: true } : {},
      ),
    false,
  );
}
