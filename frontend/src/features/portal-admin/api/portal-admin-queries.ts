import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient, sessionScope } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { toast } from "sonner";
import i18n from "@/lib/i18n";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import { useRefreshInterval } from "@/lib/refresh-interval";
import type {
  AddStaffPortalPerson,
  PortalBackupStorage,
  PortalMachineRow,
  PortalMailOutcome,
  PortalSettings,
  ResolveStaffPortalRestore,
  StaffPortal,
  UpdatePortalSettings,
  UpdateStaffPortal,
} from "@/types/api";

const GUEST_KEY = "guest-portal";
const SETTINGS_KEY = ["portal-admin", "settings"] as const;
const MACHINES_KEY = ["portal-admin", "machines"] as const;

// -- One guest's handover (the Portal tab) --

/**
 * A guest's portal handover. `templateWatch` makes it the guest page's read of
 * a template, whose Portal tab shows only while a handover is still on it: off
 * unless true, fresh each time it switches on (a conversion just happened), and
 * polled until the collector has ended the handover.
 */
export function useGuestPortal(
  clusterId: string,
  vmid: number,
  templateWatch?: boolean,
) {
  const interval = useRefreshInterval(10_000);
  return useQuery({
    queryKey: [GUEST_KEY, clusterId, vmid],
    queryFn: () =>
      apiClient.get<StaffPortal>(
        apiPath`/api/v1/clusters/${clusterId}/guests/${vmid}/portal`,
      ),
    enabled: templateWatch ?? true,
    ...(templateWatch === undefined ? {} : { staleTime: 0 }),
    refetchInterval: (query) => {
      // An open restore ends on its own: read until it has, so Resolve comes on. A literal:
      // the rate is part of how the tab works.
      const newest = query.state.data?.restores?.[0];
      if (
        newest !== undefined &&
        newest.state !== "done" &&
        newest.state !== "failed"
      ) {
        return 10_000;
      }
      return templateWatch === true && query.state.data?.handed_over === true
        ? interval
        : false;
    },
  });
}

/**
 * Hands the guest over or changes its owner and limits. The Portal tab shows a
 * failure inline (a 409 explains what to set up), so it opts out of the toast.
 */
export function useUpdateGuestPortal(clusterId: string, vmid: number) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (body: UpdateStaffPortal) =>
      apiClient.put<StaffPortal>(
        apiPath`/api/v1/clusters/${clusterId}/guests/${vmid}/portal`,
        body,
      ),
    // Also after a failure: a 409 conflict means the tab is out of date.
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: [GUEST_KEY, clusterId, vmid] });
      void qc.invalidateQueries({ queryKey: MACHINES_KEY });
    },
  });
}

/**
 * Marks the machine's newest restore as looked at. The tab shows a refusal itself (409
 * firewall_differs offers the resend), so it opts out of the toast.
 */
export function useResolvePortalRestore(clusterId: string, vmid: number) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (v: { restoreId: string; body: ResolveStaffPortalRestore }) =>
      apiClient.post<{ resolved: boolean; firewall_restored: boolean }>(
        apiPath`/api/v1/clusters/${clusterId}/guests/${vmid}/portal/restores/${v.restoreId}/resolve`,
        v.body,
      ),
    // Also after a failure: a 409 means the tab is out of date.
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: [GUEST_KEY, clusterId, vmid] });
      void qc.invalidateQueries({ queryKey: MACHINES_KEY });
    },
  });
}

type GuestAction = "suspend" | "resume";

/** The row actions: a failure is the app's toast, which names the server's words. */
export function useGuestPortalAction(clusterId: string, vmid: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (action: GuestAction) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/guests/${vmid}/portal/${action}`,
      ),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: [GUEST_KEY, clusterId, vmid] });
      void qc.invalidateQueries({ queryKey: MACHINES_KEY });
    },
  });
}

/** What the tab showed of the guest holding the VMID; the server checks it still does. */
export interface ExpectedIdentity {
  expected_uid: string;
  expected_created_at: string;
  /** Go ahead although the container carries host-level access. */
  acknowledge_risks?: boolean;
}

export function useConfirmGuestIdentity(clusterId: string, vmid: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (expected: ExpectedIdentity) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/guests/${vmid}/portal/confirm-identity`,
        expected,
      ),
    onMutate: () => sessionScope(),
    // Its own report, so a changed guest reads in our words; none once the session that
    // asked has ended (a context a skipped onMutate leaves out is treated as ended).
    onError: (err, _expected, ended: (() => boolean) | undefined) => {
      if (ended === undefined || ended()) return;
      // The tab shows these risks with the way to go ahead.
      if (err instanceof ApiClientError && err.body.error === "container_risks")
        return;
      toast.error(
        err instanceof ApiClientError && err.body.error === "identity_changed"
          ? i18n.t("portal-admin:identityChanged")
          : describeError(err),
      );
    },
    // Also after a failure: the tab shows the guest as it is now.
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: [GUEST_KEY, clusterId, vmid] });
      void qc.invalidateQueries({ queryKey: MACHINES_KEY });
    },
  });
}

