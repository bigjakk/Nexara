import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import { defaultMetricServerPort } from "../lib/metric-server-form";

export interface MetricServerConfig {
  id: string;
  type: string;
  server: string;
  port: number;
  disable?: number;
  proto?: string;
  path?: string;
  mtu?: number;
  timeout?: number;
  influxdbproto?: string;
  organization?: string;
  bucket?: string;
  "api-path-prefix"?: string;
  "max-body-size"?: number;
  "verify-certificate"?: number;
  "otel-protocol"?: string;
  "otel-path"?: string;
  "otel-timeout"?: number;
  "otel-verify-ssl"?: number;
  "otel-max-body-size"?: number;
  /** Base64 of JSON. The headers are never returned: they are write-only. */
  "otel-resource-attributes"?: string;
  "otel-compression"?: string;
  [key: string]: unknown;
}

export function useMetricServers(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "metric-servers"],
    queryFn: () =>
      apiClient.list<MetricServerConfig>(
        apiPath`/api/v1/clusters/${clusterId}/metric-servers`,
      ),
    enabled: clusterId.length > 0,
  });
}

/**
 * One server's whole configuration, the token blanked, for its Edit dialog.
 * Read afresh on every open (staleTime 0): every save sends server and port,
 * so a copy kept from an earlier open would write back a host changed since.
 */
export function useMetricServer(clusterId: string, id: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "metric-servers", id],
    queryFn: () =>
      apiClient.get<MetricServerConfig>(
        apiPath`/api/v1/clusters/${clusterId}/metric-servers/${id}`,
      ),
    enabled: clusterId.length > 0 && id.length > 0,
    staleTime: 0,
  });
}

// The metric server dialog shows a failure itself, and settles each save
// through useSaveOutcome, which toasts one that lands after it closed.
export function useCreateMetricServer(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (data: Record<string, string | number>) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/metric-servers`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "metric-servers"],
      });
    },
  });
}

export function useUpdateMetricServer(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      id,
      body,
    }: {
      id: string;
      body: Record<string, string | number>;
    }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/metric-servers/${id}`,
        body,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "metric-servers"],
      });
    },
  });
}

/**
 * The Enabled toggle of a row. Proxmox requires server and port on every
 * update, so they are read again just before it, rather than taken from a list
 * that may be older than an edit made since. A failure is the app's toast: the
 * row has nothing open to show it in.
 */
export function useSetMetricServerEnabled(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, enabled }: { id: string; enabled: boolean }) => {
      const path = apiPath`/api/v1/clusters/${clusterId}/metric-servers/${id}`;
      const now = await apiClient.get<MetricServerConfig>(path);
      return apiClient.put(path, {
        server: now.server,
        port:
          now.port || defaultMetricServerPort(now.type, now["otel-protocol"]),
        ...(enabled ? { delete: "disable" } : { disable: 1 }),
      });
    },
    onSettled: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "metric-servers"],
      });
    },
  });
}

export function useDeleteMetricServer(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/metric-servers/${id}`,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "metric-servers"],
      });
    },
  });
}
