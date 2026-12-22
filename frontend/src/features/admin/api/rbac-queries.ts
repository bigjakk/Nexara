import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { apiClient } from "@/lib/api-client";
import i18n from "@/lib/i18n";
import { apiPath, queryParams } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type {
  RBACRole,
  RBACPermission,
  RBACUserRole,
  UserListItem,
  MyPermissionsResponse,
} from "@/types/api";

// -- Roles --

export function useRoles() {
  return useQuery({
    queryKey: ["rbac", "roles"],
    queryFn: () => apiClient.list<RBACRole>(apiPath`/api/v1/rbac/roles`),
  });
}

export function useRole(id: string) {
  return useQuery({
    queryKey: ["rbac", "roles", id],
    queryFn: () => apiClient.get<RBACRole>(apiPath`/api/v1/rbac/roles/${id}`),
    enabled: !!id,
  });
}

export function useCreateRole() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: {
      name: string;
      description: string;
      permission_ids: string[];
    }) => apiClient.post<RBACRole>(apiPath`/api/v1/rbac/roles`, data),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["rbac", "roles"] });
    },
  });
}

export function useUpdateRole() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      id,
      ...data
    }: {
      id: string;
      name?: string;
      description?: string;
      permission_ids?: string[];
    }) => apiClient.put<RBACRole>(apiPath`/api/v1/rbac/roles/${id}`, data),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["rbac", "roles"] });
    },
  });
}

export function useDeleteRole() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      apiClient.delete(apiPath`/api/v1/rbac/roles/${id}`),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["rbac", "roles"] });
    },
  });
}

// -- Permissions --

export function usePermissionCatalog() {
  return useQuery({
    queryKey: ["rbac", "permissions"],
    queryFn: () =>
      apiClient.list<RBACPermission>(apiPath`/api/v1/rbac/permissions`),
  });
}

// -- User Roles --

export function useUserRoles(userId: string) {
  return useQuery({
    queryKey: ["rbac", "user-roles", userId],
    queryFn: () =>
      apiClient.list<RBACUserRole>(apiPath`/api/v1/rbac/users/${userId}/roles`),
    enabled: !!userId,
  });
}

/**
 * Its failures are not toasted: RoleAssignDialog shows them, and answers the
 * portal-account confirmation with a prompt.
 */
export function useAssignRole() {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      userId,
      ...data
    }: {
      userId: string;
      role_id: string;
      scope_type: string;
      scope_id?: string;
      /** Confirms giving a role to an account that uses the portal. */
      acknowledge_portal_account?: boolean;
    }) => apiClient.post(apiPath`/api/v1/rbac/users/${userId}/roles`, data),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({
        queryKey: ["rbac", "user-roles", vars.userId],
      });
      void qc.invalidateQueries({ queryKey: ["admin", "users"] });
    },
  });
}

export function useRevokeRole() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      userId,
      assignmentId,
    }: {
      userId: string;
      assignmentId: string;
    }) =>
      apiClient.delete(
        apiPath`/api/v1/rbac/users/${userId}/roles/${assignmentId}`,
      ),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({
        queryKey: ["rbac", "user-roles", vars.userId],
      });
      void qc.invalidateQueries({ queryKey: ["admin", "users"] });
    },
  });
}

// -- My Permissions --

export function useMyPermissions() {
  return useQuery({
    queryKey: ["rbac", "me", "permissions"],
    queryFn: () =>
      apiClient.get<MyPermissionsResponse>(
        apiPath`/api/v1/rbac/me/permissions`,
      ),
  });
}

// -- Users --

export function useCreateUser() {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (data: {
      email: string;
      password: string;
      display_name?: string;
      rbac_role?: "viewer" | "none";
    }) => apiClient.post(apiPath`/api/v1/auth/register`, data),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["admin", "users"] });
    },
  });
}

export function useUsers() {
  return useQuery({
    queryKey: ["admin", "users"],
    queryFn: () => apiClient.list<UserListItem>(apiPath`/api/v1/users`),
  });
}

export function useUpdateUser() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      id,
      ...data
    }: {
      id: string;
      display_name?: string;
      is_active?: boolean;
      role?: string;
    }) => apiClient.put<UserListItem>(apiPath`/api/v1/users/${id}`, data),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["admin", "users"] });
    },
  });
}

/**
 * Changes a local account's sign-in address. The server ends its sessions and
 * spends its password links. The dialog shows a failure on the field.
 */
export function useChangeUserEmail() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, email }: { id: string; email: string }) =>
      apiClient.put<UserListItem>(apiPath`/api/v1/users/${id}`, { email }),
    // Read again whatever the answer: a lost one may follow a change that was made.
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ["admin", "users"] });
      // The portal's staff lists show the address too.
      void qc.invalidateQueries({ queryKey: ["portal-admin", "machines"] });
      void qc.invalidateQueries({ queryKey: ["guest-portal"] });
    },
    ...errorsHandledLocally,
  });
}

/**
 * Clears an SSO account's link to its provider identity and ends its sessions;
 * its next sign-in links again by address. A failure is the global toast's.
 */
export function useResetSSOLink() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      apiClient.delete(apiPath`/api/v1/users/${id}/sso-link`),
    onSuccess: () => {
      toast.success(i18n.t("admin:usersPage.ssoLinkReset"));
      void qc.invalidateQueries({ queryKey: ["admin", "users"] });
    },
  });
}

/**
 * Clears a directory account's link to its directory entry and ends its
 * sessions; its next sign-in or sync binds it again by address. A failure is
 * the global toast's.
 */
export function useResetDirectoryLink() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      apiClient.delete(apiPath`/api/v1/users/${id}/directory-link`),
    onSuccess: () => {
      toast.success(i18n.t("admin:usersPage.directoryLinkReset"));
      void qc.invalidateQueries({ queryKey: ["admin", "users"] });
    },
  });
}

/**
 * Deletes an account. `detachMachines` is the owns_machines refusal's confirm
 * value: the delete then detaches the portal machines that refusal listed.
 */
export function useDeleteUser() {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ id, detachMachines }: DeleteUserRequest) =>
      apiClient.delete(
        apiPath`/api/v1/users/${id}?${queryParams({ detach_machines: detachMachines })}`,
      ),
    // Read again whatever the answer: a 404 means someone else deleted it.
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ["admin", "users"] });
    },
    onSuccess: (_data, { detachMachines }) => {
      if (detachMachines !== undefined) {
        // The portal's staff lists (features/portal-admin/api/portal-admin-queries.ts).
        void qc.invalidateQueries({ queryKey: ["portal-admin", "machines"] });
        void qc.invalidateQueries({ queryKey: ["guest-portal"] });
      }
    },
  });
}

export interface DeleteUserRequest {
  id: string;
  detachMachines?: string | undefined;
}
