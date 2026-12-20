import { useMutation, useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { useRefreshInterval } from "@/lib/refresh-interval";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/** One privilege Nexara's token needs, and whether PBS says it holds it. */
export interface PBSTokenNeed {
  id: string;
  path: string;
  privilege: string;
  for: string;
  /** null: PBS could not be asked, which is neither held nor missing. */
  held: boolean | null;
}

/** GET /pbs-servers/:id/permissions: what Nexara can tell about the server with its token. */
export interface PBSProbe {
  reachable: boolean;
  authenticated: boolean;
  version: string;
  message: string;
  /** Names message, for the dialog to say in its own words (secret_missing, token_refused, …). */
  code?: string;
  needs: PBSTokenNeed[];
  /** The name of a registered server that is the same PBS (the registration check, 4.1.10 and later). */
  same_as?: string;
}

/**
 * The server's state and the privileges its token holds. Fresh for a minute and
 * read again on focus, so a privilege granted in PBS shows without a reload. A
 * role that may not read the server's host (view:pbs) gets a 403 here, and the
 * page falls back to what it can read.
 */
export function usePBSProbe(pbsId: string, allowed = true) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: [...pbsHostKey(pbsId), "probe"],
    queryFn: () =>
      apiClient.get<PBSProbe>(
        apiPath`/api/v1/pbs-servers/${pbsId}/permissions`,
      ),
    enabled: pbsId.length > 0 && allowed,
    staleTime: 60_000,
    refetchOnWindowFocus: true,
    refetchInterval,
    retry: false,
  });
}

/** The needs the probe says PBS does not grant: held is false, not unknown. */
export function missingNeeds(probe: PBSProbe | undefined): PBSTokenNeed[] {
  return (probe?.needs ?? []).filter((need) => need.held === false);
}

/** The body of POST /pbs-servers/check: Create's, or an edit's with the server named. */
export interface PBSCheckRequest {
  pbs_server_id?: string;
  api_url: string;
  token_id: string;
  token_secret?: string;
  tls_fingerprint: string;
  cluster_id?: string;
  allow_private_address?: boolean;
}

/**
 * Check a server before it is saved. The answer is the probe's. The dialogs
 * word a failure themselves, so the app's toast stays out of it.
 */
export function useCheckPBSServer() {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (body: PBSCheckRequest) =>
      apiClient.post<PBSProbe>(apiPath`/api/v1/pbs-servers/check`, body),
  });
}
