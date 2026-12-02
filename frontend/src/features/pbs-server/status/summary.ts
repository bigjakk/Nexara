import { pbsWorkerId } from "@/features/backup/lib/pbs-live-tasks";
import type { PBSTask } from "@/features/backup/types/backup";

/** One Task Summary row's counts. */
export interface SummaryCount {
  ok: number;
  warning: number;
  error: number;
}

/** GET /pbs-servers/:id/task-summary. */
export interface PBSTaskSummary {
  days: number;
  counts: Record<string, SummaryCount>;
  longest: (PBSTask & { duration: number })[];
  /** The window's start, Unix seconds. */
  since: number;
  /** More tasks fell in the window than the summary reads. */
  truncated: boolean;
}

/** The seven types of PBS's Task Summary, in its order, with the typefilter that lists them. */
export const SUMMARY_TYPES = [
  { type: "backup", filter: "backup" },
  { type: "prune", filter: "prune" },
  { type: "garbage_collection", filter: "garbage_collection" },
  { type: "sync", filter: "sync" },
  { type: "verify", filter: "verif" },
  { type: "tape-backup", filter: "tape-backup" },
  { type: "tape-restore", filter: "tape-restore" },
] as const;

/** The Tasks tab, filtered to one type and result: where a summary count leads. */
export function tasksLink(
  pbsId: string,
  filter: string,
  result: keyof SummaryCount,
  since: number,
): string {
  const query = new URLSearchParams({
    tab: "tasks",
    type: filter,
    result,
    since: String(since),
  });
  return `/backup/pbs/${encodeURIComponent(pbsId)}?${query.toString()}`;
}

/** A task's one-line name, as PBS's Dashboard lists it: its type and what it ran on. */
export function taskTitle(task: { worker_type: string; upid: string }): string {
  const worker = pbsWorkerId(task.upid);
  return worker === "" ? task.worker_type : `${task.worker_type} ${worker}`;
}
