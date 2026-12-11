import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { saveTextFile } from "@/lib/download";
import type { TaskLogLine } from "../api/tasks-queries";

/** The most lines one read of the log route returns (proxmox.TaskLogPageLines). */
const TASK_LOG_PAGE_LINES = 5000;

const NO_CONTENT = "no content";

/**
 * The name Proxmox gives a downloaded task log, task-<node>-<type>-<start>.log
 * with the start in UTC (pve-manager PVE/API2/Tasks.pm read_task_log), read
 * from the UPID: UPID:<node>:<pid>:<pstart>:<starttime>:<type>:<id>:<user>:,
 * its times in hex.
 */
export function taskLogFileName(upid: string): string {
  const [, node = "", , , start = "", type = ""] = upid.split(":");
  const at = new Date(Number.parseInt(start, 16) * 1000);
  if (node === "" || type === "" || Number.isNaN(at.getTime())) {
    return "task.log";
  }
  const time = at.toISOString().replace(/\.\d{3}Z$/, "Z");
  return `task-${node}-${type}-${time}.log`;
}

/**
 * Saves a task's whole log as Proxmox's task viewer Download does. It is built
 * from the log route's pages, which Nexara redacts, rather than Proxmox's
 * download=1, which streams the raw file: each read starts where the last one
 * ended, until one comes back short.
 */
export async function downloadTaskLog(
  clusterId: string,
  upid: string,
): Promise<void> {
  const lines: string[] = [];
  for (;;) {
    const params = new URLSearchParams();
    if (lines.length > 0) params.set("start", String(lines.length));
    const page = await apiClient.list<TaskLogLine>(
      apiPath`/api/v1/clusters/${clusterId}/tasks/${upid}/log?${params}`,
    );
    // An empty log reads as this one line (pve-common Tools.pm dump_logfile
    // "no content"); Proxmox's download=1 streams the file, which is empty.
    if (lines.length === 0 && page.length === 1 && page[0]?.t === NO_CONTENT) {
      break;
    }
    for (const line of page) lines.push(line.t);
    if (page.length < TASK_LOG_PAGE_LINES) break;
  }
  saveTextFile(taskLogFileName(upid), lines.map((l) => `${l}\n`).join(""));
}
