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
