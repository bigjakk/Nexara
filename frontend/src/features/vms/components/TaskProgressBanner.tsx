import { useEffect, useRef } from "react";
import { Loader2, CheckCircle2, XCircle } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { useTaskStatus } from "@/features/tasks/api/tasks-queries";
import { ApiClientError } from "@/lib/api-client";

interface TaskProgressBannerProps {
  clusterId: string;
  upid: string | null;
  onComplete?: (success: boolean, exitStatus?: string) => void;
  description?: string;
}

export function TaskProgressBanner({
  clusterId,
  upid,
  onComplete,
}: TaskProgressBannerProps) {
  const { data: task, error } = useTaskStatus(clusterId, upid);
  const queryClient = useQueryClient();
  // Starting a task can need less than viewing tasks (manage:node, not view:task).
  const unfollowable =
    !task && error instanceof ApiClientError && error.status === 403;

  const isStopped = task?.status === "stopped";
  const isOk =
    isStopped &&
    (task.exit_status === "OK" ||
      task.exit_status === "" ||
      task.exit_status.startsWith("WARNINGS"));
  const isFailed = isStopped && !isOk;

  // Track whether we've already fired onComplete for this UPID.
  const firedRef = useRef<string | null>(null);

  useEffect(() => {
    if (isStopped && upid && firedRef.current !== upid) {
      firedRef.current = upid;
      void queryClient.invalidateQueries({
        queryKey: ["recent-activity"],
      });
      onComplete?.(isOk, task.exit_status);
    }
  }, [isStopped, isOk, upid, onComplete, queryClient, task]);

  if (!upid) return null;

  return (
    <div
      role="status"
      className="flex items-center gap-2 rounded-[10px] bg-info/10 px-3.5 py-2.5 text-sm"
    >
      {unfollowable && (
        <span>
          Task started. You may not view tasks, so its progress isn&apos;t
          shown.
        </span>
      )}
      {!isStopped && !unfollowable && (
        <>
          <Loader2 className="h-4 w-4 animate-spin text-info" />
          <div className="flex flex-1 items-center gap-2">
            <span>
              Task running
              {task?.progress != null
                ? `… ${String(Math.round(task.progress * 100))}%`
                : "…"}
            </span>
            <span className="text-xs text-muted-foreground">{task?.type}</span>
            {task?.progress != null && (
              <div className="ml-auto h-2 w-32 overflow-hidden rounded-full bg-muted">
                <div
                  className="h-full rounded-full bg-info transition-all duration-300"
                  style={{
                    width: `${String(Math.round(task.progress * 100))}%`,
                  }}
                />
              </div>
            )}
          </div>
        </>
      )}
      {isOk && (
        <>
          <CheckCircle2 className="h-4 w-4 text-emerald-500" />
          <span>Task completed successfully</span>
        </>
      )}
      {isFailed && (
        <>
          <XCircle className="h-4 w-4 text-red-500" />
          <span>
            Task failed{task.exit_status ? `: ${task.exit_status}` : ""}
          </span>
        </>
      )}
    </div>
  );
}
