import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

const metricsKey = (pbsId: string) =>
  [...pbsHostKey(pbsId), "metric-servers"] as const;

export type PBSMetricKind = "influxdb-http" | "influxdb-udp";

/** An entry of PBS's metric server list; `enable` is true unless PBS said false. */
export interface PBSMetricServer {
  name: string;
  type: PBSMetricKind;
  enable: boolean;
  server: string;
  comment?: string;
}

/** An InfluxDB HTTP server as PBS reads it: it never returns the token. */
export interface PBSInfluxHTTP {
  name: string;
  url: string;
  enable: boolean;
  organization?: string;
  bucket?: string;
  "max-body-size"?: number;
  "verify-tls"?: boolean;
  comment?: string;
}

export interface PBSInfluxUDP {
  name: string;
  host: string;
  enable: boolean;
  mtu?: number;
  comment?: string;
}

/** One server and the save token of metricserver.cfg, sent back with a change. */
export interface PBSMetricRead<T> {
  server: T;
  save_token: string;
}

export function usePBSMetricServers(pbsId: string) {
  return useQuery({
    queryKey: [...metricsKey(pbsId), "list"],
    queryFn: () =>
      apiClient.list<PBSMetricServer>(
        apiPath`/api/v1/pbs-servers/${pbsId}/metric-servers`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
  });
}

/** The server an editor opens on, read fresh, with its save token. */
export function usePBSMetricServer<T>(
  pbsId: string,
  kind: PBSMetricKind,
  name: string | null,
) {
  return useQuery({
    queryKey: [...metricsKey(pbsId), kind, name],
    queryFn: () =>
      apiClient.get<PBSMetricRead<T>>(
        apiPath`/api/v1/pbs-servers/${pbsId}/metric-servers/${kind}/${name ?? ""}`,
      ),
    enabled: pbsId.length > 0 && name !== null,
    retry: false,
  });
}

/** A create or change body, PBS's names. The token is write-only. */
export interface PBSMetricBody {
  enable?: boolean;
  comment?: string;
  url?: string;
  organization?: string;
  bucket?: string;
  token?: string;
  "max-body-size"?: number;
  host?: string;
  mtu?: number;
  delete?: string[];
  save_token?: string;
}

/** Create (POST) or change (PUT) a server; the dialog shows a failure and the token is not kept. */
export function useSavePBSMetricServer(pbsId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    gcTime: 0,
    mutationFn: ({
      kind,
      name,
      create,
      body,
    }: {
      kind: PBSMetricKind;
      name: string;
      create: boolean;
      body: PBSMetricBody;
    }) =>
      create
        ? apiClient.post(
            apiPath`/api/v1/pbs-servers/${pbsId}/metric-servers/${kind}`,
            { name, ...body },
          )
        : apiClient.put(
            apiPath`/api/v1/pbs-servers/${pbsId}/metric-servers/${kind}/${name}`,
            body,
          ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: metricsKey(pbsId) });
    },
  });
}

/** Remove a server. The save token of a fresh read makes a changed file refuse it. */
export function useDeletePBSMetricServer(pbsId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({
      kind,
      name,
    }: {
      kind: PBSMetricKind;
      name: string;
    }) => {
      const read = await apiClient.get<PBSMetricRead<unknown>>(
        apiPath`/api/v1/pbs-servers/${pbsId}/metric-servers/${kind}/${name}`,
      );
      return apiClient.delete(
        apiPath`/api/v1/pbs-servers/${pbsId}/metric-servers/${kind}/${name}?save_token=${read.save_token}`,
      );
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: metricsKey(pbsId) });
    },
  });
}
