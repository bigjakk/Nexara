import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import i18n from "@/lib/i18n";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type { PortalMember, PortalPeople } from "@/types/api";
import { refusalKey } from "../lib/refusal";
import { portalKeys } from "./portal-queries";

export const peopleKeys = {
  list: (id: string) => ["portal", "people", id] as const,
};

export const PEOPLE_ERRORS = [
  "invalid_permissions",
  "invalid_email",
  "not_grantable",
  "not_allowed",
  "too_many_people",
  "too_many_invites",
  "already_member",
  "invites_not_ready",
  "not_invited",
  "is_owner",
  "person_not_found",
  "machine_suspended",
  "machine_unavailable",
  "forbidden",
] as const;

export function usePortalPeople(id: string) {
  return useQuery({
    queryKey: peopleKeys.list(id),
    queryFn: () =>
      apiClient.get<PortalPeople>(apiPath`/api/v1/portal/machines/${id}/users`),
    staleTime: 0,
  });
}

function reportFailure(err: unknown) {
  toast.error(i18n.t(`portal:people.errors.${refusalKey(err, PEOPLE_ERRORS)}`));
}

export type MailOutcome = "sent" | "failed";

/** Invite (no `userId`) or edit permissions (with one). */
export function usePortalPersonSave(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: {
      userId: string | null;
      email: string;
      permissions: string[];
    }) =>
      v.userId === null
        ? apiClient
            .post<{ person: PortalMember; mail: MailOutcome }>(
              apiPath`/api/v1/portal/machines/${id}/users`,
              { email: v.email, permissions: v.permissions },
            )
            .then((r): { mail: MailOutcome | null } => ({ mail: r.mail }))
        : apiClient
            .put<PortalMember>(
              apiPath`/api/v1/portal/machines/${id}/users/${v.userId}`,
              { permissions: v.permissions },
            )
            .then((): { mail: MailOutcome | null } => ({ mail: null })),
    onError: reportFailure,
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: peopleKeys.list(id) });
    },
  });
}

export function usePortalPersonRemove(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (userId: string) =>
      apiClient.delete(apiPath`/api/v1/portal/machines/${id}/users/${userId}`),
    onError: reportFailure,
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: peopleKeys.list(id) });
    },
  });
}

export function usePortalInviteResend(id: string) {
  return useMutation({
    mutationFn: (userId: string) =>
      apiClient.post<{ mail: MailOutcome }>(
        apiPath`/api/v1/portal/machines/${id}/users/${userId}/resend`,
      ),
    onSuccess: (r) => {
      if (r.mail === "sent") toast.success(i18n.t("portal:people.resent"));
      else toast.error(i18n.t("portal:people.mailFailed"));
    },
    onError: reportFailure,
  });
}

/** A member leaves; the owner is refused (is_owner). */
export function usePortalLeave(id: string, onLeft: () => void) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiClient.delete(apiPath`/api/v1/portal/machines/${id}/membership`),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: portalKeys.machines });
      onLeft();
    },
    onError: reportFailure,
  });
}
