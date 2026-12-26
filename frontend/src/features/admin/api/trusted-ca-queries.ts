import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";

export interface TrustedCA {
  id: string;
  name: string;
  subject: string;
  issuer: string;
  fingerprint: string;
  not_before: string;
  not_after: string;
  /** False for a server's self-signed certificate, which vouches for it alone. */
  is_ca: boolean;
  created_at: string;
}

export interface TrustedCAImport {
  items: TrustedCA[];
  already_trusted: number;
}

const KEY = ["admin", "trusted-cas"];

/** The list, and what was judged by it: which servers' certificates are trusted. */
function useTrustChanged() {
  const qc = useQueryClient();
  return () => {
    void qc.invalidateQueries({ queryKey: KEY });
    void qc.invalidateQueries({
      predicate: ({ queryKey }) => queryKey.includes("pinned-certificate"),
    });
  };
}

export function useTrustedCAs() {
  return useQuery({
    queryKey: KEY,
    queryFn: () => apiClient.list<TrustedCA>(apiPath`/api/v1/trusted-cas`),
  });
}

/** Its failures are not toasted: ImportCADialog shows them. */
export function useImportCAs() {
  const changed = useTrustChanged();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (certificates: string) =>
      apiClient.post<TrustedCAImport>(apiPath`/api/v1/trusted-cas`, {
        certificates,
      }),
    onSuccess: changed,
  });
}

export function useRemoveCA() {
  const changed = useTrustChanged();
  return useMutation({
    mutationFn: (id: string) =>
      apiClient.delete(apiPath`/api/v1/trusted-cas/${id}`),
    onSettled: changed,
  });
}
