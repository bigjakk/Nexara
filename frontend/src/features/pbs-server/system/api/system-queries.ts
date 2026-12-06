import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/** node.cfg as GET .../node/options answers it: PBS's own names, notes and ACME keys left out. */
export interface PBSNodeConfig {
  "email-from"?: string;
  "http-proxy"?: string;
  "default-lang"?: string;
  "consent-text"?: string;
  location?: string;
  "ciphers-tls-1.2"?: string;
  "ciphers-tls-1.3"?: string;
  "task-log-max-days"?: number;
}

export interface PBSNodeOptions {
  config: PBSNodeConfig;
  /** Sent back with a change: node.cfg may hold credentials, so it is no digest. */
  save_token: string;
}

/** PBS's WebAuthn relying party; {} when none is configured. */
export interface PBSWebAuthnConfig {
  rp?: string;
  origin?: string;
  id?: string;
  "allow-subdomains"?: boolean;
}

export interface PBSNodeNotes {
  description: string;
  save_token: string;
}

/** What a change may carry: a key left out is untouched, "" or `delete` clears it. */
export type PBSNodeOptionsUpdate = Partial<
  Record<
    | "email-from"
    | "http-proxy"
    | "default-lang"
    | "consent-text"
    | "location"
    | "ciphers-tls-1.2"
    | "ciphers-tls-1.3"
    | "description",
    string
  >
> & {
  "task-log-max-days"?: number;
  delete?: string[];
  save_token?: string;
};

const optionsKey = (pbsId: string) =>
  [...pbsHostKey(pbsId), "node-options"] as const;
const notesKey = (pbsId: string) =>
  [...pbsHostKey(pbsId), "node-notes"] as const;

/** The server's node options (Sys.Audit on /system). */
export function usePBSNodeOptions(pbsId: string) {
  return useQuery({
    queryKey: optionsKey(pbsId),
    queryFn: () =>
      apiClient.get<PBSNodeOptions>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/options`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
  });
}

/** The server's WebAuthn settings (PBS answers any token; view:pbs here). */
export function usePBSWebAuthn(pbsId: string) {
  return useQuery({
    queryKey: [...pbsHostKey(pbsId), "webauthn"] as const,
    queryFn: () =>
      apiClient.get<PBSWebAuthnConfig>(
        apiPath`/api/v1/pbs-servers/${pbsId}/webauthn`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
  });
}

/** The server's notes; they take manage:pbs to read, so the tab is hidden without it. */
export function usePBSNodeNotes(pbsId: string) {
  return useQuery({
    queryKey: notesKey(pbsId),
    queryFn: () =>
      apiClient.get<PBSNodeNotes>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/notes`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
  });
}

/** Changes node.cfg. The callers show a failure themselves (useSaveOutcome). */
export function useUpdatePBSNodeOptions(pbsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (body: PBSNodeOptionsUpdate) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/options`,
        body,
      ),
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: optionsKey(pbsId) }),
        queryClient.invalidateQueries({ queryKey: notesKey(pbsId) }),
      ]),
  });
}

export interface PBSDNSRead {
  config: { search?: string; dns1?: string; dns2?: string; dns3?: string };
  /** /etc/resolv.conf holds no secret, so its digest itself is sent back. */
  digest: string;
}

export interface PBSTime {
  timezone: string;
  time: number;
  localtime: number;
}

const dnsKey = (pbsId: string) => [...pbsHostKey(pbsId), "node-dns"] as const;
const timeKey = (pbsId: string) => [...pbsHostKey(pbsId), "node-time"] as const;

/** The server's DNS settings (Sys.Audit on /system/network/dns). */
export function usePBSDNS(pbsId: string) {
  return useQuery({
    queryKey: dnsKey(pbsId),
    queryFn: () =>
      apiClient.get<PBSDNSRead>(apiPath`/api/v1/pbs-servers/${pbsId}/node/dns`),
    enabled: pbsId.length > 0,
    retry: false,
  });
}

/** The server's clock and time zone; PBS answers it to anybody. */
export function usePBSTime(pbsId: string) {
  return useQuery({
    queryKey: timeKey(pbsId),
    queryFn: () =>
      apiClient.get<PBSTime>(apiPath`/api/v1/pbs-servers/${pbsId}/node/time`),
    enabled: pbsId.length > 0,
    retry: false,
  });
}

/** Changes the DNS settings: only the keys named, `delete` clearing a resolver. */
export function useUpdatePBSDNS(pbsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: {
      search?: string;
      dns1?: string;
      dns2?: string;
      dns3?: string;
      delete?: string[];
      digest?: string;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/dns`,
        body,
      ),
    onSettled: () => queryClient.invalidateQueries({ queryKey: dnsKey(pbsId) }),
  });
}

