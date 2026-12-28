import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { apiClient } from "@/lib/api-client";
import i18n from "@/lib/i18n";
import { apiPath } from "@/lib/api-path";
import type {
  OIDCConfig,
  OIDCConfigRequest,
  OIDCTestResponse,
} from "@/types/api";

export function useOIDCConfigs() {
  return useQuery({
    queryKey: ["oidc", "configs"],
    queryFn: () => apiClient.list<OIDCConfig>(apiPath`/api/v1/oidc/configs`),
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

export function useCreateOIDCConfig() {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (data: OIDCConfigRequest) =>
      apiClient.post<OIDCConfig>(apiPath`/api/v1/oidc/configs`, data),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["oidc", "configs"] });
    },
  });
}

export function useUpdateOIDCConfig() {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ id, ...data }: OIDCConfigRequest & { id: string }) =>
      apiClient.put<OIDCConfig>(apiPath`/api/v1/oidc/configs/${id}`, data),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["oidc", "configs"] });
    },
  });
}

export function useDeleteOIDCConfig() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      apiClient.delete(apiPath`/api/v1/oidc/configs/${id}`),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["oidc", "configs"] });
    },
  });
}

/**
 * Clears the provider link of every SSO account and ends their sessions, for
 * after an issuer change. A failure is the global toast's.
 */
export function useResetAllSSOLinks() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiClient.delete<{ reset: number }>(apiPath`/api/v1/oidc/links`),
    onSuccess: (result) => {
      toast.success(
        i18n.t("admin:oidcPage.linksReset", { count: result.reset }),
      );
      void qc.invalidateQueries({ queryKey: ["oidc", "configs"] });
      void qc.invalidateQueries({ queryKey: ["admin", "users"] });
    },
  });
}

/** A test of the issuer in the form, saved or not. */
export function useTestOIDCConnection() {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (body: {
      issuer_url: string;
      /** The configuration being edited: it may have confirmed a private address. */
      config_id?: string;
      allow_private_address?: boolean;
    }) =>
      apiClient.post<OIDCTestResponse>(
        apiPath`/api/v1/oidc/configs/probe`,
        body,
      ),
  });
}
