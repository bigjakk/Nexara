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
  /** A CA Nexara trusts vouches for it. */
  ca_verified: boolean;
}

/** GET /pbs-servers/:id/pinned-certificate. */
export interface PBSPinnedCertificate {
  pinned: boolean;
  pinned_fingerprint: string;
  live: PBSLiveCertificate;
  /** Pinned, and the live certificate is the pin. */
  matches_pin: boolean;
  /** Trusting the live certificate needs the API token secret again. */
  secret_needed: boolean;
  /**
   * What a Proxmox storage of this server needs: the pin, the live fingerprint
   * when only an imported CA vouches for it, or "" when a public one does.
   */
  storage_fingerprint: string;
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
    mutationFn: (body: {
      fingerprint: string;
      pinned_fingerprint: string;
      token_secret?: string;
    }) =>
      apiClient.put<{ fingerprint: string; updated: boolean }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/pinned-certificate`,
        body,
      ),
    // It carries the token secret: drop it once settled.
    gcTime: 0,
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: pbsHostKey(pbsId) });
      void qc.invalidateQueries({ queryKey: ["pbs-servers"] });
    },
    // A refusal may mean the attestation lapsed: read whether a secret is needed again.
    onError: () => {
      void qc.invalidateQueries({ queryKey: pinnedKey(pbsId) });
    },
  });
}

/** A certificate PBS serves, as GET …/node/certificates answers (PBS's CertificateInfo). */
export interface PBSCertificate {
  filename: string;
  fingerprint?: string;
  subject: string;
  issuer: string;
  /** Unix seconds. */
  notbefore?: number;
  notafter?: number;
  san: string[];
  "public-key-type": string;
  "public-key-bits"?: number;
  /** The public certificate chain, PEM. Never a key. */
  pem?: string;
}

/** What an upload sends. The key is write-only: it is never read back or kept. */
export interface PBSCertificateUpload {
  certificates: string;
  key?: string;
  force?: boolean;
  confirm_key_mismatch?: boolean;
}

export interface PBSCertificateUploadResult {
  /** The fingerprint PBS named for the certificate it serves now. */
  attested_fingerprint: string;
  certificates: PBSCertificate[];
}

const certificatesKey = (pbsId: string) =>
  [...pbsHostKey(pbsId), "certificates"] as const;

/** The certificate PBS serves. PBS asks Sys.Modify on /system/certificates even to read it. */
export function usePBSCertificates(pbsId: string) {
  return useQuery({
    queryKey: certificatesKey(pbsId),
    queryFn: () =>
      apiClient.list<PBSCertificate>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/certificates`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
  });
}

function useCertificateChange<T, V>(
  pbsId: string,
  mutationFn: (vars: V) => Promise<T>,
  handledLocally: boolean,
  secret = false,
) {
  const qc = useQueryClient();
  return useMutation({
    ...(handledLocally ? errorsHandledLocally : {}),
    // A mutation that carries a private key is not kept once it settles.
    ...(secret ? { gcTime: 0 } : {}),
    mutationFn,
    onSuccess: () => {
      // The fingerprint changed: the pin and every read Nexara holds are stale.
      void qc.invalidateQueries({ queryKey: pbsHostKey(pbsId) });
    },
  });
}

/** Replace the certificate with a custom chain; the upload dialog shows a failure itself. */
export function useUploadPBSCertificate(pbsId: string) {
  return useCertificateChange(
    pbsId,
    (body: PBSCertificateUpload) =>
      apiClient.post<PBSCertificateUploadResult>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/certificates/custom`,
        body,
      ),
    true,
    true,
  );
}

/** Delete the custom certificate: PBS makes a self-signed one. A failure is the app's toast. */
export function useDeletePBSCertificate(pbsId: string) {
  return useCertificateChange(
    pbsId,
    () =>
      apiClient.delete(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/certificates/custom`,
      ),
    false,
  );
}
