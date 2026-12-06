import { useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/**
 * A realm's create, change and removal (POST, PUT, DELETE .../access/domains).
 * The body of a create or change can hold a bind password, an OpenID client key
 * or a Yubico API key: nothing of it is kept once the request settles (gcTime 0).
 */

export type RealmBody = Record<
  string,
  string | number | boolean | string[] | undefined
>;

function useInvalidateAccess(clusterId: string) {
  const qc = useQueryClient();
  return () =>
    qc.invalidateQueries({ queryKey: ["clusters", clusterId, "access"] });
}

export function useCreateAccessRealm(clusterId: string) {
  const invalidate = useInvalidateAccess(clusterId);
  return useMutation({
    mutationFn: (body: RealmBody) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/access/domains`,
        body,
      ),
    gcTime: 0,
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

export function useUpdateAccessRealm(clusterId: string, realm: string) {
  const invalidate = useInvalidateAccess(clusterId);
  return useMutation({
    mutationFn: (body: RealmBody) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/access/domains/${realm}`,
        body,
      ),
    gcTime: 0,
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

export function useDeleteAccessRealm(clusterId: string) {
  const invalidate = useInvalidateAccess(clusterId);
  return useMutation({
    mutationFn: ({ realm, force }: { realm: string; force?: boolean }) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/access/domains/${realm}?${queryParams({ force: force ? "true" : undefined })}`,
      ),
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}
