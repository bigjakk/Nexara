import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/** The certificate a PBS server's address serves right now; times in Unix seconds. */
export interface PBSLiveCertificate {
  fingerprint: string;
  not_before: number;
  not_after: number;
  subject: string;
  issuer: string;
  /** The system CAs vouch for it. */
  ca_verified: boolean;
}

/** GET /pbs-servers/:id/pinned-certificate. */
export interface PBSPinnedCertificate {
  pinned: boolean;
  pinned_fingerprint: string;
  live: PBSLiveCertificate;
  /** Pinned, and the live certificate is the pin. */
  matches_pin: boolean;
}

const pinnedKey = (pbsId: string) =>
  [...pbsHostKey(pbsId), "pinned-certificate"] as const;

/**
 * The pin against the live certificate. Read over a handshake of the server's
 * own, so it answers when Nexara's calls are refused. Fresh for an hour: a
 * certificate changes rarely, and the banner reads it again when the server's
 * status read fails.
 */
export function usePBSPinnedCertificate(pbsId: string) {
  return useQuery({
    queryKey: pinnedKey(pbsId),
    queryFn: () =>
      apiClient.get<PBSPinnedCertificate>(
        apiPath`/api/v1/pbs-servers/${pbsId}/pinned-certificate`,
      ),
    enabled: pbsId.length > 0,
    staleTime: 3_600_000,
    retry: false,
  });
}

/** Move the pin to the certificate the operator compared. */
export function useTrustPBSCertificate(pbsId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (body: { fingerprint: string; pinned_fingerprint: string }) =>
      apiClient.put<{ fingerprint: string; updated: boolean }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/pinned-certificate`,
        body,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: pbsHostKey(pbsId) });
      void qc.invalidateQueries({ queryKey: ["pbs-servers"] });
    },
  });
}
