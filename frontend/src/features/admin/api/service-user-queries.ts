import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type {
  APIKeyResponse,
  CreateAPIKeyRequest,
  CreateAPIKeyResponse,
  UserListItem,
} from "@/types/api";

/** Its failures are not toasted: CreateServiceUserDialog shows them. */
export function useCreateServiceUser() {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (data: {
      name: string;
      display_name?: string;
      rbac_role: "viewer" | "none";
    }) => apiClient.post<UserListItem>(apiPath`/api/v1/service-users`, data),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["admin", "users"] });
    },
  });
}

const keysOf = (userId: string) => ["admin", "service-user-keys", userId];

export function useServiceUserKeys(userId: string) {
  return useQuery({
    queryKey: keysOf(userId),
    queryFn: () =>
      apiClient.list<APIKeyResponse>(
        apiPath`/api/v1/service-users/${userId}/api-keys`,
      ),
  });
}

/** Its failures are not toasted: CreateAPIKeyDialog shows them. */
export function useCreateServiceUserKey(userId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (data: CreateAPIKeyRequest) =>
      apiClient.post<CreateAPIKeyResponse>(
        apiPath`/api/v1/service-users/${userId}/api-keys`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: keysOf(userId) });
      // The list counts each service user's keys.
      void qc.invalidateQueries({ queryKey: ["admin", "users"] });
    },
  });
}

export function useRevokeServiceUserKey(userId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (keyId: string) =>
      apiClient.delete(apiPath`/api/v1/admin/api-keys/${keyId}`),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: keysOf(userId) });
      void qc.invalidateQueries({ queryKey: ["admin", "users"] });
    },
  });
}
