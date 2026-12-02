import { useEffect, useRef } from "react";
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { apiClient, type ListResponse } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { saveTextFile } from "@/lib/download";
import { pbsUpidStart } from "../lib/pbs-live-tasks";
import type { PBSTaskLogEntry, PBSTaskStatus } from "../types/backup";

/** A task's log as the server answers it with test_status: `active` is whether
 *  the task's worker still runs, read with the log. */
export type PBSTaskLogPage = ListResponse<PBSTaskLogEntry> & {
  active?: boolean;
};

/**
 * One PBS task's log, read with test_status so the same answer says whether
 * the task is still running. The one read both the log panel and
 * useFollowPBSTask make, under one key.
 */
export function pbsTaskLogQueryOptions(pbsId: string, upid: string) {
  return queryOptions({
    queryKey: ["pbs-servers", pbsId, "tasks", upid, "log"],
    queryFn: () =>
      apiClient.page<PBSTaskLogEntry>(
        apiPath`/api/v1/pbs-servers/${pbsId}/tasks/${upid}/log?test_status=true`,
      ) as Promise<PBSTaskLogPage>,
    enabled: pbsId.length > 0 && upid.length > 0,
  });
}

/**
 * One PBS task's status: "running", or "stopped" with its exitstatus. Read
 * again every two seconds until it stops or the read fails, as PBS's own task
 * viewer polls it; the rate is part of watching a task, not a general refresh.
 * `poll` false reads it once, for a caller that learns the task has ended from
 * its log (useFollowPBSTask).
 */
export function usePBSTaskStatus(pbsId: string, upid: string, poll = true) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "tasks", upid, "status"],
    queryFn: () =>
      apiClient.get<PBSTaskStatus>(
        apiPath`/api/v1/pbs-servers/${pbsId}/tasks/${upid}`,
      ),
    enabled: pbsId.length > 0 && upid.length > 0,
    refetchInterval: (query) =>
      !poll ||
      query.state.status === "error" ||
      query.state.data?.status === "stopped"
        ? false
        : 2_000,
  });
}

/**
 * Follows one PBS task as PBS's task viewer does (widget-toolkit
 * window/TaskViewer.js): its log is read every two seconds with test_status,
 * one request a tick, and the same answer says when the worker has ended. Then
 * every read of the server is redone, once, as Proxmox VE's task dialog does:
 * the status (how it ended), the lines written after the last read, and what
 * the task changed. A task already over at the first read ends there too. The
 * status is read once at the start; the returned query is that read.
 * `enabled` false follows nothing.
 */
export function useFollowPBSTask(pbsId: string, upid: string, enabled = true) {
  const target = enabled ? upid : "";
  const queryClient = useQueryClient();
  const statusQuery = usePBSTaskStatus(pbsId, target, false);
  const { data: log } = useQuery({
    ...pbsTaskLogQueryOptions(pbsId, target),
    refetchInterval: (query) =>
      query.state.status === "error" || query.state.data?.active === false
        ? false
        : 2_000,
  });
  const active = log?.active;
  const ended = useRef("");
  useEffect(() => {
    if (active !== false || ended.current === target) return;
    ended.current = target;
    void queryClient.invalidateQueries({ queryKey: ["pbs-servers", pbsId] });
  }, [active, target, pbsId, queryClient]);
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
