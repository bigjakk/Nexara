import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

const trafficKey = (pbsId: string) =>
  [...pbsHostKey(pbsId), "traffic-control"] as const;

/** PBS's refresh of the Rate In/Out Used columns (config/TrafficControlView.js). */
const REFRESH_MS = 5_000;

/** A rule. Rates are PBS's own text ("10 MiB"); the current rates come only with the list. */
export interface PBSTrafficRule {
  name: string;
  comment?: string;
  network: string[];
  "rate-in"?: string;
  "burst-in"?: string;
  "rate-out"?: string;
  "burst-out"?: string;
  timeframe?: string[];
  users?: string[];
  /** Bytes per second. */
  "cur-rate-in"?: number;
  "cur-rate-out"?: number;
}

export interface PBSTrafficList {
  items: PBSTrafficRule[];
  total: number;
  /** The digest of traffic-control.cfg, sent back with a change. */
  digest: string;
}

/** The rules, refreshed while the tab is visible, as PBS's own view does. */
export function usePBSTrafficRules(pbsId: string) {
  return useQuery({
    queryKey: [...trafficKey(pbsId), "list"],
    queryFn: () =>
      apiClient.get<PBSTrafficList>(
        apiPath`/api/v1/pbs-servers/${pbsId}/traffic-control`,
      ),
    enabled: pbsId.length > 0,
    refetchInterval: REFRESH_MS,
    retry: false,
  });
}

/** One rule with the digest of the file, for the editor to send back. */
export function usePBSTrafficRule(pbsId: string, name: string | null) {
  return useQuery({
    queryKey: [...trafficKey(pbsId), "rule", name],
    queryFn: () =>
      apiClient.get<PBSTrafficRule & { digest: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/traffic-control/${name ?? ""}`,
      ),
    enabled: pbsId.length > 0 && name !== null,
    retry: false,
  });
}

/** A create or change body, PBS's names. */
export interface PBSTrafficBody {
  comment?: string;
  "rate-in"?: string;
  "burst-in"?: string;
  "rate-out"?: string;
  "burst-out"?: string;
  network?: string[];
  timeframe?: string[];
  users?: string[];
  delete?: string[];
  digest?: string;
}

/** Create (POST) or change (PUT) a rule; the dialog shows a failure. */
export function useSavePBSTrafficRule(pbsId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      name,
      create,
      body,
    }: {
      name: string;
      create: boolean;
      body: PBSTrafficBody;
    }) =>
      create
        ? apiClient.post(
            apiPath`/api/v1/pbs-servers/${pbsId}/traffic-control`,
            { name, ...body },
          )
        : apiClient.put(
            apiPath`/api/v1/pbs-servers/${pbsId}/traffic-control/${name}`,
            body,
          ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: trafficKey(pbsId) });
    },
  });
}

/** Remove a rule; the digest of the list it was chosen from makes a changed file refuse it. */
export function useDeletePBSTrafficRule(pbsId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ name, digest }: { name: string; digest: string }) =>
      apiClient.delete(
        apiPath`/api/v1/pbs-servers/${pbsId}/traffic-control/${name}?digest=${digest}`,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: trafficKey(pbsId) });
    },
  });
}
