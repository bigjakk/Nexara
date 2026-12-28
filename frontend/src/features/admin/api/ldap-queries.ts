import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type {
  LDAPConfig,
  LDAPConfigRequest,
  LDAPTestResponse,
  LDAPSyncResponse,
} from "@/types/api";

export function useLDAPConfigs() {
  return useQuery({
    queryKey: ["ldap", "configs"],
    queryFn: () => apiClient.list<LDAPConfig>(apiPath`/api/v1/ldap/configs`),
  });
}

export function useLDAPConfig(id: string) {
  return useQuery({
    queryKey: ["ldap", "configs", id],
    queryFn: () =>
      apiClient.get<LDAPConfig>(apiPath`/api/v1/ldap/configs/${id}`),
    enabled: !!id,
  });
}

/**
 * Opts a mutation out of the global error toast in lib/query-client.ts.
 *
 * That toast is a safety net for mutations with no error handling of their own.
 * It checks `mutation.options.onError`, which only sees callbacks given to
 * useMutation — not the per-call ones passed to mutate(). So a mutation whose
 * component already renders the failure gets it reported twice without this,
 * and a confirm-required 422 reads as a hard red failure next to the amber
 * prompt offering to proceed.
 *
 * What the component does with the failure cannot be left to the callbacks it
 * gives mutate(), though: those are dropped once it unmounts — a dialog
 * dismissed while the request is out, a page left, a session ended — and then
 * neither they nor the net would report the failure. So a caller settles the
 * save through `mutateAsync` and useSaveOutcome (hooks/useSaveOutcome.ts), which
 * hands the outcome to the dialog while it is there and toasts a failure,
 * naming the object, once it is not. A hook opted out and settled any other way
 * loses its failures.
 *
 * Apply it ONLY where the component surfaces the error somewhere the operator
 * is looking at the moment it happens — an open dialog, or a banner in the
 * section body. Applying it to a mutation that relies on the toast makes the
 * failure silent, which is strictly worse than reporting it twice.
 */
const errorsHandledLocally = { onError: () => undefined };

export function useCreateLDAPConfig() {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (data: LDAPConfigRequest) =>
      apiClient.post<LDAPConfig>(apiPath`/api/v1/ldap/configs`, data),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["ldap", "configs"] });
    },
  });
}

export function useUpdateLDAPConfig() {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ id, ...data }: LDAPConfigRequest & { id: string }) =>
      apiClient.put<LDAPConfig>(apiPath`/api/v1/ldap/configs/${id}`, data),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["ldap", "configs"] });
    },
  });
}

export function useDeleteLDAPConfig() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      apiClient.delete(apiPath`/api/v1/ldap/configs/${id}`),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["ldap", "configs"] });
    },
  });
}

/** A test of the settings in the form, saved or not. */
export interface LDAPProbeRequest extends LDAPConfigRequest {
  /** The configuration being edited: its stored bind password is used when none is typed. */
  config_id?: string;
  test_username?: string;
}

export function useTestLDAPConnection() {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (body: LDAPProbeRequest) =>
      apiClient.post<LDAPTestResponse>(
        apiPath`/api/v1/ldap/configs/probe`,
        body,
      ),
  });
}

/**
 * Sync Now. acknowledge_missing repeats a sync the mass-miss rule stopped,
 * with the count of missing accounts the operator confirmed.
 */
export function useSyncLDAP() {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      id,
      acknowledge_missing,
    }: {
      id: string;
      acknowledge_missing?: number | undefined;
    }) =>
      apiClient.post<LDAPSyncResponse>(
        apiPath`/api/v1/ldap/configs/${id}/sync`,
        acknowledge_missing != null ? { acknowledge_missing } : undefined,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["ldap", "configs"] });
      void qc.invalidateQueries({ queryKey: ["admin", "users"] });
    },
  });
}