export function useDetachGuestPortal(clusterId: string, vmid: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/guests/${vmid}/portal`,
      ),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: [GUEST_KEY, clusterId, vmid] });
      void qc.invalidateQueries({ queryKey: MACHINES_KEY });
    },
  });
}

/** Staff add a person. The dialog shows a failure itself, so it opts out of the toast. */
export function useAddPortalPerson(clusterId: string, vmid: number) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (body: AddStaffPortalPerson) =>
      apiClient.post<{ mail: Exclude<PortalMailOutcome, "none"> }>(
        apiPath`/api/v1/clusters/${clusterId}/guests/${vmid}/portal/users`,
        body,
      ),
    // Also after a failure: a 409 means the tab is out of date.
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: [GUEST_KEY, clusterId, vmid] });
      void qc.invalidateQueries({ queryKey: MACHINES_KEY });
    },
  });
}

export function useRemovePortalPerson(clusterId: string, vmid: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (userId: string) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/guests/${vmid}/portal/users/${userId}`,
      ),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: [GUEST_KEY, clusterId, vmid] });
      void qc.invalidateQueries({ queryKey: MACHINES_KEY });
    },
  });
}

export function useResendPortalInvite(clusterId: string, vmid: number) {
  return useMutation({
    mutationFn: (userId: string) =>
      apiClient.post<{ mail: Exclude<PortalMailOutcome, "skipped"> }>(
        apiPath`/api/v1/clusters/${clusterId}/guests/${vmid}/portal/users/${userId}/resend`,
      ),
  });
}

export function useSendPortalPasswordReset(clusterId: string, vmid: number) {
  return useMutation({
    mutationFn: (userId: string) =>
      apiClient.post<{ mail: "sent" | "failed" }>(
        apiPath`/api/v1/clusters/${clusterId}/guests/${vmid}/portal/users/${userId}/password-reset`,
      ),
  });
}

// -- The Admin Portal page --

export function usePortalSettings() {
  return useQuery({
    queryKey: SETTINGS_KEY,
    queryFn: () =>
      apiClient.get<PortalSettings>(apiPath`/api/v1/portal-admin/settings`),
  });
}

/** The page shows a refusal's per-field details beside their fields, so no toast. */
export function useUpdatePortalSettings() {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (body: UpdatePortalSettings) =>
      apiClient.put<PortalSettings>(
        apiPath`/api/v1/portal-admin/settings`,
        body,
      ),
    onSuccess: (data) => {
      qc.setQueryData(SETTINGS_KEY, data);
    },
  });
}

/** Tests the saved mail channel, or the saved staff channel. */
export function useSendPortalTest(kind: "mail" | "notice") {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: () =>
      apiClient.post<{ sent: boolean; sent_to: string }>(
        apiPath`/api/v1/portal-admin/settings/${`test-${kind}`}`,
      ),
  });
}

export function usePortalMachines() {
  const interval = useRefreshInterval(30_000);
  return useQuery({
    queryKey: MACHINES_KEY,
    queryFn: () =>
      apiClient.page<PortalMachineRow>(apiPath`/api/v1/portal-admin/machines`),
    refetchInterval: interval,
  });
}

// -- The backup storages customers may restore from --

const storagesKey = (clusterId: string) =>
  ["portal-admin", "backup-storages", clusterId] as const;

/** A cluster's backup storages; a caller without the permission gets a 403. */
export function useBackupStorages(clusterId: string) {
  return useQuery({
    queryKey: storagesKey(clusterId),
    queryFn: () =>
      apiClient.list<PortalBackupStorage>(
        apiPath`/api/v1/clusters/${clusterId}/portal/backup-storages`,
      ),
  });
}

/** The section shows a failure itself, so no toast. */
export function useSaveBackupStorages(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (v: { storages: string[]; target: string }) =>
      apiClient.put<{ items: PortalBackupStorage[] }>(
        apiPath`/api/v1/clusters/${clusterId}/portal/backup-storages`,
        v,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: storagesKey(clusterId) });
    },
  });
}