export function useSetPBSTimezone(pbsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: { timezone: string }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/time`,
        body,
      ),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: timeKey(pbsId) }),
  });
}

/** One interface as PBS answers it, under PBS's own names. */
export interface PBSInterface {
  name: string;
  type: string;
  method?: string;
  method6?: string;
  cidr?: string;
  cidr6?: string;
  gateway?: string;
  gateway6?: string;
  mtu?: number;
  autostart: boolean;
  active: boolean;
  bridge_ports?: string[];
  bridge_vlan_aware?: boolean;
  slaves?: string[];
  bond_mode?: string;
  "bond-primary"?: string;
  bond_xmit_hash_policy?: string;
  "vlan-id"?: number;
  "vlan-raw-device"?: string;
  comments?: string;
  comments6?: string;
}

export interface PBSInterfaces {
  interfaces: PBSInterface[];
  /** The diff of what is staged against what runs; empty when nothing is. */
  changes: string;
  digest: string;
}

const networkKey = (pbsId: string) =>
  [...pbsHostKey(pbsId), "node-network"] as const;

/** The server's interfaces as staged, with the pending diff (Sys.Audit on /system/network/interfaces). */
export function usePBSInterfaces(pbsId: string) {
  return useQuery({
    queryKey: networkKey(pbsId),
    queryFn: () =>
      apiClient.get<PBSInterfaces>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/network`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
  });
}

/**
 * Applies the staged configuration and answers the task that does it. The
 * server may stop answering while it runs, so the read is not asked again
 * on failure: the task dialog is where the outcome shows.
 */
export function useApplyPBSNetwork(pbsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiClient.put<{ status: string; upid: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/network`,
      ),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: networkKey(pbsId) }),
  });
}

export function useRevertPBSNetwork(pbsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/network`,
      ),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: networkKey(pbsId) }),
  });
}

export function useDeletePBSInterface(pbsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ name, digest }: { name: string; digest: string }) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/network/${name}?digest=${digest}`,
      ),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: networkKey(pbsId) }),
  });
}

/** What a create or a change may carry, under PBS's own names; lists are arrays. */
export interface PBSInterfaceBody {
  iface?: string;
  type?: string;
  method?: string;
  method6?: string;
  cidr?: string;
  cidr6?: string;
  gateway?: string;
  gateway6?: string;
  mtu?: number;
  autostart?: boolean;
  bridge_ports?: string[];
  bridge_vlan_aware?: boolean;
  slaves?: string[];
  bond_mode?: string;
  "bond-primary"?: string;
  bond_xmit_hash_policy?: string;
  "vlan-id"?: number;
  "vlan-raw-device"?: string;
  comments?: string;
  delete?: string[];
  digest?: string;
}

/** Stages a new interface (no `name`) or a change to one (with it). */
export function useSavePBSInterface(pbsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ name, body }: { name?: string; body: PBSInterfaceBody }) =>
      name === undefined
        ? apiClient.post<{ status: string }>(
            apiPath`/api/v1/pbs-servers/${pbsId}/node/network`,
            body,
          )
        : apiClient.put<{ status: string }>(
            apiPath`/api/v1/pbs-servers/${pbsId}/node/network/${name}`,
            body,
          ),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: networkKey(pbsId) }),
  });
}
