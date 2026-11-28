import { useEffect, useRef } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { saveTextFile } from "@/lib/download";
import { pbsUpidStart } from "../lib/pbs-live-tasks";
import type { PBSTaskLogEntry, PBSTaskStatus } from "../types/backup";

/**
 * One PBS task's status: "running", or "stopped" with its exitstatus. Read
 * again every two seconds until it stops or the read fails, as PBS's own task
 * viewer polls it; the rate is part of watching a task, not a general refresh.
 */
export function usePBSTaskStatus(pbsId: string, upid: string) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "tasks", upid, "status"],
    queryFn: () =>
      apiClient.get<PBSTaskStatus>(
        apiPath`/api/v1/pbs-servers/${pbsId}/tasks/${upid}`,
      ),
    enabled: pbsId.length > 0 && upid.length > 0,
    refetchInterval: (query) =>
      query.state.status === "error" || query.state.data?.status === "stopped"
        ? false
        : 2_000,
  });
}

/**
 * Follows one PBS task as PBS's task viewer does (widget-toolkit
 * window/TaskViewer.js), through its status: while it runs each status read
 * re-reads its log (usePBSTaskLog's key), and once it ends every read of the
 * server is redone, once, as Proxmox VE's task dialog does, so what the task
 * changed shows. A task already over at the first read ends there too.
 * `enabled` false follows nothing.
 */
export function useFollowPBSTask(pbsId: string, upid: string, enabled = true) {
  const statusQuery = usePBSTaskStatus(pbsId, enabled ? upid : "");
  const state = statusQuery.data?.status;
  const queryClient = useQueryClient();
  const previous = useRef<string | undefined>(undefined);
  useEffect(() => {
    const was = previous.current;
    previous.current = state;
    if (was === "running" && state === "running") {
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", pbsId, "tasks", upid, "log"],
        exact: true,
      });
    } else if (state === "stopped" && was !== "stopped") {
      void queryClient.invalidateQueries({ queryKey: ["pbs-servers", pbsId] });
    }
  }, [statusQuery.dataUpdatedAt, state, pbsId, upid, queryClient]);
  return statusQuery;
}

/** The most lines one read of the log takes here: the server's page. */
const PBS_TASK_LOG_PAGE_LINES = 5000;

/**
 * The name PBS gives a downloaded task log, task-<node>-<type>-<start>.log
 * with the start in UTC (src/api2/node/tasks.rs read_task_log), read from the
 * UPID: UPID:<node>:<pid>:<pstart>:<task>:<start>:<type>:<id>:<user>:.
 */
export function pbsTaskLogFileName(upid: string): string {
  const [, node = "", , , , , type = ""] = upid.split(":");
  const start = pbsUpidStart(upid);
  if (node === "" || type === "" || start === undefined) return "task.log";
  const time = new Date(start * 1000).toISOString().replace(/\.\d{3}Z$/, "Z");
  return `task-${node}-${type}-${time}.log`;
}

/**
 * Saves a PBS task's whole log as PBS's task viewer Download does, built from
 * Nexara's log pages rather than PBS's download=1: each read starts at the
 * line after the last (PBS counts from 1), until one comes back short.
 */
export async function downloadPBSTaskLog(
  pbsId: string,
  upid: string,
): Promise<void> {
  const lines: string[] = [];
  for (;;) {
    const page = await apiClient.page<PBSTaskLogEntry>(
      apiPath`/api/v1/pbs-servers/${pbsId}/tasks/${upid}/log?start=${lines.length + 1}&limit=${PBS_TASK_LOG_PAGE_LINES}`,
    );
    for (const line of page.items) lines.push(line.t);
    if (page.items.length < PBS_TASK_LOG_PAGE_LINES) break;
  }
  saveTextFile(pbsTaskLogFileName(upid), lines.map((l) => `${l}\n`).join(""));
}

/** Download of a stopped task's log; a failure is the mutation cache's one toast. */
export function useDownloadPBSTaskLog() {
  return useMutation({
    mutationFn: ({ pbsId, upid }: { pbsId: string; upid: string }) =>
      downloadPBSTaskLog(pbsId, upid),
  });
}
