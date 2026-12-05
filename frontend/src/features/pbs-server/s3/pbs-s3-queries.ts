import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/** The query key prefix of a server's S3 reads. */
export function pbsS3Key(pbsId: string) {
  return [...pbsHostKey(pbsId), "s3"] as const;
}

/**
 * An S3 endpoint of the server's s3.cfg, PBS's own names. The keys are never
 * read: the two booleans say whether one is set.
 */
export interface PBSS3Endpoint {
  id: string;
  endpoint: string;
  port?: number;
  region?: string;
  fingerprint?: string;
  "path-style"?: boolean;
  "provider-quirks"?: string[];
  "rate-in"?: string;
  "burst-in"?: string;
  "rate-out"?: string;
  "burst-out"?: string;
  "limit-active-requests"?: number;
  "limit-passive-requests"?: number;
  "use-node-proxy"?: boolean;
  "access-key-set": boolean;
  "secret-key-set": boolean;
  /** Sent back with a change, so an s3.cfg that changed since is refused. */
  save_token: string;
}

export function usePBSS3Endpoints(pbsId: string) {
  return useQuery({
    queryKey: [...pbsS3Key(pbsId), "endpoints"],
    queryFn: () =>
      apiClient.list<PBSS3Endpoint>(
        apiPath`/api/v1/pbs-servers/${pbsId}/s3-endpoints`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
  });
}

export interface PBSS3Bucket {
  name: string;
}

/** The buckets an endpoint's credentials reach; PBS asks the object store. */
export function usePBSS3Buckets(pbsId: string, endpointId: string) {
  return useQuery({
    queryKey: [...pbsS3Key(pbsId), "buckets", endpointId],
    queryFn: () =>
      apiClient.list<PBSS3Bucket>(
        apiPath`/api/v1/pbs-servers/${pbsId}/s3-endpoints/${endpointId}/buckets`,
      ),
    enabled: pbsId.length > 0 && endpointId.length > 0,
    retry: false,
    staleTime: 30_000,
  });
}

/** What a create or a change sends; keys are PBS's names. */
export interface PBSS3Save {
  endpoint_id: string;
  endpoint?: string;
  port?: number;
  region?: string;
  fingerprint?: string;
  "access-key"?: string;
  "secret-key"?: string;
  "path-style"?: boolean;
  "provider-quirks"?: string[];
  "rate-in"?: string;
  "burst-in"?: string;
  "rate-out"?: string;
  "burst-out"?: string;
  "limit-active-requests"?: number;
  "limit-passive-requests"?: number;
  "use-node-proxy"?: boolean;
  delete?: string[];
  save_token?: string;
}

/**
 * Create (POST) or change (PUT) an endpoint. The dialog shows a failure, and the
 * keys it carried are not kept once it settles.
 */
export function useSavePBSS3Endpoint(pbsId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    gcTime: 0,
    mutationFn: ({ create, ...body }: PBSS3Save & { create: boolean }) => {
      if (create) {
        return apiClient.post(
          apiPath`/api/v1/pbs-servers/${pbsId}/s3-endpoints`,
          body,
        );
      }
      // A change names the endpoint in its path, and the registry refuses it in
      // the body as well.
      const { endpoint_id: id, ...rest } = body;
      return apiClient.put(
        apiPath`/api/v1/pbs-servers/${pbsId}/s3-endpoints/${id}`,
        rest,
      );
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: pbsS3Key(pbsId) });
    },
  });
}

/** Remove an endpoint; PBS refuses one a datastore uses, and the toast says so. */
export function useDeletePBSS3Endpoint(pbsId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (endpoint: PBSS3Endpoint) =>
      apiClient.delete(
        apiPath`/api/v1/pbs-servers/${pbsId}/s3-endpoints/${endpoint.id}?save_token=${endpoint.save_token}`,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: pbsS3Key(pbsId) });
    },
  });
}
