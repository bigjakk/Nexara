import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiClientError, apiClient, apiFetch } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { saveBlob, startDownload } from "@/lib/download";
import { dispositionFilename, refusalMessage } from "@/lib/file-answer";

/** What one of Nexara's own logs has on disk. */
export interface SupportLog {
  size_bytes: number;
  /** When its oldest file was begun; null when nothing is kept. */
  since: string | null;
  /** Why it is not being written, "" while it is. */
  problem: string;
}

export interface SupportLogs {
  /** False when the install keeps no log files (LOG_RETENTION is 0). */
  kept: boolean;
  /** How long a line is kept (LOG_RETENTION); 0 when every line is. */
  retention_seconds: number;
  /** The volume is nearly full, so the oldest files are being removed. */
  nearly_full: boolean;
  /** What LOG_LEVEL says. */
  level: string;
  /** When verbose logging ends; null while it is off. */
  verbose_until: string | null;
  server_log: SupportLog;
  access_log: SupportLog;
}

export const SUPPORT_RANGES = ["1h", "24h", "7d", "all"] as const;
export type SupportRange = (typeof SUPPORT_RANGES)[number];

const LOGS_KEY = ["support-logs"];

export function useSupportLogs() {
  return useQuery({
    queryKey: LOGS_KEY,
    queryFn: () => apiClient.get<SupportLogs>(apiPath`/api/v1/support/logs`),
    // Verbose logging ends by itself: look again a moment after. Within the
    // hour, as a browser's clock can be wrong by more than a timer holds.
    refetchInterval: ({ state }) => {
      const until = state.data?.verbose_until;
      if (until === undefined || until === null) return false;
      const left = Date.parse(until) - Date.now();
      return Math.min(Math.max(left, 0), 3_600_000) + 5000;
    },
  });
}

export const VERBOSE_DURATIONS = ["15m", "1h", "24h"] as const;
export type VerboseDuration = (typeof VERBOSE_DURATIONS)[number];

/** Turns verbose logging on for a while, or off with null. A failure is the app's toast. */
export function useSetVerboseLogging() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (duration: VerboseDuration | null) =>
      duration === null
        ? apiClient.delete(apiPath`/api/v1/support/verbose-logging`)
        : apiClient.put(apiPath`/api/v1/support/verbose-logging`, { duration }),
    // Awaited, so the button is busy until the page says what holds now.
    onSettled: () => qc.invalidateQueries({ queryKey: LOGS_KEY }),
  });
}

/** Statuses that say the server has no ticket service: it needs Redis. */
const NO_TICKETS = [404, 405, 503];

/**
 * Downloads the support bundle. The browser streams it to disk with a one-use
 * ticket, however large it is: "ticket" says that it has been started. Without
 * Redis there are no tickets, and a support bundle is wanted then too, so the
 * page fetches the file itself: "saved". One that breaks off on the way rejects
 * rather than saving a short file. A failure is the app's toast.
 */
export function useDownloadSupportBundle() {
  return useMutation({
    mutationFn: async (ask: {
      range: SupportRange;
      accessLog: boolean;
    }): Promise<"ticket" | "saved"> => {
      try {
        const { ticket } = await apiClient.post<{ ticket: string }>(
          apiPath`/api/v1/support/bundle`,
          { range: ask.range, access_log: ask.accessLog },
        );
        startDownload(apiPath`/api/v1/downloads/${ticket}`);
        return "ticket";
      } catch (err) {
        if (!(
          err instanceof ApiClientError && NO_TICKETS.includes(err.status)
        )) {
          throw err;
        }
      }
      const params = new URLSearchParams({
        range: ask.range,
        access_log: String(ask.accessLog),
      });
      const res = await apiFetch(apiPath`/api/v1/support/bundle?${params}`, {
        credentials: "same-origin",
      });
      if (!res.ok) {
        throw new Error(
          await refusalMessage(res, "Failed to build the support bundle"),
        );
      }
      saveBlob(
        dispositionFilename(res.headers.get("Content-Disposition")) ||
          "nexara-support.zip",
        await res.blob(),
      );
      return "saved";
    },
  });
}
